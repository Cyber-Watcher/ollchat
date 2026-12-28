package tools

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Cyber-Watcher/ollchat/internal/permissions"
)

// windowRegistry — реестр с bash и read_file и файл big.log на 90 КБ.
func windowRegistry(t *testing.T, maxKB int) (*Registry, string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	sb, err := permissions.NewSandbox(root, false, false, 512)
	if err != nil {
		t.Fatal(err)
	}
	big := strings.Repeat("строка журнала сборки, всё в порядке\n", 90*1024/70) + "ПРИЧИНА-В-КОНЦЕ\n"
	if err := os.WriteFile(filepath.Join(root, "big.log"), []byte(big), 0o600); err != nil {
		t.Fatal(err)
	}
	reg, err := NewRegistry([]string{NameBash, NameReadFile},
		Options{Sandbox: sb, BashTimeout: 5 * time.Second, MaxOutputKB: maxKB})
	if err != nil {
		t.Fatal(err)
	}
	return reg, root
}

func windowRun(t *testing.T, reg *Registry, name string, args map[string]any) string {
	t.Helper()
	plan, err := reg.Plan(name, args)
	if err != nil {
		t.Fatal(err)
	}
	out, err := plan.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// Предел вывода считается от окна модели: 1 КБ на 2048 токенов, не меньше 4 КБ
// и не больше agent.max_output_kb; окно неизвестно — как задано (этап 136, Б14).
func TestOutputLimitFollowsWindow(t *testing.T) {
	cases := []struct {
		name          string
		maxKB, window int
		wantKB        int
	}{
		{"окно 32768", 64, 32768, 16},
		{"окно 8192", 64, 8192, 4},
		{"крошечное окно — не меньше 4 КБ", 64, 2048, 4},
		{"большое окно — предел из настроек", 64, 262144, 64},
		{"настройка меньше расчёта", 8, 32768, 8},
		{"настройка меньше нижней границы", 2, 8192, 2},
		{"окно неизвестно", 64, 0, 64},
	}
	for _, c := range cases {
		reg, _ := windowRegistry(t, c.maxKB)
		reg.SetWindow(c.window)
		for tool, args := range map[string]map[string]any{
			NameBash:     {"command": "cat big.log"},
			NameReadFile: {"path": "big.log"},
		} {
			out := windowRun(t, reg, tool, args)
			// Сверху — заголовок и пометка об обрезке, не больше 600 байт.
			if n, limit := len(out), c.wantKB*1024; n > limit+600 || n < limit*9/10 {
				t.Errorf("%s, %s: ответ %d байт, ожидалось около %d", c.name, tool, n, limit)
			}
		}
		if out := windowRun(t, reg, NameBash, map[string]any{"command": "cat big.log"}); !strings.Contains(out, "ПРИЧИНА-В-КОНЦЕ") {
			t.Errorf("%s: конец вывода потерян", c.name)
		}
	}
}

// Модель и окно меняют посреди сеанса: новый предел действует со следующего вызова.
func TestOutputLimitChangesWithWindow(t *testing.T) {
	reg, _ := windowRegistry(t, 64)
	for _, step := range []struct{ window, wantKB int }{{8192, 4}, {262144, 64}, {32768, 16}} {
		reg.SetWindow(step.window)
		if n := len(windowRun(t, reg, NameBash, map[string]any{"command": "cat big.log"})); n > step.wantKB*1024+600 || n < step.wantKB*900 {
			t.Errorf("окно %d: %d байт, ожидалось около %d КБ", step.window, n, step.wantKB)
		}
	}
}
