package tools

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"github.com/Cyber-Watcher/ollchat/internal/fsx"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/Cyber-Watcher/ollchat/internal/document"
	"github.com/Cyber-Watcher/ollchat/internal/ollama"
	"github.com/Cyber-Watcher/ollchat/internal/permissions"
)

// ── read_file ────────────────────────────────────────────────────────────────

type readFileTool struct{ opts Options }

func (t *readFileTool) Name() string { return NameReadFile }

func (t *readFileTool) Spec() ollama.Tool {
	return ollama.Tool{Type: "function", Function: ollama.ToolSpec{
		Name: NameReadFile,
		Description: "Читает файл из рабочего каталога и возвращает его содержимое с номерами строк. " +
			"Документы PDF и книги EPUB читаются напрямую: инструмент сам извлекает из них текст, " +
			"постранично или по разделам. Никаких внешних программ для этого не нужно — " +
			"не пытайтесь ставить pdftotext, pypdf, ebook-convert, средства распознавания " +
			"или иные библиотеки: всё уже есть. " +
			"Метки вида [рисунок 4.1] в тексте означают картинку на этом месте. Текста в ней нет, " +
			"и часто именно в ней лежит важное — таблицы цен в коммерческих предложениях " +
			"нередко свёрстаны картинкой целиком. Чтобы посмотреть на неё, вызовите " +
			NameViewImage + ".",
		Parameters: ollama.ToolParams{
			Type: "object",
			Properties: map[string]ollama.ToolProp{
				"path":   {Type: "string", Description: "Путь к файлу относительно рабочего каталога"},
				"offset": {Type: "integer", Description: "Номер первой читаемой строки, начиная с 1"},
				"limit":  {Type: "integer", Description: "Сколько строк прочитать (по умолчанию 2000)"},
			},
			Required: []string{"path"},
		},
	}}
}

func (t *readFileTool) Plan(args map[string]any) (*Plan, error) {
	raw, err := requireText(args, "path")
	if err != nil {
		return nil, err
	}
	abs, err := t.opts.Sandbox.Resolve(raw)
	if err != nil {
		return nil, err
	}
	offset := argInt(args, "offset", 1)
	limit := argInt(args, "limit", 2000)
	rel := t.opts.Sandbox.Rel(abs)

	p := &Plan{
		Tool:  NameReadFile,
		Req:   permissions.Request{Kind: permissions.KindRead, Target: abs, Tool: NameReadFile},
		Title: fmt.Sprintf("%s(%s)", NameReadFile, rel),
	}
	p.Run = func(ctx context.Context) (string, error) {
		text, foreign, err := readFile(abs, offset, limit, t.opts)
		// Книга — чужой текст, как страница из сети; собственный файл
		// пользователя — нет. Что именно перед нами, известно только после
		// разбора содержимого, поэтому признак ставится здесь, а не в плане.
		p.Foreign = foreign
		return text, err
	}
	return p, nil
}

// readFile читает файл или документ. Второе значение — «текст чужой»:
// true для PDF и EPUB, false для обычных файлов пользователя.
func readFile(abs string, offset, limit int, opts Options) (string, bool, error) {
	info, err := os.Stat(abs)
	if err != nil {
		return "", false, err
	}
	if info.IsDir() {
		return "", false, fmt.Errorf("%s — это каталог, используйте list_dir", abs)
	}
	// Документы читаются отдельным путём: в контекст идёт извлечённый текст,
	// поэтому предел размера у них свой.
	if document.DetectFile(abs) != document.KindNone {
		text, err := readDocument(abs, offset, limit, opts)
		return text, true, err
	}

	if info.Size() > opts.Sandbox.MaxFileBytes() {
		return "", false, fmt.Errorf("файл слишком велик: %d байт, предел %d (sandbox.max_file_kb)",
			info.Size(), opts.Sandbox.MaxFileBytes())
	}

	data, err := os.ReadFile(abs)
	if err != nil {
		return "", false, err
	}
	if !utf8.Valid(data) {
		return "", false, fmt.Errorf("файл не является текстом в кодировке UTF-8 (%d байт)", len(data))
	}

	lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	return opts.truncate(numberLines(lines, offset, limit)), false, nil
}

