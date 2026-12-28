// Package config загружает и валидирует файл настроек ollchat (TOML).
package config

import (
	"bytes"
	"fmt"
	"github.com/Cyber-Watcher/ollchat/internal/fsx"
	"github.com/Cyber-Watcher/ollchat/internal/graphex"
	"github.com/Cyber-Watcher/ollchat/internal/kbembed"
	"github.com/Cyber-Watcher/ollchat/internal/kbrerank"
	"maps"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	glamourstyles "charm.land/glamour/v2/styles"
	"github.com/BurntSushi/toml"
	"github.com/alecthomas/chroma/v2"
	chromastyles "github.com/alecthomas/chroma/v2/styles"

	"github.com/Cyber-Watcher/ollchat/internal/chatlog"
	"github.com/Cyber-Watcher/ollchat/internal/graph"
	"github.com/Cyber-Watcher/ollchat/internal/kb"
)

// Режимы подтверждения действий агента.
const (
	ModeSafe     = "safe"      // запись и bash — всегда спрашивать
	ModeAutoEdit = "auto-edit" // запись без спроса, bash — спрашивать
	ModeNoAsk    = "noask"     // не спрашивать, кроме необратимого (deny-правила действуют)

	// ModeYolo — не спрашивать ничего, даже про необратимое (deny действует).
	// До 16.10.2026 — прежнее имя noask; с того дня, как noask стал спрашивать
	// про необратимое, — отдельный режим (слово владельца).
	ModeYolo = "yolo"
)

// Config — корень файла настроек.
type Config struct {
	General     General     `toml:"general"`
	Input       Input       `toml:"input"`
	Theme       Theme       `toml:"theme"`
	Log         Log         `toml:"log"`
	Agent       Agent       `toml:"agent"`
	Permissions Permissions `toml:"permissions"`
	Sandbox     Sandbox     `toml:"sandbox"`
	KB          KB          `toml:"kb"`
	Graph       Graph       `toml:"graph"`

	// GraphNamed — настройки именованных графов: [graph.lab] поверх [graph].
	// Заполняется при чтении файла, в самом файле отдельного ключа не имеет.
	GraphNamed map[string]Graph `toml:"-"`

	// graphBase — общий раздел [graph], каким он прочитан из файла.
	//
	// Хранится отдельно потому, что UseGraph подменяет c.Graph настройками
	// выбранного графа. Без сохранённой основы возврат к рабочему графу
	// вернул бы настройки опытного — поймано тестом 03.09.2026.
	graphBase    Graph
	graphBaseSet bool
	Mix          Mix        `toml:"mix"`
	Web          Web        `toml:"web"`
	Confluence   Confluence `toml:"confluence"`
	Viewers      Viewers    `toml:"viewers"`
	Servers      []Server   `toml:"servers"`
	MCP          MCP        `toml:"mcp"`

	// Path — фактический путь, откуда загружен конфиг (не из файла).
	Path string `toml:"-"`
	// ProjectPath — конфиг проекта (.ollchat/config.toml в каталоге запуска),
	// наложенный поверх Path; пусто — не было или ему не доверились (project.go).
	ProjectPath string `toml:"-"`

	// Warnings — замечания к файлу, которые запуск не останавливают:
	// неизвестные ключи, см. unknownKeys. Печатаются при запуске, до
	// интерфейса. Не настройка: в TOML не читается.
	Warnings []string `toml:"-"`

	// sections — разделы, написанные в самом файле. Пусто означает «файла
	// не было»; см. Has.
	sections []string
}

// Viewers — чем открывать книгу по Ctrl+O в панели найденного.
//
// Пусто — системный просмотрщик (`xdg-open`), тот же, что открывает файл
// из проводника. Настройка нужна там, где системный выбор неудобен: открыть
// PDF сразу на нужной странице умеет `zathura -P {page} {file}`, а системный
// просмотрщик страницу не знает.
//
// Строка задаётся как командная. Подстановки: `{file}` — путь к книге
// (без неё путь дописывается в конец), `{page}` — страница из выдачи.
// Довод со страницей выбрасывается целиком, когда страница неизвестна:
// у книги EPUB страниц нет, там единица ссылки — раздел.
type Viewers struct {
	PDF  string `toml:"pdf"`
	EPUB string `toml:"epub"`
	MD   string `toml:"md"`
}

// General — общие настройки приложения.
// Роли машины. Библиотеку и граф пишет ровно одна машина: у графа нет слияния,
// и два экземпляра, собранные порознь, склеить нечем (docs/ProjectMoveAndSync.md).
// Прежде это держалось только на памяти человека; с 22.09.2026 — настройкой.
const (
	RoleBuilder = "builder" // всё можно: сборка, индексация, векторы, обслуживание
	RoleReader  = "reader"  // только читать и принимать архивы с ведущей машины
)

type General struct {
	DefaultServer string `toml:"default_server"`

	// Role — что этой машине позволено делать с коллекцией и графом.
	// Пусто или "builder" — прежнее поведение, всё разрешено. "reader" —
	// машина-читатель: чат, поиск, обзор, доктор и приём архивов
	// (--graph-restore, --kb-rebase) работают, а всё, что СОЗДАЁТ содержимое —
	// сборка графа, индексация, векторы, темы, склейки, уплотнение — отклоняется
	// с объяснением. Защита от единственной по-настоящему дорогой ошибки:
	// собрать граф на второй машине и обнаружить это через неделю.
	Role string `toml:"role"`
	// VRAMProfile — путь к профилю замеров olldiagtools. Пустой путь означает
	// стандартное расположение рядом с конфигом.
	VRAMProfile    string `toml:"vram_profile"`
	RenderMarkdown bool   `toml:"render_markdown"`
	ShowThinking   bool   `toml:"show_thinking"`
	// ShowTurnID — показывать ли идентификатор обмена в строке состояния.
	// В ленте под ответом и по команде /id он виден всегда.
	ShowTurnID bool `toml:"show_turn_id"`

	// StartupHints — показывать ли советы при запуске: о выключенных
	// инструментах, об устаревших настройках конфига и подобные. "on"
	// (умолчание) или "off".
	//
	// Выключается там, где конфиг сокращён намеренно. На рабочей машине
	// пользователей рабочей машины из конфигов убраны база книг и граф, и совет
	// «допишите kb_search в agent.tools» там не помощь, а помеха: человек
	// каждый запуск читает предложение включить то, чего на машине нет.
	// Ошибки и предупреждения по ходу работы настройка не трогает.
	StartupHints string `toml:"startup_hints"`

	// TokenSpeed — что показывать в строке состояния о скорости ответа:
	// off, live (текущая во время ответа), final (итог по ответу сервера),
	// full (и то и другое плюс время до первого токена).
	TokenSpeed string `toml:"token_speed"`

	// Today — подставлять ли сегодняшнюю дату в системное сообщение.
	// Модель её не знает: в весах остался предел обучения, и на вопрос «какой
	// сейчас год» она называет год выпуска (замерено на deepseek-r1 — 2023-й).
	// Стоит около двух десятков токенов на запрос.
	Today bool `toml:"today"`

	Mode string `toml:"mode"`
}

// Input — поле ввода: курсор и работа с мышью.
type Input struct {
	// Mouse — запрашивать ли у терминала события мыши. При true работают колесо
	// и бегунок прокрутки, но выделить текст мышью нельзя: события уходят
	// приложению. При false лента выделяется и копируется средствами самого
	// терминала. Переключается на лету, в конфиге задано лишь начальное значение.
	Mouse bool `toml:"mouse"`

	// CommandRows — сколько команд видно в подсказке, которая открывается,
	// когда строка ввода начинается с косой черты. Панель занимает на три
	// строки больше: рамка и заголовок. 0 — четыре, как задумано;
	// на большом экране можно поставить больше.
	CommandRows int `toml:"command_rows"`

	// FindRows — сколько строк видно в списке найденного (Ctrl+F). Панель
	// занимает на три строки больше: рамка и заголовок. 0 — пять.
	FindRows int `toml:"find_rows"`

	// CollapsePaste — сворачивать ли большую вставку из буфера обмена в метку
	// вида «[Текст01: 4321 знак]». Порог — не число знаков, а место в поле
	// ввода: сворачивается то, что в него не помещается.
	//
	// При false вставка попадает в поле как есть. Так удобнее тем, кто хочет
	// видеть и править вставленное целиком, и неудобно тем, у кого поле низкое:
	// сто строк в трёхстрочном поле не видны ни началом, ни концом. Поэтому
	// настройка, а не общее решение (этап 100, слово владельца 07.09.2026).
	//
	// Свёрнутое разворачивается по F6 и сворачивается обратно по Shift+F6,
	// так что «true» ничего не прячет насовсем.
	CollapsePaste bool `toml:"collapse_paste"`

	// PasteImageTimeout — сколько ждать картинку из буфера обмена (Ctrl+V,
	// /paste). По ssh -X она идёт через проброс X11: замер владельца — снимок
	// 4621343 байта за 23.596 с, и прежний жёсткий срок 5 с обрывал xclip
	// («signal: killed»). Умолчание 120 с покрывает предел вложения 20 МиБ на
	// той же скорости. Пусто — умолчание; не длительность или не больше нуля —
	// отказ загрузки.
	PasteImageTimeout string `toml:"paste_image_timeout"`
	pasteImageTimeout time.Duration

	Cursor Cursor `toml:"cursor"`
}

// DefaultPasteImageTimeout — срок ожидания картинки из буфера обмена,
// когда input.paste_image_timeout не задан.
const DefaultPasteImageTimeout = 120 * time.Second

// PasteImageTimeoutDuration — разобранный input.paste_image_timeout; у конфига,
// собранного без загрузки (тесты), — умолчание.
func (i Input) PasteImageTimeoutDuration() time.Duration {
	if i.pasteImageTimeout > 0 {
		return i.pasteImageTimeout
	}
	return DefaultPasteImageTimeout
}

// Cursor — вид курсора в поле ввода. Курсор рисует сам терминал, поэтому
// символ под ним остаётся виден, а строка не сдвигается.
type Cursor struct {
	Shape string `toml:"shape"` // block, underline или bar
	Blink bool   `toml:"blink"`
	// Color — пусто означает цвет курсора по умолчанию, заданный терминалом.
	// Иначе номер цвета ANSI 256 ("212") либо запись вида "#ff87d7".
	Color string `toml:"color"`
}

// Допустимые формы курсора.
const (
	CursorBlock     = "block"
	CursorUnderline = "underline"
	CursorBar       = "bar"
)

// ThemeAuto — определять светлую или тёмную базу по цвету фона терминала.
const ThemeAuto = "auto"

// Умолчания оформления. Красный код на серой заливке из встроенного стиля
// glamour читается как сообщение об ошибке (ANSI 203 — тот же цвет, что у
// ошибок в ленте), а любая заливка вырезает прямоугольник в фоне терминала,
// если у него обои или прозрачность. Поэтому свои умолчания: песочный код
// без заливки и тема gruvbox в блоках кода.
const (
	DefaultCodeTheme  = "gruvbox"
	DefaultInlineCode = "179"
)

// DefaultTokens — правки цветов подсветки поверх темы по умолчанию.
//
// gruvbox красит токен NameTag своим ярко-красным #fb4934 — в этой теме цвет
// предназначался тегам HTML. Но тем же токеном лексер размечает ключи YAML
// и JSON, и файл GitLab CI в ответе модели выглядит так, будто в нём всё
// сломано. Синий #83a598 — из той же палитры gruvbox.
func DefaultTokens() map[string]string { return map[string]string{"NameTag": "#83a598"} }

// Theme — оформление markdown в ленте ответов.
type Theme struct {
	// Style — база оформления: auto (по фону терминала), dark, light,
	// dracula, tokyo-night, notty, ascii, pink.
	Style string `toml:"style"`
	// CodeTheme — тема подсветки синтаксиса в блоках кода, любая из тем
	// chroma. Пусто — цвета базового стиля.
	CodeTheme string `toml:"code_theme"`
	// CodeBG — заливка блока кода. Пусто — фон терминала.
	CodeBG string `toml:"code_bg"`
	// Italic — рисовать ли заметки, рассуждения и выделение курсивом:
	// auto (по терминалу), on, off. Терминал без курсива показывает вместо
	// него инверсию — серую заливку строки; так выглядит справка в tmux
	// с умолчанием TERM=screen-256color.
	Italic string `toml:"italic"`
	// InlineCode и InlineCodeBG — цвет и заливка кода в тексте (`так`).
	InlineCode   string `toml:"inline_code"`
	InlineCodeBG string `toml:"inline_code_bg"`
	// Tokens — цвета отдельных видов токенов поверх темы подсветки,
	// например {"NameTag": "#83a598"}. Имена — виды токенов chroma.
	Tokens map[string]string `toml:"tokens"`
}

// Значения настройки theme.italic.
const (
	ItalicAuto = "auto"
	ItalicOn   = "on"
	ItalicOff  = "off"
)

// validate проверяет имена стилей и цвета.
//
// Неизвестное имя темы chroma особенно коварно: chroma на него не ругается,
// а молча берёт запасную тему swapoff. Настройка выглядела бы рабочей, а вид
// менялся бы неизвестно на что — поэтому имя проверяется здесь, до запуска.
func (t *Theme) validate() error {
	if t.Style == "" {
		t.Style = ThemeAuto
	}
	if t.Style != ThemeAuto {
		if _, ok := glamourstyles.DefaultStyles[t.Style]; !ok {
			return fmt.Errorf("theme.style: неизвестный стиль %q (допустимы %s и %s)",
				t.Style, ThemeAuto, strings.Join(themeStyleNames(), ", "))
		}
	}
	// Курсив: auto — смотреть на терминал. Терминал без поддержки курсива
	// (TERM=screen-256color, умолчание tmux) рисует его инверсией, и лента
	// выглядит залитой серым.
	if t.Italic == "" {
		t.Italic = ItalicAuto
	}
	switch t.Italic {
	case ItalicAuto, ItalicOn, ItalicOff:
	default:
		return fmt.Errorf("theme.italic: %q — допустимы %s, %s и %s",
			t.Italic, ItalicAuto, ItalicOn, ItalicOff)
	}
	if t.CodeTheme != "" {
		if _, ok := chromastyles.Registry[t.CodeTheme]; !ok {
			return fmt.Errorf("theme.code_theme: неизвестная тема подсветки %q (см. %s)",
				t.CodeTheme, strings.Join(chromastyles.Names(), ", "))
		}
	}
	// Раздел не задан вовсе — берём умолчание. Заданный пустым означает
	// «цвета темы как есть», поэтому пустая карта умолчанием не заменяется:
	// иначе от правки нельзя было бы отказаться. Различить эти два случая
	// позволяет то, что Load снимает умолчание перед разбором конфига.
	if t.Tokens == nil && t.CodeTheme != "" {
		t.Tokens = DefaultTokens()
	}
	if len(t.Tokens) > 0 && t.CodeTheme == "" {
		return fmt.Errorf("theme.tokens: правки цветов действуют только вместе с theme.code_theme; " +
			"без темы подсветку рисует glamour своим набором цветов")
	}
	for name, colour := range t.Tokens {
		if _, err := chroma.TokenTypeString(name); err != nil {
			return fmt.Errorf("theme.tokens: неизвестный вид токена %q "+
				"(ходовые: NameTag — ключи YAML и теги XML, Keyword, LiteralString, Comment, "+
				"NameFunction, Operator, Punctuation, LiteralNumber)", name)
		}
		if err := checkHexColor(colour); err != nil {
			return fmt.Errorf("theme.tokens.%s: %w", name, err)
		}
	}
	for _, c := range []struct {
		name, value string
	}{
		{"theme.code_bg", t.CodeBG},
		{"theme.inline_code", t.InlineCode},
		{"theme.inline_code_bg", t.InlineCodeBG},
	} {
		if err := checkColor(c.value); err != nil {
			return fmt.Errorf("%s: %w", c.name, err)
		}
	}
	return nil
}

// checkHexColor принимает только запись вида "#83a598" или "#8ae".
//
// Обычной checkColor тут мало: она пропускает номера ANSI, а chroma читает
// значение как шестнадцатеричное число — номер 179 молча превратился бы
// в #000179, тёмно-синий вместо песочного. Молчаливая подмена цвета хуже
// отказа при запуске.
func checkHexColor(s string) error {
	if !strings.HasPrefix(s, "#") {
		return fmt.Errorf("значение %q должно быть записью вида \"#83a598\": "+
			"номера цветов ANSI здесь не работают, chroma читает их как шестнадцатеричное число", s)
	}
	return checkColor(s)
}

