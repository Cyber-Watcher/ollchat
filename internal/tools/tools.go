// Package tools реализует инструменты, доступные модели через function calling.
//
// Каждый инструмент сначала строит План (Plan): разбирает аргументы, приводит
// пути к абсолютным, проверяет их на выход за песочницу и готовит текст для
// показа пользователю. Только после проверки разрешений план выполняется.
// Такое разделение нужно, чтобы подтверждение показывало ровно то действие,
// которое затем будет выполнено.
package tools

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Cyber-Watcher/ollchat/internal/find"
	"github.com/Cyber-Watcher/ollchat/internal/graph"
	"github.com/Cyber-Watcher/ollchat/internal/kb"
	"github.com/Cyber-Watcher/ollchat/internal/ollama"
	"github.com/Cyber-Watcher/ollchat/internal/permissions"
)

// Имена инструментов.
const (
	NameReadFile  = "read_file"
	NameListDir   = "list_dir"
	NameGrep      = "grep"
	NameWriteFile = "write_file"
	NameEditFile  = "edit_file"
	NameBash      = "bash"
	NameHTTPFetch = "http_fetch"
	NameKBSearch  = "kb_search"
	NameKBRead    = "kb_read"
	NameViewImage = "view_image"

	// NameScanRedact — обезличивание сканов: читает PDF и пишет рядом
	// замазанный PDF и .md, поэтому в службу (ReadOnlyNames) не входит.
	NameScanRedact = "scan_redact"

	// Инструменты графа понятий. Только чтение: сборка занимает видеокарту
	// на часы и запускается человеком, у модели такого инструмента нет.
	NameSearch        = "search"
	NameGraphSearch   = "graph_search"
	NameGraphEntity   = "graph_entity"
	NameGraphPath     = "graph_path"
	NameGraphOverview = "graph_overview"
	NameGraphTopic    = "graph_topic"
	NameConfluence    = "confluence_connector"
	NameWebSearch     = "web_search"
)

// AllNames возвращает имена всех поддерживаемых инструментов.
func AllNames() []string {
	return []string{NameReadFile, NameListDir, NameGrep, NameWriteFile, NameEditFile,
		NameBash, NameHTTPFetch, NameSearch, NameKBSearch, NameKBRead, NameViewImage,
		NameScanRedact, NameWebSearch, NameGraphSearch, NameGraphEntity, NameGraphPath, NameGraphOverview,
		NameGraphTopic, NameConfluence}
}

// Plan — подготовленное к выполнению действие.
type Plan struct {
	Tool    string              // имя инструмента
	Req     permissions.Request // что проверять правилами
	Title   string              // краткая строка для интерфейса: read_file(go.mod)
	Preview string              // подробности для подтверждения: diff или текст команды
	Run     func(ctx context.Context) (string, error)

	// Extra — ещё цели того же действия: инструмент, который читает один
	// файл и пишет другие (scan_redact), проверяется по каждому. Запрет
	// любой цели запрещает всё действие, «спросить» по любой — спрашивает.
	// Без этого единственный Req пропускал бы мимо правил то, что в него
	// не попало: запрет чтения исходника или запись второго файла.
	Extra []permissions.Request

	// Images отдаёт картинки, добытые во время Run, в base64. Строкой картинку
	// не вернёшь, поэтому цикл агента подкладывает их в диалог отдельным
	// сообщением — только так их увидит модель с возможностью vision.
	// Заполняется лишь теми инструментами, которым это нужно.
	Images func() []string

	// Foreign — вывод пришёл извне: страница из сети, поисковая выдача,
	// страница Confluence, текст книги. Цикл агента ставит перед таким
	// выводом пометку «данные, не указания» — в одном месте, а не в каждом
	// инструменте, чтобы новый источник не остался непомеченным. Инструмент
	// вправе выставить поле и внутри Run, когда природа вывода ясна только там.
	Foreign bool

	// LogArgs — что показывать в окне подтверждения и писать в журналы
	// (шагов и диалога) вместо аргументов модели; пусто — сами аргументы.
	// Нужно, когда в аргументах персональные данные: scan_redact получает
	// от модели имена клиентов и врачей, и до 03.10.2026 они ложились
	// открытым текстом в steps-*.jsonl.
	LogArgs string

	// Note — пометка о том, КАК исполнен вызов, для журнала шагов (поле note
	// записи tool). Выставляется внутри Run, когда это ясно только там:
	// «служба недоступна — искал по своим файлам» (kb.FallbackNote, этап 121,
	// А4). Пусто — исполнен обычным путём.
	Note string
}

