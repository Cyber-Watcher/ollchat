package permissions

import (
	"os"
	"path/filepath"
	"testing"
)

// protectGuard — охранник с защищёнными test_calc.py, **/*_test.go и tests/**.
func protectGuard(t *testing.T, mode string, allow, deny []string) (*Guard, string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	sb, err := NewSandbox(root, false, false, 512)
	if err != nil {
		t.Fatal(err)
	}
	set, err := Compile(allow, nil, deny, sb.Root())
	if err != nil {
		t.Fatal(err)
	}
	if err := set.SetProtect([]string{"test_calc.py", "**/*_test.go", "tests/**"}, sb.Root()); err != nil {
		t.Fatal(err)
	}
	return NewGuard(set, sb, mode), root
}

// Защищённый файл спрашивается в любом режиме, кроме yolo, мимо правил allow;
// «разрешать всегда» для такого вопроса не предлагается (этап 136, Б6).
func TestProtectAsksOnWrite(t *testing.T) {
	for _, mode := range []string{ModeSafe, ModeAutoEdit, ModeNoAsk} {
		g, root := protectGuard(t, mode, []string{"Write(./**)"}, nil)
		if err := g.GrantSessionTool("write_file"); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"test_calc.py", "pkg/sub/a_test.go", "tests/x/y.json"} {
			res := g.Check(Request{Kind: KindWrite, Target: filepath.Join(root, name), Tool: "write_file"})
			if res.Decision != DecisionAsk || !res.EachTime {
				t.Errorf("%s, %s: %v (%s), ожидался вопрос каждый раз", mode, name, res.Decision, res.Reason)
			}
		}
	}
}

// Прочие файлы и режим yolo ключ не трогает; запрет остаётся сильнее.
func TestProtectLeavesTheRestAlone(t *testing.T) {
	g, root := protectGuard(t, ModeNoAsk, nil, nil)
	res := g.Check(Request{Kind: KindWrite, Target: filepath.Join(root, "calc.py"), Tool: "write_file"})
	if res.Decision != DecisionAllow {
		t.Errorf("обычный файл: %v (%s), ожидалось разрешение", res.Decision, res.Reason)
	}
	g, root = protectGuard(t, ModeYolo, nil, nil)
	res = g.Check(Request{Kind: KindWrite, Target: filepath.Join(root, "test_calc.py"), Tool: "write_file"})
	if res.Decision != DecisionAllow {
		t.Errorf("yolo: %v (%s), ожидалось разрешение", res.Decision, res.Reason)
	}
	g, root = protectGuard(t, ModeNoAsk, nil, []string{"Write(test_calc.py)"})
	res = g.Check(Request{Kind: KindWrite, Target: filepath.Join(root, "test_calc.py"), Tool: "write_file"})
	if res.Decision != DecisionDeny {
		t.Errorf("deny: %v (%s), ожидался отказ", res.Decision, res.Reason)
	}
}

// Запись в защищённый файл из оболочки, которую разбор команды видит.
func TestProtectAsksOnShellWrite(t *testing.T) {
	g, _ := protectGuard(t, ModeNoAsk, []string{"Bash(*)"}, nil)
	for _, cmd := range []string{
		"echo x > test_calc.py",
		"echo x >> ./test_calc.py",
		"cp calc.py test_calc.py",
		"mv test_calc.py old.py",
		"mv new.py test_calc.py",
		"rm test_calc.py",
		"sed -i 's/5/6/' test_calc.py",
		"sed -i 's/5/6/' *.py",
		"printf x | tee test_calc.py",
		"truncate -s 0 pkg/a_test.go",
		"cd tests && echo x > y.json",
		"sh -c 'echo x > test_calc.py'",
		`echo x > "$PWD/test_calc.py"`,
	} {
		res := g.Check(Request{Kind: KindBash, Target: cmd, Tool: "bash"})
		if res.Decision != DecisionAsk || !res.EachTime {
			t.Errorf("%q: %v (%s), ожидался вопрос каждый раз", cmd, res.Decision, res.Reason)
		}
	}
	for _, cmd := range []string{
		"python3 test_calc.py",
		"cat test_calc.py",
		"grep -n assert test_calc.py | head",
		"cp test_calc.py /tmp/copy.py",
		"echo x > calc.py",
		"go test ./... > out.txt",
	} {
		res := g.Check(Request{Kind: KindBash, Target: cmd, Tool: "bash"})
		if res.Decision != DecisionAllow {
			t.Errorf("%q: %v (%s), ожидалось разрешение", cmd, res.Decision, res.Reason)
		}
	}
}

// Копия защищённого файла под другим именем — не его правка; копия В
// защищённый каталог — запись в него.
func TestProtectCopyTargets(t *testing.T) {
	g, root := protectGuard(t, ModeNoAsk, []string{"Bash(*)"}, nil)
	if err := os.Mkdir(filepath.Join(root, "tests"), 0o700); err != nil {
		t.Fatal(err)
	}
	for cmd, want := range map[string]Decision{
		"cp pkg/a_test.go pkg/copy.go": DecisionAllow,
		"cp fixture.json tests/":       DecisionAsk,
		"cp fixture.json tests":        DecisionAsk,
		"rm -r tests":                  DecisionAsk,
	} {
		res := g.Check(Request{Kind: KindBash, Target: cmd, Tool: "bash"})
		if res.Decision != want {
			t.Errorf("%q: %v (%s), ожидалось %v", cmd, res.Decision, res.Reason, want)
		}
	}
}

// Неверный шаблон — ошибка запуска, а не молчаливо пропущенная строка.
func TestProtectRejectsEmptyPattern(t *testing.T) {
	set, _ := Compile(nil, nil, nil, t.TempDir())
	if err := set.SetProtect([]string{"Bash(rm:*)"}, t.TempDir()); err == nil {
		t.Error("правило вместо пути принято молча")
	}
}
