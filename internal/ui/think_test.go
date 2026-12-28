package ui

import (
	"strings"
	"testing"

	"github.com/Cyber-Watcher/ollchat/internal/ollama"
	"github.com/charmbracelet/x/ansi"
)

func reasoningModel(t *testing.T) *Model {
	t.Helper()
	m := newTestModel(t)
	m.modelCaps = []string{"completion", "tools", "thinking"}
	m.modelThinking = &ollama.ThinkingInfo{Values: []string{"off", "low", "medium", "xhigh"}, Default: "medium"}
	m.think = ""
	return m
}

// Уровень стоит справа от имени модели через пробел: выбранный, иначе умолчание
// сервера; у модели без рассуждения — ничего.
func TestThinkMarkInHeader(t *testing.T) {
	m := reasoningModel(t)
	m.width = 200
	name := m.modelName
	for _, c := range []struct{ level, want string }{{"", "medium"}, {"xhigh", "xhigh"}, {"off", "off"}, {"on", "medium"}} {
		m.think = c.level
		if got := ansi.Strip(m.headerView()); !strings.Contains(got, name+" "+c.want+" [") {
			t.Errorf("уровень %q: в шапке нет %q: %s", c.level, name+" "+c.want, got)
		}
	}
	// Выключатель без уровней и умолчание «выключено»: «on» остаётся «on».
	for _, def := range []string{ollama.ThinkOn, ollama.ThinkOff, ""} {
		m.think = ollama.ThinkOn
		m.modelThinking = &ollama.ThinkingInfo{Values: []string{"off", "on"}, Default: def}
		if got := ansi.Strip(m.thinkMark()); got != " on" {
			t.Errorf("on при умолчании %q: %q", def, got)
		}
	}
	m.think = ""
	m.modelThinking = nil
	if got := m.thinkMark(); got != "" {
		t.Errorf("без сведений об уровнях: %q, ждали пусто", got)
	}
	m.think = "low"
	m.modelCaps = []string{"completion"}
	if got := m.thinkMark(); got != "" {
		t.Errorf("модель не рассуждает: %q, ждали пусто", got)
	}
}

func TestThinkCommandLevels(t *testing.T) {
	m := reasoningModel(t)

	m.thinkCmd("XHigh")
	if m.think != "xhigh" || m.effectiveThink() != "xhigh" {
		t.Fatalf("уровень %q", m.think)
	}
	// Уровня нет у модели: Ollama взяла бы умолчание молча — отказываем сами.
	m.thinkCmd("high")
	if m.think != "xhigh" || lastBlock(m).kind != blockError {
		t.Errorf("неизвестный уровень принят: %q", m.think)
	}
	m.thinkCmd("")
	if got := lastBlock(m).text; !strings.Contains(got, "medium") || !strings.Contains(got, "low") {
		t.Errorf("/think без довода: %s", got)
	}
	m.thinkCmd("default")
	if m.think != "" {
		t.Errorf("default не сбросил: %q", m.think)
	}
	m.thinkCmd("выкл")
	if m.think != ollama.ThinkOff {
		t.Errorf("выкл: %q", m.think)
	}

	// Старая Ollama: уровней не объявляет — именованный не принимаем.
	m.modelThinking, m.think = nil, ""
	m.thinkCmd("low")
	if m.think != "" || lastBlock(m).kind != blockError {
		t.Errorf("уровень без списка на Ollama принят: %q", m.think)
	}
	m.thinkCmd("on")
	if m.think != ollama.ThinkOn {
		t.Errorf("on: %q", m.think)
	}
}

// У сервера API OpenAI без списка уровень уходит как набран.
func TestThinkCommandUnknownListOpenAI(t *testing.T) {
	m := newOpenAIModel(t)
	m.modelCaps = []string{"completion", "thinking"}
	m.thinkCmd("low")
	if m.think != "low" || !strings.Contains(lastBlock(m).text, "неизвестен") {
		t.Errorf("уровень %q, строка %q", m.think, lastBlock(m).text)
	}
}

// Уровень прежней модели не уходит новой: сброс на умолчание со строкой в ленте.
func TestThinkResetOnModelWithoutLevel(t *testing.T) {
	m := reasoningModel(t)
	m.think = "xhigh"
	m.Update(modelInfoMsg{gen: m.gen.srv, model: m.modelName,
		caps:     []string{"completion", "thinking"},
		thinking: &ollama.ThinkingInfo{Values: []string{"off", "on"}, Default: "on"}})
	if m.think != "" {
		t.Errorf("уровень %q, ждали сброс", m.think)
	}
	found := false
	for _, b := range m.blocks {
		found = found || strings.Contains(b.text, `нет уровня рассуждения "xhigh"`)
	}
	if !found {
		t.Error("в ленте нет строки о сбросе")
	}
}

func TestThinkMenuEntries(t *testing.T) {
	m := reasoningModel(t)
	got, ok := m.thinkEntries("/think ")
	var names []string
	for _, e := range got {
		names = append(names, e.Full)
	}
	want := "/think default,/think off,/think low,/think medium,/think xhigh"
	if !ok || strings.Join(names, ",") != want {
		t.Errorf("подсказки %v", names)
	}
	if got, _ := m.thinkEntries("/think x"); len(got) != 1 || got[0].Full != "/think xhigh" {
		t.Errorf("по «/think x»: %+v", got)
	}
	if _, ok := m.thinkEntries("/thi"); ok {
		t.Error("имя команды — не довод")
	}
}
