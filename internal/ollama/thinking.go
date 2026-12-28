package ollama

import (
	"encoding/json"
	"slices"
	"strings"
)

// Уровень рассуждения (этап 135).
//
// Выбор пользователя — одна строка: "" — как решит сервер, "on" и "off" —
// включить и выключить, иначе имя уровня ("low", "xhigh", …). Общего набора
// уровней у моделей нет: у qwen3.8 — low, medium, xhigh, у inkling-mini —
// шесть других, у glm только выключатель. Поэтому список берётся у сервера
// или из настроек, а не из кода.

const (
	// ThinkOn — рассуждать, уровень выбирает сервер.
	ThinkOn = "on"
	// ThinkOff — не рассуждать.
	ThinkOff = "off"
)

// ThinkingInfo — что модель умеет по части рассуждения: объект thinking ответа
// /api/show у Ollama; у серверов API OpenAI его собирает chatclient.
type ThinkingInfo struct {
	// Values — допустимые значения; false и true из ответа сервера лежат здесь
	// как "off" и "on". Пусто — список неизвестен.
	Values []string
	// Default — что сервер возьмёт, если уровень не задан; пусто — неизвестно.
	Default string
}

// UnmarshalJSON принимает в values и default и строки, и логические значения.
func (t *ThinkingInfo) UnmarshalJSON(b []byte) error {
	var raw struct {
		Values  []any `json:"values"`
		Default any   `json:"default"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	*t = ThinkingInfo{Default: thinkWord(raw.Default)}
	for _, v := range raw.Values {
		// У qwen4 в списке и false, и "off" — это одно и то же.
		if w := thinkWord(v); w != "" && !slices.Contains(t.Values, w) {
			t.Values = append(t.Values, w)
		}
	}
	return nil
}

func thinkWord(v any) string {
	switch x := v.(type) {
	case bool:
		if x {
			return ThinkOn
		}
		return ThinkOff
	case string:
		return x
	}
	return ""
}

// NormalizeThink приводит набранное человеком или записанное в настройках
// к выбору уровня.
func NormalizeThink(s string) string {
	switch s = strings.ToLower(strings.TrimSpace(s)); s {
	case "on", "true", "1", "вкл", "да":
		return ThinkOn
	case "off", "false", "0", "выкл", "нет":
		return ThinkOff
	case "default", "умолчание":
		return ""
	}
	return s
}

// Reasons — рассуждает ли модель вообще: список из одного "off" значит «нет».
// Неизвестный список не отрицает.
func (t *ThinkingInfo) Reasons() bool {
	return t == nil || len(t.Values) != 1 || t.Values[0] != ThinkOff
}

// Supports — можно ли отправить модели такой выбор. Неизвестный список
// пропускает всё: судить не по чему. "on" годится всякой модели, у которой
// есть хоть одно значение, кроме выключенного.
func (t *ThinkingInfo) Supports(level string) bool {
	switch {
	case t == nil || len(t.Values) == 0 || level == "":
		return true
	case level == ThinkOn:
		return t.Reasons()
	}
	return slices.Contains(t.Values, level)
}

// SetThinking кладёт выбор уровня в запрос: выключатель — в Think, имя уровня —
// в Effort.
func (r *ChatRequest) SetThinking(level string) {
	r.Think, r.Effort = nil, ""
	switch level {
	case "":
	case ThinkOn, ThinkOff:
		v := level == ThinkOn
		r.Think = &v
	default:
		r.Effort = level
	}
}

// MarshalJSON: у Ollama уровень — строка в том же поле think, что и выключатель.
func (r ChatRequest) MarshalJSON() ([]byte, error) {
	type plain ChatRequest
	if r.Effort == "" {
		return json.Marshal(plain(r))
	}
	// Поле внешней структуры перекрывает вложенное с тем же именем.
	return json.Marshal(struct {
		plain
		Think string `json:"think"`
	}{plain(r), r.Effort})
}
