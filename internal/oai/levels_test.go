package oai

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/Cyber-Watcher/ollchat/internal/ollama"
)

// Тело отказа — как снято с LiteLLM поверх vLLM 0.32.0 27.12.2026.
const effortRefusal = `{"error":{"message":"litellm.BadRequestError: Hosted_vllmException - ` +
	`{\"error\":{\"message\":\"Unexpected reasoning effort max. Supported types are xhigh (default), ` +
	`medium, and low.\",\"code\":400}}. Received Model Group=m","code":"400"}}`

func TestThinkLevels(t *testing.T) {
	cases := []struct {
		name   string
		props  string
		group  string
		status int
		refuse string
		levels []string
		def    string
	}{
		{name: "llama-server: /props", props: `{"chat_template_caps":{"reasoning_effort_levels":["low","high"]}}`,
			levels: []string{"low", "high"}},
		{name: "LiteLLM: объявленные уровни",
			group:  `{"data":[{"model_group":"m","supported_reasoning_efforts":["high","low"]}]}`,
			levels: []string{"low", "high"}},
		{name: "vLLM: отказ пробы", group: `{"data":[{"model_group":"m","supported_reasoning_efforts":null}]}`,
			status: http.StatusBadRequest, refuse: effortRefusal,
			levels: []string{"low", "medium", "xhigh"}, def: "xhigh"},
		{name: "уровень пробы принят", status: http.StatusOK, refuse: `{}`},
		{name: "отказ другими словами", status: http.StatusBadRequest, refuse: `{"error":"bad effort"}`},
	}
	for _, c := range cases {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/props":
				if c.props == "" {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				_, _ = io.WriteString(w, c.props)
			case "/model_group/info":
				if c.group == "" {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				_, _ = io.WriteString(w, c.group)
			case "/v1/chat/completions":
				var body map[string]any
				_ = json.NewDecoder(r.Body).Decode(&body)
				if body["reasoning_effort"] != probeEffort || body["max_tokens"] != float64(1) {
					t.Errorf("%s: тело пробы %v", c.name, body)
				}
				w.WriteHeader(c.status)
				_, _ = io.WriteString(w, c.refuse)
			default:
				t.Errorf("%s: лишний путь %s", c.name, r.URL.Path)
			}
		}))
		cl := New(ts.URL, "", 0, 0, 0, nil)
		levels, def := cl.ThinkLevels(context.Background(), "m")
		ts.Close()
		if !reflect.DeepEqual(levels, c.levels) || def != c.def {
			t.Errorf("%s: уровни %q, умолчание %q; ждали %q и %q", c.name, levels, def, c.levels, c.def)
		}
	}
}

func TestRequestReasoningEffort(t *testing.T) {
	req := ollama.ChatRequest{Model: "m"}
	req.SetThinking("medium")
	out := buildRequest(req, "")
	if out.ReasoningEffort != "medium" || out.ChatTemplateKwargs != nil {
		t.Errorf("уровень: reasoning_effort %q, kwargs %v", out.ReasoningEffort, out.ChatTemplateKwargs)
	}
	req.SetThinking(ollama.ThinkOff)
	out = buildRequest(req, "")
	if out.ReasoningEffort != "" || out.ChatTemplateKwargs["enable_thinking"] != false {
		t.Errorf("выключено: reasoning_effort %q, kwargs %v", out.ReasoningEffort, out.ChatTemplateKwargs)
	}
}
