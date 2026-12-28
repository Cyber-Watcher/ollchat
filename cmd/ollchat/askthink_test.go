package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Cyber-Watcher/ollchat/internal/config"
	"github.com/Cyber-Watcher/ollchat/internal/ollama"
)

// Уровень, которого у модели нет, --ask отвергает до запроса: Ollama на него
// ответила бы уровнем по умолчанию без ошибки (этап 135).
func TestAskCheckThink(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/show" {
			t.Errorf("лишний путь %s", r.URL.Path)
		}
		_, _ = io.WriteString(w, `{"capabilities":["thinking"],"thinking":{"values":[false,"low","xhigh"],"default":"low"}}`)
	}))
	defer ts.Close()
	client := ollama.New(ts.URL, 0, 0, nil)
	srv := &config.Server{Name: "o", URL: ts.URL, Think: "xhigh"}

	for _, level := range []string{"", "on", "off", "low", "xhigh"} {
		if err := askCheckThink(client, srv, "m", level); err != nil {
			t.Errorf("%q: %v", level, err)
		}
	}
	if err := askCheckThink(client, srv, "m", "high"); err == nil {
		t.Error("high должен отвергаться")
	}
	for flag, want := range map[string]string{"": "xhigh", "выкл": "off", "default": "", "Low": "low"} {
		if got := askThink(srv, askOpts{Think: flag}); got != want {
			t.Errorf("--think %q: %q, ждали %q", flag, got, want)
		}
	}
}