// numberLines нумерует запрошенный участок строк и говорит, если показано не всё.
func numberLines(lines []string, offset, limit int) string {
	if offset < 1 {
		offset = 1
	}
	if limit <= 0 {
		limit = 2000
	}
	if offset > len(lines) {
		return fmt.Sprintf("[в файле %d строк, запрошено начало со строки %d]\n", len(lines), offset)
	}
	end := offset - 1 + limit
	if end > len(lines) {
		end = len(lines)
	}

	var b strings.Builder
	for i := offset - 1; i < end; i++ {
		fmt.Fprintf(&b, "%6d\t%s\n", i+1, lines[i])
	}
	if end < len(lines) {
		fmt.Fprintf(&b, "\n[показаны строки %d-%d из %d]\n", offset, end, len(lines))
	}
	return b.String()
}

// readDocument извлекает текст из PDF или книги EPUB. Внешние программы для
// этого не нужны: разбор идёт внутри приложения, поэтому чтение работает и там,
// где ничего нельзя доустановить.
func readDocument(abs string, offset, limit int, opts Options) (string, error) {
	doc, err := document.Read(abs, opts.Sandbox.MaxPDFBytes())
	if err != nil {
		return "", err
	}
	lines := strings.Split(doc.Text, "\n")
	return opts.truncate(doc.Header(opts.CanViewImages) + "\n\n" + numberLines(lines, offset, limit)), nil
}

// ── list_dir ─────────────────────────────────────────────────────────────────

type listDirTool struct{ opts Options }

func (t *listDirTool) Name() string { return NameListDir }

func (t *listDirTool) Spec() ollama.Tool {
	return ollama.Tool{Type: "function", Function: ollama.ToolSpec{
		Name:        NameListDir,
		Description: "Показывает содержимое каталога в рабочем каталоге проекта.",
		Parameters: ollama.ToolParams{
			Type: "object",
			Properties: map[string]ollama.ToolProp{
				"path":   {Type: "string", Description: "Путь к каталогу (по умолчанию — корень рабочего каталога)"},
				"depth":  {Type: "integer", Description: "Глубина обхода вложенных каталогов, по умолчанию 1"},
				"hidden": {Type: "boolean", Description: "Показывать файлы, начинающиеся с точки"},
			},
		},
	}}
}

func (t *listDirTool) Plan(args map[string]any) (*Plan, error) {
	raw, ok, err := argText(args, "path")
	if err != nil {
		return nil, err
	}
	if !ok || strings.TrimSpace(raw) == "" {
		raw = "."
	}
	abs, err := t.opts.Sandbox.Resolve(raw)
	if err != nil {
		return nil, err
	}
	depth := argInt(args, "depth", 1)
	if depth < 1 {
		depth = 1
	}
	if depth > 8 {
		depth = 8
	}
	hidden := argBool(args, "hidden", false)
	rel := t.opts.Sandbox.Rel(abs)

	return &Plan{
		Tool:  NameListDir,
		Req:   permissions.Request{Kind: permissions.KindRead, Target: abs, Tool: NameListDir},
		Title: fmt.Sprintf("%s(%s)", NameListDir, rel),
		Run: func(ctx context.Context) (string, error) {
			return listDir(abs, depth, hidden, t.opts)
		},
	}, nil
}