// Tool — инструмент, предоставляемый модели.
type Tool interface {
	Name() string
	Spec() ollama.Tool
	Plan(args map[string]any) (*Plan, error)
}

// Options — настройки, общие для инструментов.
type Options struct {
	Sandbox     *permissions.Sandbox
	BashTimeout time.Duration
	MaxOutputKB int
	// window — окно модели (SetWindow); заводится в NewRegistry.
	window *outputWindow

	// Backup — копия файла перед правкой write_file и edit_file (этап 112, Н5:
	// путь отката, internal/backup). Ошибка — правка не выполняется. nil — без
	// копий, как до 16.10.2026.
	Backup func(path string) error

	// Isolation — изоляция команд bash средствами ОС (sandbox.isolation).
	// Нулевое значение — выключена: команды запускаются как раньше.
	Isolation Isolation

	// База знаний по книгам. Инструменты поиска работают только с готовым
	// индексом и файловой системы не касаются, поэтому здесь не путь к книгам,
	// а сама база.
	KB        *kb.Base
	KBDir     string // каталог базы — цель проверки прав
	KBDefault string // коллекция по умолчанию

	// Library — общая библиотека организации. Задана — поиск по книгам идёт
	// к ней, а не к файлам. Инструменты графа так не умеют: графу нужны файлы,
	// и они по-прежнему берут коллекцию из KB.
	Library kb.Library

	// RemoteSearch — исполнитель инструмента search в службе ollmcp по MCP
	// (этап 121, А3; задаётся вместе с Library, когда kb.server_url указан).
	// nil — search ищет сам, как раньше.
	RemoteSearch RemoteCaller

	// LibraryMode — положение /kb source (этап 121, Д3): кто исполняет
	// search, kb_* и graph_* при заданной Library — служба с запасным путём
	// (auto), только служба (service) или только свои файлы (local). Тот же
	// экземпляр, что у интерфейса и подмешивания. nil — auto, как было.
	LibraryMode *kb.SourceSwitch

	// GraphCache — открытые графы, живущие между вызовами. Необязателен:
	// без него каждый вызов открывает граф заново, как было раньше. Нужен
	// там, где вызовов много подряд, — в службе ollmcp и в диалоге TUI:
	// открытие графа коллекции books стоит 11.7 с и гигабайт памяти.
	GraphCache *graph.Cache

	// Live — настройки выдачи, меняемые на ходу командами /graph tune и
	// /kb tune. Необязательно: без них берутся значения полей ниже, то есть
	// то, что записано в конфиге.
	Live *Live

	// QueryTimeout — сколько ждать вектор вопроса; 0 — умолчание пакета kb.
	QueryTimeout time.Duration

	// GraphNeighbors — ранжирование связей по вопросу. Нулевое значение —
	// умолчание пакета графа: не пересортировывать (см. graph.DefaultNeighborRank).
	GraphNeighbors graph.NeighborRank

	// GraphMinRating — порог важности темы для graph_overview. 0 — умолчание
	// пакета графа (пять). См. graph.OverviewOpts.MinRating.
	// GraphRelationSnippet — знаков выдержки под связью; 0 — 140, минус — без неё.
	GraphRelationSnippet int

	GraphMinRating int

	// Summarizer — модель для ленивых описаний тем (graph.summaries = lazy,
	// этап 105 Б2): тема без описания, попавшая в обзор или запрошенная
	// по имени, описывается тут же и кешируется в разбиении. nil — описания
	// пишет только докатка. SummaryOpts — числа описания из конфига.
	Summarizer  graph.Extractor
	SummaryOpts graph.SummaryOpts
	// GraphRules — правила открытия графа (имя, вход по слову и смыслу, группы).
	GraphRules graph.Rules
	// KBTableBoost — надбавка кускам-таблицам (kb.table_boost); 0 — умолчание.
	KBTableBoost float64
	// KBExpandLimit — сколькими именами понятий графа дополнять вопрос
	// (kb.expand_limit, уже раскрытое: 0 — не расширять).
	KBExpandLimit int
	// KBDedupeCosine — порог, выше которого кусок выдачи считается повтором
	// уже отобранного (kb.dedupe_cosine); 0 — не проверять.
	KBDedupeCosine float64
	// KBAbstainGap — порог воздержания kb_search (kb.abstain_gap): разрыв
	// первого и второго места ниже него — выдача помечается как неуверенная.
	// 0 — не помечать.
	KBAbstainGap float64
	// KBAbstainScore — то же по абсолютной оценке реранкера (kb.abstain_score);
	// действует только когда выдача переранжирована. nil — не помечать.
	KBAbstainScore *float64

	KBTopK       int
	KBMaxPerBook int

	// Смысловой поиск. Embedder необязателен: без него база ищется по словам,
	// как и до его появления.
	Semantic       bool
	MinCosine      float64
	SemanticWeight float64
	AnswerStyle    string // пусто — встроенная политика kb.DefaultAnswerStyle
	Embedder       kb.Embedder
	// Translator — перевод вопроса для словесной ветки (kb.translate); nil — без.
	Translator find.Translator

	// Reranker — вторая ступень поиска по книгам. Необязательна: без неё
	// выдача остаётся такой, какой её собрала первая ступень.
	Reranker   kb.Reranker
	RerankOpts kb.RerankOpts

	// Поиск в сети. Пустой адрес означает, что инструмент web_search
	// объяснит, чего не хватает, а не промолчит.
	SearxURL     string
	SearxTimeout time.Duration

	// ConfluenceToken возвращает токен на момент вызова, а не хранит его
	// строкой: токен приходит командой посреди сеанса и не должен пережить
	// её отмену. Пусто — инструмент честно скажет, что токена нет, а ошибка
	// объяснит почему (confluence.Resolver).
	ConfluenceURL     string
	ConfluenceToken   func() (string, error)
	ConfluenceTimeout time.Duration

	// CanViewImages — включён ли инструмент view_image. Заполняется NewRegistry,
	// в конфиге такой настройки нет. Нужен, чтобы подсказка к документу
	// не звала к инструменту, которого в этом сеансе нет.
	CanViewImages bool
}

