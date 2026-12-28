package config

import (
	"testing"

	"github.com/BurntSushi/toml"
)

func TestThinkSetting(t *testing.T) {
	cases := map[string]ThinkSetting{
		`think = true`:      "on",
		`think = false`:     "off",
		`think = "XHigh"`:   "xhigh",
		`think = "default"`: "",
		``:                  "",
	}
	for in, want := range cases {
		var s Server
		if _, err := toml.Decode(in, &s); err != nil {
			t.Fatalf("%q: %v", in, err)
		}
		if s.Think != want {
			t.Errorf("%q: %q, ждали %q", in, s.Think, want)
		}
	}
	var s Server
	if _, err := toml.Decode(`think = 3`, &s); err == nil {
		t.Error("число должно отвергаться")
	}
}

func TestThinkLevelsOnlyOpenAI(t *testing.T) {
	bad := []Server{
		{Name: "o", ThinkLevels: []string{"low"}},
		{Name: "v", API: APIOpenAI, ThinkLevels: []string{"low"}, ThinkDefault: "high"},
	}
	for _, s := range bad {
		if err := s.checkAPI(); err == nil {
			t.Errorf("%+v: ждали отказ", s)
		}
	}
	ok := Server{Name: "v", API: APIOpenAI, ThinkLevels: []string{"low", "xhigh"}, ThinkDefault: "xhigh"}
	if err := ok.checkAPI(); err != nil {
		t.Error(err)
	}
}