func listDir(root string, depth int, hidden bool, opts Options) (string, error) {
	info, err := os.Stat(root)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%s — это файл, используйте read_file", root)
	}

	var b strings.Builder
	count := 0
	const maxEntries = 2000

	var walk func(dir string, level int, prefix string) error
	walk = func(dir string, level int, prefix string) error {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		sort.Slice(entries, func(i, j int) bool {
			if entries[i].IsDir() != entries[j].IsDir() {
				return entries[i].IsDir()
			}
			return entries[i].Name() < entries[j].Name()
		})
		for _, e := range entries {
			if count >= maxEntries {
				return nil
			}
			name := e.Name()
			if !hidden && strings.HasPrefix(name, ".") {
				continue
			}
			if e.IsDir() {
				fmt.Fprintf(&b, "%s%s/\n", prefix, name)
				count++
				if level < depth {
					if err := walk(filepath.Join(dir, name), level+1, prefix+"  "); err != nil {
						fmt.Fprintf(&b, "%s  [нет доступа: %v]\n", prefix, err)
					}
				}
				continue
			}
			size := int64(0)
			if fi, err := e.Info(); err == nil {
				size = fi.Size()
			}
			fmt.Fprintf(&b, "%s%s (%s)\n", prefix, name, fsx.HumanSize(size))
			count++
		}
		return nil
	}

	if err := walk(root, 1, ""); err != nil {
		return "", err
	}
	if count == 0 {
		return "(каталог пуст)", nil
	}
	if count >= maxEntries {
		fmt.Fprintf(&b, "\n[показаны первые %d записей]\n", maxEntries)
	}
	return opts.truncate(b.String()), nil
}

// ── write_file ───────────────────────────────────────────────────────────────

type writeFileTool struct{ opts Options }

func (t *writeFileTool) Name() string { return NameWriteFile }

func (t *writeFileTool) Spec() ollama.Tool {
	return ollama.Tool{Type: "function", Function: ollama.ToolSpec{
		Name:        NameWriteFile,
		Description: "Создаёт файл или полностью заменяет его содержимое. Требует подтверждения пользователя.",
		Parameters: ollama.ToolParams{
			Type: "object",
			Properties: map[string]ollama.ToolProp{
				"path":    {Type: "string", Description: "Путь к файлу относительно рабочего каталога"},
				"content": {Type: "string", Description: "Новое содержимое файла целиком"},
			},
			Required: []string{"path", "content"},
		},
	}}
}

func (t *writeFileTool) Plan(args map[string]any) (*Plan, error) {
	raw, err := requireText(args, "path")
	if err != nil {
		return nil, err
	}
	content, ok := argString(args, "content")
	if !ok {
		return nil, fmt.Errorf("не указан обязательный параметр %q", "content")
	}
	abs, err := t.opts.Sandbox.Resolve(raw)
	if err != nil {
		return nil, err
	}
	if int64(len(content)) > t.opts.Sandbox.MaxFileBytes() {
		return nil, fmt.Errorf("содержимое слишком велико: %d байт, предел %d (sandbox.max_file_kb)",
			len(content), t.opts.Sandbox.MaxFileBytes())
	}

	old := ""
	exists := false
	if data, err := os.ReadFile(abs); err == nil {
		old = string(data)
		exists = true
	}
	rel := t.opts.Sandbox.Rel(abs)
	added, removed := DiffStat(old, content)

	title := fmt.Sprintf("%s(%s) +%d -%d", NameWriteFile, rel, added, removed)
	if !exists {
		title = fmt.Sprintf("%s(%s) новый файл, строк: %d", NameWriteFile, rel, len(splitLines(content)))
	}

	return &Plan{
		Tool:    NameWriteFile,
		Req:     permissions.Request{Kind: permissions.KindWrite, Target: abs, Tool: NameWriteFile},
		Title:   title,
		Preview: UnifiedDiff(old, content, 3),
		Run: func(ctx context.Context) (string, error) {
			if err := unchangedSincePlan(abs, rel, old, exists); err != nil {
				return "", err
			}
			if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
				return "", err
			}
			if err := writeFile(t.opts, abs, []byte(content)); err != nil {
				return "", err
			}
			if exists {
				return fmt.Sprintf("Файл %s перезаписан (добавлено строк: %d, удалено: %d).", rel, added, removed), nil
			}
			return fmt.Sprintf("Файл %s создан (%d строк).", rel, len(splitLines(content))), nil
		},
	}, nil
}

