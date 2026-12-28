package ollama

import (
	"encoding/json"
	"reflect"
	"testing"
)

// TestThinkingFromShow: объекты thinking, снятые с наших серверов 27.12.2026
// (privatescripts/thinklevels.py): логические значения и строки вперемешку.
func TestThinkingFromShow(t *testing.T) {
	cases := []struct {
		in   string
		want ThinkingInfo
	}{
		{`{"values":[false,"low","medium","xhigh"],"default":"medium"}`,
			ThinkingInfo{Values: []string{"off", "low", "medium", "xhigh"}, Default: "medium"}},
		{`{"values":[false,true],"default":true}`,
			ThinkingInfo{Values: []string{"off", "on"}, Default: "on"}},
		{`{"values":[false,"off","low"],"default":"low"}`,
			ThinkingInfo{Values: []string{"off", "low"}, Default: "low"}},
	}
	for _, c := range cases {
		var s ShowResponse
		if err := json.Unmarshal([]byte(`{"thinking":`+c.in+`}`), &s); err != nil {
			t.Fatalf("%s: %v", c.in, err)
		}
		if s.Thinking == nil || !reflect.DeepEqual(*s.Thinking, c.want) {
			t.Errorf("%s: получено %+v, ждали %+v", c.in, s.Thinking, c.want)
		}
	}
}

func TestThinkingSupports(t *testing.T) {
	levels := &ThinkingInfo{Values: []string{"off", "low", "medium", "xhigh"}}
	noOff := &ThinkingInfo{Values: []string{"low", "high"}}
	none := &ThinkingInfo{Values: []string{"off"}}
	cases := []struct {
		info  *ThinkingInfo
		level string
		want  bool
	}{
		{levels, "xhigh", true},
		{levels, "high", false}, // Ollama молча взяла бы умолчание
		{levels, ThinkOn, true},
		{levels, ThinkOff, true},
		{noOff, ThinkOff, false},
		{noOff, ThinkOn, true},
		{none, ThinkOn, false},
		{none, "", true},
		{nil, "что угодно", true},
		{&ThinkingInfo{Default: "xhigh"}, "high", true},
	}
	for _, c := range cases {
		if got := c.info.Supports(c.level); got != c.want {
			t.Errorf("Supports(%+v, %q) = %v, ждали %v", c.info, c.level, got, c.want)
		}
	}
	if none.Reasons() || !levels.Reasons() {
		t.Errorf("Reasons: %v и %v", none.Reasons(), levels.Reasons())
	}
}

// TestChatRequestThink: без уровня тело запроса побайтно прежнее — им пользуются
// сборка графа и сжатие; уровень уходит строкой в то же поле think.
func TestChatRequestThink(t *testing.T) {
	no := false
	old, err := json.Marshal(ChatRequest{Model: "m", Stream: true, Think: &no})
	if err != nil {
		t.Fatal(err)
	}
	const want = `{"model":"m","messages":null,"stream":true,"think":false}`
	if string(old) != want {
		t.Errorf("без уровня: %s, ждали %s", old, want)
	}

	cases := []struct{ level, want string }{
		{"", `{"model":"m","messages":null,"stream":false}`},
		{ThinkOn, `{"model":"m","messages":null,"stream":false,"think":true}`},
		{ThinkOff, `{"model":"m","messages":null,"stream":false,"think":false}`},
		{"xhigh", `{"model":"m","messages":null,"stream":false,"think":"xhigh"}`},
	}
	for _, c := range cases {
		r := ChatRequest{Model: "m"}
		r.SetThinking(c.level)
		got, err := json.Marshal(&r)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != c.want {
			t.Errorf("уровень %q: %s, ждали %s", c.level, got, c.want)
		}
	}
}
