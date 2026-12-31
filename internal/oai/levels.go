package oai

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strings"
)

// Уровни рассуждения у серверов API OpenAI (этап 135).
//
// Единого пути нет: llama-server отдаёт их в /props, LiteLLM — в
// /model_group/info (только объявленные в настройках шлюза), vLLM и SGLang не
// отдают вовсе. Последний путь — проба: уровень, который шаблон модели не
// знает, он отвергает и перечисляет свои («Unexpected reasoning effort max.
// Supported types are xhigh (default), medium, and low.», vLLM 0.32.0 с Qwen3.8,
// снято 27.12.2026). Формулировка принадлежит шаблону, а не движку: не
// разобралась — уровни неизвестны.

// probeEffort — уровень пробы: перечислен в схеме vLLM, а шаблон Qwen3.8 его не
// знает. Модель, которая его принимает, выдаст на пробу один токен.
const probeEffort = "max"

// unknownEffort — слово, которое не уровень ни у одного движка.
const unknownEffort = "ollchat-probe"

var (
	supportedTypes = regexp.MustCompile(`Supported types are ([^.\\"]+)`)
	useList        = regexp.MustCompile(`unknown reasoning effort '[^']*': use ([^.\\"]+)`)
)

// effortRank — порядок показа уровней; незнакомые идут после, как пришли.
var effortRank = []string{"off", "none", "minimal", "low", "medium", "high", "xhigh", "max"}

// SortEfforts выстраивает уровни от меньшего к большему.
func SortEfforts(levels []string) {
	rank := func(s string) int {
		if i := slices.Index(effortRank, s); i >= 0 {
			return i
		}
		return len(effortRank)
	}
	slices.SortStableFunc(levels, func(a, b string) int { return rank(a) - rank(b) })
}

// ThinkLevels выясняет у сервера уровни модели и умолчание. Пустые значения —
// не узнали; это не ошибка.
func (c *Client) ThinkLevels(ctx context.Context, model string) (levels []string, def string) {
	if levels, def = c.listedLevels(ctx, model); len(levels) == 0 {
		levels = c.propsLevels(ctx)
	}
	if len(levels) == 0 {
		levels = c.gatewayLevels(ctx, model)
	}
	if len(levels) == 0 {
		levels, def = c.probeLevels(ctx, model)
	}
	// «none» — это «не рассуждать»: для него у клиента есть свой выключатель.
	levels = slices.DeleteFunc(levels, func(s string) bool { return s == "none" })
	SortEfforts(levels)
	return levels, def
}

// listedLevels — уровни из самого списка моделей: Basalt кладёт в /v1/models
// объект reasoning с перечнем и умолчанием (снято вживую на Spark, этап 136).
func (c *Client) listedLevels(ctx context.Context, model string) ([]string, string) {
	var p struct {
		Data []struct {
			ID        string `json:"id"`
			Reasoning struct {
				Efforts []string `json:"supported_efforts"`
				Default string   `json:"default_effort"`
			} `json:"reasoning"`
		} `json:"data"`
	}
	if !c.getRoot(ctx, "/v1/models", &p) {
		return nil, ""
	}
	for _, d := range p.Data {
		if d.ID == model {
			return d.Reasoning.Efforts, d.Reasoning.Default
		}
	}
	return nil, ""
}

// getRoot читает JSON с пути от корня сервера: /props и /model_group/info
// лежат не под /v1.
func (c *Client) getRoot(ctx context.Context, path string, out any) bool {
	req, err := c.newRequest(ctx, http.MethodGet, path, nil)
	if err != nil {
		return false
	}
	req.URL, err = req.URL.Parse(strings.TrimSuffix(c.apiURL, "/v1") + path)
	if err != nil {
		return false
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode == http.StatusOK &&
		json.NewDecoder(io.LimitReader(resp.Body, c.maxBody)).Decode(out) == nil
}

func (c *Client) propsLevels(ctx context.Context) []string {
	var p struct {
		Caps struct {
			Levels []string `json:"reasoning_effort_levels"`
		} `json:"chat_template_caps"`
	}
	if !c.getRoot(ctx, "/props", &p) {
		return nil
	}
	return p.Caps.Levels
}

func (c *Client) gatewayLevels(ctx context.Context, model string) []string {
	var p struct {
		Data []struct {
			Group   string   `json:"model_group"`
			Efforts []string `json:"supported_reasoning_efforts"`
		} `json:"data"`
	}
	if !c.getRoot(ctx, "/model_group/info", &p) {
		return nil
	}
	for _, d := range p.Data {
		if d.Group == model {
			return d.Efforts
		}
	}
	return nil
}

func (c *Client) probeLevels(ctx context.Context, model string) ([]string, string) {
	body := map[string]any{"model": model, "max_tokens": 1, "stream": false,
		"reasoning_effort": probeEffort,
		"messages":         []any{map[string]any{"role": "user", "content": "2+2?"}}}
	if c.user != "" {
		body["user"] = c.user
	}
	r := c.probe(ctx, body)
	if r.err != nil {
		return nil, ""
	}
	if r.code == http.StatusBadRequest {
		return parseSupportedTypes(string(r.body))
	}
	if r.code != http.StatusOK {
		return nil, ""
	}
	// Уровень пробы принят. Strata называет свой список только в отказе на
	// слово, которого нет ни у кого (снято вживую на Spark, этап 136).
	body["reasoning_effort"] = unknownEffort
	if r = c.probe(ctx, body); r.err != nil || r.code != http.StatusBadRequest {
		return nil, ""
	}
	return parseUseList(string(r.body)), ""
}

// parseUseList разбирает «unknown reasoning effort 'x': use none, low or high».
func parseUseList(body string) (levels []string) {
	m := useList.FindStringSubmatch(body)
	if m == nil {
		return nil
	}
	for _, part := range strings.Split(strings.ReplaceAll(m[1], " or ", ","), ",") {
		if words := strings.Fields(part); len(words) == 1 {
			levels = append(levels, words[0])
		}
	}
	return levels
}

// parseSupportedTypes разбирает «… Supported types are xhigh (default), medium,
// and low. …».
func parseSupportedTypes(body string) (levels []string, def string) {
	m := supportedTypes.FindStringSubmatch(body)
	if m == nil {
		return nil, ""
	}
	for _, part := range strings.Split(m[1], ",") {
		words := strings.Fields(strings.TrimPrefix(strings.TrimSpace(part), "and "))
		if len(words) == 0 {
			continue
		}
		levels = append(levels, words[0])
		if len(words) > 1 && words[1] == "(default)" {
			def = words[0]
		}
	}
	return levels, def
}