// ── edit_file ────────────────────────────────────────────────────────────────

type editFileTool struct{ opts Options }

func (t *editFileTool) Name() string { return NameEditFile }

func (t *editFileTool) Spec() ollama.Tool {
	return ollama.Tool{Type: "function", Function: ollama.ToolSpec{
		Name: NameEditFile,
		// Описание переписано 28.09.2026 (этап 105, К8) и в тот же вечер
		// смягчено по итогам замера. Первая редакция говорила «читать файл
		// перед правкой НЕ требуется» — и это оказалось ВРЕДНЫМ советом:
		// замер показал, что модель читает файл не от непонятливости,
		// а по делу (в задаче набора слово встречалось дважды, и без чтения
		// уникальный old_string не составить). Осталось то, что честно:
		// слова просьбы пользователя, условие уникальности рецептом,
		// граница с write_file.
		Description: "Правит существующий файл: заменяет в нём один фрагмент текста на другой. " +
			"Это нужный инструмент, когда просят «замени», «поправь», «исправь», «переименуй», " +
			"«убери строку» в файле, который уже есть. " +
			"old_string должен встретиться ровно один раз: если точный текст известен и явно " +
			"единственный — зовите сразу, а если фрагмент может повторяться, сперва " +
			"посмотрите файл и возьмите его вместе с соседними строками, пока он не станет " +
			"единственным. " +
			"Для создания нового файла или замены содержимого целиком — " + NameWriteFile + ". " +
			"Требует подтверждения пользователя.",
		Parameters: ollama.ToolParams{
			Type: "object",
			Properties: map[string]ollama.ToolProp{
				"path":       {Type: "string", Description: "Путь к файлу относительно рабочего каталога"},
				"old_string": {Type: "string", Description: "Заменяемый фрагмент, точно как в файле"},
				"new_string": {Type: "string", Description: "Текст замены"},
			},
			Required: []string{"path", "old_string", "new_string"},
		},
	}}
}

func (t *editFileTool) Plan(args map[string]any) (*Plan, error) {
	raw, err := requireText(args, "path")
	if err != nil {
		return nil, err
	}
	oldStr, err := requireString(args, "old_string")
	if err != nil {
		return nil, err
	}
	newStr, ok := argString(args, "new_string")
	if !ok {
		return nil, fmt.Errorf("не указан обязательный параметр %q", "new_string")
	}
	abs, err := t.opts.Sandbox.Resolve(raw)
	if err != nil {
		return nil, err
	}

	data, err := os.ReadFile(abs)
	if err != nil {
		return nil, err
	}
	content := string(data)
	switch n := strings.Count(content, oldStr); n {
	case 1:
	case 0:
		return nil, fmt.Errorf("фрагмент не найден в файле %s", t.opts.Sandbox.Rel(abs))
	default:
		return nil, fmt.Errorf("фрагмент встречается в файле %s %d раз — уточните его, чтобы совпадение было единственным",
			t.opts.Sandbox.Rel(abs), n)
	}

	updated := strings.Replace(content, oldStr, newStr, 1)
	rel := t.opts.Sandbox.Rel(abs)
	added, removed := DiffStat(content, updated)

	return &Plan{
		Tool:    NameEditFile,
		Req:     permissions.Request{Kind: permissions.KindWrite, Target: abs, Tool: NameEditFile},
		Title:   fmt.Sprintf("%s(%s) +%d -%d", NameEditFile, rel, added, removed),
		Preview: UnifiedDiff(content, updated, 3),
		Run: func(ctx context.Context) (string, error) {
			if err := unchangedSincePlan(abs, rel, content, true); err != nil {
				return "", err
			}
			if err := writeFile(t.opts, abs, []byte(updated)); err != nil {
				return "", err
			}
			return fmt.Sprintf("Файл %s изменён (добавлено строк: %d, удалено: %d).", rel, added, removed), nil
		},
	}, nil
}