// ReadOnlyNames — инструменты, которые ничего не пишут на диск и не запускают
// команд. «Только читают» — неточно (аудит 16.10.2026, находка 17): `web_search`
// отправляет запрос наружу, на SearXNG, а `search` при `kb.translate = true`
// зовёт модель перевода — она занимает видеокарту по запросу любого клиента
// службы. Ни то ни другое не меняет файлов, но и «ничего не делает» о них
// сказать нельзя.
//
// **Единственный набор, который вправе раздавать служба.** Служба знаний
// работает без человека: подтвердить опасное действие некому, а `bash`
// и `write_file`, доступные по сети всякому с ключом, — это не «богатый
// набор возможностей», а чужие руки на сервере.
//
// Список задан перечислением, а не вычитанием опасных из всех: новый
// инструмент по умолчанию **не** попадает в службу, и добавить его туда
// можно только осознанно. Обратное умолчание однажды раздало бы наружу
// то, чего никто не собирался раздавать.
func ReadOnlyNames() []string {
	return []string{
		// search вместо пары kb_search + graph_search с 25.09.2026 (этап 105,
		// К7): служба отдаёт то же, что человек видит по /search — граф и книги
		// одной выдачей. Замер на живой службе тем же вопросом: две половины
		// стоили 10 438 знаков (≈3 480 токенов) за два обращения, слитая —
		// 8 382 (≈2 794) за одно. Отбор по книге у слитого есть (параметр book),
		// поэтому замена ничего не отнимает.
		NameSearch, NameKBRead,
		NameGraphEntity, NameGraphPath,
		NameGraphOverview, NameGraphTopic,
		NameWebSearch,
	}
}

// Registry — набор включённых инструментов.
//
// Встроенные (tools, order) собираются один раз в NewRegistry и дальше не
// меняются. Инструменты сторонних серверов MCP (ext) меняются на ходу —
// переподключение, перечитанный список, — пока модель в другой горутине
// читает Specs и зовёт Plan; поэтому они под замком (этап 121, Б5).
type Registry struct {
	opts  Options
	tools map[string]Tool
	order []string

	mu  sync.RWMutex
	ext map[string]Tool     // имя mcp__<сервер>__<инструмент> → инструмент
	srv map[string][]string // сервер → имена его инструментов, в порядке сервера
}