// themeStyleNames возвращает имена встроенных стилей glamour по порядку.
func themeStyleNames() []string {
	out := make([]string, 0, len(glamourstyles.DefaultStyles))
	for name := range glamourstyles.DefaultStyles {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// DefaultFilePattern — имя файла журнала по умолчанию: свой файл на каждый
// запуск ollchat. Иначе несколько экземпляров, запущенных на одной машине
// в разных сеансах ssh или окнах tmux, писали бы в общий файл вперемешку.
const DefaultFilePattern = "chat-%Y-%m-%d_%H-%M-%S.md"

// Log — настройки журнала чата.
type Log struct {
	Enabled bool   `toml:"enabled"`
	Dir     string `toml:"dir"`
	// FilePattern — шаблон имени файла в духе strftime, см. chatlog.ParsePattern.
	FilePattern string `toml:"file_pattern"`
	// Pattern — устаревшая настройка: раскладка времени Go ("chat-2006-01-02.md").
	// Оставлена, чтобы не ломать существующие конфиги; действует, только когда
	// file_pattern не задан.
	Pattern     string `toml:"pattern"`
	LogThinking bool   `toml:"log_thinking"`
	LogTools    bool   `toml:"log_tools"`
	// StepsFilePattern — шаблон имени журнала шагов (строка JSON на каждый
	// обмен с моделью, вызов инструмента и поиск). Пусто — умолчание
	// steps-%Y-%m-%d_%H-%M-%S.jsonl рядом с журналом чата; "off" — не писать.
	StepsFilePattern string `toml:"steps_file_pattern"`
	// StepsOutHead — сколько рун вывода инструмента агента писать в запись
	// вызова журнала шагов: 0 — умолчание 200, отрицательное — не писать.
	// Пишется только у инструментов, чей вывод составил наш код (правка файла,
	// список каталога), и у отказов с ошибками — содержимое прочитанных файлов,
	// страниц и книг в журнал не идёт (аудит 16.10.2026, находка 16).
	StepsOutHead int `toml:"steps_out_head"`
	// StepsKeepDays — сколько дней хранить журналы шагов: при запуске файлы,
	// подходящие под steps_file_pattern и не менявшиеся дольше, удаляются.
	// 0 — умолчание 7, отрицательное — не удалять никогда. Путь из
	// --steps-file не трогается: он назван человеком для замера.
	StepsKeepDays int `toml:"steps_keep_days"`
	// StepsFile — готовый путь журнала шагов для этого запуска (ключ
	// --steps-file, для замеров). Не настройка: в TOML не читается. Сильнее
	// шаблона и может быть абсолютным — шаблон обязан быть относительным,
	// потому что ложится под каталог журналов, а этот путь называют целиком.
	StepsFile string `toml:"-"`
}

// DefaultStepsPattern — имя журнала шагов, когда настройка не задана.
const DefaultStepsPattern = "steps-%Y-%m-%d_%H-%M-%S.jsonl"

// StepsPattern возвращает разобранный шаблон имени журнала шагов;
// nil без ошибки — журнал шагов выключен словом "off".
func (l Log) StepsPattern() (*chatlog.Pattern, error) {
	if f := strings.TrimSpace(l.StepsFile); f != "" {
		return chatlog.FixedName(f), nil
	}
	s := strings.TrimSpace(l.StepsFilePattern)
	if strings.EqualFold(s, "off") {
		return nil, nil
	}
	if s == "" {
		s = DefaultStepsPattern
	}
	return chatlog.ParsePattern(s)
}

// NamePattern возвращает разобранный шаблон имени файла журнала.
// Новая настройка file_pattern имеет приоритет над устаревшей pattern.
func (l Log) NamePattern() (*chatlog.Pattern, error) {
	if strings.TrimSpace(l.FilePattern) != "" {
		return chatlog.ParsePattern(l.FilePattern)
	}
	return chatlog.LegacyPattern(l.Pattern), nil
}

// LegacyPatternIgnored сообщает, что в конфиге заданы обе настройки сразу
// и устаревшая не действует — об этом стоит предупредить пользователя.
func (l Log) LegacyPatternIgnored() bool {
	return strings.TrimSpace(l.FilePattern) != "" && strings.TrimSpace(l.Pattern) != ""
}

// Agent — настройки агентного режима.
type Agent struct {
	Enabled bool `toml:"enabled"`
	// MaxIterations — сколько раз подряд модель может попросить инструмент
	// в одном обмене. Предохранитель от зацикливания: модель, застрявшая
	// в цикле «прочитать — не понять — прочитать снова», иначе крутится, пока
	// не кончится контекст.
	//
	// **-1 — без ограничения.** Годится для обхода документации и разбора
	// каталогов, где вызовов заведомо много; прервать ход всегда можно Esc.
	// 0 — умолчание (25).
	MaxIterations int      `toml:"max_iterations"`
	MaxRetries    int      `toml:"max_retries"`
	Tools         []string `toml:"tools"`
	BashTimeout   string   `toml:"bash_timeout"`
	MaxOutputKB   int      `toml:"max_output_kb"`

	// CompactAt — доля окна, при которой история сжимается перед следующим
	// вопросом: 0.75 — при трёх четвертях. Проверяется по точному числу из
	// последнего ответа сервера. 0 — выключено. В агентном режиме сперва
	// обрезаются старые выводы инструментов (PruneKeepTurns) без модели, и
	// только если места всё ещё мало — сводка; вопрос уходит следом. До этапа
	// 133 агентный ход при пороге не начинался вовсе (решение 04.09.2026).
	CompactAt float64 `toml:"compact_at"`
	// CompactKeep — сколько последних сообщений оставить дословно; остальное
	// уходит в сводку. То же умолчание, что у ручной /compact.
	CompactKeep int `toml:"compact_keep"`
	// PruneKeepTurns — при сжатии в агентном режиме выводы инструментов старше
	// стольких последних ходов заменяются пометкой (вызовы и аргументы
	// остаются). 0 — умолчание 2, отрицательное — не обрезать, сразу сводка.
	PruneKeepTurns int `toml:"prune_keep_turns"`
	// CompactModel — какой моделью писать сводку; пусто — той же, что отвечает.
	// Лёгкая модель быстрее, но на одной карте может вытеснить основную.
	CompactModel string `toml:"compact_model"`
	// Autosave — сохранять сеанс самому после каждого хода (этап 112, Х3): обрыв
	// ssh или выход двойным Ctrl+C не теряют диалог, /resume находит его первым.
	// Один файл на сеанс в каталоге сессий, переписывается атомарно.
	Autosave bool `toml:"autosave"`
	// BackupKeepDays — сколько дней хранить копии файлов, сделанные перед
	// правкой (`.ollchat/backups/<дата>/` в каталоге запуска, этап 112, Н5):
	// 0 — умолчание 14, отрицательное — не удалять никогда.
	BackupKeepDays int `toml:"backup_keep_days"`

	// Защита и пределы хода (этап 112, решения владельца 15.10.2026: «Все это должно
	// включаться и выключаться в настройках ollchat»).
	//
	// JournalFailClosed (Н6) — не исполнять запись файлов, bash и сетевые
	// инструменты, если журнал шагов перестал писаться.
	JournalFailClosed bool `toml:"journal_fail_closed"`
	// UntrustedGate (Т7, О15) — когда в разговор вошёл чужой текст (веб, книги,
	// прочитанный документ), исходящие http_fetch и web_search идут только через
	// вопрос человеку, даже в режиме noask.
	UntrustedGate bool `toml:"untrusted_gate"`
	// PrivateEgressCheck (Н16) — отказ, если в аргументах исходящего инструмента
	// частный адрес (10.*, 192.168.*, 172.16–31.*) или имя хоста из ~/.ssh/config.
	PrivateEgressCheck bool `toml:"private_egress_check"`
	// MaxWritesNoask (Ч3) — после стольких правок файлов за ход в режиме noask
	// следующая спрашивается у человека. 0 и отрицательное — без предела: умолчание
	// с тех пор, как владелец сказал «noask это значит noask не спрашивать» (было 25).
	MaxWritesNoask int `toml:"max_writes_noask"`
	// TurnSummary (Ц8) — строка итога хода в ленте: вызовов, отклонено, с ошибкой.
	TurnSummary bool `toml:"turn_summary"`
	// MaxTurnTokens (Т11) — потолок входных токенов за ход (сумма по обменам с
	// моделью); превысил — ход останавливается с отчётом. 0 — 60 окон модели
	// (при неизвестном окне 4 000 000, agent.TurnTokenCap), отрицательное — без
	// предела.
	MaxTurnTokens int `toml:"max_turn_tokens"`

	bashTimeout time.Duration
}

// BashTimeoutDuration возвращает разобранный таймаут выполнения команд.
func (a Agent) BashTimeoutDuration() time.Duration { return a.bashTimeout }

// Permissions — правила разрешений в стиле Claude Code.
type Permissions struct {
	Allow []string `toml:"allow"`
	Ask   []string `toml:"ask"`
	Deny  []string `toml:"deny"`
	// Irreversible — класс «необратимое» (этап 112, Н5 и Т9): спрашивается
	// в safe, auto-edit и noask даже под allow; без вопроса — только в yolo.
	// Сверх списка код сам ловит то, чего префиксом не записать: `sed -i`,
	// `perl -i`, `find -delete`, подкоманды git мимо общих ключей, `>` в
	// существующий файл (internal/permissions/irreversible.go).
	Irreversible []string `toml:"irreversible"`
	// Protect — защищённые файлы (этап 136, Б6): пути и шаблоны путей, о
	// правке которых спрашивается в любом режиме, кроме yolo, мимо allow.
	// Пусто по умолчанию (internal/permissions/protect.go).
	Protect []string `toml:"protect"`
}

// DefaultIrreversible — класс «необратимое» по умолчанию (решение владельца
// 16.10.2026): откат дольше 10 минут или невозможен.
var DefaultIrreversible = []string{
	"Bash(git push:*)", "Bash(git reset --hard:*)", "Bash(git clean:*)", "Bash(git restore:*)",
	"Bash(git checkout --:*)", "Bash(git branch -D:*)", "Bash(git stash drop:*)",
	"Bash(git stash clear:*)", "Bash(git rebase:*)",
	"Bash(mv:*)", "Bash(truncate:*)", "Bash(shred:*)",
	"Bash(psql:*)", "Bash(mysql:*)", "Bash(sqlite3:*)", "Bash(mongosh:*)", "Bash(redis-cli:*)",
	"Bash(docker:*)", "Bash(podman:*)", "Bash(kubectl:*)", "Bash(terraform:*)", "Bash(ansible-playbook:*)",
}

// Sandbox — границы файловой песочницы.
type Sandbox struct {
	Root           string `toml:"root"`
	AllowOutside   bool   `toml:"allow_outside"`
	FollowSymlinks bool   `toml:"follow_symlinks"`
	MaxFileKB      int    `toml:"max_file_kb"`
	MaxPDFMB       int    `toml:"max_pdf_mb"`

	// Isolation — изоляция команд bash средствами ОС: "" — выключена,
	// "bwrap" — bubblewrap (только Linux). Зачем и что она даёт — в шаблоне
	// конфига и в sandbox.go.
	Isolation string `toml:"isolation"`
	// IsolationNetwork — оставить командам сеть внутри изоляции.
	IsolationNetwork bool `toml:"isolation_network"`
	// IsolationHide — что спрятать от команд пустым каталогом (файл —
	// пустым файлом). Пути раскрываются при проверке конфига.
	IsolationHide []string `toml:"isolation_hide"`
}

// KB — база знаний по книгам.
type KB struct {
	// TableBoost — надбавка кускам-таблицам при словесном поиске. 0 — умолчание
	// (1.5, выбрано перебором 03.09.2026: recall 0.325 → 0.358 на наборе
	// терминов, и без потерь на переформулированных вопросах). 1.0 выключает.
	TableBoost float64 `toml:"table_boost"`

	// ExpandLimit — сколькими именами понятий графа дополнять вопрос перед
	// поиском по книгам у инструмента kb_search и подмеса (перевод вопроса
	// на язык библиотеки через синонимы понятий). 0 — умолчание кода
	// (DefaultExpandLimit: не расширять), -1 — не расширять явно, N — N имён.
	// Замер 18.09.2026 (этап 105, Б1): расширение ухудшало поиск на обоих
	// наборах во всех режимах, сильнее всего на вопросах своими словами.
	ExpandLimit int `toml:"expand_limit"`

	// Тощая книга: текст извлёкся, но его слишком мало для такого файла —
	// страницы-картинки в обёртке из разметки или превью издательства, где
	// от каждой главы взят один абзац. Такая книга в индекс не попадает:
	// в выдаче она даёт обрывки, а человек всё равно удаляет её руками
	// (23.09.2026 так пришлось удалить две). Числа выбраны замером на 559
	// книгах — подробности и таблица ложных срабатываний в kb.ThinLimits.
	// Отрицательное значение выключает признак, 0 — умолчание кода.
	// DedupeCosine — порог близости, выше которого кусок выдачи считается
	// повтором уже отобранного и место не занимает. Куски режутся
	// с перекрытием, и соседние куски одной книги делят по нескольку
	// предложений (на графе это уже дало 16 % подтверждений-копий).
	// 0 — не проверять; замер — этап 105, Ж4.
	DedupeCosine float64 `toml:"dedupe_cosine"`

	ThinMinChunks   int     `toml:"thin_min_chunks"`    // меньше кусков у файла крупнее thin_min_mb — отказ (0 — 100)
	ThinMinMB       int     `toml:"thin_min_mb"`        // с какого размера файла работает предел по кускам (0 — 3)
	ThinChunksPerMB float64 `toml:"thin_chunks_per_mb"` // плотность текста: меньше кусков на МБ — отказ (0 — 1.0)

	Dir         string   `toml:"dir"`           // где держать индексы
	Roots       []string `toml:"roots"`         // откуда разрешено брать книги
	Default     string   `toml:"default"`       // коллекция по умолчанию
	Auto        bool     `toml:"auto"`          // подмешивать найденное перед каждым вопросом
	SyncOnStart bool     `toml:"sync_on_start"` // сверять папки коллекций при запуске
	Workers     int      `toml:"workers"`
	MaxBookMB   int      `toml:"max_book_mb"`
	TopK        int      `toml:"top_k"`
	MaxPerBook  int      `toml:"max_per_book"`

	// Смысловой поиск. Пустой embed_model выключает его целиком: коллекция
	// ищется по словам, как и до его появления.
	Semantic     bool   `toml:"semantic"`
	EmbedURL     string `toml:"embed_url"`   // пусто — сервер, выбранный для чата
	EmbedModel   string `toml:"embed_model"` // пусто — смысловой поиск выключен
	EmbedBatch   int    `toml:"embed_batch"`
	EmbedWorkers int    `toml:"embed_workers"` // пачек одновременно

	// EmbedServer — имя сервера из [[servers]], на котором считать векторы
	// (этап 123). Задано — перекрывает embed_url; пишется из TUI командой
	// /embed-server, его видят сборка графа, индексация и служба.
	EmbedServer string `toml:"embed_server"`

	// EmbedHeader — дописывать ли к куску шапку «название книги · с. N» перед
	// тем, как считать его вектор.
	//
	// **Умолчание — false, и это итог замера 09.09.2026** (этап 101, Г8).
	// Шапка стояла в коде с самого начала: фрагмент из середины главы без неё
	// беднее, чем на самом деле. Замер на золотом наборе (457 вопросов,
	// коллекция books, 533 тыс. кусков) показал, что пользы она не даёт:
	// с шапкой recall@10 векторов 0.339, без неё 0.346; MRR 0.225 против 0.228;
	// промахов 302 против 299. Разница — три вопроса из 457, то есть в пределах
	// шума, но в пользу «без шапки», а вектор куска при этом устроен так же,
	// как вектор вопроса (книга «Machine Learning Production Systems», 2024,
	// стр. 43–44 называет расхождение между ними training–serving skew).
	//
	// Смена этой настройки делает уже посчитанные векторы несогласованными:
	// доливка считала бы новые куски иначе, чем всю библиотеку. Поэтому она
	// записывается в паспорт векторов, а `--kb-doctor` о расхождении говорит.
	EmbedHeader    bool    `toml:"embed_header"`
	MinCosine      float64 `toml:"min_cosine"`      // порог близости по смыслу
	SemanticWeight float64 `toml:"semantic_weight"` // вес смыслового списка против словесного
	// AbstainGap — порог воздержания kb_search: если разрыв первого и второго
	// места выдачи ((score₁ − score₂) / score₁) ниже него, инструмент помечает
	// выдачу как неуверенную и велит модели сказать «в книгах нет», а не
	// ссылаться на случайную страницу. 0 — не помечать. Значение снимается
	// замером `--kb-eval` (таблица «воздержание»), не назначается.
	AbstainGap float64 `toml:"abstain_gap"`
	// AbstainScore — порог воздержания по абсолютной оценке реранкера: лучший
	// кусок оценён ниже — выдача помечается как «в книгах, скорее всего, нет».
	// Действует только при включённом реранкере (у него шкала сопоставима между
	// запросами). Не задан — выключено. Замер 04.09.2026 на 457 вопросах: −2
	// молчит честно на 11 вопросах и зря на одном (0.6% найденного).
	AbstainScore   *float64 `toml:"abstain_score"`
	AnswerStyle    string   `toml:"answer_style"` // как модель должна отвечать по книгам
	EmbedKeepAlive string   `toml:"embed_keep_alive"`

	// Translate — переводить русский вопрос на английский для СЛОВЕСНОЙ ветки
	// поиска по книгам (этап 112, шаг 2). Вектор считается по вопросу как есть.
	// Замер 13.10.2026, kb_golden, k = 8, с реранкером: слияние 0,317 → 0,361
	// (145 → 165 из 457, парно 1 против 21); на kb_answers2 без изменений.
	// Цена: вызов модели на вопрос — 704–830 мс тёплой (медиана 765 мс из 27),
	// 7,8 с при загрузке; glm-4.7-flash:q8_0 занимает на карте 30,3 ГиБ.
	// По умолчанию выключено.
	Translate bool `toml:"translate"`
	// TranslateModel — чем переводить; пусто — graph.summary_model. Сервер,
	// окно и keep_alive — из [graph], как у извлечения.
	TranslateModel string `toml:"translate_model"`
	// FollowupConcat — искать для подмешивания по «предыдущий вопрос + реплика»,
	// если реплика похожа на продолжение: не больше пяти слов или зачин «а», «и»,
	// «то есть», «что насчёт» (этап 112, У9, слово владельца 16.10.2026: ключ,
	// по умолчанию выключен). Замер на 50 случаях (40 продолжений, 10 смен темы,
	// слияние, k = 8, без реранкера): находит 14 против 7 у голой реплики, парно
	// +8 −1, p = 0,039; смен темы теряет 1 из 10. Реранкер получает ту же склейку —
	// это не замерялось.
	FollowupConcat bool `toml:"followup_concat"`

	// Общая библиотека организации.
	//
	// Пусто (умолчание) — коллекции лежат файлами рядом с человеком, и это
	// главный сценарий: один бинарь, ни служб, ни портов. Задан адрес —
	// поиск по книгам идёт к общей библиотеке, которую администратор собрал
	// один раз: индекс строится часами на видеокарте, и повторять это
	// на каждом рабочем месте незачем.
	//
	// Пишет по-прежнему только администратор, локально. Клиент читает.
	ServerURL string `toml:"server_url"`

	// Ключ доступа к общей библиотеке. **В самом файле настроек его нет
	// намеренно**: файл копируют и пересылают. Порядок тот же, что у токена
	// Confluence: файл с правами 600, переменная окружения, команда.
	ServerTokenFile string `toml:"server_token_file"`
	ServerTokenEnv  string `toml:"server_token_env"`
	ServerTokenCmd  string `toml:"server_token_cmd"`

	// ServerTimeout — сколько ждать ответа общей библиотеки. Пусто или 0 —
	// 30 с: поиск по сети идёт дольше местного, но не минутами. Отрицательное —
	// отказ запуска. finalize записывает сюда умолчание явно: из этой строки
	// заводится и сервер kb для ключей --mcp-* и /mcp, а пустое там — 60 с.
	ServerTimeout string `toml:"server_timeout"`

	// RerankURL — адрес службы переранжирования (llama-server с --reranking).
	// Пусто — второй ступени нет, поиск работает одной.
	//
	// Отдельная служба потому, что Ollama кросс-энкодеры не обслуживает:
	// ручки переранжирования у неё нет, а эмбеддинги она отдаёт только при
	// заданном типе пулинга, которого у реранкеров особый.
	RerankURL string `toml:"rerank_url"`

	// RerankModel — имя модели для отчётов; служба обслуживает одну и без него.
	RerankModel string `toml:"rerank_model"`

	// RerankTimeout — предел ожидания ответа. Пусто — минута: сорок пар
	// по замеру идут 1.7 с, минуты хватает с большим запасом.
	RerankTimeout string `toml:"rerank_timeout"`

	// RerankCandidates — сколько кусков отдавать второй ступени. 0 — двадцать.
	//
	// Двадцать, а не больше, выбрано замером 27.08.2026 на 457 вопросах:
	// с ростом до восьмидесяти полнота растёт (0.396 → 0.440), но среднее
	// место ухудшается (1.7 → 1.9), а цена вчетверо выше (0.9 с против 3.4).
	// Для ответа по книгам важнее место: модель читает первые куски, и разница
	// между «первый» и «второй» решает, ответит она по существу или по соседнему.
	RerankCandidates int `toml:"rerank_candidates"`

	// RerankSnippet — подавать выдержку вокруг совпадения вместо куска целиком.
	//
	// По умолчанию выключено: замер 27.08.2026 показал, что выдержки хуже
	// на всех трёх глубинах отбора (nDCG 0.289 против 0.344 при двадцати
	// кандидатах, 0.295 против 0.359 при сорока, 0.301 против 0.372 при
	// восьмидесяти). Предположение, что половина работы уходит на текст мимо
	// вопроса и выдержки сработают не хуже, замером опровергнуто:
	// кросс-энкодеру нужен весь кусок.
	RerankSnippet bool `toml:"rerank_snippet"`

	// EmbedTimeout — сколько ждать ответа сервера эмбеддингов.
	//
	// Отдельно от общего timeout по той же причине, что и chat_timeout: первый
	// запрос заставляет сервер выгрузить чужую модель и загрузить эту, и это
	// минуты, а не секунды. Замер 24.08.2026: `--kb-embed` при загруженной
	// glm-4.7-flash (32 ГБ) отдал четыре попытки по 300 с и сдался, а ручной
	// запрос сразу после этого прошёл за 1 мин 42 с.
	EmbedTimeout string `toml:"embed_timeout"`

	// QueryTimeout — сколько ждать вектор ОДНОГО вопроса при поиске.
	//
	// Отдельно от embed_timeout (пятнадцать минут): тот про счёт векторов всей
	// библиотеки, где минуты нормальны. Здесь человек ждёт ответа, и недоступный
	// эмбеддер должен уступить место словесному поиску за секунды. Замер
	// 29.08.2026: пока карту занимает сборка графа, сервер не отдаёт эмбеддинги
	// вовсе — и поиск вставал на четверть часа.
	//
	// Пусто — пятнадцать секунд. "0" — не ждать вовсе, сразу искать по словам.
	QueryTimeout string `toml:"query_timeout"`

	// ReadAround — сколько соседних кусков показывает /read с каждой стороны.
	// 0 — один: оборванная мысль чаще всего дочитывается соседом.
	ReadAround int `toml:"read_around"`

	// EmbedCheck — как часто проверять, отвечает ли модель эмбеддингов.
	//
	// Смысловой поиск отваливается молча: модель могли выгрузить, сервер
	// перезапустить, место кончиться. Поиск при этом не падает — он теряет
	// половину, и человек видит только ухудшившиеся ответы. Поэтому состояние
	// проверяется не раз при запуске, а по кругу, и видно в строке состояния.
	// Пусто — минута; "0" — проверять только при запуске.
	EmbedCheck string `toml:"embed_check"`
}

// Mix — подмешивание знаний к вопросу: обычный RAG и граф понятий.
//
// Вынесено в отдельный раздел затем, что это единственные настройки, которые
// тратят контекст на **каждый** вопрос, включая «спасибо». Всё остальное
// в [kb] и [graph] описывает, как устроены поиск и сборка, а здесь сказано,
// что уходит модели без её просьбы.
//
// Привратник: вопрос сперва связывается с понятиями графа — местная работа
// на миллисекунды. Не связался ни с одним понятием — не подмешивается ничего,
// ни граф, ни выдержки из книг.
type Mix struct {
	// Chain — добавлять ли в карту понятий цепочку между двумя понятиями
	// вопроса, когда прямой связи между ними нет (этап 101, D1).
	//
	// **Умолчание — false, по замеру D1б (09.09.2026):** слепое сравнение
	// ответов с цепочкой и без неё на 26 вопросах о связях дало 6 против 12
	// при 8 несогласных вердиктах, p = 0.24 — пользы цепочка не показала.
	// В `/search` цепочка остаётся: там её читает человек, и вопрос «как
	// связаны X и Y» она закрывает буквально.
	Chain bool `toml:"chain"`
	// RelationYears — печатать у связей в карте понятий, уходящей модели, год
	// самой свежей подтверждающей книги: «(подтверждений 12, свежайшее 2021 г.)».
	// Человек в /search это видит с 16.09.2026, модель — нет; 17,1% связей графа
	// держатся только на книгах старше 2023 года (этап 104, П10). Умолчание —
	// true с 18.09.2026 по замеру: вреда нет (kb_answers 11 из 11 против 10 из 11,
	// «устаревшее без оговорки» 1 из 14 в обоих случаях), цена — десяток токенов.
	RelationYears bool `toml:"relation_years"`
	// MapStyle — как подавать карту модели: "counts" — с числами
	// («упоминаний 12 в 4 книгах», «подтверждений 17»), как в /search;
	// "plain" — без чисел и с запретом пересказывать карту. Этап 105, Б1.б:
	// судья 20.09.2026 на 20 вопросах предпочёл ответы БЕЗ карты с числами
	// 17:1 — `qwen3.8` пересказывала числа вместо ответа; карта без чисел
	// выиграла у карты с числами 16:3 и сравнялась с ответом без карты (7:9).
	// Умолчание — "plain" с 20.09.2026; пусто — то же.
	MapStyle string `toml:"map_style"`
	// MapWhen — когда класть карту: "always" — на всякий вопрос, связавшийся
	// с графом; "pair" — только на вопрос о связи понятий (найдено не меньше
	// двух и между ними есть связь или цепочка), вопрос об одном понятии
	// получает только выдержки. Порядок Хуанга (этап 105, Б1): на точных
	// терминах граф вредит. Умолчание — "always": замер 20.09.2026 на
	// тематических вопросах выигрыша у "pair" не показал (8:7 против ответа
	// без карты, 8 одинаковых из 20 против "plain").
	MapWhen string `toml:"map_when"`

	// Abstain — привратник подмеса молчит, когда реранкер считает, что
	// в библиотеке об этом нет. Порог берётся тот же, что у kb_search
	// (kb.abstain_score −2 по замеру на 457 вопросах, kb.abstain_gap).
	//
	// Без этой проверки привратнику достаточно одного понятия с двумя
	// упоминаниями, а это ловится бытовыми словами: «какая погода в Москве
	// на выходных» цепляет понятие weather (в книгах про ИИ-агентов погодный
	// инструмент — стандартный пример) и получает карту про NetworkPolicy
	// и функции активации Keras (замер этапа 105, Ж6).
	//
	// Цена: в режиме «только карта» (mix.books = false) это лишний поиск
	// с реранкером на каждый вопрос — замер цены в Ж9. Умолчание false.
	Abstain bool `toml:"abstain"`

	// SenseEntry — входить в граф не только по написанию слов, но и по смыслу
	// (вектор вопроса). До 24.09.2026 подмешивание входило только по словам,
	// в отличие от /search и инструментов, и в карту приходило 2,2 понятия
	// при разрешённых шести (замер этапа 105, Ж6 и Ж10). Цена — вызов
	// эмбеддера перед каждым вопросом. Умолчание false.
	SenseEntry bool `toml:"sense_entry"`
	// Books — класть выдержки из книг к каждому вопросу (обычный RAG).
	// По умолчанию выключено: восемь фрагментов это около двух тысяч токенов
	// на вопрос, а модель с инструментами возьмёт их сама, когда они нужны.
	// Прежнее имя этой настройки — kb.auto, оно продолжает работать.
	Books bool `toml:"books"`

	// Graph — класть карту понятий из графа (GraphRAG). Включено: карта
	// короткая (две-три сотни токенов) и появляется только тогда, когда
	// вопрос связался с графом.
	Graph bool `toml:"graph"`

	// Entities и Neighbors — размер карты: сколько понятий и сколько связей
	// у каждого.
	Entities  int `toml:"entities"`
	Neighbors int `toml:"neighbors"`

	// QuotesWithoutTools — сколько выдержек из книг добавлять к карте, когда
	// у модели нет инструментов. Такая модель не может ничего дозапросить,
	// и без выдержек ей не на что сослаться. 0 — не добавлять.
	QuotesWithoutTools int `toml:"quotes_without_tools"`
}

// GraphNode — один сервер Ollama, занятый сборкой графа.
//
// Имя, а не адрес, попадает в строку хода, журнал сборки и паспорт графа:
// эти три места читают посторонние, а адрес сервера — частные данные.
type GraphNode struct {
	Name    string `toml:"name"`    // короткое имя для показа: «a100», «rtx3090»
	URL     string `toml:"url"`     // адрес сервера Ollama
	Workers int    `toml:"workers"` // сколько запросов держать на нём разом; 0 — 4

	// Probe — адрес наблюдателя ollnode на этом сервере (этап 96). Пусто —
	// узел без наблюдателя: сборка идёт как прежде, просто не видно чужой
	// работы на карте.
	Probe string `toml:"probe"`

	// ProbeToken — токен наблюдателя. Пусто — берётся из переменной окружения
	// OLLNODE_TOKEN. Держать секрет в переменной безопаснее, чем в файле
	// настроек, который копируют между машинами.
	ProbeToken string `toml:"probe_token"`
}

// Graph — граф понятий поверх базы знаний (см. GraphRAGPlan.md).
//
// Пустая model выключает сборку графа: искать по уже собранному это не мешает,
// а собирать нечем — и об этом честно говорится словами.
type Graph struct {
	URL         string  `toml:"url"`   // пусто — сервер, выбранный для чата
	Model       string  `toml:"model"` // чем извлекать сущности и связи
	Workers     int     `toml:"workers"`
	NumCtx      int     `toml:"num_ctx"`
	Temperature float64 `toml:"temperature"`

	// Nodes — несколько серверов Ollama для сборки графа: каждый со своей
	// видеокартой (этап 95). Пусто — прежнее поведение: один сервер из url.
	//
	// Нужно потому, что модель извлечения не умеет параллельных запросов:
	// на одной карте `workers` почти ничего не покупает (замер 26.08.2026 —
	// ускорение 0.96–1.47x на четырёх слотах), а вторая карта это настоящий
	// второй слот. Модель и её веса на узлах обязаны совпадать, иначе половина
	// графа окажется собрана одной моделью, половина другой; сборка это
	// проверяет и отказывается идти.
	Nodes []GraphNode `toml:"nodes"`

	// Server — имя сервера из [[servers]], на котором собирать граф (этап 123).
	// Задано — перекрывает url и nodes раздела: адрес берётся у сервера, узлы —
	// из его [[servers.nodes]], а без них сервер — один узел (с его probe,
	// если задан). Пишется из TUI командой /graph-server, и следующая сборка
	// и ночной cron видят выбор, перечитав конфиг. Подраздел [graph.<имя>]
	// наследует его, как любой ключ; сбросить там — server = "".
	Server string `toml:"server"`
	// resolvedServer — для какого Server уже подставлены url и nodes:
	// finalize бывает вызван дважды, а замечание о перекрытых узлах
	// должно сравнивать с узлами из файла, а не с подставленными.
	resolvedServer string
	// serverFollows — подраздел [graph.<имя>] идёт за [graph].server: server
	// в нём не написан, своих url и nodes нет. Только такие подразделы
	// переводит запись [graph].server — в файле при перечитывании и в окне
	// (SetGraphServer); у подраздела со своим адресом унаследованный server
	// не действует (аудит этапа 123: свой url молча уезжал на чужой сервер).
	serverFollows bool
	// ownNodes — [[graph.<имя>.nodes]] написаны в самом подразделе: замечание
	// «server перекрывает узлы» — только о таких, унаследованные не его.
	ownNodes bool

	// MaxTokens — потолок длины ответа модели (num_predict). Замерено
	// 23.08.2026: без него на отдельных кусках модель писала 3 648 токенов
	// вместо трёхсот, то есть тридцать пять секунд вместо трёх.
	MaxTokens int    `toml:"max_tokens"`
	KeepAlive string `toml:"keep_alive"`

	// Retry — повторять ли один раз кусок, на котором модель не выдала JSON.
	Retry bool `toml:"retry"`

	// StallTimeout — сколько поток ответа модели может молчать, прежде чем
	// запрос считается зависшим. Пусто — 2 минуты, "0" — без предела.
	//
	// Заведено этапом 95: сборка идёт часами и через интернет, а chat_timeout
	// ограничивает только ожидание ЗАГОЛОВКОВ. Уже начавшийся поток, замолчавший
	// на оборванном канале, до этого не ограничивал никто — и держал слот
	// на карте, пока не истекут десять минут ожидания заголовков (которые
	// давно пришли). Замер из журнала стенда 27.08.2026: чужой запрос
	// без сторожа провисел 9 ч 49 мин и заблокировал карту всем.
	StallTimeout string `toml:"stall_timeout"`
	stallTimeout time.Duration

	// NodeWait — сколько ждать возвращения узлов, когда живых не осталось
	// вовсе. Пусто — 15 минут, "0" — не ждать (прежнее поведение: заход
	// останавливается сразу).
	//
	// Для канала через интернет отказ по первому же обрыву слишком дорог:
	// прерванный заход возобновляем, но ночная сборка при этом простаивает
	// до утра. Пока идёт ожидание, узлы проверяются каждые полминуты.
	NodeWait string `toml:"node_wait"`
	nodeWait time.Duration

	// Ниже — разметка тем и их описание. Числа вынесены сюда не для красоты:
	// подобранные на одном графе, они перестают работать на графе вдвое
	// большем, и подбирать их приходится замером. Пересобирать ради этого
	// бинарь незачем.

	// Resolution — разрешение Louvain (γ): чем больше, тем мельче темы.
	// 0 — значение по умолчанию, подобранное замером.
	Resolution float64 `toml:"resolution"`

	// Partition — алгоритм разбиения на темы: "louvain" (умолчание, рабочий
	// граф) или "leiden" (связные темы по построению и лестница уровней;
	// этап 105, Б6). Менять только с замером на копии графа.
	Partition string `toml:"partition"`

	// MaxCommunity — тема крупнее дробится заново. 0 — двести.
	MaxCommunity int `toml:"max_community"`

	// SplitDepth — сколько раз подряд дробить. 0 — шесть.
	SplitDepth int `toml:"split_depth"`

	// SummaryModel — чем описывать темы. Пусто — той же моделью, что и извлечение.
	//
	// Отдельная настройка нужна потому, что Ollama отказывает некоторым
	// архитектурам в параллельных запросах, и на такой модели описание тем идёт
	// втрое дольше при любом числе воркеров. Резюме темы — обычный абзац
	// по-русски, и его можно доверить другой модели, не трогая извлечение.
	SummaryModel string `toml:"summary_model"`

	// Summaries — когда писать описания тем: "eager" — все новые темы описывает
	// докатка (--graph-summaries), "lazy" — описание пишется при первом
	// обращении к теме (graph_overview, graph_topic) и кешируется в разбиении,
	// а --graph-summaries без --graph-summaries-force ничего не пишет.
	// Этап 105, Б2: докатка описывала все темы подряд — минуты карты на книгу,
	// а читаются единицы (перепись А1). Цена ленивости — первый обзор новой
	// темы ждёт модель секунды. Слово владельца 20.09.2026: делать; умолчание
	// пока "eager", включается после замера «тот же текст в обоих режимах».
	Summaries string `toml:"summaries"`

	// MinRating — не показывать в обзоре темы с оценкой ниже. 0 — пять.
	// Столько же в MS GraphRAG: глобальный поиск отбирает сообщества
	// по оценке (Essential GraphRAG, 2025, стр. 127).
	MinRating int `toml:"min_rating"`

	// SummaryWorkers — сколько тем описывать одновременно. 0 — четыре.
	SummaryWorkers int `toml:"summary_workers"`

	// SummaryMinMembers — темы мельче не описываются: тема из двух понятий
	// темой не является, а запрос стоит столько же. 0 — пять.
	SummaryMinMembers int `toml:"summary_min_members"`

	// SummaryMaxMembers — сколько понятий показывать модели. 0 — сорок.
	SummaryMaxMembers int `toml:"summary_max_members"`

	// SummaryMaxRelations — сколько связей показывать. 0 — тридцать.
	SummaryMaxRelations int `toml:"summary_max_relations"`

	// NeighborSenseWeight — сколько стоит близость связи к вопросу против её
	// подтверждённости книгами. **0 (умолчание) — не пересортировывать вовсе.**
	//
	// Замер 28.08.2026 на графе books: 100 вопросов, слепое судейство
	// qwen3.5:122b в оба порядка, из 24 согласных вердиктов 18 в пользу выдачи
	// БЕЗ пересортировки, 5 за, p = 0.011. Пересортировка выбивала конкретное
	// и подтверждённое ради близкого к теме вообще. Настройка оставлена
	// потому, что ответ зависит от набора книг: на другом графе он может
	// оказаться иным, и проверять это пересборкой бинаря неправильно —
	// у пользователей бинарь готовый. Осмысленное значение для проб — 1.5.
	NeighborSenseWeight float64 `toml:"neighbor_sense_weight"`

	// Cache — держать открытый граф в памяти между вопросами.
	//
	// Включено. Открытие стоит 11.5 с и до 1.03 ГБ пика (замер 29.08.2026),
	// а вопросов за сеанс десятки — платить за каждый незачем. Выключают там,
	// где памяти мало: тогда граф читается на каждый вопрос заново и сразу
	// освобождается. В службе ollmcp выключение означает то же самое.
	// Name — с каким графом работать. Пусто — рабочий, в каталоге `graph`
	// коллекции. Иное имя выбирает опытный граф рядом: `lab` → `graph-lab`.
	// Заведено 03.09.2026: опыты со схемой извлечения и связыванием сущностей
	// требуют новой сборки, а рабочий граф стоит недель работы видеокарты.
	Name string `toml:"name"`

	// Format — версия формата, которой заводится НОВЫЙ граф: 1 — рабочий
	// формат, 2 — схема 2 (GraphSchemaV2.md: журнал синонимов с
	// источником и свой промпт извлечения). 0 — формат 1. На собранный граф
	// не действует: его версия в паспорте. Формат 2 допустим только в разделе
	// именованного графа ([graph.lab]), в рабочий каталог graph он не попадает
	// никогда — решение владельца 04.09.2026.
	Format int `toml:"format"`

	// StemMinLen — короче этой длины основа слова не становится ключом поиска
	// по графу. 0 — умолчание (3). Замер 03.09.2026: понятие «ИИ» лежало
	// в указателе под основой «и» и приходило в 60 вопросов из 60.
	StemMinLen int `toml:"stem_min_len"`
	// SharedAliasLimit — синоним, стоящий у стольких и более понятий, ключом
	// реестра не служит: «api» у 138 понятий не должно вести все упоминания
	// «API» в одно из них. 0 — умолчание (3), -1 — выключить.
	SharedAliasLimit int `toml:"shared_alias_limit"`

	// StemMinBooks — сколько книг должно знать понятие, чтобы оно годилось
	// в ответ на совпадение по ОСНОВЕ слова (догадка о форме). 0 — умолчание (2).
	// Замер: «Связанность» (6 упоминаний в одной книге) приходила в 59 вопросов
	// из 60, потому что «связаны» совпадает с ней основой.
	StemMinBooks int `toml:"stem_min_books"`

	// EntryStopWords — слова рамки вопроса, которые сами по себе входом
	// в граф не бывают: артикли, предлоги, союзы, вопросительные слова.
	// Не задано — встроенный список graph.DefaultEntryStopWords; задать
	// пустой список — выключить правило. Замер 07.09.2026: «AND», «The»,
	// «WITH», «In» входили в граф по 9 английским вопросам из 16.
	EntryStopWords []string `toml:"entry_stop_words"`

	// SenseTie — ступень огрубления смысловой близости: всё, что попало в одну
	// ступень, считается одинаково близким, и выбор внутри неё решает
	// распространённость понятия. 0 — умолчание (0.05).
	SenseTie float64 `toml:"sense_tie"`

	// SenseMargin — насколько понятие должно быть выше середины верхушки, чтобы
	// попасть в смысловой вход. Порог относительный: абсолютный не работает,
	// у чужой пары близость бывает выше, чем у своей. 0 — умолчание (0.03).
	SenseMargin float64 `toml:"sense_margin"`

	// VectorAliases — сколько синонимов уходит в вектор понятия вместе с именем.
	// Длинный хвост размывает вектор, мусорный синоним в первых строках его
	// отравляет. 0 — умолчание (4).
	VectorAliases int `toml:"vector_aliases"`

	// VectorDesc — класть ли описание понятия из `entdesc.jsonl` в текст его
	// вектора, следом за синонимами отдельным предложением. Описания собраны
	// только для хабов (262 понятия на 16.09.2026), у остальных поле пусто
	// и ничего не меняется.
	//
	// **Умолчание false.** Включение меняет векторы понятий, то есть смысловой
	// вход в граф, которым пользуются и поиск, и подмешивание к вопросу.
	// После включения нужен пересчёт векторов описанных понятий
	// (`--graph-embed-recount`), иначе половина графа останется на старых.
	VectorDesc bool `toml:"vector_desc"`

	// MaxEvidences — из скольких первых подтверждений связи выбирать выдержку,
	// печатаемую под ней. 0 — умолчание (16).
	MaxEvidences int `toml:"max_evidences"`

	// PathFlow — цепочку «как связаны X и Y» искать по потоку (приём
	// PathRAG, этап 105 Б5): ресурс от начала делится на узле между связями
	// по весу и затухает за шаг, путь — по которому до конца доходит больше.
	// Цепочка через общее понятие («data») почти ничего не доносит и
	// проигрывает столь же короткой через узкое. false — прежний обход по
	// числу шагов; включается по замеру (graphstats -chains до/после).
	PathFlow bool `toml:"path_flow"`

	// TripleLimit — вход в граф по тройкам (этап 105, Б8): сколько ближайших
	// к вопросу связей «X —тип→ Y» добавлять во вход; их концы попадают в выдачу
	// с пометкой «по связи». 0 — выключено, индекс троек не читается.
	// Индекс лежит рядом с графом (edges.vec) и считается --graph-embed-edges.
	// Умолчание 0: без выигрыша на замере (--graph-entry-eval) не включается.
	TripleLimit int `toml:"triple_limit"`
	// TripleMinOrigins — с какого числа источников связь попадает в индекс
	// троек. 0 — умолчание (2): одиночные подтверждения — 83% связей графа
	// и в основном шум разбора. Другой порог — другой индекс, счёт заново.
	TripleMinOrigins int `toml:"triple_min_origins"`
	// TripleQuota — сколько мест входа отдать тройкам ПЕРЕД смысловыми
	// понятиями (этап 105, В2.б). 0 — прежний порядок, и тогда тройкам
	// не достаётся ничего: замер В1 показал room = 0 и побайтно одинаковую
	// выдачу при triple_limit 0 и 3. Включается по замеру входа
	// (--graph-entry-eval) и судье по ответам, не «заодно».
	TripleQuota int `toml:"triple_quota"`

	// ChainHubLimit — с какого числа связей понятие считается «хабом», через
	// который цепочка между двумя понятиями вопроса не идёт (этап 101, D1).
	// 0 — умолчание (500), отрицательное — не запрещать.
	ChainHubLimit int `toml:"chain_hub_limit"`

	// PathCount — сколько цепочек показывать на «как связаны X и Y»
	// (graph_path, /search, инструмент search; этап 126, Я2; карта подмешивания
	// при mix.chain — Я2.1, через службу число уходит в запрос): первая — та
	// же, что всегда, следующие — другие пути той же длины или на шаг длиннее.
	// 0 и отрицательное — 1, как было.
	PathCount int `toml:"path_count"`

	// HierarchyMajority — правило перевеса (этап 126, Я1, вариант б): у
	// встречной пары «является» или «часть» слабая сторона не отдаётся при
	// чтении, если у сильной записей не меньше чем в K раз больше. Граф на
	// диске не меняется, только выдача. 0 — умолчание (3), отрицательное —
	// выключить.
	HierarchyMajority int `toml:"hierarchy_majority"`

	// WeightsByOrigins — веса связей в разбиении тем считать по источникам,
	// а не по кускам: соседние куски одной книги перекрываются на треть, и
	// фраза из перекрытия подтверждает связь дважды (этап 101, Г9: 16%
	// подтверждений графа books — такие копии). Умолчание false: смена
	// перестраивает темы у пятой части понятий, и после неё нужны
	// --graph-communities и описания изменившихся тем (карта).
	WeightsByOrigins bool `toml:"weights_by_origins"`

	// RelatedWeight — множитель веса нетипизированной связи «связано»
	// в разбиении тем. Пусто (0) — умолчание **0.5**, поставленное
	// 13.09.2026 по замеру Ф1: «связано» — 29.7% связей и самый слабый вид
	// (модель не назвала отношение), при весе 0.5 тем 24 694 против 27 779
	// (−11.1%), медиана размера темы 3 вместо 2, **потерь понятий нет**;
	// при весе 0 (выбросить вид вовсе) теряется 48 988 понятий — 19.7%,
	// у них других связей нет. 1 — прежнее поведение. Отрицательное —
	// ошибка запуска: вид связи не выбрасывают молча.
	//
	// Правка числа сама по себе граф не меняет: разбиение пересчитывает
	// --graph-communities, и после него нужны описания изменившихся тем.
	RelatedWeight float64 `toml:"related_weight"`

	// Groups — как применять группы понятий в поиске: "union" (объединять
	// выдачу), "expand" (расширять запрос), "off". Пусто — "off". Ключ
	// --graph-groups перекрывает на один запуск.
	Groups string `toml:"groups"`

	// GroupsEnabled — учитывать группы вообще. false выключает их полностью,
	// не трогая режим. Пусто в TOML читается как false, поэтому умолчание
	// (true) подставляется в UseGraph, если строки groups нет вовсе.
	GroupsEnabled *bool `toml:"groups_enabled"`

	// MergesEnabled — действуют ли склейки двойников. Держится для отката и
	// сравнения «граф со склейками» против «граф с группами». Nil — true.
	MergesEnabled *bool `toml:"merges_enabled"`

	Cache bool `toml:"cache"`

	// ShowMemory — показывать в строке состояния, сколько памяти держит
	// открытый граф («GR: 160 МБ»). Включено; значок появляется, только когда
	// граф действительно открыт.
	ShowMemory bool `toml:"show_memory"`

	// OpenSlowSeconds, OpenHotSeconds — пороги для сообщения о том, во что
	// обошлось открытие графа. Меньше первого — спокойный цвет, между ними —
	// оранжевый, выше второго — красный. 0 — 10 и 20 секунд.
	//
	// Числа вынесены в настройки не для красоты: они зависят от машины и от
	// того, сколько человек готов ждать. На быстром диске 10 секунд — уже
	// много, на медленном ноутбуке — норма.
	OpenSlowSeconds int `toml:"open_slow_seconds"`
	OpenHotSeconds  int `toml:"open_hot_seconds"`

	// OpenColorOK, OpenColorSlow, OpenColorHot — цвета для трёх состояний.
	// Пусто — песочный тусклый, светло-оранжевый, красный. Формат тот же,
	// что в [theme]: номер ANSI 256 либо "#rrggbb".
	OpenColorOK   string `toml:"open_color_ok"`
	OpenColorSlow string `toml:"open_color_slow"`
	OpenColorHot  string `toml:"open_color_hot"`

	// NeighborPool — во сколько раз шире показанного берётся пул для
	// пересортировки. 0 — три. Действует только при ненулевом весе.
	// Восьмикратный пул менял не порядок, а состав выдачи — треть связей
	// в ней оказывалась новой.
	NeighborPool int `toml:"neighbor_pool"`

	// RelationSnippet — сколько знаков выдержки из книги показывать под связью
	// графа. 0 — умолчание (140), отрицательное — не показывать вовсе.
	//
	// Строка «горутина —использует→ канал (подтверждений 48)» говорит, ЧТО
	// связано, но не говорит, ЧЕМ именно. Выдержка берётся из куска, которым
	// связь подтверждена, — окном вокруг имени понятия. Стоит она места
	// в контексте модели, поэтому вынесена в настройку: на коротком окне
	// её разумно выключить.
	RelationSnippet int `toml:"relation_snippet"`

	// LinkMinCos — порог близости, с которого новое имя при сборке с ключом
	// --graph-link-new показывается арбитру как возможный двойник существующего
	// понятия (этап 90, пункт 5). 0 — умолчание 0.85. Ниже — кандидатов
	// больше и арбитр чаще; выше — двойники проскакивают в новые узлы.
	LinkMinCos float64 `toml:"link_min_cos"`

	// Ниже — архив коллекции с графом (см. internal/graph/archive.go).
	// Рабочий граф — недели работы видеокарты, и лучше старый рабочий граф,
	// чем никакой: снимок делается сам, по расписанию, пока ollchat запущен.
	// Настройки лежат в разделе графа, потому что архив нужен графу; снимается
	// при этом коллекция целиком — иначе граф после пересборки коллекции
	// указывал бы не на те книги (номера книг раздаёт индексация).

	// ArchiveDir — каталог архивов. Пусто — ~/.local/share/ollchat/kb_archives.
	ArchiveDir string `toml:"archive_dir"`
	// ArchiveEvery — как часто снимать архив: "24h". Пусто — раз в сутки;
	// "off" или "0" — не снимать по расписанию (руками — /graph archive).
	ArchiveEvery string `toml:"archive_every"`
	// ArchiveKeep — сколько последних плановых архивов коллекции хранить,
	// старые удаляются. 0 — хранить все. Умолчание — 7.
	ArchiveKeep int `toml:"archive_keep"`
}

// DefaultArchiveDir — где лежат архивы, если archive_dir не задан.
const DefaultArchiveDir = "~/.local/share/ollchat/kb_archives"

// ArchiveDirPath — каталог архивов с раскрытым «~» и умолчанием.
//
// Раскрывается при чтении, а не в finalize: основа настроек графа
// запоминается до раскрытия путей, и именованный граф без своего раздела
// получил бы нераскрытый путь.
func (g Graph) ArchiveDirPath() string {
	if strings.TrimSpace(g.ArchiveDir) == "" {
		return ExpandPath(DefaultArchiveDir)
	}
	return ExpandPath(g.ArchiveDir)
}

// ArchiveEveryDuration — период плановых архивов; 0 — по расписанию не снимать.
func (g Graph) ArchiveEveryDuration() (time.Duration, error) {
	v := strings.TrimSpace(strings.ToLower(g.ArchiveEvery))
	switch v {
	case "":
		return 24 * time.Hour, nil
	case "off", "0", "false", "никогда":
		return 0, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return 0, fmt.Errorf("graph.archive_every = %q: ожидается срок вроде \"24h\" или \"off\"", g.ArchiveEvery)
	}
	if d < 10*time.Minute {
		return 0, fmt.Errorf("graph.archive_every = %q: архив занимает до минуты и снимается не чаще, чем раз в 10 минут", g.ArchiveEvery)
	}
	return d, nil
}

// defaultServerTimeout — срок общей библиотеки, когда kb.server_timeout пуст
// или ноль.
const defaultServerTimeout = 30 * time.Second

// ServerTimeoutDuration — предел ожидания общей библиотеки.
func (k KB) ServerTimeoutDuration() time.Duration {
	if d, err := time.ParseDuration(k.ServerTimeout); err == nil && d > 0 {
		return d
	}
	return defaultServerTimeout
}

// LibraryMCPName — имя, под которым ключам --mcp-* и команде /mcp видна служба
// общей библиотеки (kb.server_url). При заданном kb.server_url оно занято ею:
// раздел [mcp.servers.kb] с другим адресом — отказ запуска (finalize).
// mcphub.LibraryServer обязан совпадать с ним (TestLibraryNameAgrees).
const LibraryMCPName = "kb"

// LibraryMCPURL — вход MCP службы общей библиотеки, <kb.server_url>/mcp;
// пусто — служба не настроена.
func (k KB) LibraryMCPURL() string {
	u := strings.TrimRight(strings.TrimSpace(k.ServerURL), "/")
	if u == "" {
		return ""
	}
	return u + "/mcp"
}

// SameEndpoint — один и тот же вход: схема и машина без учёта регистра, порт
// по умолчанию для схемы (http — 80, https — 443) равен пропущенному, путь без
// конечной косой черты. Так хаб узнаёт службу библиотеки среди [mcp.servers]
// (mcphub sameURL), и так же её обязана узнавать проверка имени kb: иначе
// конфиг отверг бы раздел, который хаб счёл службой, или наоборот
// (TestLibraryEndpointAgrees в cmd/ollchat сверяет оба).
func SameEndpoint(a, b string) bool {
	ka, oka := endpointKey(a)
	kb, okb := endpointKey(b)
	return oka && okb && ka == kb
}

// endpointKey — адрес в одном виде для SameEndpoint; false — не разобрался
// или без машины.
func endpointKey(raw string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return "", false
	}
	scheme, port := strings.ToLower(u.Scheme), u.Port()
	if port == "" {
		switch scheme {
		case "http":
			port = "80"
		case "https":
			port = "443"
		}
	}
	return scheme + "://" + net.JoinHostPort(strings.ToLower(u.Hostname()), port) +
		strings.TrimRight(u.EscapedPath(), "/"), true
}

// checkServiceURL — в адресе службы нет ключа (решение владельца 23.10.2026:
// ключ в адресе не поддерживается): ни учётных данных user:pass@, ни строки
// запроса, ни якоря. Адрес показывается в /mcp и --mcp-servers, пишется
// в журналы и входит в тексты ошибок, а ключ живёт только в источниках
// tokenKeys. Сам адрес в отказ не попадает: в нём и может быть ключ.
func checkServiceURL(where, raw string, u *url.URL, tokenKeys string) error {
	if u.User != nil {
		return fmt.Errorf("%s: учётные данные в адресе (user:pass@) не поддерживаются — ключ задаётся %s", where, tokenKeys)
	}
	if strings.ContainsAny(raw, "?#") {
		return fmt.Errorf("%s: строка запроса и якорь (?… и #…) в адресе не поддерживаются — ключ задаётся %s", where, tokenKeys)
	}
	return nil
}

// noCredentials — в адресе Ollama нет учётных данных user:pass@ (аудит этапа
// 123): адреса серверов, узлов, сборки и векторов печатаются в ленте TUI,
// в журнале чата, в выводе --role-servers и в текстах отказов, и пароль
// ушёл бы туда как есть. Запрет на загрузке закрывает все места печати
// разом. Авторизация — заголовком сервера. Сам адрес в отказ не попадает.
// Неразборный адрес здесь не ошибка: его проверяют там, где он нужен.
func noCredentials(where, raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.User == nil {
		return nil
	}
	return fmt.Errorf("%s: учётные данные в адресе (user:pass@) не поддерживаются — адрес печатается "+
		"в ленте, журнале и отказах; авторизация — заголовком сервера: [servers.headers] "+
		"Authorization = \"Basic …\", а для векторов — kb.embed_server", where)
}

// HintsAtStartup — показывать ли советы при запуске.
func (g General) HintsAtStartup() bool { return !strings.EqualFold(g.StartupHints, "off") }

// Пороги и цвета сообщения об открытии графа: подставляют умолчания.
//
// Умолчания названы владельцем 29.08.2026: до 10 секунд — песочный тусклый,
// от 10 до 20 — светло-оранжевый, выше — красный.
func (g Graph) OpenSlow() time.Duration {
	if g.OpenSlowSeconds <= 0 {
		return 10 * time.Second
	}
	return time.Duration(g.OpenSlowSeconds) * time.Second
}

func (g Graph) OpenHot() time.Duration {
	if g.OpenHotSeconds <= 0 {
		return 20 * time.Second
	}
	return time.Duration(g.OpenHotSeconds) * time.Second
}

func (g Graph) ColorOK() string   { return colorOr(g.OpenColorOK, "180") }
func (g Graph) ColorSlow() string { return colorOr(g.OpenColorSlow, "214") }
func (g Graph) ColorHot() string  { return colorOr(g.OpenColorHot, "203") }

func colorOr(v, def string) string {
	if strings.TrimSpace(v) == "" {
		return def
	}
	return strings.TrimSpace(v)
}

// Has сообщает, есть ли раздел в файле настроек.
//
// **Зачем это, если у настроек есть умолчания.** Раздел `[kb]` можно не писать
// вовсе — программа возьмёт значения по умолчанию и будет работать. Но там,
// где библиотеки книг нет и не будет, команды `/kb` и `/graph` в меню только
// мешают: человек их видит, зовёт и получает «коллекций нет». Отсутствие
// раздела — внятное «мне это не нужно», и по нему команды скрываются.
//
// Конфига нет на диске вовсе (первый запуск) — считаем, что есть всё: прятать
// от нового пользователя половину команд незачем.
func (c *Config) Has(section string) bool {
	if c.sections == nil {
		return true
	}
	for _, s := range c.sections {
		if s == section {
			return true
		}
	}
	return false
}

// EmbedTimeoutDuration — сколько ждать ответа сервера эмбеддингов.
// QueryTimeoutDuration — сколько ждать вектор одного вопроса.
//
// Ноль означает «не ждать вовсе», и это осмысленный выбор: на машине, где карта
// вечно занята сборкой, ожидание не даёт ничего, кроме задержки.
func (k KB) QueryTimeoutDuration() time.Duration {
	v := strings.TrimSpace(k.QueryTimeout)
	if v == "" {
		return 15 * time.Second
	}
	d, err := time.ParseDuration(v)
	if err != nil || d < 0 {
		return 15 * time.Second
	}
	return d
}

// ReadAroundCount — сколько соседних кусков показывает /read.
func (k KB) ReadAroundCount() int {
	if k.ReadAround <= 0 {
		return 1
	}
	return k.ReadAround
}

// EmbedCheckDuration — как часто проверять доступность модели эмбеддингов.
// Ноль выключает повторные проверки, оставляя только начальную.
func (k KB) EmbedCheckDuration() time.Duration {
	v := strings.TrimSpace(k.EmbedCheck)
	if v == "" {
		return time.Minute
	}
	d, err := time.ParseDuration(v)
	if err != nil || d < 0 {
		return time.Minute
	}
	return d
}

func (k KB) EmbedTimeoutDuration() time.Duration {
	if d, err := time.ParseDuration(k.EmbedTimeout); err == nil && d > 0 {
		return d
	}
	return 15 * time.Minute
}

// RerankTimeoutDuration — предел ожидания ответа службы переранжирования.
func (k KB) RerankTimeoutDuration() time.Duration {
	if d, err := time.ParseDuration(k.RerankTimeout); err == nil && d > 0 {
		return d
	}
	return time.Minute
}

// Confluence — доступ к корпоративной вики.
//
// Токена здесь нет и не будет. Файл настроек копируют, пересылают и кладут
// в репозиторий; секрету в нём не место. Указывается только **откуда взять**
// токен, а сам он живёт в файле с правами 600, в переменной окружения
// или приходит командой на сеанс.
type Confluence struct {
	URL string `toml:"url"`

	// TokenFile — путь к файлу с токеном. Права проверяются при чтении:
	// файл, читаемый всеми, отклоняется с объяснением.
	TokenFile string `toml:"token_file"`

	// TokenEnv — имя переменной окружения с токеном.
	TokenEnv string `toml:"token_env"`

	// TokenCmd — команда, печатающая токен: для хранилищ паролей.
	TokenCmd string `toml:"token_cmd"`

	Timeout string `toml:"timeout"`
}

// TimeoutDuration — предел ожидания Confluence.
func (c Confluence) TimeoutDuration() time.Duration {
	if d, err := time.ParseDuration(c.Timeout); err == nil && d > 0 {
		return d
	}
	return 60 * time.Second
}

// MCP — сторонние серверы MCP, чьи инструменты получает модель (этап 121, Б2).
//
// Только HTTP (Streamable HTTP, ревизии с рукопожатием): запуск сервера
// командой — отдельный этап. Инструменты приходят под именами
// mcp__<сервер>__<инструмент>, встроенных не заменяют, и каждый вызов идёт
// через подтверждение (вид Fetch, цель mcp://<сервер>/<инструмент>) — даже
// в noask; без вопроса — перечисленные в allow (и любое правило
// Fetch(mcp://…) в permissions.allow), разрешённые человеком на сеанс и режим
// yolo; общее Fetch(**) их не разрешает (решения владельца 22.10.2026,
// permissions.Guard.checkExternal).
//
// Имя kb при заданном kb.server_url занято службой общей библиотеки
// (LibraryMCPName). Конфиг проекта складывает серверы с общими по имени
// (ApplyProject).
type MCP struct {
	Servers map[string]MCPServer `toml:"servers"`
}

// MCPServer — один сторонний сервер, раздел [mcp.servers.<имя>].
//
// Ключа здесь нет, как и у Confluence: только откуда его взять — файл,
// переменная окружения или команда (первое заданное). В url его тоже быть
// не может: адрес с user:pass@, строкой запроса или якорем — отказ запуска
// (checkServiceURL).
type MCPServer struct {
	URL       string `toml:"url"`
	TokenFile string `toml:"token_file"`
	TokenEnv  string `toml:"token_env"`
	TokenCmd  string `toml:"token_cmd"`
	// Timeout — срок одного обмена с сервером; пусто — 60 с.
	Timeout string `toml:"timeout"`
	// Tools — какие инструменты сервера видит модель; пусто — все.
	Tools []string `toml:"tools"`
	// Allow — какие из них вызываются без вопроса. Имя обязано быть в Tools,
	// если тот непуст: разрешить невидимое — опечатка, а не намерение.
	Allow []string `toml:"allow"`
	// Enabled — подключаться ли; не задано — да. Выключенный сервер виден
	// в /mcp и --mcp-servers, но не подключается.
	Enabled *bool `toml:"enabled"`
}

// On — включён ли сервер.
func (s MCPServer) On() bool { return s.Enabled == nil || *s.Enabled }

// TimeoutDuration — срок одного обмена с сервером.
func (s MCPServer) TimeoutDuration() time.Duration {
	if d, err := time.ParseDuration(s.Timeout); err == nil && d > 0 {
		return d
	}
	return 60 * time.Second
}

// Names — имена серверов по алфавиту: порядок инструментов в запросе к модели
// от него зависит, и он не должен меняться от запуска к запуску (кеш промпта).
func (m MCP) Names() []string {
	out := make([]string, 0, len(m.Servers))
	for name := range m.Servers {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// mcpServerName — имя сервера: строчные латинские буквы, цифры и дефис. Без
// подчёркиваний вовсе — «__» разделяет части имени инструмента
// mcp__<сервер>__<инструмент>, и сервер с ним сделал бы имя двусмысленным.
var mcpServerName = regexp.MustCompile(`^[a-z0-9-]{1,32}$`)

// mcpToolName — имя инструмента в tools и allow: латиница, цифры, «_», «-»,
// «.». Звёздочки и скобки здесь — не шаблон, а ошибка: allow = ["*"]
// разрешил бы всё молча, а правило Fetch(mcp://…) читает их как шаблон.
var mcpToolName = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,128}$`)

// validate проверяет [mcp.servers.*] при запуске, а не на первом вызове.
func (m *MCP) validate() error {
	for _, name := range m.Names() {
		s := m.Servers[name]
		where := "mcp.servers." + name
		if !mcpServerName.MatchString(name) {
			return fmt.Errorf("%s: недопустимое имя сервера (строчные латинские буквы, цифры и дефис, до 32 знаков)", where)
		}
		u, err := url.Parse(strings.TrimSpace(s.URL))
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return fmt.Errorf("%s.url: нужен адрес http:// или https:// с именем машины, например http://mcp.example:8377/mcp "+
				"(другие транспорты не поддержаны)", where)
		}
		if err := checkServiceURL(where+".url", strings.TrimSpace(s.URL), u, where+".token_file, token_env или token_cmd"); err != nil {
			return err
		}
		if s.Timeout != "" {
			if d, err := time.ParseDuration(s.Timeout); err != nil || d <= 0 {
				return fmt.Errorf("%s.timeout = %q: ожидается длительность вида \"30s\" или \"2m\"", where, s.Timeout)
			}
		}
		visible := map[string]bool{}
		for _, t := range s.Tools {
			if !mcpToolName.MatchString(t) {
				return fmt.Errorf("%s.tools: недопустимое имя инструмента %q (латиница, цифры, _ - .)", where, t)
			}
			visible[t] = true
		}
		for _, t := range s.Allow {
			if !mcpToolName.MatchString(t) {
				return fmt.Errorf("%s.allow: недопустимое имя инструмента %q (латиница, цифры, _ - .; шаблонов нет)", where, t)
			}
			if len(s.Tools) > 0 && !visible[t] {
				return fmt.Errorf("%s.allow: инструмента %q нет в tools — модель его не увидит", where, t)
			}
		}
		s.URL = strings.TrimSpace(s.URL)
		s.TokenFile = ExpandPath(s.TokenFile)
		m.Servers[name] = s
	}
	return nil
}

// Web — поиск в сети.
//
// Публичные поисковики запросы от программ отклоняют, поэтому нужен свой
// экземпляр SearXNG: ollscripts/searxngmanage.sh поднимает его одной командой.
// Пустой адрес выключает инструмент web_search целиком.
type Web struct {
	SearxngURL string `toml:"searxng_url"`
	Timeout    string `toml:"timeout"`
}

// TimeoutDuration разбирает предел ожидания поисковика.
func (w Web) TimeoutDuration() time.Duration {
	if d, err := time.ParseDuration(w.Timeout); err == nil && d > 0 {
		return d
	}
	return 20 * time.Second
}

// Server — описание одного сервера Ollama.
type Server struct {
	Name        string `toml:"name"`
	URL         string `toml:"url"`
	Model       string `toml:"model"`
	Timeout     string `toml:"timeout"`
	ChatTimeout string `toml:"chat_timeout"`

	// StallTimeout — сколько поток ответа может молчать, прежде чем запрос
	// будет оборван. Пусто — две минуты, «0» — сторож выключен.
	//
	// Это не то же, что chat_timeout: тот ограничивает ожидание заголовков,
	// то есть время до первого признака ответа. Молчание уже начавшегося
	// потока не ограничивал никто, и 27.08.2026 это стоило дорого: запрос
	// с боевого сервера провисел в очереди 9 часов 49 минут и всё это время
	// держал единственный слот модели, из-за чего сервер был недоступен
	// остальным. Разбор — в internal/ollama/stall.go.
	StallTimeout string            `toml:"stall_timeout"`
	KeepAlive    string            `toml:"keep_alive"`
	SystemPrompt string            `toml:"system_prompt"`
	Think        ThinkSetting      `toml:"think"`
	Headers      map[string]string `toml:"headers"`
	Options      map[string]any    `toml:"options"`
	// VRAMGiB — сколько видеопамяти у карты сервера. Нужен только для грубого
	// расчёта /calc, когда замеров olldiagtools ещё нет: по сети размер карты
	// узнать неоткуда, Ollama его не сообщает.
	VRAMGiB float64 `toml:"vram_gib"`

	// Nodes — карты этого сервера для сборки графа (этап 123): то же, что
	// [[graph.nodes]], но у сервера, — раздел [[servers.nodes]]. Действуют,
	// когда сервер выбран для графа ([graph].server); на чат не влияют.
	Nodes []GraphNode `toml:"nodes"`
	// Probe и ProbeToken — наблюдатель ollnode сервера без своих узлов: при
	// выборе для графа сервер становится одним узлом с этим probe.
	Probe      string `toml:"probe"`
	ProbeToken string `toml:"probe_token"`

	// API — на каком API говорить с сервером (этап 127): "ollama" (пусто — то
	// же) или "openai" — OpenAI-совместимый /v1/chat/completions у vLLM, SGLang,
	// LiteLLM, llama-server. Сервер "openai" годится только для чата: сборка
	// графа и векторы держат паспорт весов по digest из /api/tags и /api/show,
	// а у /v1/models его нет (решение владельца 17.11.2026).
	API string `toml:"api"`
	// APIKeyEnv и APIKeyFile — откуда взять ключ API сервера "openai" (нужен
	// шлюзу LiteLLM; vLLM и SGLang без ключа): имя переменной окружения или файл
	// с правами 600. Самого ключа в файле настроек нет, как у token_* серверов
	// MCP и Confluence; задаётся одно из двух.
	APIKeyEnv  string `toml:"api_key_env"`
	APIKeyFile string `toml:"api_key_file"`
	// SendUser — слать ли серверу "openai" имя учётной записи ОС полем user
	// запроса: по нему шлюз LiteLLM ведёт учёт конечных пользователей (решение
	// владельца 17.11.2026 — учёт пилота по людям). Не задано — да; false — для
	// сервера вне компании, которому имя знать незачем.
	SendUser *bool `toml:"send_user"`
	// ProbeCaps — узнавать ли возможности модели сервера "openai" пробами (этап
	// 129, слово владельца 17.11.2026 «затемнять то что у модели есть, но
	// выключено в движке»): /v1/models их не сообщает, ключей запуска vLLM не
	// отдаёт. Три крошечных запроса на модель за сеанс; в журнале шлюза они от
	// имени пользователя. Не задано — да; false — все возможности объявлены и
	// помечены «?» (так было до этапа 129 без пометки).
	ProbeCaps *bool `toml:"probe_caps"`
	// ThinkLevels и ThinkDefault — уровни рассуждения модели сервера "openai" и
	// тот, что она берёт без указания (этап 135): vLLM и LiteLLM их не сообщают.
	// Заданное здесь заменяет выяснение у сервера.
	ThinkLevels  []string `toml:"think_levels"`
	ThinkDefault string   `toml:"think_default"`
	// PriorityLongTokens и PriorityLong — приоритет больших входов у сервера
	// "openai" (решение владельца 17.11.2026 по итогам серии Z, «утренний залп»):
	// запрос, чей новый вход хода (сообщения пользователя и инструментов после
	// последнего ответа модели) не меньше PriorityLongTokens токенов, уходит с
	// полем priority = PriorityLong (0 — умолчание 10), остальные — без поля.
	// Движок нужен с политикой приоритета: vLLM --scheduling-policy priority,
	// SGLang --enable-priority-scheduling --schedule-low-priority-values-first;
	// без неё запрос с полем отвергается. 0 PriorityLongTokens — выключено.
	PriorityLongTokens int `toml:"priority_long_tokens"`
	PriorityLong       int `toml:"priority_long"`
	// ContextLength — окно модели сервера "openai", если сервер его не сообщает
	// в /v1/models (vLLM и SGLang сообщают max_model_len, llama-server —
	// meta.n_ctx, LiteLLM — max_input_tokens псевдонима). 0 — брать у сервера.
	ContextLength int `toml:"context_length"`

	timeout      time.Duration
	chatTimeout  time.Duration
	stallTimeout time.Duration
}

// VRAMMiB возвращает размер видеопамяти сервера в МиБ, 0 — не задан.
func (s Server) VRAMMiB() float64 { return s.VRAMGiB * 1024 }

// TimeoutDuration возвращает разобранный таймаут ожидания заголовков у
// быстрых вызовов (Version/Tags/PS/Show).
func (s Server) TimeoutDuration() time.Duration { return s.timeout }

// ChatTimeoutDuration возвращает разобранный таймаут ожидания заголовков у
// потокового /api/chat. Он намного щедрее TimeoutDuration: Ollama не шлёт ни
// байта ответа, пока не обработает весь промпт, а на большом контексте,
// пересчитываемом с нуля, это может честно занять много минут.
func (s Server) ChatTimeoutDuration() time.Duration { return s.chatTimeout }

// StallTimeoutDuration — сколько поток ответа может молчать. Ноль — без предела.
func (s Server) StallTimeoutDuration() time.Duration { return s.stallTimeout }

// Значения [[servers]].api (этап 127).
const (
	APIOllama = "ollama"
	APIOpenAI = "openai"
)

// IsOpenAI — сервер говорит на OpenAI-совместимом API, а не на API Ollama.
func (s Server) IsOpenAI() bool { return s.API == APIOpenAI }

// SendsUser — слать ли имя учётной записи полем user (только сервер "openai";
// send_user не задан — да).
func (s Server) SendsUser() bool { return s.IsOpenAI() && (s.SendUser == nil || *s.SendUser) }

// ProbesCaps — узнавать ли возможности модели пробами (только сервер "openai";
// probe_caps не задан — да).
func (s Server) ProbesCaps() bool { return s.IsOpenAI() && (s.ProbeCaps == nil || *s.ProbeCaps) }

// checkAPI проверяет поля этапа 127 и раскрывает ~ в api_key_file. Ключ здесь
// не читается: он нужен только клиенту чата, и отказ из-за пустой переменной
// окружения не должен ломать загрузку конфига тем, кто этот сервер не выбрал.
func (s *Server) checkAPI() error {
	switch s.API {
	case "", APIOllama, APIOpenAI:
	default:
		return fmt.Errorf("сервер %q: api = %q — допустимо %q (умолчание) или %q "+
			"(OpenAI-совместимый API: vLLM, SGLang, LiteLLM, llama-server)", s.Name, s.API, APIOllama, APIOpenAI)
	}
	if s.ContextLength < 0 {
		return fmt.Errorf("сервер %q: context_length не может быть отрицательным", s.Name)
	}
	if s.PriorityLongTokens < 0 {
		return fmt.Errorf("сервер %q: priority_long_tokens не может быть отрицательным", s.Name)
	}
	if (s.PriorityLongTokens > 0 || s.PriorityLong != 0) && !s.IsOpenAI() {
		return fmt.Errorf("сервер %q: priority_long_tokens и priority_long — только для api = %q "+
			"(у API Ollama поля priority нет)", s.Name, APIOpenAI)
	}
	if s.PriorityLongTokens > 0 && s.PriorityLong == 0 {
		s.PriorityLong = 10
	}
	if s.ProbeCaps != nil && !s.IsOpenAI() {
		return fmt.Errorf("сервер %q: probe_caps — только для api = %q "+
			"(у Ollama возможности приходят из /api/show без проб)", s.Name, APIOpenAI)
	}
	if (len(s.ThinkLevels) > 0 || s.ThinkDefault != "") && !s.IsOpenAI() {
		return fmt.Errorf("сервер %q: think_levels и think_default — только для api = %q "+
			"(у Ollama уровни приходят из /api/show)", s.Name, APIOpenAI)
	}
	if len(s.ThinkLevels) > 0 && s.ThinkDefault != "" && !slices.Contains(s.ThinkLevels, s.ThinkDefault) {
		return fmt.Errorf("сервер %q: think_default = %q нет в think_levels", s.Name, s.ThinkDefault)
	}
	if s.APIKeyEnv != "" || s.APIKeyFile != "" {
		if !s.IsOpenAI() {
			return fmt.Errorf("сервер %q: api_key_env и api_key_file — только для api = %q; "+
				"Ollama за прокси с авторизацией — заголовком в [servers.headers]", s.Name, APIOpenAI)
		}
		if s.APIKeyEnv != "" && s.APIKeyFile != "" {
			return fmt.Errorf("сервер %q: заданы и api_key_env, и api_key_file — оставьте одно", s.Name)
		}
	}
	s.APIKeyFile = ExpandPath(s.APIKeyFile)
	return nil
}

// NumCtx возвращает num_ctx из options, если он задан явно.
func (s Server) NumCtx() (int, bool) {
	v, ok := s.Options["num_ctx"]
	if !ok {
		return 0, false
	}
	switch n := v.(type) {
	case int64:
		return int(n), n > 0
	case int:
		return n, n > 0
	case float64:
		return int(n), n > 0
	}
	return 0, false
}

// Default возвращает конфигурацию по умолчанию — она же основа для --init-config.
func Default() *Config {
	return &Config{
		General: General{
			DefaultServer:  "local",
			RenderMarkdown: true,
			ShowThinking:   true,
			// По умолчанию итог: он точен, берётся из ответа сервера
			// и не мельтешит в строке во время генерации.
			TokenSpeed: "final",
			Today:      true,
			ShowTurnID: true,
			Mode:       ModeSafe,
		},
		Theme: Theme{
			Style:      ThemeAuto,
			CodeTheme:  DefaultCodeTheme,
			InlineCode: DefaultInlineCode,
		},
		Input: Input{
			Mouse:         true,
			CollapsePaste: true, // прежнее поведение: большая вставка сворачивается
			Cursor: Cursor{
				Shape: CursorBlock,
				Blink: true,
				Color: "",
			},
		},
		Log: Log{
			Enabled:     true,
			Dir:         "~/.local/share/ollchat/logs",
			FilePattern: DefaultFilePattern,
			LogThinking: false,
			LogTools:    true,
		},
		Agent: Agent{
			Enabled:       true,
			MaxIterations: 25,
			MaxRetries:    2,
			CompactAt:     0.75,
			CompactKeep:   6,
			// Замер этапа 133: выводы старше двух ходов — 45,1 % истории
			// агентного сеанса из 11 ходов.
			PruneKeepTurns: 2,
			Autosave:       true,
			// Этап 112, решения владельца 15.10.2026: защита и пределы хода включены.
			JournalFailClosed:  true,
			UntrustedGate:      true,
			PrivateEgressCheck: true,
			MaxWritesNoask:     0, // без предела: noask не спрашивает (было 25)
			TurnSummary:        true,
			// 0 — потолок от окна модели (agent.TurnTokenCap); прежнее
			// число 4 000 000 при окне 262144 — всего 15 окон на ход.
			MaxTurnTokens: 0,
			// Тот же список, что в образце конфига (template.go): поиск слит
			// в один search по замеру 25.09.2026, а умолчание оставалось
			// с kb_search, и конфиг без tools получал не тот набор, что
			// созданный --init-config. Расхождение ловит TestTemplateMatchesDefaults.
			Tools: []string{"read_file", "list_dir", "grep", "write_file", "edit_file",
				"bash", "http_fetch", "view_image", "scan_redact", "search", "kb_read",
				"graph_entity", "graph_path"},
			BashTimeout: "120s",
			MaxOutputKB: 64,
		},
		Permissions: Permissions{
			// Списки совпадают с образцом (--init-config) слово в слово и в том же
			// порядке: конфиг без раздела [permissions] берёт их отсюда, и машина
			// с «нетронутыми» настройками не должна получать другие права, чем
			// созданная командой --init-config. Сверяет TestTemplateMatchesDefaults.
			Allow: []string{"Read(./**)", "Bash(go build:*)", "Bash(go test:*)", "Bash(go vet:*)",
				"Bash(git status:*)", "Bash(git diff:*)", "Bash(git log:*)", "Bash(ls:*)"},
			Ask:          []string{"Write(./**)", "Bash(*)", "Fetch(*)"},
			Irreversible: append([]string(nil), DefaultIrreversible...),
			Deny: []string{
				// Копии перед правкой (.ollchat/backups) — зеркало файлов: без
				// этого запрета правка ./.env клала копию, которую Read(./**)
				// разрешал (аудит 16.10.2026, находка 11). Соседи .env тоже закрыты.
				// Правила Read(./.env) и Read(./.env.*) закрывают только корень
				// песочницы; .env и .env.* в ЛЮБОМ каталоге (sub/.env,
				// a/b/.env.local) с этапа 119 закрыты кодом во всех режимах —
				// permissions.envFile, grep по каталогу их пропускает. Здесь
				// правила оставлены: безвредны и видны в /permissions.
				"Read(./.env)", "Read(./.env.*)", "Read(./.ollchat/backups/**)", "Read(~/.ssh/**)", "Read(~/.aws/**)", "Write(~/.ssh/**)",
				"Bash(rm:*)", "Bash(rmdir:*)", "Bash(dd:*)", "Bash(mkfs:*)", "Bash(mkfs.ext4:*)", "Bash(fdisk:*)", "Bash(parted:*)",
				"Bash(mount:*)", "Bash(umount:*)",
				"Bash(sudo:*)", "Bash(su:*)", "Bash(useradd:*)", "Bash(userdel:*)", "Bash(passwd:*)", "Bash(visudo:*)",
				"Bash(chmod:*)", "Bash(chown:*)",
				"Bash(shutdown:*)", "Bash(reboot:*)", "Bash(halt:*)", "Bash(poweroff:*)", "Bash(init:*)",
				"Bash(systemctl:*)", "Bash(service:*)", "Bash(crontab:*)",
				"Bash(kill:*)", "Bash(killall:*)", "Bash(pkill:*)",
				"Bash(apt:*)", "Bash(apt-get:*)", "Bash(dpkg:*)", "Bash(snap:*)", "Bash(pip:*)",
				"Bash(iptables:*)", "Bash(nft:*)", "Bash(ip:*)",
				"Bash(curl:*)", "Bash(wget:*)", "Bash(nc:*)", "Bash(ssh:*)", "Bash(scp:*)",
			},
		},
		KB: KB{
			Dir:        "~/.local/share/ollchat/kb",
			Workers:    0, // 0 — по числу физических ядер
			MaxBookMB:  512,
			TopK:       8,
			MaxPerBook: 3,
			// Смысловой поиск включён, но модель не задана: без неё он молчит,
			// а с ней начинает работать без правки остальных настроек.
			Semantic:     true,
			EmbedModel:   "",
			EmbedBatch:   64,
			EmbedWorkers: 2,
			EmbedHeader:  false,
			// Порог близости выключен намеренно: замер на живой библиотеке
			// показал, что он режет полезное раньше вредного. Подробности —
			// в kb_semantic_search.md.
			MinCosine: 0,
			// Веса поровну: замер показал, что между 0.3 и 1.0 разницы нет,
			// а ниже 0.3 польза от смысла пропадает.
			SemanticWeight: 1.5,
			EmbedKeepAlive: "5m",
			EmbedTimeout:   "15m",
			// Тот же срок, что подставляет ServerTimeoutDuration: из этой
			// строки хаб заводит сервер kb, а у сервера MCP пустое — 60 с.
			ServerTimeout: defaultServerTimeout.String(),
		},
		Graph: Graph{
			// Модель не задана: сборка графа включается сознательно, потому
			// что это часы работы карты. Поиск по уже собранному графу
			// от этой настройки не зависит.
			Model:   "",
			Workers: 4,
			// Архив коллекции с графом: раз в сутки, семь последних —
			// решение владельца 04.09.2026. Каталог — DefaultArchiveDir.
			ArchiveEvery: "24h",
			ArchiveKeep:  7,
			// Кэш и показ памяти включены: и то и другое помогает молча,
			// а выключение осмысленно лишь там, где памяти мало.
			Cache:      true,
			ShowMemory: true,
			// Окно короткое: кусок книги это около тысячи знаков, а большое
			// окно занимает видеопамять зря и замедляет загрузку модели.
			NumCtx:    4096,
			MaxTokens: 900,
			// Низкая температура — из замеров в ModelsParams.md: чем она
			// выше, тем чаще модель отвечает не в том виде, который просили,
			// а здесь просят строгий JSON.
			Temperature: 0.2,
			KeepAlive:   "30m",
			Retry:       true,
		},
		Mix: Mix{
			// Книги выключены, граф включён. Это не вкусовщина, а цена:
			// восемь фрагментов книг — около двух тысяч токенов на каждый
			// вопрос, карта понятий — две-три сотни, и появляется она только
			// тогда, когда вопрос вообще связался с графом.
			Books:              false,
			Graph:              true,
			Entities:           6,
			Neighbors:          4,
			QuotesWithoutTools: 3,
			RelationYears:      true,
			MapStyle:           "plain",
			MapWhen:            "always",
		},
		Web: Web{Timeout: "20s"},
		Sandbox: Sandbox{
			Root:           ".",
			AllowOutside:   false,
			FollowSymlinks: false,
			MaxFileKB:      512,
			MaxPDFMB:       64,
			// Изоляция выключена: включается сознательно, она меняет среду
			// команд (всё вне корня — только чтение, /tmp свой).
			Isolation:        "",
			IsolationNetwork: true,
			IsolationHide:    []string{"~/.ssh", "~/.gnupg", "~/.aws", "~/.config/ollchat"},
		},
		Servers: []Server{{
			Name:      "local",
			URL:       "http://127.0.0.1:11434",
			Model:     "",
			Timeout:   "300s",
			KeepAlive: "10m",
		}},
	}
}

// DefaultPath — стандартное расположение конфига.
func DefaultPath() string {
	if dir, err := os.UserConfigDir(); err == nil && dir != "" {
		return filepath.Join(dir, "ollchat", "config.toml")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config", "ollchat", "config.toml")
}

// ExpandPath раскрывает ведущий "~" в домашний каталог пользователя.
func ExpandPath(p string) string { return fsx.ExpandHome(p) }

// checkColor проверяет запись цвета: пусто (цвет терминала), номер ANSI 256
// от 0 до 255 либо шестнадцатеричная запись "#rgb" или "#rrggbb".
// Проверяем здесь, при загрузке, чтобы опечатка в конфиге всплыла сразу,
// а не превратилась молча в чёрный цвет на чёрном фоне.
func checkColor(s string) error {
	if s == "" {
		return nil
	}
	if strings.HasPrefix(s, "#") {
		hex := s[1:]
		if len(hex) != 3 && len(hex) != 6 {
			return fmt.Errorf("в записи %q должно быть 3 или 6 шестнадцатеричных цифр после #", s)
		}
		for _, r := range hex {
			if !strings.ContainsRune("0123456789abcdefABCDEF", r) {
				return fmt.Errorf("в записи %q символ %q не является шестнадцатеричной цифрой", s, string(r))
			}
		}
		return nil
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return fmt.Errorf("значение %q не является ни номером цвета ANSI 256, ни записью вида \"#ff87d7\"", s)
	}
	if n < 0 || n > 255 {
		return fmt.Errorf("номер цвета ANSI 256 должен быть от 0 до 255, получено %d", n)
	}
	return nil
}

// Load читает конфиг из path. Отсутствие файла — не ошибка: возвращаются значения
// по умолчанию с флагом exists=false, чтобы приложение могло предложить --init-config.
func Load(path string) (cfg *Config, exists bool, err error) {
	cfg = Default()
	cfg.Path = path

	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			if verr := cfg.finalize(); verr != nil {
				return nil, false, verr
			}
			return cfg, false, nil
		}
		return nil, false, fmt.Errorf("чтение конфига %s: %w", path, err)
	}

	// Пользовательский конфиг накладывается на значения по умолчанию, но списки
	// (servers, tools, правила) заменяются целиком — так задумано: иначе от
	// deny-правил по умолчанию нельзя было бы отказаться осознанно.
	loaded := Default()
	loaded.Servers = nil
	// Шаблон имени журнала снимаем с умолчания перед разбором: иначе конфиг,
	// созданный до появления file_pattern, получил бы новый шаблон поверх своей
	// настройки pattern и незаметно сменил бы поведение журнала. Пустыми обе
	// настройки остаться не могут — умолчание подставит finalize.
	loaded.Log.FilePattern = ""
	// И по той же причине — правки цветов подсветки: TOML дописывает ключи
	// в существующую карту, а не заменяет её, и умолчание пережило бы любой
	// пользовательский раздел.
	loaded.Theme.Tokens = nil
	md, err := toml.Decode(string(data), loaded)
	if err != nil {
		return nil, true, fmt.Errorf("разбор конфига %s: %w", path, err)
	}
	loaded.Path = path
	// Какие разделы человек в файле написал. Не то же, что «у настройки есть
	// значение»: умолчания подставляются всем, и по значению не отличить
	// «не настраивал» от «настроил так же». А отличать нужно: команды
	// ненастроенной возможности в меню не показываются — см. Config.Has.
	for _, name := range []string{"kb", "graph", "mix", "confluence", "web", "mcp"} {
		if md.IsDefined(name) {
			loaded.sections = append(loaded.sections, name)
		}
	}

	// Настройки отдельных графов: [graph.lab] поверх общего [graph].
	var namedUnknown []string
	if loaded.GraphNamed, namedUnknown, err = namedGraphs(string(data), loaded.Graph); err != nil {
		return nil, true, fmt.Errorf("разбор конфига %s: %w", path, err)
	}
	loaded.Warnings = unknownKeys(md.Undecoded(), loaded.GraphNamed, namedUnknown)

	if err := loaded.finalize(); err != nil {
		return nil, true, err
	}
	return loaded, true, nil
}

// namedGraphs собирает настройки именованных графов: [graph.lab] поверх [graph].
//
// **Зачем.** Над одной библиотекой живут несколько графов, и опытный собирается
// другой моделью, другим промптом и другой схемой. Хранить это ключами запуска
// нельзя: граф стоит недель работы видеокарты, и «каким промптом он собран»
// должно читаться из файла, а не вспоминаться. Решение владельца 03.09.2026.
//
// Наследование по полям: раздел графа перекрывает только те настройки, которые
// в нём написаны, остальные берутся из общего [graph]. Поэтому подраздел
// разбирается ПОВЕРХ копии общих настроек, а не отдельно.
//
// Вторым значением идут неизвестные ключи подразделов ("graph.lab.modle"):
// общий разбор их не видит — для него весь подраздел вне настроек.
func namedGraphs(data string, base Graph) (map[string]Graph, []string, error) {
	var raw map[string]any
	if _, err := toml.Decode(data, &raw); err != nil {
		return nil, nil, err
	}
	sec, _ := raw["graph"].(map[string]any)
	if len(sec) == 0 {
		return nil, nil, nil
	}
	out := map[string]Graph{}
	var unknown []string
	for name, v := range sec {
		sub, ok := v.(map[string]any)
		if !ok {
			continue // обычная настройка общего раздела, а не подраздел графа
		}
		if !graph.ValidName(name) || name == "" {
			return nil, nil, fmt.Errorf("graph.%s: недопустимое имя графа "+
				"(строчные латинские буквы, цифры и дефис, до 32 знаков)", name)
		}
		var buf bytes.Buffer
		if err := toml.NewEncoder(&buf).Encode(sub); err != nil {
			return nil, nil, fmt.Errorf("graph.%s: %w", name, err)
		}
		eff := base
		md, err := toml.Decode(buf.String(), &eff)
		if err != nil {
			return nil, nil, fmt.Errorf("graph.%s: %w", name, err)
		}
		for _, k := range md.Undecoded() {
			unknown = append(unknown, "graph."+name+"."+k.String())
		}
		// server наследуется, как любой ключ, — но не поверх своего адреса:
		// подраздел, где написан url или [[nodes]], а server нет, собирается
		// там, где написано. Явный server перекрывает свой адрес, как в [graph].
		own, addr := md.IsDefined("server"), md.IsDefined("url") || md.IsDefined("nodes")
		if !own && addr {
			eff.Server = ""
		}
		eff.serverFollows = !own && !addr
		eff.ownNodes = md.IsDefined("nodes")
		eff.Name = name
		out[name] = eff
	}
	return out, unknown, nil
}

// unknownKeys — предупреждения о ключах файла, которым не нашлось настройки.
//
// Опечатка в имени ключа молча оставляла умолчание: `[permissions] deny_list`
// вместо deny не запрещал ничего, и узнать об этом было не из чего (аудит
// 07.10.2026; ollmcp свой файл так проверяет давно). Это предупреждение,
// а не отказ — решение владельца: ключ, убранный из программы, не должен
// мешать запуску со старым конфигом.
//
// Пропускаются подразделы [graph.<имя>] — их ключи сверяет namedGraphs —
// и свободные словари: options сервера уходит в Ollama как есть, и вложенные
// таблицы в нём законны. Неизвестный раздел называется один раз, без
// перечисления всего, что в нём написано.
func unknownKeys(undecoded []toml.Key, named map[string]Graph, namedUnknown []string) []string {
	seen := make(map[string]bool, len(undecoded))
	for _, k := range undecoded {
		seen[k.String()] = true
	}
	var keys []string
	for _, k := range undecoded {
		if len(k) >= 2 && k[0] == "graph" {
			if _, ok := named[k[1]]; ok {
				continue
			}
		}
		if len(k) >= 2 && k[0] == "servers" && k[1] == "options" {
			continue
		}
		top := true
		for i := 1; i < len(k); i++ {
			if seen[k[:i].String()] {
				top = false // о разделе уже сказано целиком
				break
			}
		}
		if top {
			keys = append(keys, k.String())
		}
	}
	keys = append(keys, namedUnknown...)
	sort.Strings(keys)
	out := make([]string, 0, len(keys))
	// Ключи прямо в словаре разделов ([[mcp.servers]] или [mcp.servers]
	// с url внутри) — одно предупреждение на словарь, а не по ключу.
	tables := map[string][]string{}
	var tableOrder []string
	for _, k := range keys {
		path := strings.Split(k, ".")
		if len(path) >= 3 && path[0] == "graph" {
			if _, ok := named[path[1]]; ok {
				// [graph.<имя>] — те же ключи, что у [graph]
				path = append([]string{"graph"}, path[2:]...)
			}
		}
		near, table := keyHint(path)
		switch {
		case table != "":
			if _, seen := tables[table]; !seen {
				tableOrder = append(tableOrder, table)
			}
			tables[table] = append(tables[table], k)
		case len(near) > 0:
			// Подсказка — тем же путём, что написан: graph.lab.modle → graph.lab.model.
			full := strings.Split(k, ".")
			at := len(full) - len(path) + len(near) - 1 // где в написанном опечатка
			fixed := append(slices.Clone(full[:at]), near[len(near)-1])
			out = append(out, fmt.Sprintf("неизвестный ключ %s не действует — возможно, имелось в виду %s?",
				k, strings.Join(fixed, ".")))
		default:
			out = append(out, fmt.Sprintf("неизвестный ключ %s не действует — опечатка или устаревшая настройка?", k))
		}
	}
	for _, table := range tableOrder {
		out = append(out, fmt.Sprintf("ключи %s не действуют: здесь ждут разделы [%s.<имя>], по одному на каждый "+
			"(например [%s.wiki]), а не [[%s]] и не ключи прямо в [%s]",
			strings.Join(tables[table], ", "), table, table, table, table))
	}
	return out
}

// keyHint — подсказка к неизвестному ключу path по устройству Config (теги
// toml): near — путь к близкому по написанию настоящему ключу (опечатка
// в последнем неизвестном звене: enable → enabled, mcp.server → mcp.servers);
// table — словарь разделов вида [mcp.servers.<имя>], в который ключ записан
// напрямую (так выходит у [[mcp.servers]]: ноль серверов и ни слова, почему).
// Свободные словари (options, tokens) подсказок не дают.
func keyHint(path []string) (near []string, table string) {
	t := reflect.TypeOf(Config{})
	for i := 0; i < len(path); {
		switch t.Kind() {
		case reflect.Pointer, reflect.Slice:
			t = t.Elem() // [[servers]]: ключи элемента пишутся без номера
		case reflect.Map:
			if t.Elem().Kind() != reflect.Struct {
				return nil, ""
			}
			if i == len(path)-1 {
				return nil, strings.Join(path[:i], ".")
			}
			t = t.Elem()
			i++ // имя раздела
		case reflect.Struct:
			f, ok := fieldByKey(t, path[i])
			if !ok {
				if k := closestKey(t, path[i]); k != "" {
					return append(slices.Clone(path[:i]), k), ""
				}
				return nil, ""
			}
			t = f.Type
			i++
		default:
			return nil, ""
		}
	}
	return nil, ""
}

// fieldByKey — поле структуры по имени ключа toml.
func fieldByKey(t reflect.Type, key string) (reflect.StructField, bool) {
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if name, _, _ := strings.Cut(f.Tag.Get("toml"), ","); f.IsExported() && name == key {
			return f, true
		}
	}
	return reflect.StructField{}, false
}

// closestKey — ключ структуры t, ближайший к опечатке key: не дальше двух
// правок (одной — у ключей до четырёх знаков), единственный на этом
// расстоянии. Нет такого — пусто: подсказка наугад хуже никакой.
func closestKey(t reflect.Type, key string) string {
	limit := 2
	if len([]rune(key)) <= 4 {
		limit = 1
	}
	best, bestD, ties := "", limit+1, 0
	for i := 0; i < t.NumField(); i++ {
		name, _, _ := strings.Cut(t.Field(i).Tag.Get("toml"), ",")
		if name == "" || name == "-" || !t.Field(i).IsExported() {
			continue
		}
		switch d := typoDistance(key, name); {
		case d < bestD:
			best, bestD, ties = name, d, 1
		case d == bestD:
			ties++
		}
	}
	if ties != 1 {
		return ""
	}
	return best
}

// typoDistance — число правок (вставка, удаление, замена, перестановка
// соседних знаков) от a до b: «modle» и «model» — одна правка, а не две.
// Своя, а не redact.near: та знает только одну правку и не знает
// перестановок, а тянуть пакет обезличивания в конфиг незачем.
func typoDistance(a, b string) int {
	x, y := []rune(a), []rune(b)
	d := make([][]int, len(x)+1)
	for i := range d {
		d[i] = make([]int, len(y)+1)
		d[i][0] = i
	}
	for j := range d[0] {
		d[0][j] = j
	}
	for i := 1; i <= len(x); i++ {
		for j := 1; j <= len(y); j++ {
			cost := 1
			if x[i-1] == y[j-1] {
				cost = 0
			}
			d[i][j] = min(d[i-1][j]+1, d[i][j-1]+1, d[i-1][j-1]+cost)
			if i > 1 && j > 1 && x[i-1] == y[j-2] && x[i-2] == y[j-1] {
				d[i][j] = min(d[i][j], d[i-2][j-2]+1)
			}
		}
	}
	return d[len(x)][len(y)]
}

// GraphFor отдаёт настройки для названного графа: раздел графа поверх общего.
// Для безымянного (рабочего) — общие настройки как есть.
func (c *Config) GraphFor(name string) Graph {
	base := c.Graph
	if c.graphBaseSet {
		base = c.graphBase
	}
	if name == "" {
		return base
	}
	if g, ok := c.GraphNamed[name]; ok {
		return g
	}
	// Раздела нет — это не ошибка: опытный граф может собираться теми же
	// настройками, что рабочий. Имя всё равно проставляем, чтобы дальше
	// по коду было видно, о каком графе речь.
	g := base
	g.Name = name
	return g
}

// UseGraph выбирает граф: и каталог на диске, и настройки его сборки.
//
// Настройки подменяются здесь, в одном месте, а не тащатся параметром через
// шесть десятков мест, где читается cfg.Graph. Цена — состояние; выигрыш —
// невозможность забыть про подмену в одном из них.
func (c *Config) UseGraph(name string) error {
	if err := (graph.Rules{Name: name}).Validate(); err != nil {
		return err
	}
	c.Graph = c.GraphFor(name)
	return nil
}

// EmbedOptions — настройки эмбеддера для kbembed.New.
func (k KB) EmbedOptions() kbembed.Options {
	return kbembed.Options{URL: k.EmbedURL, Model: k.EmbedModel, KeepAlive: k.EmbedKeepAlive,
		Timeout: k.EmbedTimeoutDuration(), CacheDir: k.Dir}
}

// RerankOptions — настройки переранжирования для kbrerank.New.
func (k KB) RerankOptions() kbrerank.Options {
	return kbrerank.Options{URL: k.RerankURL, Model: k.RerankModel, Timeout: k.RerankTimeoutDuration()}
}

// ReadOnlyMachine — машина объявлена читателем (general.role = "reader").
func (c *Config) ReadOnlyMachine() bool { return c.General.Role == RoleReader }

// LazySummaries — описания тем пишутся при обращении, а не докаткой.
func (g Graph) LazySummaries() bool { return g.Summaries == "lazy" }

// ExtractOptions — настройки извлечения для graphex.New и graphex.NewPool.
func (g Graph) ExtractOptions() graphex.Options {
	return graphex.Options{URL: g.URL, Model: g.Model, KeepAlive: g.KeepAlive, Workers: g.Workers,
		NumCtx: g.NumCtx, MaxTokens: g.MaxTokens, Temperature: g.Temperature,
		Stall: g.stallTimeout, NodeWait: g.nodeWait}
}

// StallTimeoutDuration — предел молчания потока при извлечении. Ноль — без предела.
func (g Graph) StallTimeoutDuration() time.Duration { return g.stallTimeout }

// NodeWaitDuration — сколько ждать возвращения узлов, когда живых нет.
func (g Graph) NodeWaitDuration() time.Duration { return g.nodeWait }

// ExtractNodes — узлы пула для graphex.NewPool. Пусто — сборка идёт по-старому,
// одним сервером из ExtractOptions.
func (g Graph) ExtractNodes() []graphex.Node {
	if len(g.Nodes) == 0 {
		return nil
	}
	out := make([]graphex.Node, 0, len(g.Nodes))
	for _, n := range g.Nodes {
		w := n.Workers
		if w <= 0 {
			w = g.Workers
		}
		out = append(out, graphex.Node{Name: n.Name, URL: n.URL, Workers: w,
			Probe: n.Probe, ProbeToken: n.ProbeToken})
	}
	return out
}

// parseGraphDurations разбирает сроки раздела графа: предел молчания потока
// и ожидание возвращения узлов. Разбирается на запуске, а не при каждом
// обращении: опечатка в сроке должна быть ошибкой запуска, а не тихим
// умолчанием посреди ночной сборки.
func parseGraphDurations(g *Graph, section string) error {
	if g.StallTimeout == "" {
		g.StallTimeout = "2m"
	}
	d, err := time.ParseDuration(g.StallTimeout)
	if err != nil {
		return fmt.Errorf("%s.stall_timeout: %w", section, err)
	}
	if d < 0 {
		return fmt.Errorf("%s.stall_timeout не может быть отрицательным", section)
	}
	g.stallTimeout = d

	if g.NodeWait == "" {
		g.NodeWait = "15m"
	}
	w, err := time.ParseDuration(g.NodeWait)
	if err != nil {
		return fmt.Errorf("%s.node_wait: %w", section, err)
	}
	if w < 0 {
		return fmt.Errorf("%s.node_wait не может быть отрицательным", section)
	}
	g.nodeWait = w
	return nil
}

// validateGraphNodes проверяет список узлов сборки одного раздела настроек.
// section — имя раздела для сообщения об ошибке: «graph» или «graph.lab».
func validateGraphNodes(section string, nodes []GraphNode) error {
	seen := map[string]bool{}
	for i, n := range nodes {
		if n.Name == "" {
			return fmt.Errorf("%s.nodes[%d]: не задано имя узла", section, i)
		}
		if seen[n.Name] {
			return fmt.Errorf("%s.nodes: имя узла %q встречается дважды", section, n.Name)
		}
		seen[n.Name] = true
		if n.URL == "" {
			return fmt.Errorf("%s.nodes: у узла %q не задан url", section, n.Name)
		}
		u, err := url.Parse(n.URL)
		if err != nil {
			return fmt.Errorf("%s.nodes: узел %q, некорректный url: %w", section, n.Name, err)
		}
		if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return fmt.Errorf("%s.nodes: узел %q, url должен начинаться с http:// или https:// и содержать хост",
				section, n.Name)
		}
		if err := noCredentials(fmt.Sprintf("%s.nodes: узел %q, url", section, n.Name), n.URL); err != nil {
			return err
		}
		if err := noCredentials(fmt.Sprintf("%s.nodes: узел %q, probe", section, n.Name), n.Probe); err != nil {
			return err
		}
		if n.Probe != "" {
			pu, err := url.Parse(n.Probe)
			if err != nil || (pu.Scheme != "http" && pu.Scheme != "https") || pu.Host == "" {
				return fmt.Errorf("%s.nodes: узел %q, probe должен быть адресом вида "+
					"http://хост:11435", section, n.Name)
			}
		}
		if n.Workers < 0 || n.Workers > 16 {
			return fmt.Errorf("%s.nodes: узел %q, workers = %d — допустимо от 1 до 16 (0 — как graph.workers)",
				section, n.Name, n.Workers)
		}
	}
	return nil
}

// EmbedFallback — сервер для эмбеддера, когда kb.embed_url не задан:
// первый сервер конфига. Одно место вместо восьми одинаковых блоков
// в командах обслуживания.
//
// С kb.embed_server он не меняется: адрес эмбеддера тогда уже в KB.EmbedURL,
// а этот же запасной адрес берут извлечение графа при пустом [graph].url и
// переводчик вопросов — им сервер эмбеддера не годится.
func (c *Config) EmbedFallback() string {
	if len(c.Servers) > 0 {
		return c.Servers[0].URL
	}
	return ""
}

// EmbedFallbackHeaders — заголовки того же сервера, что EmbedFallback: Ollama
// за прокси с авторизацией без них отказывает эмбеддеру, и поиск молча
// откатывается на слова. Один источник для службы и её карты понятий.
func (c *Config) EmbedFallbackHeaders() map[string]string {
	if len(c.Servers) > 0 {
		return c.Servers[0].Headers
	}
	return nil
}

// EmbedHeaders — заголовки для самого эмбеддера: выбран kb.embed_server —
// его, иначе те же, что у запасного сервера, — если эмбеддер идёт на его
// машину (embedGoesTo). Переводчику и извлечению — EmbedFallbackHeaders:
// они говорят с первым сервером.
func (c *Config) EmbedHeaders() map[string]string {
	if s := c.embedServer(); s != nil {
		return s.Headers
	}
	if len(c.Servers) > 0 && c.embedGoesTo(c.Servers[0].URL) {
		return c.Servers[0].Headers
	}
	return nil
}

// embedGoesTo — эмбеддер идёт на машину сервера с адресом serverURL:
// kb.embed_url пуст (эмбеддер берёт адрес самого сервера) или указывает на
// тот же хост, хоть и на другой порт. Явный kb.embed_url на чужой хост
// заголовков сервера не получает: иначе его токен уходил бы третьей машине
// (аудит этапа 123). Серверу векторов с авторизацией — kb.embed_server.
func (c *Config) embedGoesTo(serverURL string) bool {
	if strings.TrimSpace(c.KB.EmbedURL) == "" {
		return true
	}
	a, err := url.Parse(strings.TrimSpace(c.KB.EmbedURL))
	if err != nil || a.Hostname() == "" {
		return false
	}
	b, err := url.Parse(strings.TrimSpace(serverURL))
	return err == nil && strings.EqualFold(a.Hostname(), b.Hostname())
}

// embedServer — сервер из kb.embed_server; nil — не выбран.
func (c *Config) embedServer() *Server {
	if c.KB.EmbedServer == "" {
		return nil
	}
	s, _ := c.ServerByName(c.KB.EmbedServer)
	return s
}

// EmbedHeadersFor — заголовки для эмбеддера, которому как запасной сервер
// передан сервер чата: выбран kb.embed_server — его заголовки, а не чата,
// иначе авторизация одного сервера уходила бы другому. Без него — заголовки
// чата, только если эмбеддер идёт на машину чата (embedGoesTo).
func (c *Config) EmbedHeadersFor(chat *Server) map[string]string {
	if s := c.embedServer(); s != nil {
		return s.Headers
	}
	if chat != nil && c.embedGoesTo(chat.URL) {
		return chat.Headers
	}
	return nil
}

// ThinLimits собирает пределы «тощей» книги для индексации — так же, как
// Graph.Rules() собирает правила графа: пакет kb не знает о конфиге, числа
// приходят к нему параметром.
//
// Отрицательное значение в конфиге значит «не проверять этот признак» и
// доезжает до kb как -1; ноль означает «умолчание кода» и передаётся нулём.
func (k KB) ThinLimits() kb.ThinLimits {
	neg := func(v int) int {
		if v < 0 {
			return -1
		}
		return v
	}
	lim := kb.ThinLimits{MinChunks: neg(k.ThinMinChunks), MinMB: k.ThinMinMB, ChunksPerMB: k.ThinChunksPerMB}
	if lim.ChunksPerMB < 0 {
		lim.ChunksPerMB = -1
	}
	// Отрицательный thin_min_mb выключает признак «мало кусков», а не снимает
	// с него охрану по размеру: без неё предел по кускам ловил бы каждую
	// статью на 40 страниц, то есть значение «выключить» делало бы проверку
	// строже всего.
	if lim.MinMB < 0 {
		lim.MinChunks = -1
		lim.MinMB = 0
	}
	return lim
}

// Rules собирает правила открытия графа из его раздела настроек.
//
// С этапа 91 (R3) это единственный путь от настроек к поведению графа:
// пакет graph глобалов не держит, правила передаются в graph.Open и живут
// в открытом графе. Два графа с разными правилами в одном процессе — норма.
func (g Graph) Rules() graph.Rules {
	// Режим групп: выключен, если groups_enabled=false, иначе — что задано.
	mode := g.Groups
	if g.GroupsEnabled != nil && !*g.GroupsEnabled {
		mode = graph.GroupOff
	}
	return graph.Rules{
		Name:              g.Name,
		StemMinLen:        g.StemMinLen,
		SharedAliasLimit:  g.SharedAliasLimit,
		StemMinBooks:      g.StemMinBooks,
		EntryStopWords:    g.EntryStopWords,
		SenseTie:          g.SenseTie,
		SenseMargin:       g.SenseMargin,
		VectorAliases:     g.VectorAliases,
		VectorDesc:        g.VectorDesc,
		MaxEvidences:      g.MaxEvidences,
		PathFlow:          g.PathFlow,
		TripleLimit:       g.TripleLimit,
		TripleMinOrigins:  g.TripleMinOrigins,
		TripleQuota:       g.TripleQuota,
		ChainHubLimit:     g.ChainHubLimit,
		PathCount:         g.PathCount,
		HierarchyMajority: g.HierarchyMajority,
		WeightsByOrigins:  g.WeightsByOrigins,
		RelatedWeight:     g.RelatedWeight,
		Groups:            mode,
		MergesOff:         g.MergesEnabled != nil && !*g.MergesEnabled,
		Format:            g.Format,
	}
}

// finalize проверяет корректность значений и раскрывает производные поля.
func (c *Config) finalize() error {
	// Основа настроек графа запоминается до любых подмен выбором графа.
	if !c.graphBaseSet {
		c.graphBase, c.graphBaseSet = c.Graph, true
	}
	// Старые написания приводятся к нынешнему имени молча: конфиг человека
	// не должен ломаться из-за того, что мы переименовали режим. «yolo» с
	// 16.10.2026 — отдельный режим (не спрашивать ничего), а не имя noask.
	switch c.General.Mode {
	case "no-ask", "dont-ask", "no_ask":
		c.General.Mode = ModeNoAsk
	}
	switch c.General.Mode {
	case ModeSafe, ModeAutoEdit, ModeNoAsk, ModeYolo:
	case "":
		c.General.Mode = ModeSafe
	default:
		return fmt.Errorf("general.mode: недопустимое значение %q (ожидается safe, auto-edit, noask или yolo)", c.General.Mode)
	}
	if c.Agent.BackupKeepDays == 0 {
		c.Agent.BackupKeepDays = 14
	}
	if c.Log.StepsOutHead == 0 {
		c.Log.StepsOutHead = 200
	}
	if c.Log.StepsKeepDays == 0 {
		c.Log.StepsKeepDays = 7
	}

	// Имя графа становится частью пути на диске, поэтому проверяется здесь,
	// а не там, где открывается: опечатка в имени должна быть ошибкой запуска,
	// а не тихой сборкой второго графа в каталоге со странным именем.
	if !graph.ValidName(c.Graph.Name) {
		return fmt.Errorf("graph.name: недопустимое имя %q "+
			"(строчные латинские буквы, цифры и дефис, до 32 знаков; пусто — рабочий граф)",
			c.Graph.Name)
	}
	// Формат графа: неизвестный — ошибка запуска; формат 2 — только у
	// именованного графа. Проверяется и общий раздел, и каждый подраздел:
	// [graph] с format = 2 означал бы заведение рабочего графа новым форматом.
	if f := c.graphBase.Format; f != 0 && (!graph.KnownVersion(f) || f >= graph.FormatV2) {
		return fmt.Errorf("graph.format = %d: в общем разделе допустим только формат 1; "+
			"формат %d задаётся в разделе именованного графа, например [graph.lab]", f, graph.FormatV2)
	}
	// Пусто — eager (LazySummaries смотрит только на "lazy").
	switch c.graphBase.Summaries {
	case "", "eager", "lazy":
	default:
		return fmt.Errorf("graph.summaries = %q: допустимо eager или lazy", c.graphBase.Summaries)
	}
	if !graph.KnownAlgorithm(c.graphBase.Partition) {
		return fmt.Errorf("graph.partition = %q: допустимо louvain или leiden", c.graphBase.Partition)
	}
	for name, g := range c.GraphNamed {
		if g.Format != 0 && !graph.KnownVersion(g.Format) {
			return fmt.Errorf("graph.%s.format = %d: неизвестный формат графа", name, g.Format)
		}
		if !graph.KnownAlgorithm(g.Partition) {
			return fmt.Errorf("graph.%s.partition = %q: допустимо louvain или leiden", name, g.Partition)
		}
	}
	// Адреса сборки и векторов печатаются, как адреса серверов (noCredentials).
	if err := noCredentials("graph.url", c.graphBase.URL); err != nil {
		return err
	}
	for _, name := range slices.Sorted(maps.Keys(c.GraphNamed)) {
		if err := noCredentials("graph."+name+".url", c.GraphNamed[name].URL); err != nil {
			return err
		}
	}
	if err := noCredentials("kb.embed_url", c.KB.EmbedURL); err != nil {
		return err
	}
	// Узлы сборки: опечатка в имени или адресе должна быть ошибкой запуска,
	// а не выясняться через час работы, когда узел впервые понадобится.
	if err := validateGraphNodes("graph", c.graphBase.Nodes); err != nil {
		return err
	}
	if err := parseGraphDurations(&c.Graph, "graph"); err != nil {
		return err
	}
	if err := parseGraphDurations(&c.graphBase, "graph"); err != nil {
		return err
	}
	for name, g := range c.GraphNamed {
		if err := validateGraphNodes("graph."+name, g.Nodes); err != nil {
			return err
		}
		if err := parseGraphDurations(&g, "graph."+name); err != nil {
			return err
		}
		c.GraphNamed[name] = g
	}

	// Скорость ответа в строке состояния. Недопустимое значение — ошибка
	// запуска с именем настройки, а не тихая подмена умолчанием: человек
	// написал что-то осмысленное и должен узнать, что его не поняли.
	switch c.General.TokenSpeed {
	case "off", "live", "final", "full":
	case "":
		c.General.TokenSpeed = "final"
	default:
		return fmt.Errorf("general.token_speed: недопустимое значение %q (ожидается off, live, final или full)",
			c.General.TokenSpeed)
	}

	switch c.Input.Cursor.Shape {
	case CursorBlock, CursorUnderline, CursorBar:
	case "":
		c.Input.Cursor.Shape = CursorBlock
	default:
		return fmt.Errorf("input.cursor.shape: недопустимое значение %q (ожидается block, underline или bar)",
			c.Input.Cursor.Shape)
	}
	// Ноль означает «по умолчанию», всё остальное должно быть разумным:
	// панель выше экрана не поместится, а отрицательная высота — опечатка.
	if c.Input.FindRows < 0 || c.Input.FindRows > 20 {
		return fmt.Errorf("input.find_rows = %d: допустимо от 1 до 20 (0 — по умолчанию)",
			c.Input.FindRows)
	}
	if c.Input.CommandRows < 0 || c.Input.CommandRows > 20 {
		return fmt.Errorf("input.command_rows = %d: допустимо от 1 до 20 (0 — по умолчанию)",
			c.Input.CommandRows)
	}
	if err := checkColor(c.Input.Cursor.Color); err != nil {
		return fmt.Errorf("input.cursor.color: %w", err)
	}

	if err := c.Theme.validate(); err != nil {
		return err
	}

	// Устаревшая настройка pattern продолжает работать, но только когда
	// file_pattern не задан; обе пустые — берём умолчание.
	if strings.TrimSpace(c.Log.FilePattern) == "" && strings.TrimSpace(c.Log.Pattern) == "" {
		c.Log.FilePattern = DefaultFilePattern
	}
	if _, err := c.Log.NamePattern(); err != nil {
		return fmt.Errorf("log.file_pattern: %w", err)
	}
	c.Log.Dir = ExpandPath(c.Log.Dir)

	// Ноль — настройка не задана, подставляем умолчание. Отрицательное —
	// осознанное «без ограничения», и затирать его нельзя.
	if c.Agent.MaxIterations == 0 {
		c.Agent.MaxIterations = 25
	}
	// MaxWritesNoask ноль — без предела, как и отрицательное: заменять нечем.
	// MaxTurnTokens ноль не заменяется числом: умолчание зависит от окна модели,
	// которое известно только при запуске хода (agent.TurnTokenCap).
	if c.Agent.CompactAt < 0 || c.Agent.CompactAt >= 1 {
		return fmt.Errorf("agent.compact_at = %v: доля окна от 0 до 1 (0 — не сжимать)", c.Agent.CompactAt)
	}
	if c.Agent.PruneKeepTurns == 0 {
		c.Agent.PruneKeepTurns = 2
	}
	if c.Agent.CompactKeep < 0 {
		return fmt.Errorf("agent.compact_keep = %d: число сообщений не бывает отрицательным", c.Agent.CompactKeep)
	}
	if c.Agent.MaxRetries < 0 {
		c.Agent.MaxRetries = 0
	}
	if c.Agent.MaxOutputKB <= 0 {
		c.Agent.MaxOutputKB = 64
	}
	if c.Agent.BashTimeout == "" {
		c.Agent.BashTimeout = "120s"
	}
	d, err := time.ParseDuration(c.Agent.BashTimeout)
	if err != nil {
		return fmt.Errorf("agent.bash_timeout: %w", err)
	}
	c.Agent.bashTimeout = d

	if strings.TrimSpace(c.Input.PasteImageTimeout) == "" {
		c.Input.PasteImageTimeout = DefaultPasteImageTimeout.String()
	}
	pd, err := time.ParseDuration(strings.TrimSpace(c.Input.PasteImageTimeout))
	if err != nil {
		return fmt.Errorf("input.paste_image_timeout: %w", err)
	}
	if pd <= 0 {
		return fmt.Errorf("input.paste_image_timeout = %q: срок должен быть больше нуля", c.Input.PasteImageTimeout)
	}
	c.Input.pasteImageTimeout = pd

	// Просмотрщики: строка должна быть командой, а не голой подстановкой.
	//
	// Проверяется наличие имени программы, а не её существование в системе:
	// конфиг переезжает между машинами, и отказ запускаться из-за отсутствия
	// zathura на другой машине хуже, чем внятная ошибка в момент открытия.
	for name, v := range map[string]string{
		"viewers.pdf":  c.Viewers.PDF,
		"viewers.epub": c.Viewers.EPUB,
		"viewers.md":   c.Viewers.MD,
	} {
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		first := strings.Fields(v)[0]
		if strings.Contains(first, "{file}") || strings.Contains(first, "{page}") {
			return fmt.Errorf("%s = %q: первым словом должна стоять программа, "+
				"а не подстановка — например \"zathura -P {page} {file}\"", name, v)
		}
	}

	// Советы при запуске: пусто — показывать. Значение проверяется, а не
	// приводится молча к умолчанию: "of" вместо "off" иначе включило бы
	// то, что человек выключал.
	switch strings.ToLower(strings.TrimSpace(c.General.StartupHints)) {
	case "", "on":
		c.General.StartupHints = "on"
	case "off":
		c.General.StartupHints = "off"
	default:
		return fmt.Errorf("general.startup_hints = %q: допустимо on или off",
			c.General.StartupHints)
	}

	// «0» здесь законно и означает «не ждать»; отрицательное — опечатка.
	if v := strings.TrimSpace(c.KB.QueryTimeout); v != "" {
		if d, err := time.ParseDuration(v); err != nil || d < 0 {
			return fmt.Errorf("kb.query_timeout = %q: ожидается длительность вида \"15s\" или \"0\"", v)
		}
	}
	if c.KB.ReadAround < 0 || c.KB.ReadAround > 5 {
		return fmt.Errorf("kb.read_around = %d: допустимо от 0 до 5", c.KB.ReadAround)
	}

	if v := strings.TrimSpace(c.KB.EmbedCheck); v != "" {
		if d, err := time.ParseDuration(v); err != nil || d < 0 {
			return fmt.Errorf("kb.embed_check = %q: ожидается длительность вида \"1m\", \"30s\" или \"0\"", v)
		}
	}

	// Общая библиотека: адрес проверяется при запуске, а не при первом вопросе.
	// «kb.corp.local:8377» без схемы — самая частая опечатка, и узнавать о ней
	// посреди работы дороже, чем на старте.
	if u := strings.TrimSpace(c.KB.ServerURL); u != "" {
		const tokenKeys = "kb.server_token_file, _env или _cmd"
		pu, perr := url.Parse(u)
		if perr == nil {
			if err := checkServiceURL("kb.server_url", u, pu, tokenKeys); err != nil {
				return err
			}
		}
		if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
			if strings.Contains(u, "@") {
				// Без схемы user:pass@ не разбирается как учётные данные —
				// и всё равно не печатается.
				return fmt.Errorf("kb.server_url: нужен адрес со схемой, например http://kb.example:8377; ключ задаётся %s", tokenKeys)
			}
			return fmt.Errorf("kb.server_url = %q: нужен адрес со схемой, например http://%s", u, u)
		}
		if perr != nil || pu.Host == "" {
			return fmt.Errorf("kb.server_url: адрес не разбирается или без имени машины — нужен вид http://kb.example:8377")
		}
		c.KB.ServerURL = strings.TrimRight(u, "/")
	}
	if v := strings.TrimSpace(c.KB.ServerTimeout); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil {
			return fmt.Errorf("kb.server_timeout: %w", err)
		}
		if d < 0 {
			return fmt.Errorf("kb.server_timeout = %q: срок не бывает отрицательным (пусто или 0 — 30 с)", v)
		}
	}
	// Срок службы один на все пути (аудит 23.10.2026, находка 10): хаб заводит
	// сервер kb из этой строки как MCPServer.Timeout, а там пустое и ноль — 60 с.
	if c.KB.ServerTimeoutDuration() == defaultServerTimeout {
		c.KB.ServerTimeout = defaultServerTimeout.String()
	}
	c.KB.ServerTokenFile = ExpandPath(c.KB.ServerTokenFile)

	// Сторонние серверы MCP (этап 121, Б2): имя, адрес, сроки и списки —
	// при запуске, а не на первом вызове модели.
	if err := c.MCP.validate(); err != nil {
		return err
	}
	// Имя kb при общей библиотеке занято ею (аудит 23.10.2026, находка 9):
	// раздел с этим именем и другим адресом прятал службу от --mcp-*
	// и --kb-remote-check. Тот же вход — законно: служба, описанная сама.
	if lib := c.KB.LibraryMCPURL(); lib != "" {
		if s, ok := c.MCP.Servers[LibraryMCPName]; ok && !SameEndpoint(s.URL, lib) {
			return fmt.Errorf("mcp.servers.%s: имя %q зарезервировано за службой общей библиотеки (kb.server_url) — "+
				"под ним её видят --mcp-*, --kb-remote-check и /mcp. Назовите этот сервер иначе или укажите в url "+
				"вход службы: адрес kb.server_url и /mcp на конце", LibraryMCPName, LibraryMCPName)
		}
	}

	// Ранжирование связей графа. Отрицательный вес — не «выключено наоборот»,
	// а опечатка: он поднял бы наверх связи, наиболее далёкие от вопроса.
	if c.Graph.NeighborSenseWeight < 0 {
		return fmt.Errorf("graph.neighbor_sense_weight = %v: вес не бывает отрицательным (0 — не пересортировывать)",
			c.Graph.NeighborSenseWeight)
	}
	// Пороги открытия графа: порядок важен, иначе «жёлтый» никогда не покажется.
	if c.Graph.OpenSlowSeconds < 0 || c.Graph.OpenHotSeconds < 0 {
		return fmt.Errorf("graph.open_slow_seconds и graph.open_hot_seconds не бывают отрицательными")
	}
	if c.Graph.OpenSlowSeconds > 0 && c.Graph.OpenHotSeconds > 0 &&
		c.Graph.OpenHotSeconds <= c.Graph.OpenSlowSeconds {
		return fmt.Errorf("graph.open_hot_seconds (%d) должен быть больше graph.open_slow_seconds (%d): "+
			"иначе среднее состояние никогда не показывается",
			c.Graph.OpenHotSeconds, c.Graph.OpenSlowSeconds)
	}
	for name, v := range map[string]string{
		"graph.open_color_ok":   c.Graph.OpenColorOK,
		"graph.open_color_slow": c.Graph.OpenColorSlow,
		"graph.open_color_hot":  c.Graph.OpenColorHot,
	} {
		if err := checkColor(v); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}

	if c.Graph.NeighborPool < 0 {
		return fmt.Errorf("graph.neighbor_pool = %d: допустимо от 1 (0 — по умолчанию)", c.Graph.NeighborPool)
	}
	if _, err := c.Graph.ArchiveEveryDuration(); err != nil {
		return err
	}
	if c.Graph.ArchiveKeep < 0 {
		return fmt.Errorf("graph.archive_keep = %d: допустимо 0 (хранить все) и больше", c.Graph.ArchiveKeep)
	}
	// Отрицательный множитель «связано» отклоняем с объяснением: соблазн
	// «выбросить шум совсем» стоит 19.7% понятий (замер Ф1), и молча такое
	// не делается.
	if c.Graph.RelatedWeight < 0 {
		return fmt.Errorf("graph.related_weight = %v: допустимо 0 (умолчание 0.5) и больше; "+
			"вес 0 выбросил бы связь «связано» вовсе, а у 19.7%% понятий других связей нет",
			c.Graph.RelatedWeight)
	}

	if c.Sandbox.Root == "" {
		c.Sandbox.Root = "."
	}
	c.Sandbox.Root = ExpandPath(c.Sandbox.Root)
	// База знаний.
	c.KB.Dir = ExpandPath(c.KB.Dir)
	if c.KB.Dir == "" {
		c.KB.Dir = ExpandPath("~/.local/share/ollchat/kb")
	}
	for i, r := range c.KB.Roots {
		c.KB.Roots[i] = ExpandPath(r)
	}
	if c.KB.MaxBookMB <= 0 {
		c.KB.MaxBookMB = 512
	}
	if c.KB.TopK <= 0 {
		c.KB.TopK = 8
	}
	if c.KB.MaxPerBook <= 0 {
		c.KB.MaxPerBook = 3
	}
	if c.KB.Workers < 0 {
		c.KB.Workers = 0
	}
	if _, err := c.Log.StepsPattern(); err != nil {
		return fmt.Errorf("log.steps_file_pattern: %w", err)
	}
	if _, err := time.ParseDuration(c.KB.EmbedTimeout); c.KB.EmbedTimeout != "" && err != nil {
		return fmt.Errorf("kb.embed_timeout: %w (пример: \"15m\")", err)
	}

	if c.Mix.Entities <= 0 {
		c.Mix.Entities = 6
	}
	if c.Mix.Neighbors < 0 {
		c.Mix.Neighbors = 4
	}
	switch c.General.Role {
	case "", RoleBuilder, RoleReader:
	default:
		return fmt.Errorf("general.role = %q: допустимо %q (всё можно) или %q (только чтение и приём архивов)",
			c.General.Role, RoleBuilder, RoleReader)
	}
	if c.Mix.QuotesWithoutTools < 0 {
		c.Mix.QuotesWithoutTools = 0
	}
	switch c.Mix.MapStyle {
	case "":
		c.Mix.MapStyle = "plain"
	case "counts", "plain":
	default:
		return fmt.Errorf("mix.map_style = %q: допустимо counts или plain", c.Mix.MapStyle)
	}
	switch c.Mix.MapWhen {
	case "":
		c.Mix.MapWhen = "always"
	case "always", "pair":
	default:
		return fmt.Errorf("mix.map_when = %q: допустимо always или pair", c.Mix.MapWhen)
	}
	// Прежнее имя настройки. kb.auto жил в конфигах раньше [mix], и молча
	// перестать его слушать значит выключить человеку подмешивание, которым
	// он пользовался.
	if c.KB.Auto {
		c.Mix.Books = true
	}

	if c.Sandbox.MaxPDFMB <= 0 {
		c.Sandbox.MaxPDFMB = 64
	}
	if c.Sandbox.MaxFileKB <= 0 {
		c.Sandbox.MaxFileKB = 512
	}
	if err := c.Sandbox.validate(); err != nil {
		return err
	}

	if len(c.Servers) == 0 {
		return fmt.Errorf("в конфиге не задано ни одного сервера ([[servers]])")
	}

	seen := make(map[string]bool, len(c.Servers))
	for i := range c.Servers {
		s := &c.Servers[i]
		if s.Name == "" {
			return fmt.Errorf("servers[%d]: не задано поле name", i)
		}
		if seen[s.Name] {
			return fmt.Errorf("servers[%d]: имя сервера %q встречается дважды", i, s.Name)
		}
		seen[s.Name] = true

		if s.URL == "" {
			return fmt.Errorf("сервер %q: не задан url", s.Name)
		}
		u, err := url.Parse(s.URL)
		if err != nil {
			return fmt.Errorf("сервер %q: некорректный url: %w", s.Name, err)
		}
		if u.Scheme != "http" && u.Scheme != "https" {
			return fmt.Errorf("сервер %q: url должен начинаться с http:// или https://", s.Name)
		}
		if u.Host == "" {
			return fmt.Errorf("сервер %q: в url не указан хост", s.Name)
		}
		if err := noCredentials(fmt.Sprintf("сервер %q: url", s.Name), s.URL); err != nil {
			return err
		}
		s.URL = strings.TrimRight(s.URL, "/")

		if s.Timeout == "" {
			s.Timeout = "300s"
		}
		d, err := time.ParseDuration(s.Timeout)
		if err != nil {
			return fmt.Errorf("сервер %q: timeout: %w", s.Name, err)
		}
		s.timeout = d

		if s.StallTimeout == "" {
			s.StallTimeout = "2m"
		}
		if s.ChatTimeout == "" {
			s.ChatTimeout = "30m"
		}
		cd, err := time.ParseDuration(s.ChatTimeout)
		if err != nil {
			return fmt.Errorf("сервер %q: chat_timeout: %w", s.Name, err)
		}
		s.chatTimeout = cd

		// Ноль здесь — осознанное «сторожа не надо», а не забытая настройка:
		// такое бывает нужно на машине, где модель загружается минутами.
		sd, err := time.ParseDuration(s.StallTimeout)
		if err != nil {
			return fmt.Errorf("сервер %q: stall_timeout: %w", s.Name, err)
		}
		if sd < 0 {
			return fmt.Errorf("сервер %q: stall_timeout не может быть отрицательным", s.Name)
		}
		s.stallTimeout = sd

		if s.KeepAlive != "" {
			if _, err := time.ParseDuration(s.KeepAlive); err != nil {
				return fmt.Errorf("сервер %q: keep_alive: %w", s.Name, err)
			}
		}
		if err := s.checkAPI(); err != nil {
			return err
		}
	}

	if c.General.DefaultServer == "" {
		c.General.DefaultServer = c.Servers[0].Name
	} else if !seen[c.General.DefaultServer] {
		return fmt.Errorf("general.default_server: сервер %q не описан в конфиге", c.General.DefaultServer)
	}

	return c.resolveRoles()
}

// resolveRoles подставляет серверы, выбранные по имени для графа и эмбеддера
// ([graph].server, [graph.<имя>].server, kb.embed_server), в адреса и узлы,
// которые читают сборка, индексация и служба (этап 123). Одно место: все они
// берут готовые Graph.URL, Graph.Nodes и KB.EmbedURL и о ссылке по имени не
// знают. Зовётся последним в finalize — адреса серверов к этому времени
// проверены и приведены к виду без косой черты в конце.
func (c *Config) resolveRoles() error {
	for _, s := range c.Servers {
		if err := validateGraphNodes("servers."+s.Name+".nodes", s.Nodes); err != nil {
			return err
		}
		if s.Probe != "" {
			pu, err := url.Parse(s.Probe)
			if err != nil || (pu.Scheme != "http" && pu.Scheme != "https") || pu.Host == "" {
				return fmt.Errorf("сервер %q: probe должен быть адресом вида http://хост:11435", s.Name)
			}
			if err := noCredentials(fmt.Sprintf("сервер %q: probe", s.Name), s.Probe); err != nil {
				return err
			}
		}
	}
	if err := c.resolveGraphServer(&c.graphBase, "graph", true); err != nil {
		return err
	}
	if err := c.resolveGraphServer(&c.Graph, "graph", true); err != nil {
		return err
	}
	for name, g := range c.GraphNamed {
		if err := c.resolveGraphServer(&g, "graph."+name, g.ownNodes); err != nil {
			return err
		}
		c.GraphNamed[name] = g
	}
	if c.KB.EmbedServer != "" {
		s, ok := c.ServerByName(c.KB.EmbedServer)
		if !ok {
			return fmt.Errorf("kb.embed_server = %q: такого сервера нет в [[servers]] (есть: %s)",
				c.KB.EmbedServer, strings.Join(c.ServerNames(), ", "))
		}
		if u := strings.TrimRight(c.KB.EmbedURL, "/"); u != "" && u != s.URL {
			c.warnOnce(fmt.Sprintf("kb.embed_server = %q перекрывает kb.embed_url — векторы считает %s",
				s.Name, s.Name))
		}
		if s.IsOpenAI() {
			return fmt.Errorf("kb.embed_server = %q: сервер говорит на API OpenAI (api = \"openai\") — "+
				"векторы считает только Ollama: паспорт векторов сверяется по digest модели, "+
				"которого у /v1/models нет", s.Name)
		}
		c.KB.EmbedURL = s.URL
	}
	return nil
}

// resolveGraphServer подставляет сервер раздела графа. warn — назвать
// перекрытые узлы раздела: у подраздела [graph.<имя>] — только если они
// написаны в нём самом (ownNodes), унаследованные от [graph] не его.
func (c *Config) resolveGraphServer(g *Graph, section string, warn bool) error {
	if g.Server == "" || g.resolvedServer == g.Server {
		return nil
	}
	s, ok := c.ServerByName(g.Server)
	if !ok {
		return fmt.Errorf("%s.server = %q: такого сервера нет в [[servers]] (есть: %s)",
			section, g.Server, strings.Join(c.ServerNames(), ", "))
	}
	if s.IsOpenAI() {
		return fmt.Errorf("%s.server = %q: сервер говорит на API OpenAI (api = \"openai\") — граф "+
			"собирает только Ollama: паспорт графа сверяет веса по digest, которого у /v1/models нет",
			section, g.Server)
	}
	// Ловушка my-mistakes #140: узел перекрывает адрес. Здесь ссылка на сервер
	// перекрывает и то и другое, и забытый [[graph.nodes]] не должен молча
	// пропасть — человек должен увидеть, что его узлы больше не действуют.
	if warn && len(g.Nodes) > 0 {
		c.warnOnce(fmt.Sprintf("%s.server = %q перекрывает [[%s.nodes]] — сборка идёт на узлы сервера %s",
			section, s.Name, section, s.Name))
	}
	g.URL = s.URL
	g.Nodes = s.GraphNodes()
	g.resolvedServer = g.Server
	return nil
}

// SetGraphServer повторяет в памяти запись [graph].server = name (этап 123,
// /graph-server): адрес и узлы сервера — в общем разделе графа и в тех
// подразделах, что идут за ним (serverFollows), и в выбранном графе, если он
// из них. Ровно эти подразделы переведёт и перечитывание файла: подраздел
// со своим server или своим адресом в файле не меняется — и в окне тоже
// (аудит этапа 123: окно и файл расходились). Выбранный граф правится на
// месте, а не берётся заново из GraphFor: подстройки, сделанные в нём за
// сеанс (/graph tune), не должны пропасть.
func (c *Config) SetGraphServer(name string) error {
	if _, ok := c.ServerByName(name); !ok {
		return fmt.Errorf("сервер %q не описан в конфиге (есть: %s)", name, strings.Join(c.ServerNames(), ", "))
	}
	set := func(g *Graph, section string) error {
		g.Server, g.resolvedServer = name, ""
		return c.resolveGraphServer(g, section, false)
	}
	if err := set(&c.graphBase, "graph"); err != nil {
		return err
	}
	for n, g := range c.GraphNamed {
		if g.serverFollows {
			if err := set(&g, "graph."+n); err != nil {
				return err
			}
			c.GraphNamed[n] = g
		}
	}
	// Выбранный граф: рабочий, именованный без своего раздела (он и есть
	// настройки рабочего) или подраздел, идущий за [graph].server.
	if g, ok := c.GraphNamed[c.Graph.Name]; c.Graph.Name == "" || !ok || g.serverFollows {
		return set(&c.Graph, "graph")
	}
	return nil
}

// GraphsFollowingServer — имена подразделов [graph.<имя>], которые переведёт
// запись [graph].server (serverFollows), по алфавиту. Проверка /graph-server
// сверяет модель каждого из них, а не только рабочего графа.
func (c *Config) GraphsFollowingServer() []string {
	var out []string
	for n, g := range c.GraphNamed {
		if g.serverFollows {
			out = append(out, n)
		}
	}
	sort.Strings(out)
	return out
}

// GraphHeaders — заголовки сервера, на котором собирается выбранный граф
// (cfg.Graph): сборка говорит с ним так же, как проверка /graph-server.
func (c *Config) GraphHeaders() map[string]string { return c.GraphHeadersFor(c.Graph) }

// GraphHeadersFor — заголовки сервера графа g: выбран server — его заголовки,
// иначе nil, как было до этапа 123 (адрес сборки — url или [[nodes]] без
// своих заголовков). Без них сервер за прокси проходил проверку
// /graph-server, а ночная сборка на нём падала (аудит этапа 123).
func (c *Config) GraphHeadersFor(g Graph) map[string]string {
	if g.Server == "" {
		return nil
	}
	if s, ok := c.ServerByName(g.Server); ok {
		return s.Headers
	}
	return nil
}

// SetEmbedServer повторяет в памяти запись kb.embed_server = name
// (/embed-server): эмбеддер TUI сменит адрес при следующем вопросе.
func (c *Config) SetEmbedServer(name string) error {
	s, ok := c.ServerByName(name)
	if !ok {
		return fmt.Errorf("сервер %q не описан в конфиге (есть: %s)", name, strings.Join(c.ServerNames(), ", "))
	}
	c.KB.EmbedServer, c.KB.EmbedURL = s.Name, s.URL
	return nil
}

// warnOnce добавляет замечание к конфигу, если такого ещё нет: finalize
// бывает вызван дважды (конфиг проекта поверх общего).
func (c *Config) warnOnce(msg string) {
	for _, w := range c.Warnings {
		if w == msg {
			return
		}
	}
	c.Warnings = append(c.Warnings, msg)
}

// GraphNodes — узлы сборки графа, когда сервер выбран для графа: свои
// [[servers.nodes]], а без них — сам сервер одним узлом, если у него есть
// probe (узел нужен ради наблюдателя); иначе пусто, и сборка идёт одним
// адресом сервера, как при [graph].url.
func (s Server) GraphNodes() []GraphNode {
	if len(s.Nodes) > 0 {
		return append([]GraphNode(nil), s.Nodes...)
	}
	if s.Probe != "" {
		return []GraphNode{{Name: s.Name, URL: s.URL, Probe: s.Probe, ProbeToken: s.ProbeToken}}
	}
	return nil
}

// ServerByName возвращает сервер по имени.
func (c *Config) ServerByName(name string) (*Server, bool) {
	for i := range c.Servers {
		if c.Servers[i].Name == name {
			return &c.Servers[i], true
		}
	}
	return nil, false
}

// ServerNames возвращает имена серверов в порядке их описания в конфиге.
func (c *Config) ServerNames() []string {
	names := make([]string, 0, len(c.Servers))
	for i := range c.Servers {
		names = append(names, c.Servers[i].Name)
	}
	return names
}

// ToolEnabled сообщает, разрешён ли инструмент списком agent.tools.
func (c *Config) ToolEnabled(name string) bool {
	for _, t := range c.Agent.Tools {
		if t == name {
			return true
		}
	}
	return false
}

// ParseTokens разбирает запись числа токенов: 32768, 32k, 128К, 1m.
// Суффиксы считаются двоичными: k — это 1024, как принято для размеров окна.
func ParseTokens(s string) (int, error) {
	t := strings.ToLower(strings.TrimSpace(s))
	t = strings.ReplaceAll(t, " ", "")
	runes := []rune(t)
	if len(runes) == 0 {
		return 0, fmt.Errorf("пустое значение")
	}

	// Буквы принимаем и латинские, и русские: раскладку ради одной клавиши
	// переключать не хочется.
	mult := 1
	switch runes[len(runes)-1] {
	case 'k', 'к':
		mult, runes = 1024, runes[:len(runes)-1]
	case 'm', 'м':
		mult, runes = 1024*1024, runes[:len(runes)-1]
	}

	n, err := strconv.Atoi(string(runes))
	if err != nil {
		return 0, fmt.Errorf("не понимаю %q — ожидается число токенов, например 32768 или 32k", s)
	}
	if n <= 0 {
		return 0, fmt.Errorf("прибавка должна быть положительной, получено %d", n)
	}
	return n * mult, nil
}

// DefaultExpandLimit — умолчание kb.expand_limit: сколько имён понятий графа
// дописывается к вопросу. Ноль — не расширять: замер 18.09.2026 (этап 105, Б1)
// на двух наборах и в рабочем режиме (слияние + реранкер) — kb_golden recall@10
// 0,333 → 0,243, MRR 0,277 → 0,198 с расширением; kb_terms 0,350 → 0,342.
// Перевод вопроса на язык книг, ради которого расширение заводилось 30.08.2026
// («горутина» → goroutine), с 09.09 делает смысловой поиск (bge-m3) сам.
const DefaultExpandLimit = 0

// ExpandLimitOr — действующее число имён для расширения вопроса: 0 — умолчание,
// отрицательное — расширения нет (возвращает 0).
func (k KB) ExpandLimitOr() int {
	switch {
	case k.ExpandLimit < 0:
		return 0
	case k.ExpandLimit == 0:
		return DefaultExpandLimit
	}
	return k.ExpandLimit
}