// unchangedSincePlan отказывает, если файл изменился после показа
// предпросмотра: пока висел вопрос, его мог править человек или другой
// процесс, и запись по старому снимку молча затёрла бы эту правку (этап 136,
// А3). existed и before — каким файл был при Plan.
func unchangedSincePlan(abs, rel, before string, existed bool) error {
	data, err := os.ReadFile(abs)
	switch {
	case err == nil && existed && string(data) == before:
		return nil
	case errors.Is(err, fs.ErrNotExist) && !existed:
		return nil
	case err != nil && !errors.Is(err, fs.ErrNotExist):
		return err
	}
	return fmt.Errorf("файл %s изменился после показа изменений: ничего не записано, прочитай его заново", rel)
}

// writeFile записывает файл по просьбе модели так, что сбой посреди записи
// не оставляет обрезанного файла.
//
// **Почему не os.WriteFile.** Она сначала обнуляет файл, потом пишет: убитый
// процесс, кончившееся место или отключённое питание между этими шагами
// оставляют вместо исходника пустой или обрезанный файл — и прежнего
// содержимого нет нигде. Существующий файл поэтому заменяется атомарно
// (fsx.WriteFileAtomic: временный файл рядом, fsync, переименование поверх),
// а его права переносятся явно: замена создаёт новый файл, и без этого
// файл 0600 стал бы 0644.
//
// Новый файл пишется как раньше: прежнего содержимого у него нет, а права
// по umask соблюдает только обычное создание.
func writeFile(opts Options, abs string, data []byte) error {
	sb := opts.Sandbox
	dst := abs
	// Ссылку внутри песочницы (sandbox.follow_symlinks) пишем насквозь, как
	// писала os.WriteFile: переименование поверх заменило бы саму ссылку
	// обычным файлом, а файл, на который она указывает, остался бы прежним.
	// Куда ведёт ссылка, проверяется заново: с подготовки вызова её могли
	// перенаправить за пределы песочницы.
	if real, err := filepath.EvalSymlinks(abs); err == nil && real != abs {
		if _, err := sb.Resolve(real); err != nil {
			return err
		}
		dst = real
	}
	// Копия до правки — путь отката (этап 112, Н5). Без копии файл не трогаем:
	// охранник назвал правку обратимой, рассчитывая на неё.
	if opts.Backup != nil {
		if err := opts.Backup(dst); err != nil {
			return fmt.Errorf("копия перед правкой не сделана, файл не изменён: %w", err)
		}
	}
	info, err := os.Stat(dst)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return os.WriteFile(dst, data, 0o644)
	case err != nil:
		return err
	case !info.Mode().IsRegular():
		// Канал или устройство заменять файлом нельзя — пишем в них, как прежде.
		return os.WriteFile(dst, data, info.Mode().Perm())
	}
	return fsx.WriteFileAtomic(dst, data, info.Mode().Perm())
}

// ── grep ─────────────────────────────────────────────────────────────────────

type grepTool struct{ opts Options }

func (t *grepTool) Name() string { return NameGrep }

func (t *grepTool) Spec() ollama.Tool {
	return ollama.Tool{Type: "function", Function: ollama.ToolSpec{
		Name:        NameGrep,
		Description: "Ищет регулярное выражение в файлах рабочего каталога и возвращает совпавшие строки.",
		Parameters: ollama.ToolParams{
			Type: "object",
			Properties: map[string]ollama.ToolProp{
				"pattern": {Type: "string", Description: "Регулярное выражение в синтаксисе Go (RE2)"},
				"path":    {Type: "string", Description: "Каталог или файл для поиска (по умолчанию — весь рабочий каталог)"},
				"glob":    {Type: "string", Description: "Фильтр имён файлов, например *.go"},
				"limit":   {Type: "integer", Description: "Предел числа совпадений, по умолчанию 200"},
			},
			Required: []string{"pattern"},
		},
	}}
}