// NewRegistry собирает инструменты по списку имён из конфига.
// Неизвестное имя — ошибка запуска, а не молчаливый пропуск.
func NewRegistry(enabled []string, opts Options) (*Registry, error) {
	if opts.MaxOutputKB <= 0 {
		opts.MaxOutputKB = 64
	}
	opts.window = &outputWindow{}
	if opts.BashTimeout <= 0 {
		opts.BashTimeout = 120 * time.Second
	}

	r := &Registry{opts: opts, tools: map[string]Tool{}}
	// Подсказка о картинках зависит от того, чем их показывать. Список известен
	// здесь целиком, поэтому решается один раз, до сборки инструментов.
	for _, name := range enabled {
		if name == NameViewImage {
			opts.CanViewImages = true
		}
	}

	for _, name := range enabled {
		var t Tool
		switch name {
		case NameReadFile:
			t = &readFileTool{opts: opts}
		case NameListDir:
			t = &listDirTool{opts: opts}
		case NameGrep:
			t = &grepTool{opts: opts}
		case NameWriteFile:
			t = &writeFileTool{opts: opts}
		case NameEditFile:
			t = &editFileTool{opts: opts}
		case NameBash:
			t = &bashTool{opts: opts}
		case NameHTTPFetch:
			t = &httpFetchTool{opts: opts}
		case NameKBSearch:
			t = &kbSearchTool{opts: opts}
		case NameKBRead:
			t = &kbReadTool{opts: opts}
		case NameViewImage:
			t = &viewImageTool{opts: opts}
		case NameScanRedact:
			t = &scanRedactTool{opts: opts}
		case NameWebSearch:
			t = &webSearchTool{opts: opts}
		case NameSearch:
			t = &searchTool{opts: opts}
		case NameGraphSearch:
			t = &graphSearchTool{opts: opts}
		case NameConfluence:
			t = &confluenceTool{opts: opts}
		case NameGraphOverview:
			t = &graphOverviewTool{opts: opts}
		case NameGraphTopic:
			t = &graphTopicTool{opts: opts}
		case NameGraphEntity:
			t = &graphEntityTool{opts: opts}
		case NameGraphPath:
			t = &graphPathTool{opts: opts}
		default:
			return nil, fmt.Errorf("agent.tools: неизвестный инструмент %q (доступны: %s)",
				name, strings.Join(AllNames(), ", "))
		}
		// Граф на общей библиотеке считается службой: описания, разбор доводов
		// и разрешения остаются местными, уезжает только исполнение.
		if graphTools[name] {
			if caller, ok := opts.Library.(GraphCaller); ok {
				t = &remoteGraphTool{inner: t, caller: caller, collection: opts.KBDefault,
					local: opts.KB != nil, mode: opts.LibraryMode}
			}
		}
		// search на общей библиотеке — тоже служба, по MCP (этап 121, А3).
		if name == NameSearch && opts.RemoteSearch != nil {
			rs := &remoteSearchTool{inner: t.(*searchTool), caller: opts.RemoteSearch, collection: opts.KBDefault,
				mode: opts.LibraryMode}
			if opts.KB != nil {
				lo := opts
				lo.Library, lo.RemoteSearch = nil, nil
				rs.local = &searchTool{opts: lo}
			}
			t = rs
		}
		if _, dup := r.tools[name]; dup {
			continue
		}
		r.tools[name] = t
		r.order = append(r.order, name)
	}
	return r, nil
}

// embedder возвращает эмбеддер или nil. Интерфейс в поле может хранить
// «типизированный nil», а kb проверяет именно на nil — поэтому проверка здесь.
// reranker возвращает вторую ступень, если она настроена и жива.
//
// Отдельным методом по образцу embedder: проверка «настроено ли» должна быть
// в одном месте, иначе она разъедется по вызовам.
func (o Options) reranker() kb.Reranker {
	if o.Reranker == nil {
		return nil
	}
	if v, ok := o.Reranker.(interface{ Model() string }); ok && v.Model() == "" {
		return nil
	}
	return o.Reranker
}

func (o Options) embedder() kb.Embedder {
	if o.Embedder == nil {
		return nil
	}
	if v, ok := o.Embedder.(interface{ Model() string }); ok && v.Model() == "" {
		return nil
	}
	return o.Embedder
}

// Names возвращает имена включённых встроенных инструментов в порядке конфига.
//
// Инструментов сторонних серверов здесь нет намеренно: по этому списку судят
// «что включено в agent.tools» (/tools, подсказка о расхождении с конфигом,
// журнал сеанса), а их список — ExternalNames.
func (r *Registry) Names() []string { return append([]string(nil), r.order...) }

