package chatclient

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
)

// vllmReasoning — сервер в повадках vLLM с Qwen3.8: думает, а уровень «max»
// отвергает перечнем своих (этап 135). levelProbes считает пробы уровней.
func vllmReasoning(t *testing.T, levelProbes *atomic.Int32) *httptest.Server {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			_, _ = io.WriteString(w, `{"object":"list","data":[{"id":"qwen38","object":"model"}]}`)
		case "/v1/chat/completions":
			b, _ := io.ReadAll(r.Body)
			if strings.Contains(string(b), `"reasoning_effort":"max"`) {
				levelProbes.Add(1)
				w.WriteHeader(http.StatusBadRequest)
				_, _ = io.WriteString(w, `{"error":{"message":"Unexpected reasoning effort max. Supported types are xhigh (default), medium, and low.","code":400}}`)
				return
			}
			_, _ = io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"4","reasoning":"2+2"},"finish_reason":"stop"}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(ts.Close)
	return ts
}

func TestShowThinkingLevels(t *testing.T) {
	cases := []struct {
		name, extra string
		values      []string
		def         string
		probes      int32
	}{
		{"проба", "", []string{"off", "low", "medium", "xhigh"}, "xhigh", 1},
		{"из настроек", "think_levels = [\"low\", \"high\"]\nthink_default = \"high\"\n",
			[]string{"off", "low", "high"}, "high", 0},
	}
	for _, c := range cases {
		var probes atomic.Int32
		ts := vllmReasoning(t, &probes)
		cl := New(loadServer(t, "[[servers]]\nname = \"v\"\nurl = \""+ts.URL+"\"\napi = \"openai\"\n"+c.extra))
		for range 2 {
			show, err := cl.Show(context.Background(), "qwen38")
			if err != nil {
				t.Fatalf("%s: %v", c.name, err)
			}
			if show.Thinking == nil || !reflect.DeepEqual(show.Thinking.Values, c.values) || show.Thinking.Default != c.def {
				t.Fatalf("%s: %+v, ждали %q и %q", c.name, show.Thinking, c.values, c.def)
			}
		}
		if got := probes.Load(); got != c.probes {
			t.Errorf("%s: проб уровней %d, ждали %d", c.name, got, c.probes)
		}
	}
}