func (t *grepTool) Plan(args map[string]any) (*Plan, error) {
	pattern, err := requireString(args, "pattern")
	if err != nil {
		return nil, err
	}
	re, err := compileSearch(pattern)
	if err != nil {
		return nil, err
	}
	raw, ok, err := argText(args, "path")
	if err != nil {
		return nil, err
	}
	if !ok || strings.TrimSpace(raw) == "" {
		raw = "."
	}
	abs, err := t.opts.Sandbox.Resolve(raw)
	if err != nil {
		return nil, err
	}
	glob, _ := argString(args, "glob")
	limit := argInt(args, "limit", 200)
	if limit <= 0 {
		limit = 200
	}
	rel := t.opts.Sandbox.Rel(abs)

	title := fmt.Sprintf("%s(%q в %s)", NameGrep, pattern, rel)
	if glob != "" {
		title = fmt.Sprintf("%s(%q в %s, %s)", NameGrep, pattern, rel, glob)
	}

	return &Plan{
		Tool:  NameGrep,
		Req:   permissions.Request{Kind: permissions.KindRead, Target: abs, Tool: NameGrep},
		Title: title,
		Run: func(ctx context.Context) (string, error) {
			return grepSearch(ctx, abs, re, glob, limit, t.opts)
		},
	}, nil
}

func grepSearch(ctx context.Context, root string, re *searchRE, glob string, limit int, opts Options) (string, error) {
	var b strings.Builder
	matches := 0

	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // нечитаемые каталоги просто пропускаем
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "node_modules", "vendor", ".cache":
				if p != root {
					return fs.SkipDir
				}
			}
			// Каталог с именем .env — те же тайны, что файл .env (этап 119).
			if p != root && permissions.IsEnvName(d.Name()) {
				return fs.SkipDir
			}
			return nil
		}
		if matches >= limit {
			return fs.SkipAll
		}
		// Охранник видит только каталог-цель; .env и .env.* внутри него —
		// тайны, которых модели читать нельзя ни в каком режиме (этап 119,
		// решение владельца 17.10.2026). Ссылку судим и по месту, куда она
		// ведёт (файл .env или что-то в каталоге .env): os.Open ниже идёт по
		// ней насквозь.
		if permissions.IsEnvName(d.Name()) || (d.Type()&fs.ModeSymlink != 0 && permissions.EnvPath(p, opts.Sandbox.RealRoot())) {
			return nil
		}
		if glob != "" {
			ok, _ := filepath.Match(glob, d.Name())
			if !ok {
				return nil
			}
		}
		info, err := d.Info()
		if err != nil || info.Size() > opts.Sandbox.MaxFileBytes() {
			return nil
		}

		f, err := os.Open(p)
		if err != nil {
			return nil
		}
		defer f.Close()

		rel := opts.Sandbox.Rel(p)
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		line := 0
		for sc.Scan() {
			line++
			text := sc.Text()
			if !re.MatchString(text) {
				continue
			}
			if len(text) > 400 {
				text = text[:400] + "…"
			}
			fmt.Fprintf(&b, "%s:%d: %s\n", rel, line, text)
			matches++
			if matches >= limit {
				return fs.SkipAll
			}
		}
		return nil
	})
	if err != nil && ctx.Err() != nil {
		return "", ctx.Err()
	}

	if matches == 0 {
		return "Совпадений не найдено.", nil
	}
	if matches >= limit {
		fmt.Fprintf(&b, "\n[показаны первые %d совпадений]\n", limit)
	}
	return opts.truncate(b.String()), nil
}