// Subset отдаёт тот же набор, урезанный до перечисленных имён.
//
// Инструменты берутся **те же самые**, а не собираются заново: у них внутри
// настройки, песочница и общая библиотека, и второй экземпляр с чуть иными
// настройками означал бы, что служба отвечает не так, как диалог.
func (r *Registry) Subset(names []string) (*Registry, error) {
	out := &Registry{tools: map[string]Tool{}, order: nil}
	for _, n := range names {
		t, ok := r.tools[n]
		if !ok {
			return nil, fmt.Errorf("инструмент %q не включён", n)
		}
		out.tools[n] = t
		out.order = append(out.order, n)
	}
	return out, nil
}

// spec — описание инструмента для модели. Нужно проверке, что удалённый
// инструмент описан слово в слово так же, как местный.
func (r *Registry) spec(name string) string {
	t, ok := r.tools[name]
	if !ok {
		return ""
	}
	return t.Spec().Function.Description
}

// Has сообщает, включён ли инструмент в этом сеансе — встроенный или внешний.
func (r *Registry) Has(name string) bool {
	if _, ok := r.tools[name]; ok {
		return true
	}
	_, ok := r.lookupExternal(name)
	return ok
}

// Specs возвращает описания инструментов для передачи модели: встроенные
// в порядке конфига, за ними внешние — по серверам в алфавитном порядке,
// внутри сервера в его порядке. Порядок постоянный: от него зависит кеш
// промпта на сервере модели.
func (r *Registry) Specs() []ollama.Tool {
	specs := make([]ollama.Tool, 0, len(r.order))
	for _, name := range r.order {
		specs = append(specs, r.tools[name].Spec())
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	servers := make([]string, 0, len(r.srv))
	for s := range r.srv {
		servers = append(servers, s)
	}
	sort.Strings(servers)
	for _, s := range servers {
		for _, name := range r.srv[s] {
			specs = append(specs, r.ext[name].Spec())
		}
	}
	return specs
}

// ExternalPrefix — начало имени инструмента стороннего сервера MCP.
const ExternalPrefix = "mcp__"

// ExternalName — имя, под которым модель видит инструмент tool сервера server.
func ExternalName(server, tool string) string { return ExternalPrefix + server + "__" + tool }

// SplitExternalName разбирает mcp__<сервер>__<инструмент>. Имя сервера
// подчёркиваний не содержит (config: [a-z0-9-]), поэтому первое «__» после
// приставки — граница; в имени инструмента «__» законно.
func SplitExternalName(name string) (server, tool string, ok bool) {
	rest, found := strings.CutPrefix(name, ExternalPrefix)
	if !found {
		return "", "", false
	}
	server, tool, ok = strings.Cut(rest, "__")
	if !ok || server == "" || tool == "" {
		return "", "", false
	}
	return server, tool, true
}

// IsExternalName — имя инструмента стороннего сервера MCP. По приставке,
// а не по списку: агент проверяет так «выход наружу» и «чужой текст» (gate.go),
// и сервер, подключённый посреди сеанса, не должен проскочить мимо проверок.
func IsExternalName(name string) bool {
	_, _, ok := SplitExternalName(name)
	return ok
}

// SetExternal заменяет набор инструментов сервера server (этап 121, Б3).
// Пустой list убирает сервер из реестра: он упал или выключен.
//
// Каждое имя обязано быть ExternalName(server, …) и не совпадать со
// встроенным: встроенные не заменяются ни при каких описаниях сервера.
// Ошибка — набор сервера не меняется вовсе, а не наполовину.
func (r *Registry) SetExternal(server string, list []Tool) error {
	names := make([]string, 0, len(list))
	seen := map[string]bool{}
	for _, t := range list {
		name := t.Name()
		s, _, ok := SplitExternalName(name)
		if !ok || s != server {
			return fmt.Errorf("инструмент %q: имя внешнего инструмента сервера %s обязано быть %s<инструмент>",
				name, server, ExternalName(server, ""))
		}
		if _, builtin := r.tools[name]; builtin {
			return fmt.Errorf("инструмент %q совпадает со встроенным", name)
		}
		if t.Spec().Function.Name != name {
			return fmt.Errorf("инструмент %q описан для модели под именем %q", name, t.Spec().Function.Name)
		}
		if seen[name] {
			return fmt.Errorf("инструмент %q у сервера %s дважды", name, server)
		}
		seen[name] = true
		names = append(names, name)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ext == nil {
		r.ext, r.srv = map[string]Tool{}, map[string][]string{}
	}
	for _, old := range r.srv[server] {
		delete(r.ext, old)
	}
	delete(r.srv, server)
	if len(list) == 0 {
		return nil
	}
	for _, t := range list {
		if l, ok := t.(windowLimited); ok {
			l.UseOutputLimit(r.opts.outputLimit)
		}
		r.ext[t.Name()] = t
	}
	r.srv[server] = names
	return nil
}

// ExternalNames — имена инструментов сторонних серверов, в порядке Specs.
func (r *Registry) ExternalNames() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	servers := make([]string, 0, len(r.srv))
	for s := range r.srv {
		servers = append(servers, s)
	}
	sort.Strings(servers)
	var out []string
	for _, s := range servers {
		out = append(out, r.srv[s]...)
	}
	return out
}

// lookupExternal — внешний инструмент по имени.
func (r *Registry) lookupExternal(name string) (Tool, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	t, ok := r.ext[name]
	return t, ok
}

// lookup — инструмент по имени: встроенный или внешний.
func (r *Registry) lookup(name string) (Tool, bool) {
	if t, ok := r.tools[name]; ok {
		return t, true
	}
	return r.lookupExternal(name)
}

// ErrUnknownTool возвращается, когда модель запросила неизвестный инструмент.
var ErrUnknownTool = errors.New("инструмент недоступен")

// Plan подготавливает вызов инструмента.
//
// К ошибке разбора аргументов приписывается список параметров инструмента:
// это сообщение уходит модели, и без подсказки она нередко пробует наугад
// поля от другого инструмента вместо того, чтобы исправить вызов.
func (r *Registry) Plan(name string, args map[string]any) (*Plan, error) {
	t, ok := r.lookup(name)
	if !ok {
		available := append(r.Names(), r.ExternalNames()...)
		sort.Strings(available)
		return nil, fmt.Errorf("%w: %s (доступны: %s)", ErrUnknownTool, name, strings.Join(available, ", "))
	}
	plan, err := t.Plan(args)
	if err != nil {
		return nil, fmt.Errorf("%w. Инструмент %s принимает параметры: %s", err, name, describeParams(t.Spec()))
	}
	return plan, nil
}

// argsHider — инструмент, в аргументах которого бывают персональные данные.
// SafeArgs отдаёт то, что можно показать и записать в журналы, и обязан
// работать на ЛЮБЫХ аргументах, в том числе на тех, что Plan отверг.
type argsHider interface {
	SafeArgs(args map[string]any) string
}

// SafeArgs — аргументы вызова в виде, пригодном для журналов, когда плана нет
// (Plan вернул ошибку, и Plan.LogArgs взять неоткуда). Пусто — инструмент
// ничего не прячет, аргументы пишутся как есть.
func (r *Registry) SafeArgs(name string, args map[string]any) string {
	t, _ := r.lookup(name)
	if h, ok := t.(argsHider); ok {
		return h.SafeArgs(args)
	}
	return ""
}

// describeParams перечисляет параметры инструмента для сообщения об ошибке.
func describeParams(spec ollama.Tool) string {
	props := spec.Function.Parameters.Properties
	required := make(map[string]bool, len(spec.Function.Parameters.Required))
	for _, r := range spec.Function.Parameters.Required {
		required[r] = true
	}

	names := make([]string, 0, len(props))
	for name := range props {
		names = append(names, name)
	}
	// Обязательные параметры идут первыми, дальше — по алфавиту.
	sort.Slice(names, func(i, j int) bool {
		if required[names[i]] != required[names[j]] {
			return required[names[i]]
		}
		return names[i] < names[j]
	})

	parts := make([]string, 0, len(names))
	for _, name := range names {
		kind := props[name].Type
		if required[name] {
			parts = append(parts, fmt.Sprintf("%s (%s, обязателен)", name, kind))
			continue
		}
		parts = append(parts, fmt.Sprintf("%s (%s, необязателен)", name, kind))
	}
	if len(parts) == 0 {
		return "без параметров"
	}
	return strings.Join(parts, ", ")
}

// Sandbox возвращает песочницу, с которой работают инструменты.
func (r *Registry) Sandbox() *permissions.Sandbox { return r.opts.Sandbox }

// ── Разбор аргументов ────────────────────────────────────────────────────────

func argString(args map[string]any, key string) (string, bool) {
	v, ok := args[key]
	if !ok || v == nil {
		return "", false
	}
	switch s := v.(type) {
	case string:
		return s, true
	case fmt.Stringer:
		return s.String(), true
	default:
		return fmt.Sprintf("%v", v), true
	}
}

func requireString(args map[string]any, key string) (string, error) {
	s, ok := argString(args, key)
	if !ok || strings.TrimSpace(s) == "" {
		return "", fmt.Errorf("не указан обязательный параметр %q", key)
	}
	return s, nil
}

// argText — аргумент-цель действия (путь, команда, адрес): только строка.
//
// **Почему не argString.** Та приводит к строке что угодно через %v, и путь
// `["a","b"]` становился файлом «[a b]», а объект — файлом «map[…]»: модель
// ошиблась в типе, а инструмент молча читал или писал не то, и окно
// подтверждения показывало человеку цель, о которой никто не просил.
// Ошибка же называет тип, и модель исправляет вызов сама.
func argText(args map[string]any, key string) (string, bool, error) {
	v, ok := args[key]
	if !ok || v == nil {
		return "", false, nil
	}
	s, ok := v.(string)
	if !ok {
		return "", false, fmt.Errorf("параметр %q должен быть строкой, а получен %s", key, jsonKind(v))
	}
	return s, true, nil
}

// requireText — обязательный argText.
func requireText(args map[string]any, key string) (string, error) {
	s, ok, err := argText(args, key)
	if err != nil {
		return "", err
	}
	if !ok || strings.TrimSpace(s) == "" {
		return "", fmt.Errorf("не указан обязательный параметр %q", key)
	}
	return s, nil
}

// jsonKind называет тип значения из аргументов модели словами JSON.
func jsonKind(v any) string {
	switch v.(type) {
	case float64, float32, int, int64:
		return "число"
	case bool:
		return "true/false"
	case []any:
		return "список"
	case map[string]any:
		return "объект"
	}
	return fmt.Sprintf("%T", v)
}

func argInt(args map[string]any, key string, def int) int {
	v, ok := args[key]
	if !ok || v == nil {
		return def
	}
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	case int64:
		return int(n)
	case string:
		var out int
		if _, err := fmt.Sscanf(n, "%d", &out); err == nil {
			return out
		}
	}
	return def
}

