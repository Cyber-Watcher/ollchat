package permissions

// Защищённые файлы — `permissions.protect` (этап 136, Б6). Приёмочные тесты,
// эталоны и прочее, что модель не должна менять молча: о такой правке
// спрашивается в любом режиме, кроме yolo, мимо правил allow и сеансовых
// разрешений. Замер 28.12.2026: в noask qwen3.8 переписывала тест, чтобы тот
// прошёл, в 6 прогонах из 16.
//
// Ограждение от ошибки, а не от злого умысла: в командах оболочки видны только
// перенаправления и известные пишущие программы (writeTargets). Запись из кода
// (`python3 -c`, скрипт), `git checkout` и подобное сюда не попадают.

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

// ruleForm — запись вида правила («Write(x)»): в protect пишутся только пути.
var ruleForm = regexp.MustCompile(`^\s*(Read|Write|Bash|Fetch)\(`)

// SetProtect задаёт защищённые файлы: шаблоны путей, как внутри Write(…).
func (s *Set) SetProtect(list []string, root string) error {
	rules := make([]Rule, 0, len(list))
	for _, item := range list {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if ruleForm.MatchString(item) {
			return fmt.Errorf("permissions.protect: %q — здесь пишется путь или шаблон пути, а не правило", item)
		}
		r, err := ParseRule("Write("+item+")", root)
		if err != nil {
			return fmt.Errorf("permissions.protect: %q: %w", item, err)
		}
		r.Source = item
		rules = append(rules, r)
	}
	s.protect = rules
	return nil
}

// protectedPath — шаблон protect, под который подпадает абсолютный путь p.
// Путь с подстановочными знаками (`sed -i … *.py`) сверяется в обе стороны.
func (s *Set) protectedPath(p string) string {
	p = filepath.ToSlash(filepath.Clean(p))
	for i := range s.protect {
		if s.protect[i].Match(KindWrite, p) ||
			strings.ContainsAny(p, "*?[") && matchGlob(p, s.protect[i].absPattern) {
			return s.protect[i].Source
		}
	}
	return ""
}

// protectedName — то же по одному имени файла: для цели с подстановкой
// (`> "$PWD/x"`), где каталог станет известен только при запуске.
func (s *Set) protectedName(raw string) string {
	name := path.Base(raw)
	for i := range s.protect {
		last := path.Base(s.protect[i].absPattern)
		if last == "*" || last == "**" {
			continue
		}
		if ok, err := path.Match(last, name); err == nil && ok {
			return s.protect[i].Source
		}
	}
	return ""
}

// protectedWhy — почему о действии надо спросить из-за protect; "" — не надо.
// scan — готовый разбор строки bash; для записи инструментом не читается.
func (s *Set) protectedWhy(req Request, root string, scan *commandScan) string {
	if len(s.protect) == 0 {
		return ""
	}
	ask := func(pattern, what string) string {
		return fmt.Sprintf("файл защищён (permissions.protect: %s): %s", pattern, what)
	}
	switch req.Kind {
	case KindWrite:
		if pat := s.protectedPath(resolveTarget(req.Target, root)); pat != "" {
			return ask(pat, "правка только с подтверждением")
		}
	case KindBash:
		if scan == nil {
			scan = scanCommands(req.Target)
		}
		// После `cd` относительный путь считается от другого каталога: сверяем
		// и от корня, и от каждого каталога, названного в строке.
		bases := []string{root}
		for _, c := range scan.found {
			if c.name != "cd" && c.name != "pushd" {
				continue
			}
			if words, err := SplitWords(c.text); err == nil && len(words) > 1 {
				bases = append(bases, resolveTarget(words[len(words)-1], root))
			}
		}
		hit := func(target string) string {
			if target == "" || strings.HasPrefix(target, "/dev/") {
				return ""
			}
			for _, base := range bases {
				if pat := s.protectedPath(resolveTarget(target, base)); pat != "" {
					return pat
				}
			}
			return ""
		}
		for _, t := range append(append([]string(nil), scan.truncates...), scan.appends...) {
			if pat := hit(t); pat != "" {
				return ask(pat, "команда пишет в "+t)
			}
		}
		for _, raw := range scan.dynWrites {
			if pat := s.protectedName(raw); pat != "" {
				return ask(pat, "команда пишет в "+raw)
			}
		}
		for _, c := range scan.found {
			over, touch, _ := writeTargets(c.text)
			targets := append(intoRealDirs(over, root), touch...)
			// mv уносит и источник, а writeTargets называет только назначение.
			if c.name == "mv" {
				if words, err := SplitWords(c.text); err == nil && len(words) > 2 {
					targets = append(targets, positionals(words[1:len(words)-1])...)
				}
			}
			for _, t := range targets {
				if pat := hit(t); pat != "" {
					return ask(pat, c.text)
				}
			}
		}
	}
	return ""
}

// intoRealDirs убирает догадку «назначение — каталог» (`cp a b` → ещё и `b/a`),
// когда такого каталога нет: иначе копия a_test.go под другим именем считалась
// бы правкой защищённого файла.
func intoRealDirs(targets []string, root string) []string {
	named := map[string]bool{}
	for _, t := range targets {
		named[filepath.Clean(t)] = true
	}
	out := make([]string, 0, len(targets))
	for _, t := range targets {
		dir := filepath.Dir(t)
		if dir != "." && named[dir] {
			if info, err := os.Stat(resolveTarget(dir, root)); err != nil || !info.IsDir() {
				continue
			}
		}
		out = append(out, t)
	}
	return out
}