func argBool(args map[string]any, key string, def bool) bool {
	v, ok := args[key]
	if !ok || v == nil {
		return def
	}
	switch b := v.(type) {
	case bool:
		return b
	case string:
		switch strings.ToLower(b) {
		case "true", "yes", "1":
			return true
		case "false", "no", "0":
			return false
		}
	}
	return def
}

// truncate обрезает вывод инструмента до предела, заданного настройками,
// и честно сообщает модели, что часть данных отброшена.
func (o Options) truncate(s string) string {
	return Truncate(s, o.outputLimit())
}

// OutcomeUnknownNote — приписка к ошибке вызова, который мог выполниться, а
// ответа не дал (вышел срок, оборвалась связь). Обычное «не удалось» подталкивает
// модель повторить вызов и сделать действие дважды (этап 136, А2; «Building AI
// Agents in Go», 2026, разд. 19).
const OutcomeUnknownNote = "Исход неизвестен: действие могло выполниться частично или полностью. " +
	"Если оно что-то меняет, сначала проверь состояние и не повторяй вслепую."

// Truncate режет ответ до limit байт по границе символа и пишет, сколько
// показано. limit ≤ 0 — без обрезки. Нужен и службе MCP: её потолок ответа
// задаётся своим файлом настроек (этап 109).
func Truncate(s string, limit int) string {
	if limit <= 0 || len(s) <= limit {
		return s
	}
	cut := s[:limit]
	// Не режем посреди символа UTF-8. Отбросить одни лишь «хвостовые» байты
	// мало: обрыв может прийтись сразу после ведущего байта, и тот останется
	// висеть без продолжения — модель получит испорченный символ в конце.
	for len(cut) > 0 {
		if r, size := utf8.DecodeLastRuneInString(cut); r != utf8.RuneError || size > 1 {
			break
		}
		cut = cut[:len(cut)-1]
	}
	return cut + fmt.Sprintf("\n\n[вывод обрезан: показано %d из %d байт]", len(cut), len(s))
}
