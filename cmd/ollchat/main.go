// Команда ollchat — TUI-клиент и агент для серверов Ollama.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"github.com/Cyber-Watcher/ollchat/internal/census"
	docprobe "github.com/Cyber-Watcher/ollchat/internal/document/probe"
	gmaint "github.com/Cyber-Watcher/ollchat/internal/graph/maint"
	gstats "github.com/Cyber-Watcher/ollchat/internal/graph/stats"
	"github.com/Cyber-Watcher/ollchat/internal/graphex/probes"
	kmaint "github.com/Cyber-Watcher/ollchat/internal/kb/maint"
	"github.com/Cyber-Watcher/ollchat/internal/steplog"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/Cyber-Watcher/ollchat/internal/backup"
	"github.com/Cyber-Watcher/ollchat/internal/buildinfo"
	"github.com/Cyber-Watcher/ollchat/internal/chatclient"
	"github.com/Cyber-Watcher/ollchat/internal/chatlog"
	"github.com/Cyber-Watcher/ollchat/internal/config"
	"github.com/Cyber-Watcher/ollchat/internal/confluence"
	"github.com/Cyber-Watcher/ollchat/internal/graph"
	"github.com/Cyber-Watcher/ollchat/internal/kb"
	"github.com/Cyber-Watcher/ollchat/internal/kbembed"
	"github.com/Cyber-Watcher/ollchat/internal/kbremote"
	"github.com/Cyber-Watcher/ollchat/internal/kbrerank"
	"github.com/Cyber-Watcher/ollchat/internal/mcphub"
	"github.com/Cyber-Watcher/ollchat/internal/permissions"
	"github.com/Cyber-Watcher/ollchat/internal/qtranslate"
	"github.com/Cyber-Watcher/ollchat/internal/redact"
	"github.com/Cyber-Watcher/ollchat/internal/roleserver"
	"github.com/Cyber-Watcher/ollchat/internal/session"
	"github.com/Cyber-Watcher/ollchat/internal/tools"
	"github.com/Cyber-Watcher/ollchat/internal/ui"
)

// version — версия приложения. Выпуск подставляет сюда тег ключом
// -ldflags "-X main.version=v0.1.5" (см. scripts/build-dist.sh); сборка руками
// оставляет умолчание, и тогда приметы берутся из самого бинаря — как именно,
// разобрано в internal/buildinfo.
var version = buildinfo.Unknown

func main() {
	code, msg := exitStatus(run())
	if msg != "" {
		fmt.Fprintln(os.Stderr, "ollchat: "+msg)
	}
	if code != 0 {
		os.Exit(code)
	}
}

// exitCode — завершение с особым кодом выхода. Его возвращают из run,
// а не зовут os.Exit на месте: os.Exit не ждёт отложенных вызовов, и журнал
// шагов прогона, база знаний и прочее, что закрывается через defer, остались
// бы незакрытыми — у --scan-redact-llm так терялся хвост журнала шагов.
type exitCode struct {
	code int
	msg  string // пусто — всё нужное уже напечатано
}

func (e *exitCode) Error() string {
	if e.msg != "" {
		return e.msg
	}
	return fmt.Sprintf("код выхода %d", e.code)
}

// exitStatus — код выхода и сообщение по итогу run. Единственное место,
// где решается, чем завершится процесс.
func exitStatus(err error) (int, string) {
	// Справка по просьбе (`-- -h` у census, probes, graph-stats,
	// scan-redact) — не сбой: она уже напечатана, код выхода 0.
	if err == nil || errors.Is(err, flag.ErrHelp) {
		return 0, ""
	}
	var ec *exitCode
	if errors.As(err, &ec) {
		return ec.code, ec.msg
	}
	// Свой код у --scan-redact: 3 — проверка нашла скрытое в итоге, 130 —
	// прервано Ctrl+C. Библиотека возвращает его ошибкой, а не зовёт os.Exit
	// сама: иначе временные снимки страниц с персональными данными
	// не убирались бы отложенной уборкой.
	var re *redact.ExitError
	if errors.As(err, &re) {
		return re.Code, err.Error()
	}
	return 1, err.Error()
}

// cliFlags — все ключи командной строки. Раньше 131 ключ жил локальными
// переменными внутри run() на 578 строк (этап 91, R4.9).
type cliFlags struct {
	cfgPath               *string
	initConfig            *bool
	serverName            *string
	modelName             *string
	workDir               *string
	modeFlag              *string
	showVer               *bool
	stepsFile             *string
	kbIndex               *string
	kbSync                *string
	kbMerge               *string
	kbMergeF              *bool
	kbYes                 *bool
	kbEmbed               *string
	kbRetitle             *string
	kbRebase              *string
	kbRebaseFrom          *string
	kbRebaseTo            *string
	kbRefresh             *string
	kbDry                 *bool
	kbKeepThin            *bool
	kbList                *bool
	kbDoctor              *string
	kbQuick               *bool
	kbYears               *string
	kbHash                *string
	kbReanalyze           *string
	kbFlagTOC             *string
	kbEmbedPlain          *bool
	graphForgetTOC        *string
	graphForgetChunks     *string
	graphDropDeadMarks    *string
	graphForgetFile       *string
	graphForgetSkip       *bool
	graphDenyAliases      *string
	graphUnmerge          *string
	graphRebaseBooks      *string
	graphRecordBooks      *string
	graphUnmergeFile      *string
	graphUnmergeWhy       *string
	graphDenyFile         *string
	kbReindex             *string
	kbRecnt               *bool
	graphBuild            *string
	graphFolder           *string
	graphEntryEval        *string
	graphEntryColl        *string
	graphEntryLimit       *int
	graphEntryShow        *int
	graphEntryEnts        *int
	graphGroups           *string
	graphName             *string
	graphEmbedEdges       *string
	graphSumForce         *bool
	graphKind             *string
	graphNote             *string
	graphLimit            *int
	graphWorkers          *int
	graphRedoEmpty        *bool
	graphLinkNew          *bool
	graphIgnoreBusy       *bool
	nodes                 *bool
	roleServers           *bool
	modelInfo             *bool
	roleCheck             *string
	useGraphServer        *string
	useEmbedServer        *string
	useChatServer         *string
	useForce              *bool
	graphLog              *string
	graphNewModel         *bool
	graphNewPrompt        *bool
	graphStatus           *string
	graphBooks            *bool
	graphStats            *string
	docProbe              *string
	scanRedact            *string
	scanRedactLLM         *string
	census                *string
	probes                *string
	graphComm             *string
	graphSum              *string
	graphSumMin           *int
	kbEvalGen             *string
	kbEvalGenN            *int
	kbEvalGenMust         *bool
	kbEvalGenCode         *bool
	kbEvalGenDistract     *string
	kbSeed                *int64
	kbSample              *string
	kbEval                *string
	kbEvalFresh           *bool
	kbEvalColl            *string
	kbEvalK               *int
	kbEvalWide            *int
	kbEvalDedupe          *float64
	kbEvalKeepAdj         *bool
	kbEvalPart            *string
	kbEvalWindow          *bool
	kbEvalWindowSelf      *bool
	kbEvalWeight          *float64
	kbEvalTable           *float64
	kbEvalRRFK            *float64
	kbEvalGraphMerge      *string
	kbEvalOnly            *string
	kbEvalRerank          *bool
	kbEvalCands           *int
	kbEvalSnippet         *bool
	kbEvalExpand          *int
	kbEvalOut             *string
	kbEvalBooks           *int
	kbEvalPRF             *int
	kbEvalTranslate       *string
	kbEvalTranslateW      *int
	kbGround              *string
	kbGroundRefs          *string
	graphEmbedRecount     *bool
	graphFindings         *string
	graphFindingsRating   *int
	graphFindingsMembers  *int
	graphFindingsRedo     *bool
	graphFindingsDry      *bool
	graphFreshComm        *bool
	graphCarrySim         *float64
	graphBench            *string
	graphBenchModels      *string
	graphBenchKeep        *string
	graphTune             *string
	graphTuneList         *string
	graphTuneShow         *int
	graphTuneBetas        *string
	graphEmbedFollow      *string
	graphEmbedStale       *string
	graphQueueDoubts      *string
	graphVerdicts         *string
	graphReviewExport     *string
	graphReviewApply      *string
	graphEmbedNode        *string
	graphEmbedEvery       *string
	graphEmbedLimit       *int
	graphEmbedOnce        *bool
	graphDrift            *string
	graphDriftSim         *float64
	graphDriftShow        *int
	graphMerge            *string
	graphMergeFile        *string
	graphMergeLevel       *string
	graphMergeMinSame     *float64
	graphMergeDrop        *bool
	graphBook             *string
	graphBookName         *string
	graphDocsFile         *string
	graphPending          *string
	graphGroupsBuild      *string
	graphGroupsFrom       *string
	graphGroupsMinCos     *float64
	graphGroupsMutual     *float64
	graphDropBook         *string
	graphRestoreBook      *bool
	graphDropApply        *bool
	graphCompact          *string
	graphCompactCheck     *bool
	graphCompactForce     *bool
	graphCompactDropDead  *bool
	graphMergeDry         *bool
	graphResolve          *string
	graphResolveFull      *bool
	graphResolveMinCos    *float64
	graphResolveMinCosMut *float64
	graphResolveCross     *bool
	graphResolveNormKey   *bool
	graphResolveShow      *int
	graphResolveOut       *string
	graphEmbed            *string
	graphRecheck          *string
	graphRecheckN         *int
	graphDoctor           *string
	graphRepartition      *string
	graphArchive          *string
	graphArchives         *string
	graphRestore          *string
	graphRestoreYes       *bool
	graphFind             *string
	graphColl             *string
	graphJSON             *bool
	askQ                  *string
	askStdin              *bool
	askFile               *string
	askJSON               *bool
	askRep                *int
	askMixK               *string
	askShow               *bool
	askPin                *string
	askFull               *bool
	askSenseSnip          *bool
	askMixOnly            *bool
	askLogprobs           *bool
	toolPerturb           *string
	askTools              *bool
	askTemp               *float64
	askSeed               *int
	askCtx                *string
	askThink              *string
	askColl               *string
	serveAddr             *string
	serveMCP              *bool
	askSense              *float64
	askPool               *int
	askEntities           *int
	askNeighbors          *int
	askTopK               *int
	askPerBook            *int
	askMinCos             *float64
	askSemW               *float64

	// Проверка серверов MCP и общей библиотеки без TUI (этап 121, А5, В1–В5).
	mcpServers    *bool
	mcpPing       *string
	mcpTools      *string
	mcpCall       *string
	mcpYes        *bool
	mcpRegistry   *bool
	kbRemoteCheck *bool
	kbSource      *string

	// args — значения командной строки, не относящиеся к ключам: пути книг
	// у --kb-index и --kb-reindex, всё после «--» у подкоманд. Вместо
	// flag.Args(): после разбора вперемешку (parseArgs) там лишь хвост.
	args []string

	// emptyValue — ключи со значением, заданные пустыми (`--mcp-ping=`):
	// их сверяет checkEmptyValues.
	emptyValue map[string]bool
}

// parseFlags объявляет и разбирает ключи.
func parseFlags() *cliFlags {
	f := parseFlagsNoParse()
	// Ошибка разбора до нас не доходит: flag.CommandLine сам печатает её
	// и завершает процесс с кодом 2, как и прежний flag.Parse.
	f.args, _ = parseArgs(flag.CommandLine, os.Args[1:])
	f.emptyValue = emptyValued(flag.CommandLine)
	return f
}

// emptyValued — ключи со значением (не переключатели), заданные в строке
// пустыми или из одних пробелов: `--mcp-ping=`, `--kb-index " "`.
func emptyValued(fs *flag.FlagSet) map[string]bool {
	out := map[string]bool{}
	fs.Visit(func(fl *flag.Flag) {
		if b, ok := fl.Value.(interface{ IsBoolFlag() bool }); ok && b.IsBoolFlag() {
			return
		}
		if strings.TrimSpace(fl.Value.String()) == "" {
			out[fl.Name] = true
		}
	})
	return out
}

// parseArgs разбирает ключи вперемешку со значениями и возвращает значения.
//
// Пакет flag останавливается на первом значении, и всё после него, включая
// ключи, молча уходит в значения: `--ask q --tools on --json` давал
// json=false — «on» переключателю не нужно, на нём разбор и встал.
// Здесь разбор продолжается и за значением. Останавливает его только «--»:
// за ним идут ключи подкоманды (`--graph-stats books -- -hubs`), и разбирать
// их — её дело.
func parseArgs(fs *flag.FlagSet, args []string) ([]string, error) {
	var values []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		left := fs.Args()
		if stoppedAtDashes(fs, args[:len(args)-len(left)]) {
			return append(values, left...), nil
		}
		if len(left) == 0 {
			return values, nil
		}
		values = append(values, left[0])
		args = left[1:]
	}
}

// stoppedAtDashes — разобранная часть кончается разделителем «--», а не
// значением ключа, которое случайно выглядит так же (`--ask --`).
func stoppedAtDashes(fs *flag.FlagSet, used []string) bool {
	for i := 0; i < len(used); i++ {
		if used[i] == "--" {
			return i == len(used)-1
		}
		if takesValue(fs, used[i]) {
			i++ // следующее слово — значение этого ключа, каким бы оно ни было
		}
	}
	return false
}

// takesValue — ключ ждёт значения следующим словом: он не переключатель
// и записан без «=».
func takesValue(fs *flag.FlagSet, arg string) bool {
	name, ok := strings.CutPrefix(arg, "-")
	if !ok {
		return false
	}
	name = strings.TrimPrefix(name, "-")
	if name == "" || strings.Contains(name, "=") {
		return false
	}
	fl := fs.Lookup(name)
	if fl == nil {
		return false
	}
	if b, ok := fl.Value.(interface{ IsBoolFlag() bool }); ok && b.IsBoolFlag() {
		return false
	}
	return true
}

// parseFlagsNoParse объявляет ключи, но не разбирает командную строку.
func parseFlagsNoParse() *cliFlags {
	f := &cliFlags{}
	f.cfgPath = flag.String("c", "", "путь к файлу настроек (по умолчанию "+config.DefaultPath()+")")
	f.initConfig = flag.Bool("init-config", false, "создать файл настроек с комментариями и выйти")
	f.serverName = flag.String("server", "", "имя сервера из конфига (перекрывает general.default_server)")
	f.modelName = flag.String("model", "", "модель на сервере (перекрывает настройку сервера)")
	f.workDir = flag.String("cwd", "", "рабочий каталог — корень песочницы (перекрывает sandbox.root)")
	f.modeFlag = flag.String("mode", "", "режим подтверждений: safe, auto-edit, noask (спрашивает только необратимое) или yolo (не спрашивает ничего)")
	f.showVer = flag.Bool("version", false, "показать версию и выйти")
	f.stepsFile = flag.String("steps-file", "", "куда писать журнал шагов этого запуска (перекрывает log.steps_file_pattern; для замеров)")

	f.kbIndex = flag.String("kb-index", "", "собрать коллекцию книг без запуска интерфейса: --kb-index go /путь")
	f.kbSync = flag.String("kb-sync", "", "сверить коллекцию с диском без запуска интерфейса")
	f.kbMerge = flag.String("kb-merge", "", "уплотнить коллекцию: выбросить удалённое, слить сегменты")
	f.kbMergeF = flag.Bool("kb-merge-force", false,
		"с --kb-merge: уплотнить, даже если по коллекции собран граф;\n"+
			"граф после этого не откроется, и собирать его придётся заново")
	f.kbYes = flag.Bool("kb-yes", false,
		"с --kb-merge и --graph-merge-drop: не спрашивать подтверждений (для скриптов);\n"+
			"без него уплотнение дважды переспрашивает и требует ответа ДА, снятие склеек — один раз")
	f.kbRetitle = flag.String("kb-retitle", "",
		"починить технические названия книг из метаданных: --kb-retitle books (с --kb-dry-run — только показать)")
	f.kbEmbed = flag.String("kb-embed", "", "посчитать векторы(смыслы) коллекции (эмбеддинги) без запуска интерфейса")
	f.kbRebase = flag.String("kb-rebase", "",
		"переписать корень коллекции при переносе: --kb-rebase books --kb-rebase-to /новый/путь")
	f.kbRebaseFrom = flag.String("kb-rebase-from", "",
		"с --kb-rebase: старый корень (пусто — взять из паспорта, если он один)")
	f.kbRebaseTo = flag.String("kb-rebase-to", "",
		"с --kb-rebase: новый корень, где книги лежат теперь")
	f.kbRefresh = flag.String("kb-refresh", "",
		"долить новое и сразу досчитать векторы(смыслы): --kb-refresh projectdocs")
	f.kbDry = flag.Bool("kb-dry-run", false, dryRunHelp())
	f.kbKeepThin = flag.Bool("kb-keep-thin", false,
		"с --kb-sync и --kb-index: брать в индекс и книги, отвергнутые как тощие (страницы-картинки, превью издательства)")
	f.kbList = flag.Bool("kb-list", false, "показать коллекции базы знаний и выйти")
	f.kbDoctor = flag.String("kb-doctor", "", "проверить коллекцию: пропавшие книги, сканы, повторы (\"all\" — все)")
	f.kbQuick = flag.Bool("kb-quick", false, "с --kb-doctor: без сверки книг по содержимому — быстрее, но повторы не найдутся")
	f.kbYears = flag.String("kb-years", "", "проставить книгам коллекции год издания")
	f.kbHash = flag.String("kb-hash", "", "проставить книгам коллекции хеш содержимого (ключ книги для переноса графа): --kb-hash books; с --kb-recount — пересчитать всем")
	f.kbReanalyze = flag.String("kb-reanalyze", "", "пересобрать словесный индекс коллекции новыми правилами разбора, не перечитывая книг")
	f.graphDropDeadMarks = flag.String("graph-drop-dead-marks", "",
		"убрать из графа отметки разбора у книг, которых в коллекции больше нет: "+
			"--graph-drop-dead-marks books (с --kb-dry-run — только показать)")
	f.graphForgetChunks = flag.String("graph-forget-chunks", "",
		"убрать из графа извлечённое из кусков по списку: --graph-forget-chunks books --graph-forget-file список.txt (с --kb-dry-run — только посчитать)")
	f.graphForgetFile = flag.String("graph-forget-file", "", "с --graph-forget-chunks: файл со списком, номер куска «книга#кусок» в начале строки")
	f.graphForgetSkip = flag.Bool("graph-forget-skip", false,
		"с --graph-forget-chunks: куски больше не разбирать (мусор); без ключа следующая сборка разберёт их заново")
	f.graphDenyAliases = flag.String("graph-deny-aliases", "",
		"запретить понятиям ложные синонимы по списку: --graph-deny-aliases books --graph-deny-file список.tsv (с --kb-dry-run — только показать)")
	f.graphRebaseBooks = flag.String("graph-rebase-books", "",
		"перенести граф на новую нумерацию книг коллекции по хешам содержимого: --graph-rebase-books books (с --kb-dry-run — только показать)")
	f.graphRecordBooks = flag.String("graph-record-books", "",
		"записать карту книг графа (номер → хеш содержимого) без переноса: --graph-record-books books")
	f.graphUnmerge = flag.String("graph-unmerge", "",
		"снять отдельные склейки по списку: --graph-unmerge books --graph-unmerge-file список.tsv (с --kb-dry-run — только показать)")
	f.graphUnmergeFile = flag.String("graph-unmerge-file", "", "с --graph-unmerge: файл «поглощённое<TAB>выживший<TAB>причина» или перепись со столбцами from и to")
	f.graphUnmergeWhy = flag.String("graph-unmerge-why", "", "с --graph-unmerge: причина снятия — пишется в merges-undone.jsonl")
	f.graphDenyFile = flag.String("graph-deny-file", "", "с --graph-deny-aliases: файл «номер понятия<TAB>синоним<TAB>причина»")
	f.graphForgetTOC = flag.String("graph-forget-toc", "",
		"убрать из графа упоминания и связи, извлечённые из служебных кусков — оглавлений, списков литературы, выходных данных (после --kb-flag-toc): --graph-forget-toc books; с --kb-dry-run — только посчитать")
	f.kbFlagTOC = flag.String("kb-flag-toc", "",
		"пометить служебные куски в индексе без перенарезки — оглавления, списки литературы, выходные данные: --kb-flag-toc books (с --kb-dry-run — только посчитать)")
	f.kbReindex = flag.String("kb-reindex", "", "перечитать книги коллекции заново: --kb-reindex books <путь>…")
	f.kbRecnt = flag.Bool("kb-recount", false, "с --kb-years: перечитать год и там, где он уже стоит; с --kb-embed: пересчитать все векторы заново (нужно после смены kb.embed_header)")
	f.kbEmbedPlain = flag.Bool("kb-embed-plain", false,
		"с --kb-embed: считать векторы БЕЗ шапки «книга · страница» — только для замера skew (этап 101, Г8)")

	f.graphBuild = flag.String("graph-build", "", "собрать граф понятий по коллекции: --graph-build books")
	f.graphFolder = flag.String("graph-folder", "", "с --graph-build, --graph-status, --graph-pending: только книги этого каталога библиотеки — по имени каталога (/Раздел или Раздел/Подраздел), не подстрокой")
	f.graphEntryEval = flag.String("graph-entry-eval", "",
		"замерить вход в граф по набору вопросов: --graph-entry-eval вопросы.toml")
	f.graphEntryColl = flag.String("graph-entry-eval-collection", "",
		"с --graph-entry-eval: коллекция (пусто — kb.default)")
	f.graphEntryLimit = flag.Int("graph-entry-eval-limit", 0,
		"с --graph-entry-eval: взять только первые N вопросов")
	f.graphEntryShow = flag.Int("graph-entry-eval-show", 10,
		"с --graph-entry-eval: сколько худших случаев показать")
	f.graphEntryEnts = flag.Int("graph-entry-eval-entities", 0,
		"с --graph-entry-eval: сколько мест в карте понятий (0 — как в mix.entities)")
	f.graphGroups = flag.String("graph-groups", "",
		"режим групп понятий на этот запуск: union, expand или off (пусто — как в конфиге)")
	f.graphName = flag.String("graph-name", "", "с каким графом работать: пусто — рабочий, иначе опытный рядом (lab → graph-lab)")
	f.graphKind = flag.String("graph-kind", "", "при создании графа: production или experimental (умолчание — production)")
	f.graphNote = flag.String("graph-note", "", "при создании графа: чем он отличается — схема, промпт, правила")
	f.graphLimit = flag.Int("graph-limit", 0, "с --graph-build: сколько кусков разобрать за заход (замер скорости)")
	f.graphWorkers = flag.Int("graph-workers", 0, "с --graph-build: сколько кусков разбирать одновременно")
	f.graphRedoEmpty = flag.Bool("graph-redo-empty", false,
		"с --graph-build: перепройти куски, помеченные пустыми")
	f.graphIgnoreBusy = flag.Bool("graph-ignore-busy", false,
		"оставлен для совместимости и ни на что не влияет: с 12.09.2026 наблюдатели\n"+
			"только показывают состояние карт и сборку не отменяют")
	f.nodes = flag.Bool("nodes", false,
		"состояние серверов сборки по данным ollnode: карта, память, слоты, беды из журнала")
	f.roleServers = flag.Bool("role-servers", false,
		"куда пойдут сборка графа и счёт векторов по этому конфигу: строки graph, node, embed\n"+
			"через табуляцию (для обвязки; [graph].server и kb.embed_server уже подставлены)")
	f.modelInfo = flag.Bool("model-info", false,
		"что клиент видит у модели сервера (с --server и --model): окно контекста, уровни\n"+
			"рассуждения и умолчание; у модели с уровнями сервер получает пробный запрос в один токен")
	f.roleCheck = flag.String("role-check", "",
		"сверить модель извлечения на узлах сборки с паспортом графа коллекции, ничего не записывая:\n"+
			"имя в паспорте против graph.model, тег на каждом узле, веса каждого узла против отпечатка\n"+
			"в паспорте, веса узлов между собой; код 1 — расходится, 3 — узел не ответил (для обвязки:\n"+
			"graph put, books и folder зовут его до архива и очереди)")
	f.useGraphServer = flag.String("use-graph-server", "",
		"записать в конфиг сервер сборки графа ([graph].server), проверив модель и веса на его узлах;\n"+
			"под идущей работой с коллекцией — отказ; как /graph-server в TUI")
	f.useEmbedServer = flag.String("use-embed-server", "",
		"записать в конфиг сервер векторов (kb.embed_server), сверив веса модели с паспортом векторов\n"+
			"каждой коллекции; под идущей работой с коллекцией — отказ; как /embed-server в TUI")
	f.useChatServer = flag.String("use-chat-server", "",
		"записать в конфиг сервер чата по умолчанию (general.default_server), проверив, что он\n"+
			"отвечает и его модель на нём есть")
	f.useForce = flag.Bool("use-force", false,
		"с --use-*-server: записать выбор, даже если проверка модели не прошла (идущую работу не обходит)")
	f.graphLog = flag.String("graph-log", "",
		"с --graph-build: дозаписывать ход в этот файл строками с отметкой времени")
	f.graphNewModel = flag.Bool("graph-allow-model-change", false,
		"с --graph-build: досбирать граф моделью, отличной от той, которой он начат, — и весами,\n"+
			"отличными от отпечатка в паспорте (тот же тег, перезалитый файл); по умолчанию это отказ —\n"+
			"смешанный граф выглядит исправным и не чинится; с ключом отпечаток в паспорте\n"+
			"перезаписывается новым, прежний остаётся у захода")
	f.graphNewPrompt = flag.Bool("graph-allow-prompt-change", false,
		"с --graph-build: досбирать граф промптом, отличным от записанного в паспорте;\n"+
			"по умолчанию это отказ — граф двумя схемами выглядит исправным и не чинится")
	f.graphStatus = flag.String("graph-status", "", "показать состояние графа коллекции (\"all\" — всех)")
	f.graphStats = flag.String("graph-stats", "", "исследовательские счёты по графу коллекции (бывший graphstats): --graph-stats books -- -hubs; свои ключи после «--», список: --graph-stats books -- -h")
	f.docProbe = flag.String("doc-probe", "", "что наш разбор достаёт из файла книги (бывшие docprobe и pagedump): --doc-probe «книга.pdf» -- -unit 120 | -page 40")
	f.scanRedact = flag.String("scan-redact", "", "обезличить скан PDF без модели (то же, что инструмент scan_redact): замазанный PDF и .md без персональных данных; распознанные копии со всеми данными .ocr.md и .ocr.pdf — только по просьбе: --scan-redact «скан.pdf» -- -formats all; ключи: --scan-redact x -- -h")
	f.scanRedactLLM = flag.String("scan-redact-llm", "", "обезличить скан PDF С МОДЕЛЬЮ, как в диалоге: модель зовёт scan_redact и дозамазывает оставшиеся имена; ЗАНИМАЕТ КАРТУ: --scan-redact-llm «скан.pdf» -- -formats all; ключи: --scan-redact-llm x -- -h")
	f.census = flag.String("census", "", "перепись состояния коллекции и графа: --census books -- -only toc; список режимов: --census books -- -h")
	f.probes = flag.String("probes", "", "замеры извлечения (КАРТА у режимов stability и seq): --probes books -- -only stability -axis temp; список: --probes books -- -h")
	f.graphBooks = flag.Bool("graph-books", false, "с --graph-status: таблица по книгам — кусков, разобрано, осталось (с --graph-folder — по каталогу)")
	f.graphComm = flag.String("graph-communities", "",
		"разбить граф коллекции на сообщества: --graph-communities books")
	f.graphSum = flag.String("graph-summaries", "",
		"написать моделью резюме сообществ графа: --graph-summaries books")
	f.graphSumForce = flag.Bool("graph-summaries-force", false,
		"с --graph-summaries: описать все темы и при graph.summaries = lazy")
	f.graphSumMin = flag.Int("graph-summaries-min", 0,
		"с --graph-summaries: не описывать сообщества меньше стольких понятий (по умолчанию 5)")
	f.kbEvalGen = flag.String("kb-eval-gen", "",
		"собрать замерный набор: слепая выборка кусков и вопрос к каждому")
	f.kbEvalGenN = flag.Int("kb-eval-gen-n", 200,
		"с --kb-eval-gen: сколько кусков отобрать")
	f.kbEvalGenCode = flag.Bool("kb-eval-gen-code", false,
		"с --kb-eval-gen: брать ТОЛЬКО куски-код (обычно они пропускаются) — кодовый поднабор для замера поиска по коду (Ф6)")
	f.kbEvalGenMust = flag.Bool("kb-eval-gen-must", false,
		"с --kb-eval-gen: к каждому вопросу факт из куска (поле must) — набор для проверки ответов модели, privatescripts/kbanswers.py")
	f.kbEvalGenDistract = flag.String("kb-eval-gen-distract", "",
		"с --kb-eval-gen: взять куски из этого набора (с chunk_id) и составить к каждому вопрос-отвлекатель — к куску A подбираются два ближайших по вектору куска B и C, вопрос пользуется их словами, а отвечает только A (этап 112, Ч8)")
	f.kbSeed = flag.Int64("kb-seed", 0,
		"зерно случайности для выборки; 0 — взять текущее время и напечатать его")
	f.kbSample = flag.String("kb-sample", "",
		"слепая выборка кусков коллекции в JSON: --kb-sample books")
	f.kbEval = flag.String("kb-eval", "",
		"замерить качество поиска по набору вопросов: --kb-eval набор.toml")
	f.kbEvalFresh = flag.Bool("kb-eval-fresh", false,
		"с --kb-eval: векторы вопросов считать на сервере заново, мимо кэша на диске (ключ кэша — модель и текст, без сервера: сравнение серверов эмбеддера без этого мерит кэш)")
	f.kbEvalColl = flag.String("kb-eval-collection", "",
		"с --kb-eval: коллекция, по которой мерить (по умолчанию kb.default)")
	f.kbEvalK = flag.Int("kb-eval-k", 0,
		"с --kb-eval: сколько первых кусков смотреть (по умолчанию 10)")
	f.kbEvalWide = flag.Int("kb-eval-wide", 0,
		"с --kb-eval: щедрый бюджет (кусков) для промахнувшихся вопросов — отделяет «не нашлось» от «нашлось, но не поместилось»: --kb-eval-wide 50")
	f.kbEvalDedupe = flag.Float64("kb-eval-dedupe", 0,
		"с --kb-eval: отбрасывать из выдачи куски, похожие на уже отобранные (порог близости, kb.dedupe_cosine): --kb-eval-dedupe 0.9")
	f.kbEvalKeepAdj = flag.Bool("kb-eval-keep-adjacent", false,
		"с --kb-eval: не выбрасывать соседние куски одной книги — отделяет «поиск не нашёл» от «выбросила наша доводка» (этап 105, З5)")
	f.kbEvalWindow = flag.Bool("kb-eval-window", false,
		"с --kb-eval: второй векторный вид — окна из трёх соседних кусков (сумма векторов), слитые с выдачей по RRF (С9)")
	f.kbEvalWindowSelf = flag.Bool("kb-eval-window-self", false,
		"с --kb-eval: КОНТРОЛЬ к --kb-eval-window — второй список из векторов самих кусков, без соседей (С9)")
	f.kbEvalPart = flag.String("kb-eval-part", "",
		"с --kb-eval: мерить только часть набора — dev (70 % вопросов, для подбора порогов и весов) или holdout (30 %, для вывода перед выкладкой); часть решает хеш текста вопроса")
	f.kbEvalWeight = flag.Float64("kb-eval-weight", 0,
		"с --kb-eval: вес смыслового списка при слиянии (0 — как в работе)")
	f.kbEvalTable = flag.Float64("kb-eval-table-boost", 0,
		"с --kb-eval: надбавка кускам-таблицам (0 — как в работе, 1 — без надбавки)")
	f.kbEvalRRFK = flag.Float64("kb-eval-rrfk", 0,
		"с --kb-eval: постоянная слияния k (0 — как в работе)")
	f.kbEvalGraphMerge = flag.String("kb-eval-graph-merge", "",
		"с --kb-eval: мерить слитый поиск (книги + граф, как /search) и правила слияния двух списков:\n"+
			"список k через запятую, 0 — граф в хвост (как в работе), > 0 — RRF с этой k (этап 112, П7)")
	f.kbEvalOnly = flag.String("kb-eval-only", "",
		"с --kb-eval: мерить только один режим — слова, векторы(смыслы) или слияние")
	f.kbEvalRerank = flag.Bool("kb-eval-rerank", false,
		"с --kb-eval: добавить вторую ступень — переранжирование кросс-энкодером")
	f.kbEvalCands = flag.Int("kb-eval-candidates", 0,
		"с --kb-eval-rerank: сколько кусков отдавать второй ступени (по умолчанию 40)")
	f.kbEvalExpand = flag.Int("kb-eval-expand", 0,
		"с --kb-eval: расширять вопрос именами понятий графа, как делают kb_search и подмес (0 — без расширения, 3 — как в работе)")
	f.kbEvalTranslate = flag.String("kb-eval-translate", "",
		"с --kb-eval: файл-кэш английских переводов вопросов (строки JSON); перевод дописывается только к словесной ветке, недостающие переводит модель graph.summary_model — карта занята лишь на перевод: --kb-eval-translate en.jsonl")
	f.kbEvalTranslateW = flag.Int("kb-eval-translate-workers", 0,
		"с --kb-eval-translate: сколько вопросов переводить разом (по умолчанию 4); 1 — замер задержки одного перевода, время вызова пишется в кэш полем ms")
	f.kbGround = flag.String("kb-ground", "",
		"проверка ответов реранкером (этап 112, О11): файл ответов kbanswers.py; каждое предложение ответа сверяется с поданными модели кусками, итог — отделяет ли оценка верные ответы от неверных (AUC). Нужен --kb-ground-refs; коллекция — --kb-eval-collection, строки по ответам — --kb-eval-out")
	f.kbGroundRefs = flag.String("kb-ground-refs", "",
		"с --kb-ground: файл подмесов kbanswers.py (рука refs, поле mix_refs) — какие куски поданы модели")
	f.kbEvalOut = flag.String("kb-eval-out", "",
		"с --kb-eval: записать по строке JSON на каждый вопрос и режим — место эталона, оценка первого места, разрыв, выдача с оценками: --kb-eval-out rows.jsonl")
	f.kbEvalBooks = flag.Int("kb-eval-books", 0,
		"с --kb-eval: ступень «в какой книге искать» — книги по близости вопроса к вектору книги (среднему векторов её кусков), куски только в первых N, в отчёте место книги эталона: --kb-eval-books 20 (0 — по всем книгам, как в работе)")
	f.kbEvalPRF = flag.Int("kb-eval-prf", 0,
		"с --kb-eval: дописать к словесной части вопроса N самых весомых по TF-IDF слов из первых трёх кусков слияния (псевдо-релевантная обратная связь, этап 112, О8); вектор вопроса не меняется: --kb-eval-prf 5")
	f.kbEvalSnippet = flag.Bool("kb-eval-snippet", false,
		"с --kb-eval-rerank: подавать выдержки вместо кусков целиком")
	f.graphEmbedRecount = flag.Bool("graph-embed-recount", false,
		"с --graph-embed: пересчитать все векторы понятий, а не только новые")
	f.graphFindings = flag.String("graph-findings", "",
		"написать разбор важных тем графа: --graph-findings books")
	f.graphFindingsRating = flag.Int("graph-findings-min-rating", 0,
		"с --graph-findings: брать темы с оценкой не ниже (по умолчанию 8)")
	f.graphFindingsMembers = flag.Int("graph-findings-min-members", 0,
		"с --graph-findings: брать темы не меньше стольких понятий (по умолчанию 20)")
	f.graphFindingsRedo = flag.Bool("graph-findings-redo", false,
		"с --graph-findings: пересчитать и уже разобранные темы")
	f.graphFindingsDry = flag.Bool("graph-findings-dry", false,
		"с --graph-findings: только сказать, сколько тем подходит, и выйти")
	f.graphFreshComm = flag.Bool("graph-communities-fresh", false,
		"с --graph-communities: считать начисто, не перенося описания прежних тем")
	f.graphCarrySim = flag.Float64("graph-carry-similarity", 0,
		"с --graph-communities: с какой доли общих понятий переносить описание (0 — 0.7)")
	f.graphBench = flag.String("graph-bench", "",
		"сравнить модели извлечения на одних кусках: --graph-bench books")
	f.graphBenchModels = flag.String("graph-bench-models", "",
		"с --graph-bench: модели через запятую (по умолчанию graph.model и graph.summary_model)")
	f.graphBenchKeep = flag.String("graph-bench-keep", "",
		"с --graph-bench: не удалять временные графы, а сложить их в этот каталог")
	f.graphTune = flag.String("graph-tune", "",
		"подобрать разрешение разбиения: --graph-tune books")
	f.graphTuneList = flag.String("graph-tune-resolutions", "",
		"с --graph-tune: какие значения перебрать, через запятую (по умолчанию 1,3,5,8)")
	f.graphTuneBetas = flag.String("graph-tune-betas", "",
		"с --graph-tune: перебрать долю смысла в весе связи (β) при неизменном γ: --graph-tune-betas 0,0.5,1,2")
	f.graphTuneShow = flag.Int("graph-tune-show", 3,
		"с --graph-tune: сколько крупнейших тем показать составом (0 — не показывать)")
	f.graphDrift = flag.String("graph-drift", "",
		"проверить, пора ли пересчитывать сообщества: --graph-drift books")
	f.graphDriftSim = flag.Float64("graph-drift-similarity", 0,
		"с --graph-drift: с какого совпадения состава тема считается прежней (0 — 0.7)")
	f.graphDriftShow = flag.Int("graph-drift-show", 0,
		"с --graph-drift: показать столько сильнее всего перекроившихся тем")
	f.graphMerge = flag.String("graph-merge", "",
		"склеить двойников по разбору: --graph-merge books --graph-merge-file verdicts.tsv")
	f.graphMergeFile = flag.String("graph-merge-file", "",
		"с --graph-merge: файл разбора (verdicts.tsv); без него — показать уже склеенное")
	f.graphMergeLevel = flag.String("graph-merge-level", "strict",
		"с --graph-merge: строгость отбора — strict, alias, vector, mixed, mutual (взаимный синоним и близость ≥ 0.70), soft, all-yes")
	f.graphMergeMinSame = flag.Float64("graph-merge-min-cos-same", 0,
		"с --graph-merge: отдельный порог близости для пар внутри одного языка (0 — не применять)")
	f.graphMergeDrop = flag.Bool("graph-merge-drop", false,
		"с --graph-merge: снять все склейки, вернув граф в прежний вид; журнал уходит в копию merges.jsonl.bak-<время>,\n"+
			"нужен ответ ДА (в скрипте — --kb-yes); с --graph-merge-dry или --kb-dry-run — только показать")
	f.graphBook = flag.String("graph-book", "",
		"показать вклад книги в граф: --graph-book books --graph-book-name <часть имени>")
	f.graphDocsFile = flag.String("graph-docs-file", "",
		"с --graph-build и --graph-pending: файл отбора книг — в строке номер книги или часть имени (без учёта регистра)")
	f.graphPending = flag.String("graph-pending", "",
		"напечатать одно число — сколько кусков сборка ещё возьмёт: --graph-pending books [--graph-folder … | --graph-book-name … | --graph-docs-file …]")
	f.graphBookName = flag.String("graph-book-name", "",
		"с --graph-book, --graph-drop-book и --graph-build: часть имени или пути книги")
	f.graphGroupsBuild = flag.String("graph-groups-build", "",
		"собрать группы понятий: --graph-groups-build books --from merges|resolve|both")
	f.graphGroupsFrom = flag.String("from", "both",
		"с --graph-groups-build: источник — merges (склейки), resolve (вычислить), both")
	f.graphGroupsMinCos = flag.Float64("graph-groups-min-cos", 0,
		"с --graph-groups-build --from resolve: порог близости пар (0 — 0.90)")
	f.graphGroupsMutual = flag.Float64("graph-groups-min-cos-mutual", 0,
		"с --graph-groups-build --from resolve: порог для взаимных синонимов (0 — 0.70)")
	f.graphDropBook = flag.String("graph-drop-book", "",
		"скрыть вклад книги из графа: --graph-drop-book books --graph-book-name <часть имени> --apply")
	f.graphRestoreBook = flag.Bool("graph-restore-book", false,
		"с --graph-drop-book: наоборот, вернуть ранее скрытую книгу")
	f.graphDropApply = flag.Bool("apply", false,
		"с --graph-drop-book: применить (без него — сухой прогон)")
	f.graphCompact = flag.String("graph-compact", "",
		"уплотнить реестр понятий графа: --graph-compact books")
	f.graphCompactCheck = flag.Bool("graph-compact-check", false,
		"с --graph-compact: только сличить словари и рассказать, ничего не подменяя")
	f.graphCompactDropDead = flag.Bool("graph-compact-drop-dead", false,
		"с --graph-compact: выбросить из реестра мёртвые понятия — без упоминаний, связей и склеек (после чистки или отброшенных книг); прежний файл сохраняется")
	f.graphCompactForce = flag.Bool("graph-compact-force", false,
		"с --graph-compact: подменить реестр даже при расхождении словарей")
	f.graphMergeDry = flag.Bool("graph-merge-dry", false,
		"с --graph-merge: только показать, что склеится, ничего не записывая")
	f.graphResolve = flag.String("graph-resolve", "",
		"показать двойников среди понятий графа, ничего не меняя: --graph-resolve books")
	f.graphResolveFull = flag.Bool("graph-resolve-full", false,
		"с --graph-resolve: перебрать все пары понятий, а не только связанные синонимом (минуты процессора)")
	f.graphResolveMinCos = flag.Float64("graph-resolve-min-cos", 0,
		"с --graph-resolve: ниже этой близости пара не показывается (0 — 0.90)")
	f.graphResolveMinCosMut = flag.Float64("graph-resolve-min-cos-mutual", 0,
		"с --graph-resolve: свой порог для пар со взаимным синонимом (0 — 0.70)")
	f.graphResolveCross = flag.Bool("graph-resolve-cross", false,
		"с --graph-resolve: только пары через границу алфавита")
	f.graphResolveNormKey = flag.Bool("graph-resolve-normkey", false,
		"с --graph-resolve: добавить пары с совпавшим ключом отбора — имя с точностью до регистра, разделителей, основы слова и порядка слов")
	f.graphResolveShow = flag.Int("graph-resolve-show", 0,
		"с --graph-resolve: сколько пар показать (0 — 40)")
	f.graphResolveOut = flag.String("graph-resolve-out", "",
		"с --graph-resolve: выписать все пары в файл TSV")
	f.graphEmbed = flag.String("graph-embed", "",
		"посчитать векторы понятий графа — смысловой вход: --graph-embed books")
	f.graphQueueDoubts = flag.String("graph-queue-doubts", "",
		"положить спорные вердикты разбора двойников в очередь человеку: --graph-queue-doubts books --graph-verdicts verdicts.tsv")
	f.graphVerdicts = flag.String("graph-verdicts", "", "с --graph-queue-doubts и --graph-review-apply: файл вердиктов (TSV)")
	f.graphReviewExport = flag.String("graph-review-export", "",
		"выгрузить очередь разбора пар (/graph review) в TSV с типами, весом и выдержками: --graph-review-export books > queue.tsv")
	f.graphReviewApply = flag.String("graph-review-apply", "",
		"записать решения по парам очереди разбора из TSV (id_a, id_b, вердикт, причина), автор — claude: --graph-review-apply books --graph-verdicts verdicts.tsv [--kb-dry-run]")
	f.graphEmbedEdges = flag.String("graph-embed-edges", "",
		"посчитать индекс троек — вход в граф по связи «X —тип→ Y»: --graph-embed-edges books (с --kb-dry-run — только сказать сколько)")
	f.graphEmbedStale = flag.String("graph-embed-stale", "",
		"пересчитать векторы понятий, чей текст изменился после счёта: --graph-embed-stale books (с --kb-dry-run — только сказать сколько)")
	f.graphEmbedFollow = flag.String("graph-embed-follow", "",
		"досчитывать векторы новых понятий по мере их появления: --graph-embed-follow books")
	f.graphEmbedNode = flag.String("graph-embed-node", "",
		"с --graph-embed-follow: отдельный сервер с эмбеддером, чтобы не занимать карту сборки")
	f.graphEmbedEvery = flag.String("graph-embed-every", "",
		"с --graph-embed-follow: срок между кругами (по умолчанию 10m)")
	f.graphEmbedLimit = flag.Int("graph-embed-limit", 0,
		"с --graph-embed-follow: сколько понятий считать за заход (0 — тысяча)")
	f.graphEmbedOnce = flag.Bool("graph-embed-once", false,
		"с --graph-embed-follow: один круг и выход")
	f.graphRecheck = flag.String("graph-recheck", "",
		"передоописать моделью извлечения самые рыхлые темы: --graph-recheck books")
	f.graphRecheckN = flag.Int("graph-recheck-count", 0,
		"с --graph-recheck: сколько тем пересмотреть (по умолчанию 50)")
	f.graphArchive = flag.String("graph-archive", "",
		"снять архив коллекции с графом в graph.archive_dir: --graph-archive books")
	f.graphArchives = flag.String("graph-archives", "",
		"перечислить архивы коллекции (all — всех): --graph-archives books")
	f.graphRestore = flag.String("graph-restore", "",
		"восстановить коллекцию с графом из архива, подменив нынешнюю: --graph-restore books-20260904-111305.tar.gz")
	f.graphRestoreYes = flag.Bool("graph-restore-yes", false,
		"с --graph-restore: не спрашивать подтверждения (для скриптов)")
	f.graphLinkNew = flag.Bool("graph-link-new", false,
		"с --graph-build: связывать новые имена с существующими понятиями по вектору и арбитру (опытный граф)")
	f.graphDoctor = flag.String("graph-doctor", "",
		"проверить граф и сказать, какими командами привести его в порядок: --graph-doctor books")
	f.graphRepartition = flag.String("graph-repartition-due", "",
		"сказать, пора ли пересчитывать разметку тем (доля понятий вне тем против порога), ничего не меняя: --graph-repartition-due books")
	f.graphFind = flag.String("graph-find", "", "искать по графу понятий: --graph-find \"как связаны X и Y\"")
	f.graphColl = flag.String("graph-collection", "", "с --graph-find: в какой коллекции искать")
	f.graphJSON = flag.Bool("graph-json", false, "с --graph-find: выдать разбираемый JSON")

	// ── Спросить модель из командной строки ──────────────────────────
	//
	// Ради замеров: числа отбора подбираются только прогоном, а прогон
	// должен идти без интерфейса и без временных скриптов вокруг него.
	f.askQ = flag.String("ask", "", "спросить модель и напечатать ответ: --ask \"вопрос\"")
	f.askStdin = flag.Bool("ask-stdin", false, "то же, что --ask, но вопрос читается со стандартного ввода")
	f.askFile = flag.String("questions", "", "файл с вопросами, по одному в строке — спросить каждый")
	f.askJSON = flag.Bool("json", false, "с --ask: строка JSON на ответ (вопрос, ответ, счётчики, настройки)")
	f.askRep = flag.Int("repeat", 0, "с --ask: повторить каждый вопрос N раз — видно разброс от сэмплирования")
	f.askMixK = flag.String("mix", "", "что подмешивать: off, graph, books, all (по умолчанию как в конфиге)")
	f.askShow = flag.Bool("show-mix", false, "с --ask: напечатать подмешанное вместе с ответом")
	f.askPin = flag.String("mix-pin", "",
		"с --ask и --mix books: подать модели эти куски ВМЕСТО найденных поиском, через запятую (books/53#144) — замер «потолка поиска»")
	f.askFull = flag.Bool("mix-full", false,
		"с --ask: подавать модели куски книг целиком, а не выдержкой вокруг совпадения (320 знаков)")
	f.askSenseSnip = flag.Bool("mix-sense-snippet", false,
		"с --ask: выдержку куска собирать из предложений, лучших по реранкеру, а не окном вокруг слов вопроса (замер Ч21)")
	f.askMixOnly = flag.Bool("mix-only", false,
		"с --ask и --mix: собрать подмес и НЕ спрашивать модель; с --json — ссылки на поданные куски (mix_refs) для замера выдачи")
	f.toolPerturb = flag.String("tool-perturb", "",
		"с --ask и --tools: файл JSON с другими описаниями и именами параметров инструментов — замер «держится ли выбор на формулировке» (этап 112, О19); только для замера")
	f.askLogprobs = flag.Bool("logprobs", false,
		"с --ask: попросить у сервера логарифмы вероятностей токенов; с --json — сводка по ответу (logprob_tokens, logprob_mean, logprob_min, logprob_low) для замера уверенности модели")
	f.askTools = flag.Bool("tools", false, "с --ask: разрешить модели инструменты (действия с подтверждением отклоняются)")
	f.askTemp = flag.Float64("temperature", -1, "с --ask: температура (по умолчанию 0 — ради повторяемости)")
	f.askSeed = flag.Int("seed", -1, "с --ask: зерно генератора — тот же ответ на тот же вопрос")
	f.askCtx = flag.String("num-ctx", "", "с --ask: окно контекста на запрос, например 32k")
	f.askThink = flag.String("think", "", "с --ask: рассуждения модели on, off, default или имя уровня (low, xhigh …)")
	f.askColl = flag.String("kb-use", "", "с --ask: коллекция базы знаний")

	// Служба знаний: тот же бинарь раздаёт собранную библиотеку по сети.
	f.serveAddr = flag.String("serve", "",
		"поднять службу знаний: --serve 127.0.0.1:8377; сетевой адрес (--serve 0.0.0.0:8377) —\n"+
			"только с ключом в OLLMCP_TOKEN, без него служба на таком адресе не стартует")
	f.serveMCP = flag.Bool("mcp", false, "с --serve: отдавать и протокол MCP на том же порту")

	// Числа отбора: те же, что в конфиге и в командах /graph tune, /kb tune.
	f.askSense = flag.Float64("graph-sense", -1, "вес уместности связи против подтверждённости книгами (0 — не пересортировывать)")
	f.askPool = flag.Int("graph-pool", 0, "во сколько раз шире показанного брать пул для пересортировки связей")
	f.askEntities = flag.Int("mix-entities", 0, "сколько понятий брать в карту, подмешиваемую к вопросу")
	f.askNeighbors = flag.Int("mix-neighbors", 0, "сколько связей показывать у каждого понятия карты")
	f.askTopK = flag.Int("kb-topk", 0, "сколько фрагментов книг возвращать")
	f.askPerBook = flag.Int("kb-max-per-book", 0, "не больше стольких фрагментов из одной книги")
	f.askMinCos = flag.Float64("kb-min-cosine", -1, "порог смысловой близости фрагмента")
	f.askSemW = flag.Float64("kb-semantic-weight", -1, "вес смысла против совпадения слов")

	f.mcpServers = flag.Bool("mcp-servers", false, "серверы MCP из конфига: имя, адрес, включён, сколько в tools и allow")
	f.mcpPing = flag.String("mcp-ping", "", "рукопожатие с сервером MCP: время, ревизия, имя и версия сервера: --mcp-ping <сервер>")
	f.mcpTools = flag.String("mcp-tools", "", "инструменты сервера MCP, как их увидит модель, и какие без вопроса: --mcp-tools <сервер>")
	f.mcpCall = flag.String("mcp-call", "",
		"один вызов инструмента сервера MCP через те же права, что в интерфейсе:\n"+
			"--mcp-call <сервер> <инструмент> '{\"довод\":\"значение\"}'; «спросить» — отказ без --mcp-yes")
	f.mcpYes = flag.Bool("mcp-yes", false, "с --mcp-call: подтвердить вызов, которому правила велят спросить (запрет deny не снимает)")
	f.mcpRegistry = flag.Bool("mcp-registry", false, "весь набор инструментов модели, со сторонними серверами MCP, строкой JSON")
	f.kbRemoteCheck = flag.Bool("kb-remote-check", false,
		"проверить общую библиотеку (kb.server_url) без интерфейса: коллекции, книги, поиск, карта,\n"+
			"инструмент графа, MCP — со временем каждого шага: --kb-remote-check [вопрос]")
	f.kbSource = flag.String("kb-source", "",
		"откуда брать книги и граф при kb.server_url, как /kb source: auto — служба, при отказе свои файлы;\n"+
			"service — только служба; local — свои файлы и свой граф. Для интерфейса и --ask")
	flag.Usage = usage
	return f
}

// parseFlagsWith — то же самое на заданной командной строке; нужен проверкам,
// которые разбирают ключи, не трогая os.Args.
func parseFlagsWith(args []string) *cliFlags {
	f := parseFlagsNoParse()
	f.args, _ = parseArgs(flag.CommandLine, args)
	f.emptyValue = emptyValued(flag.CommandLine)
	return f
}

// dispatchCLI выполняет безголовую команду, если её попросили ключом.
// Возвращает true, когда команда была: интерфейс тогда не запускается.
// writingFlags — команды, которые СОЗДАЮТ или ПРАВЯТ содержимое коллекции
// и графа. Машине-читателю (general.role = "reader") они запрещены.
//
// Список перечисляет запрещённое, а не разрешённое, намеренно: новая команда
// чтения должна работать на читателе сразу, а новая команда записи — быть
// внесена сюда сознательно. Тест TestEveryFlagClassified держит каждый ключ
// в одном из трёх списков — пишет, читает, уточняет: --kb-hash и --kb-retitle
// правят паспорта книг, а сюда не попали, и до 07.10.2026 читатель мог ими
// писать в коллекцию.
//
// Что читателю ОСТАЁТСЯ: чат и поиск, `--graph-doctor`, `--kb-doctor`,
// `--kb-list`, `--graph-status`, `--graph-find`, `--graph-book`,
// `--graph-pending`, замеры входа, а главное — приём архивов с ведущей машины:
// `--graph-archive`, `--graph-restore` и `--kb-rebase`. Без них читатель
// не смог бы обновить у себя граф, ради которого всё и затевалось.
func writingFlags(f *cliFlags) map[string]func() bool {
	notEmpty := func(p *string) func() bool { return func() bool { return p != nil && *p != "" } }
	isSet := func(p *bool) func() bool { return func() bool { return p != nil && *p } }
	return map[string]func() bool{
		"--kb-index":              notEmpty(f.kbIndex),
		"--kb-sync":               notEmpty(f.kbSync),
		"--kb-reindex":            notEmpty(f.kbReindex),
		"--kb-refresh":            notEmpty(f.kbRefresh),
		"--kb-merge":              notEmpty(f.kbMerge),
		"--kb-embed":              notEmpty(f.kbEmbed),
		"--kb-years":              notEmpty(f.kbYears),
		"--kb-hash":               notEmpty(f.kbHash),
		"--kb-retitle":            notEmpty(f.kbRetitle),
		"--kb-reanalyze":          notEmpty(f.kbReanalyze),
		"--kb-flag-toc":           notEmpty(f.kbFlagTOC),
		"--graph-build":           notEmpty(f.graphBuild),
		"--graph-embed":           notEmpty(f.graphEmbed),
		"--graph-embed-stale":     notEmpty(f.graphEmbedStale),
		"--graph-embed-edges":     notEmpty(f.graphEmbedEdges),
		"--graph-embed-follow":    notEmpty(f.graphEmbedFollow),
		"--graph-communities":     notEmpty(f.graphComm),
		"--graph-drift":           notEmpty(f.graphDrift),
		"--graph-summaries":       notEmpty(f.graphSum),
		"--graph-recheck":         notEmpty(f.graphRecheck),
		"--graph-findings":        notEmpty(f.graphFindings),
		"--graph-merge":           notEmpty(f.graphMerge),
		"--graph-unmerge":         notEmpty(f.graphUnmerge),
		"--graph-queue-doubts":    notEmpty(f.graphQueueDoubts),
		"--graph-review-apply":    notEmpty(f.graphReviewApply),
		"--graph-compact":         notEmpty(f.graphCompact),
		"--graph-forget-chunks":   notEmpty(f.graphForgetChunks),
		"--graph-drop-dead-marks": notEmpty(f.graphDropDeadMarks),
		"--graph-deny-aliases":    notEmpty(f.graphDenyAliases),
		"--graph-rebase-books":    notEmpty(f.graphRebaseBooks),
		"--graph-record-books":    notEmpty(f.graphRecordBooks),
		"--graph-groups-build":    notEmpty(f.graphGroupsBuild),
		"--graph-drop-book":       notEmpty(f.graphDropBook),
		"--graph-link-new":        isSet(f.graphLinkNew),
		"--graph-resolve":         notEmpty(f.graphResolve),
		"--graph-tune":            notEmpty(f.graphTune),
		"--graph-bench":           notEmpty(f.graphBench),
		"--graph-forget-toc":      notEmpty(f.graphForgetTOC),
	}
}

// Что команда умеет сверх простого запуска.
const (
	// cmdDry — понимает --kb-dry-run: показывает, что сделала бы, и ничего
	// не меняет.
	cmdDry = 1 << iota
	// cmdArgs — берёт значения после ключей: пути книг или «-- ключи»
	// подкоманды.
	cmdArgs
)

// cliCommand — команда командной строки: ключ, который её вызывает, и что
// о ней надо знать до запуска.
type cliCommand struct {
	name string      // ключ, как его пишут: "--kb-index"
	on   func() bool // запрошена ли команда в этом запуске
	can  int         // cmdDry, cmdArgs
	// ownDry — свой ключ сухого прогона у команды, которая --kb-dry-run
	// не понимает: его называет отказ, чтобы человеку не искать.
	ownDry string
}

// commands — все команды командной строки, по строке на ключ.
//
// Таблица — единственное место, где сказано, какая команда понимает
// --kb-dry-run. Ключ общий, и до 07.10.2026 его понимание держалось на памяти:
// команды, которым его не передали, пропускали его молча. --graph-merge
// с --kb-dry-run склеивал по-настоящему, --kb-reindex перечитывал книги —
// тот же путь, которым 29.08.2026 «сухая» синхронизация доиндексировала
// 49 книг (kbdry_test.go). Новая команда без строки здесь сухого прогона
// не получит: сочетание с ним будет отказом, а не работой.
//
// Порядок — как в dispatchCLI, плюс команды, которые выполняет сам run.
func commands(f *cliFlags) []cliCommand {
	str := func(p *string) func() bool { return func() bool { return *p != "" } }
	on := func(p *bool) func() bool { return func() bool { return *p } }
	return []cliCommand{
		{name: "--version", on: on(f.showVer)},
		{name: "--init-config", on: on(f.initConfig)},
		{name: "--kb-list", on: on(f.kbList)},
		{name: "--kb-doctor", on: str(f.kbDoctor)},
		{name: "--kb-index", on: str(f.kbIndex), can: cmdDry | cmdArgs},
		{name: "--kb-sync", on: str(f.kbSync), can: cmdDry},
		{name: "--kb-reindex", on: str(f.kbReindex), can: cmdArgs},
		{name: "--kb-hash", on: str(f.kbHash)},
		{name: "--kb-years", on: str(f.kbYears)},
		{name: "--kb-reanalyze", on: str(f.kbReanalyze), can: cmdDry},
		{name: "--kb-flag-toc", on: str(f.kbFlagTOC), can: cmdDry},
		{name: "--kb-merge", on: str(f.kbMerge), can: cmdDry},
		{name: "--kb-rebase", on: str(f.kbRebase), can: cmdDry},
		{name: "--kb-refresh", on: str(f.kbRefresh), can: cmdDry},
		{name: "--kb-retitle", on: str(f.kbRetitle), can: cmdDry},
		{name: "--kb-embed", on: str(f.kbEmbed), can: cmdDry},
		{name: "--graph-build", on: str(f.graphBuild)},
		{name: "--graph-pending", on: str(f.graphPending)},
		{name: "--nodes", on: on(f.nodes)},
		{name: "--role-servers", on: on(f.roleServers)},
		{name: "--model-info", on: on(f.modelInfo)},
		{name: "--role-check", on: str(f.roleCheck)},
		{name: "--use-graph-server", on: str(f.useGraphServer)},
		{name: "--use-embed-server", on: str(f.useEmbedServer)},
		{name: "--use-chat-server", on: str(f.useChatServer)},
		{name: "--graph-doctor", on: str(f.graphDoctor)},
		{name: "--graph-repartition-due", on: str(f.graphRepartition)},
		{name: "--graph-rebase-books", on: str(f.graphRebaseBooks), can: cmdDry},
		{name: "--graph-record-books", on: str(f.graphRecordBooks)},
		{name: "--graph-unmerge", on: str(f.graphUnmerge), can: cmdDry},
		{name: "--graph-deny-aliases", on: str(f.graphDenyAliases), can: cmdDry},
		{name: "--graph-drop-dead-marks", on: str(f.graphDropDeadMarks), can: cmdDry},
		{name: "--graph-forget-chunks", on: str(f.graphForgetChunks), can: cmdDry},
		{name: "--graph-forget-toc", on: str(f.graphForgetTOC), can: cmdDry},
		{name: "--graph-archive", on: str(f.graphArchive)},
		{name: "--graph-archives", on: str(f.graphArchives)},
		{name: "--graph-restore", on: str(f.graphRestore)},
		{name: "--graph-find", on: str(f.graphFind)},
		{name: "--graph-summaries", on: str(f.graphSum)},
		{name: "--kb-eval-gen", on: str(f.kbEvalGen)},
		{name: "--kb-sample", on: str(f.kbSample)},
		{name: "--kb-eval", on: str(f.kbEval)},
		{name: "--graph-findings", on: str(f.graphFindings), ownDry: "--graph-findings-dry"},
		{name: "--graph-bench", on: str(f.graphBench)},
		{name: "--graph-tune", on: str(f.graphTune)},
		{name: "--graph-drift", on: str(f.graphDrift)},
		{name: "--graph-entry-eval", on: str(f.graphEntryEval)},
		{name: "--graph-book", on: str(f.graphBook)},
		{name: "--graph-groups-build", on: str(f.graphGroupsBuild)},
		{name: "--graph-drop-book", on: str(f.graphDropBook), ownDry: "запуск без --apply"},
		{name: "--graph-compact", on: str(f.graphCompact), ownDry: "--graph-compact-check"},
		// Склейка понимает и свой --graph-merge-dry: см. cliFlags.mergeDry.
		{name: "--graph-merge", on: str(f.graphMerge), can: cmdDry},
		{name: "--graph-resolve", on: str(f.graphResolve)},
		{name: "--graph-queue-doubts", on: str(f.graphQueueDoubts)},
		{name: "--graph-review-export", on: str(f.graphReviewExport)},
		{name: "--graph-review-apply", on: str(f.graphReviewApply), can: cmdDry},
		{name: "--graph-embed-stale", on: str(f.graphEmbedStale), can: cmdDry},
		{name: "--graph-embed-edges", on: str(f.graphEmbedEdges), can: cmdDry},
		{name: "--graph-embed", on: str(f.graphEmbed)},
		{name: "--graph-embed-follow", on: str(f.graphEmbedFollow)},
		{name: "--graph-recheck", on: str(f.graphRecheck)},
		{name: "--graph-communities", on: str(f.graphComm)},
		{name: "--graph-stats", on: str(f.graphStats), can: cmdArgs},
		{name: "--doc-probe", on: str(f.docProbe), can: cmdArgs},
		{name: "--scan-redact", on: str(f.scanRedact), can: cmdArgs},
		{name: "--census", on: str(f.census), can: cmdArgs},
		{name: "--probes", on: str(f.probes), can: cmdArgs},
		{name: "--graph-status", on: str(f.graphStatus)},
		{name: "--scan-redact-llm", on: str(f.scanRedactLLM), can: cmdArgs},
		{name: "--ask", on: str(f.askQ)},
		{name: "--ask-stdin", on: on(f.askStdin)},
		{name: "--questions", on: str(f.askFile)},
		{name: "--serve", on: str(f.serveAddr)},
		// Серверы MCP и общая библиотека (этап 121): выполняет сам run.
		{name: "--mcp-servers", on: on(f.mcpServers)},
		{name: "--mcp-ping", on: str(f.mcpPing)},
		{name: "--mcp-tools", on: str(f.mcpTools)},
		{name: "--mcp-call", on: str(f.mcpCall), can: cmdArgs},
		{name: "--mcp-registry", on: on(f.mcpRegistry)},
		{name: "--kb-remote-check", on: on(f.kbRemoteCheck), can: cmdArgs},
	}
}

// requested — команды, запрошенные в этом запуске, по порядку таблицы.
func requested(f *cliFlags) []cliCommand {
	var out []cliCommand
	for _, c := range commands(f) {
		if c.on() {
			out = append(out, c)
		}
	}
	return out
}

// dryRunCommands — ключи команд, которые понимают --kb-dry-run.
func dryRunCommands() []string {
	var out []string
	for _, c := range commands(&cliFlags{}) {
		if c.can&cmdDry != 0 {
			out = append(out, c.name)
		}
	}
	return out
}

// dryRunHelp — описание ключа сухого прогона. Список команд берётся
// из таблицы, а не пишется руками: описание — обещание пользователю,
// и разойтись с тем, что команды делают на деле, оно не должно.
func dryRunHelp() string {
	return "только показать, что будет сделано, ничего не меняя; понимают: " +
		strings.Join(dryRunCommands(), ", ")
}

// checkCommandLine проверяет командную строку целиком до запуска: всё, что
// раньше молча пропускалось, теперь — отказ с объяснением.
func checkCommandLine(f *cliFlags) error {
	if err := checkEmptyValues(f); err != nil {
		return err
	}
	if err := checkOneCommand(f); err != nil {
		return err
	}
	if err := checkArgs(f); err != nil {
		return err
	}
	if err := checkMCPYes(f); err != nil {
		return err
	}
	if err := checkKBSource(f); err != nil {
		return err
	}
	if err := checkUseForce(f); err != nil {
		return err
	}
	return checkDryRun(f)
}

// checkUseForce — --use-force (этап 123) записывает выбор сервера мимо
// проверки модели; без --use-*-server ему нечего записывать, и молча
// пропущенный ключ выглядел бы выполненным (как --mcp-yes).
func checkUseForce(f *cliFlags) error {
	if *f.useForce && *f.useGraphServer == "" && *f.useEmbedServer == "" && *f.useChatServer == "" {
		return errors.New("--use-force действует только с --use-graph-server, --use-embed-server " +
			"или --use-chat-server: он записывает выбор сервера, не прошедший проверку; без них ему нечего записывать")
	}
	return nil
}

// checkEmptyValues — команда с пустым значением ключа (аудит 23.10.2026):
// `--mcp-ping=` не называл сервер, команда не считалась запрошенной,
// и запуск без единого слова уходил в интерфейс. Так у любой команды
// таблицы, которая берёт значение, поэтому проверка по таблице, а не по ключу.
func checkEmptyValues(f *cliFlags) error {
	for _, c := range commands(f) {
		if f.emptyValue[strings.TrimPrefix(c.name, "--")] {
			return fmt.Errorf("ключ %s задан с пустым значением — команда не выполнилась бы, а запуск ушёл бы в интерфейс.\n"+
				"  Значение пишется сразу за ключом: %s <значение> или %s=<значение>", c.name, c.name, c.name)
		}
	}
	return nil
}

// checkMCPYes — --mcp-yes подтверждает только вызов --mcp-call (аудит
// 23.10.2026): с другой командой и без команды он пропускался молча, и человек
// думал, что подтвердил то, чего не было. Как --kb-dry-run у команды, которая
// его не понимает (checkDryRun).
func checkMCPYes(f *cliFlags) error {
	if *f.mcpYes && *f.mcpCall == "" {
		return errors.New("--mcp-yes действует только с --mcp-call: он подтверждает вызов инструмента, " +
			"которому правила велят спросить; с другой командой и без команды ему нечего подтверждать")
	}
	return nil
}

// checkKBSource — --kb-source (этап 121, Д3) ставит положение /kb source
// интерфейсу и --ask; прочие команды библиотеку через службу не берут, и молча
// пропущенный ключ выглядел бы выполненным (как --mcp-yes).
//
// У --serve положение решает правило (serveSource): работающая служба по
// kb.server_url — отказ, молчащая — свои файлы. Выбирать нечего, а явный
// local отказ не снимает (решение владельца 31.10.2026).
func checkKBSource(f *cliFlags) error {
	if *f.kbSource == "" {
		return nil
	}
	if _, err := kb.ParseSourceMode(*f.kbSource); err != nil {
		return fmt.Errorf("--kb-source: %w", err)
	}
	for _, c := range requested(f) {
		switch c.name {
		case "--ask", "--ask-stdin", "--questions":
		case "--serve":
			return errors.New("--kb-source с --serve не задаётся: при kb.server_url служба решает сама — " +
				"работающая служба по адресу означает отказ (граф не держится в памяти дважды), " +
				"молчащая — работу по своим файлам")
		default:
			return fmt.Errorf("--kb-source действует в интерфейсе и с --ask; %s его не берёт", c.name)
		}
	}
	return nil
}

// applyKBSource ставит положение из --kb-source: у --ask команды /kb source
// нет, а интерфейсу так задаётся положение с запуска. Без службы
// положение всегда local, и «только служба» — отказ: искать было бы негде.
func applyKBSource(value string, library kb.Library, sw *kb.SourceSwitch) error {
	if value == "" {
		return nil
	}
	mode, err := kb.ParseSourceMode(value)
	if err != nil {
		return fmt.Errorf("--kb-source: %w", err)
	}
	switch {
	case library != nil:
		sw.Set(mode)
	case mode == kb.SourceService:
		return errors.New("--kb-source service: kb.server_url не задан — службы нет, искать негде")
	}
	return nil
}

// serveSource решает, по чему служить --serve при заданном kb.server_url
// (этап 121, Д2, решение владельца 31.10.2026).
//
// Служба по адресу отвечает — отказ: она уже держит граф, и вторая служба
// держала бы его в памяти дважды. Любой ответ, кроме «не достучался»
// (kb.ErrUnreachable), — ключ не подошёл, очередь полна — тоже значит, что
// служба жива. Не отвечает — служим по своим файлам: положение local, служба
// не спрашивается, и петли «служба сама в себя» на том же адресе нет.
func serveSource(library kb.Library, url string, sw *kb.SourceSwitch, warn io.Writer) error {
	if library == nil {
		return nil
	}
	_, err := library.Names()
	if err == nil || !errors.Is(err, kb.ErrUnreachable) {
		why := ""
		if err != nil {
			why = " (ответила: " + err.Error() + ")"
		}
		return fmt.Errorf("по kb.server_url (%s) уже работает служба библиотеки%s — используйте её (ollmcp): "+
			"вторая служба держала бы граф в памяти дважды. Служить по своим файлам — уберите kb.server_url "+
			"из файла настроек", url, why)
	}
	sw.Set(kb.SourceLocal)
	fmt.Fprintf(warn, "ollchat --serve: служба по kb.server_url (%s) не отвечает — служу по своим файлам\n", url)
	return nil
}

// checkArgs — значения после ключей берут только команды, которым они нужны:
// пути книг у --kb-index и --kb-reindex, «-- ключи» у подкоманд.
//
// Остальным лишнее значение — почти всегда ошибка в строке, и глотать его
// молча нельзя: `--tools off` включал инструменты (переключатель значения
// не берёт, «off» уходило в никуда), а `--ask как связаны X и Y` без кавычек
// спрашивал одно слово «как».
func checkArgs(f *cliFlags) error {
	if len(f.args) == 0 {
		return nil
	}
	cmds := requested(f)
	if len(cmds) == 1 && cmds[0].can&cmdArgs != 0 {
		return nil
	}
	who := "запуск без команды их не берёт"
	if len(cmds) == 1 {
		who = cmds[0].name + " их не берёт"
	}
	return fmt.Errorf("лишние значения в командной строке: %q — %s.\n"+
		"  Значение ключа пишется сразу за ним, с пробелами — в кавычках: --ask \"как связаны X и Y\".\n"+
		"  Ключ-переключатель значения не берёт: --tools включает, --tools=false выключает.",
		f.args, who)
}

// checkOneCommand — за один запуск выполняется одна команда.
//
// dispatchCLI выполняет первую совпавшую ветку, и вторая команда той же строки
// пропускалась без единого слова: --kb-list --graph-build books печатал список,
// а сборка не начиналась. То же внутри --ask: файл --questions молча побеждал
// вопрос из --ask.
func checkOneCommand(f *cliFlags) error {
	cmds := requested(f)
	if len(cmds) < 2 {
		return nil
	}
	names := make([]string, len(cmds))
	for i, c := range cmds {
		names[i] = c.name
	}
	return fmt.Errorf("за один запуск выполняется одна команда, а запрошено несколько: %s",
		strings.Join(names, ", "))
}

// checkDryRun отвергает --kb-dry-run у команды, которая его не понимает:
// она выполнилась бы по-настоящему, хотя человек просил только показать.
func checkDryRun(f *cliFlags) error {
	if !*f.kbDry {
		return nil
	}
	list := strings.Join(dryRunCommands(), ", ")
	cmds := requested(f)
	if len(cmds) == 0 {
		return fmt.Errorf("--kb-dry-run без команды ничего не значит.\n  Сухой прогон понимают: %s", list)
	}
	for _, c := range cmds {
		if c.can&cmdDry != 0 {
			continue
		}
		msg := "команда " + c.name + " сухого прогона не умеет: с --kb-dry-run она выполнилась бы по-настоящему"
		if c.ownDry != "" {
			msg += ".\n  Показать, ничего не меняя, у неё можно иначе: " + c.ownDry
		}
		return fmt.Errorf("%s.\n  --kb-dry-run понимают: %s", msg, list)
	}
	return nil
}

// mergeDry — сухой ли прогон у --graph-merge. У склейки свой ключ
// --graph-merge-dry, но и общий --kb-dry-run обязан действовать: иначе
// «покажи, что склеится» с общим ключом склеивало бы по-настоящему.
func (f *cliFlags) mergeDry() bool { return *f.graphMergeDry || *f.kbDry }

// readerRefusal — какая из запрещённых команд запрошена; пусто — ни одной.
// Имена перебираются по порядку, чтобы сообщение не плясало от запуска к запуску.
func readerRefusal(f *cliFlags) string {
	w := writingFlags(f)
	names := make([]string, 0, len(w))
	for name := range w {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if w[name]() {
			return name
		}
	}
	return ""
}

func dispatchCLI(cfg *config.Config, f *cliFlags) (bool, error) {
	// Машина-читатель: библиотеку и граф пишет другая машина.
	if cfg.ReadOnlyMachine() {
		if name := readerRefusal(f); name != "" {
			return true, fmt.Errorf("%s: эта машина объявлена читателем (general.role = %q в %s).\n"+
				"  Коллекцию и граф пишет одна машина — у графа нет слияния, и два собранных порознь склеить нечем.\n"+
				"  Читателю доступны: чат и поиск, --graph-doctor, --kb-doctor, --kb-list, --graph-status,\n"+
				"  и приём свежего графа: --graph-restore <архив> и --kb-rebase <коллекция>.\n"+
				"  Если эта машина и должна собирать — поменяйте general.role на %q осознанно.",
				name, config.RoleReader, cfg.Path, config.RoleBuilder)
		}
	}
	switch {
	case *f.kbList:
		return true, kmaint.List(os.Stdout, cfg)
	case *f.kbDoctor != "":
		return true, kmaint.Doctor(os.Stdout, cfg, *f.kbDoctor, *f.kbQuick)
	case *f.kbIndex != "":
		return true, kmaint.Index(os.Stdout, cfg, *f.kbIndex, f.args, false, *f.kbDry, *f.kbKeepThin)
	case *f.kbSync != "":
		return true, kmaint.Index(os.Stdout, cfg, *f.kbSync, nil, true, *f.kbDry, *f.kbKeepThin)
	case *f.kbReindex != "":
		return true, kmaint.Reindex(os.Stdout, cfg, *f.kbReindex, f.args)
	case *f.kbHash != "":
		return true, kmaint.Hashes(os.Stdout, cfg, *f.kbHash, *f.kbRecnt)
	case *f.kbYears != "":
		return true, kmaint.Years(os.Stdout, cfg, *f.kbYears, *f.kbRecnt)
	case *f.kbReanalyze != "":
		return true, kmaint.Reanalyze(os.Stdout, cfg, *f.kbReanalyze, *f.kbDry)
	case *f.kbFlagTOC != "":
		return true, kmaint.FlagTOC(os.Stdout, cfg, *f.kbFlagTOC, *f.kbDry)
	case *f.kbMerge != "":
		return true, kmaint.Merge(os.Stdout, cfg, *f.kbMerge, *f.kbMergeF, *f.kbYes, *f.kbDry)
	case *f.kbRebase != "":
		if strings.TrimSpace(*f.kbRebaseTo) == "" {
			return true, fmt.Errorf("укажите новый корень: --kb-rebase-to /новый/путь")
		}
		return true, kmaint.Rebase(os.Stdout, cfg, *f.kbRebase, *f.kbRebaseFrom, *f.kbRebaseTo, *f.kbDry)
	case *f.kbRefresh != "":
		return true, kmaint.Refresh(os.Stdout, cfg, *f.kbRefresh, *f.kbDry)
	case *f.kbRetitle != "":
		return true, kmaint.Retitle(os.Stdout, cfg, *f.kbRetitle, *f.kbDry)
	case *f.kbEmbed != "":
		return true, kmaint.Embed(os.Stdout, cfg, *f.kbEmbed, kmaint.EmbedRun{Dry: *f.kbDry, Recount: *f.kbRecnt, Plain: *f.kbEmbedPlain})
	case *f.graphBuild != "":
		return true, gmaint.Build(os.Stdout, cfg, *f.graphBuild, gmaint.BuildRun{
			Folder: *f.graphFolder, Book: *f.graphBookName, DocsFile: *f.graphDocsFile,
			Limit: *f.graphLimit, Workers: *f.graphWorkers,
			AllowModelChange: *f.graphNewModel, AllowPromptChange: *f.graphNewPrompt,
			RedoEmpty: *f.graphRedoEmpty, LinkNew: *f.graphLinkNew, IgnoreBusy: *f.graphIgnoreBusy,
			LogPath: *f.graphLog, Kind: *f.graphKind, Note: *f.graphNote,
		})
	case *f.graphPending != "":
		return true, gmaint.Pending(os.Stdout, cfg, *f.graphPending, *f.graphFolder, *f.graphBookName, *f.graphDocsFile)
	case *f.nodes:
		return true, gmaint.Nodes(os.Stdout, cfg)
	case *f.roleServers:
		return true, printRoleServers(os.Stdout, cfg)
	case *f.roleCheck != "":
		return true, checkRoleModel(os.Stdout, os.Stderr, cfg, *f.roleCheck)
	case *f.useGraphServer != "":
		return true, useRoleServer(os.Stdout, os.Stderr, cfg, roleserver.Graph, *f.useGraphServer, *f.useForce)
	case *f.useEmbedServer != "":
		return true, useRoleServer(os.Stdout, os.Stderr, cfg, roleserver.Embed, *f.useEmbedServer, *f.useForce)
	case *f.useChatServer != "":
		return true, useRoleServer(os.Stdout, os.Stderr, cfg, roleserver.Chat, *f.useChatServer, *f.useForce)
	case *f.graphDoctor != "":
		return true, gmaint.Doctor(os.Stdout, cfg, *f.graphDoctor)
	case *f.graphRepartition != "":
		return true, gmaint.Repartition(os.Stdout, cfg, *f.graphRepartition)
	case *f.graphRebaseBooks != "":
		return true, gmaint.RebaseBooks(os.Stdout, cfg, *f.graphRebaseBooks, false, *f.kbDry)
	case *f.graphRecordBooks != "":
		return true, gmaint.RebaseBooks(os.Stdout, cfg, *f.graphRecordBooks, true, false)
	case *f.graphUnmerge != "":
		if *f.graphUnmergeFile == "" {
			return true, fmt.Errorf("--graph-unmerge требует список: --graph-unmerge-file <файл>")
		}
		return true, gmaint.Unmerge(os.Stdout, cfg, *f.graphUnmerge, *f.graphUnmergeFile, *f.graphUnmergeWhy, *f.kbDry)
	case *f.graphDenyAliases != "":
		if *f.graphDenyFile == "" {
			return true, fmt.Errorf("--graph-deny-aliases требует список: --graph-deny-file <файл>")
		}
		return true, gmaint.DenyAliases(os.Stdout, cfg, *f.graphDenyAliases, *f.graphDenyFile, *f.kbDry)
	case *f.graphDropDeadMarks != "":
		return true, gmaint.DropDeadMarks(os.Stdout, cfg, *f.graphDropDeadMarks, *f.kbDry)
	case *f.graphForgetChunks != "":
		if *f.graphForgetFile == "" {
			return true, fmt.Errorf("--graph-forget-chunks требует список кусков: --graph-forget-file <файл>")
		}
		return true, gmaint.ForgetList(os.Stdout, cfg, *f.graphForgetChunks, *f.graphForgetFile, *f.graphForgetSkip, *f.kbDry)
	case *f.graphForgetTOC != "":
		return true, gmaint.ForgetTOC(os.Stdout, cfg, *f.graphForgetTOC, *f.kbDry)
	case *f.graphArchive != "":
		return true, gmaint.Archive(os.Stdout, cfg, *f.graphArchive)
	case *f.graphArchives != "":
		return true, gmaint.Archives(os.Stdout, cfg, *f.graphArchives)
	case *f.graphRestore != "":
		return true, gmaint.Restore(os.Stdout, cfg, *f.graphRestore, *f.graphRestoreYes)
	case *f.graphFind != "":
		// Ключи отбора действуют и здесь: смотреть выдачу при разных числах
		// нужно ровно так же, как ответы.
		if *f.askSense >= 0 {
			cfg.Graph.NeighborSenseWeight = *f.askSense
		}
		if *f.askPool > 0 {
			cfg.Graph.NeighborPool = *f.askPool
		}
		return true, gmaint.Find(os.Stdout, cfg, *f.graphColl, *f.graphFind, *f.graphJSON)
	case *f.graphSum != "":
		return true, gmaint.Summaries(os.Stdout, cfg, *f.graphSum, *f.graphSumMin, *f.graphSumForce)
	case *f.kbEvalGen != "":
		coll := *f.kbEvalColl
		if coll == "" {
			coll = cfg.KB.Default
		}
		if *f.kbEvalGenDistract != "" {
			return true, kmaint.EvalGenDistract(os.Stdout, cfg, coll, *f.kbEvalGenDistract, *f.kbEvalGen, cfg.Graph.SummaryWorkers)
		}
		return true, kmaint.EvalGen(os.Stdout, cfg, coll, *f.kbEvalGen, *f.kbEvalGenN, *f.kbSeed, cfg.Graph.SummaryWorkers,
			*f.kbEvalGenMust, *f.kbEvalGenCode)
	case *f.kbSample != "":
		return true, kmaint.Sample(os.Stdout, cfg, *f.kbSample, *f.kbEvalGenN, *f.kbSeed)
	case *f.kbGround != "":
		if *f.kbGroundRefs == "" {
			return true, fmt.Errorf("--kb-ground: нужен --kb-ground-refs — файл подмесов (какие куски поданы модели)")
		}
		coll := *f.kbEvalColl
		if coll == "" {
			coll = cfg.KB.Default
		}
		return true, kmaint.Ground(os.Stdout, cfg, coll, *f.kbGround, *f.kbGroundRefs, *f.kbEvalOut)
	case *f.kbEval != "":
		coll := *f.kbEvalColl
		if coll == "" {
			coll = cfg.KB.Default
		}
		kbembed.SkipDiskCache = *f.kbEvalFresh
		if *f.kbEvalGraphMerge != "" {
			ks, err := gmaint.ParseMergeKs(*f.kbEvalGraphMerge)
			if err != nil {
				return true, err
			}
			return true, gmaint.MergeEval(os.Stdout, cfg, *f.kbEval, gmaint.MergeEvalOpts{
				Collection: coll, Ks: ks, Out: *f.kbEvalOut})
		}
		return true, kmaint.Eval(os.Stdout, cfg, coll, *f.kbEval, *f.kbEvalK, *f.kbEvalWeight, *f.kbEvalRRFK, *f.kbEvalTable,
			*f.kbEvalOnly, *f.kbEvalRerank, *f.kbEvalCands, *f.kbEvalSnippet, *f.kbEvalExpand, *f.kbEvalWide, *f.kbEvalDedupe, *f.kbEvalKeepAdj,
			*f.kbEvalOut, *f.kbEvalBooks, *f.kbEvalPRF, *f.kbEvalTranslate,
			*f.kbEvalTranslateW, *f.kbEvalPart, *f.kbEvalWindow, *f.kbEvalWindowSelf)
	case *f.graphFindings != "":
		return true, gmaint.Findings(os.Stdout, cfg, *f.graphFindings, *f.graphFindingsRating,
			*f.graphFindingsMembers, *f.graphFindingsRedo, *f.graphFindingsDry)
	case *f.graphBench != "":
		models := *f.graphBenchModels
		if models == "" {
			models = cfg.Graph.Model + "," + cfg.Graph.SummaryModel
		}
		return true, gmaint.Bench(os.Stdout, cfg, *f.graphBench, models, *f.graphFolder,
			*f.graphLimit, *f.graphWorkers, *f.graphBenchKeep)
	case *f.graphTune != "":
		return true, gmaint.Tune(os.Stdout, cfg, *f.graphTune, *f.graphTuneList,
			*f.graphTuneBetas, *f.graphTuneShow)
	case *f.graphDrift != "":
		return true, gmaint.Drift(os.Stdout, cfg, *f.graphDrift, *f.graphDriftSim, *f.graphDriftShow)
	case *f.graphEntryEval != "":
		return true, gmaint.EntryEval(os.Stdout, cfg, *f.graphEntryEval, gmaint.EntryEvalOpts{
			Collection: *f.graphEntryColl, Limit: *f.graphEntryLimit, Show: *f.graphEntryShow,
			Entities: *f.graphEntryEnts})

	case *f.graphBook != "":
		return true, gmaint.Book(os.Stdout, cfg, *f.graphBook, *f.graphBookName)

	case *f.graphGroupsBuild != "":
		return true, gmaint.GroupsBuild(os.Stdout, cfg, *f.graphGroupsBuild, *f.graphGroupsFrom,
			*f.graphGroupsMinCos, *f.graphGroupsMutual)

	case *f.graphDropBook != "":
		return true, gmaint.DropBook(os.Stdout, cfg, *f.graphDropBook, *f.graphBookName, gmaint.DropRun{Restore: *f.graphRestoreBook, Apply: *f.graphDropApply})

	case *f.graphCompact != "":
		return true, gmaint.Compact(os.Stdout, cfg, *f.graphCompact, *f.graphCompactCheck, *f.graphCompactForce, *f.graphCompactDropDead)

	case *f.graphMerge != "":
		return true, gmaint.Merge(os.Stdout, cfg, *f.graphMerge, *f.graphMergeFile, *f.graphMergeLevel,
			*f.graphMergeMinSame, *f.graphMergeDrop, f.mergeDry(), *f.kbYes)
	case *f.graphResolve != "":
		return true, gmaint.Resolve(os.Stdout, cfg, *f.graphResolve, *f.graphResolveMinCos, *f.graphResolveMinCosMut, *f.graphResolveFull,
			*f.graphResolveCross, *f.graphResolveNormKey, *f.graphResolveShow, *f.graphResolveOut)
	case *f.graphQueueDoubts != "":
		if *f.graphVerdicts == "" {
			return true, fmt.Errorf("--graph-queue-doubts требует --graph-verdicts <файл.tsv>")
		}
		return true, gmaint.QueueDoubts(os.Stdout, cfg, *f.graphQueueDoubts, *f.graphVerdicts)
	case *f.graphReviewExport != "":
		return true, gmaint.ReviewExport(os.Stdout, cfg, *f.graphReviewExport)
	case *f.graphReviewApply != "":
		if *f.graphVerdicts == "" {
			return true, fmt.Errorf("--graph-review-apply требует --graph-verdicts <файл.tsv>")
		}
		return true, gmaint.ReviewApply(os.Stdout, cfg, *f.graphReviewApply, *f.graphVerdicts, *f.kbDry)
	case *f.graphEmbedStale != "":
		return true, gmaint.EmbedStale(os.Stdout, cfg, *f.graphEmbedStale, *f.kbDry)
	case *f.graphEmbedEdges != "":
		return true, gmaint.EmbedEdges(os.Stdout, cfg, *f.graphEmbedEdges, *f.kbDry)
	case *f.graphEmbed != "":
		return true, gmaint.Embed(os.Stdout, cfg, *f.graphEmbed, *f.graphEmbedRecount)
	case *f.graphEmbedFollow != "":
		every, err := parseEvery(*f.graphEmbedEvery)
		if err != nil {
			return true, err
		}
		return true, gmaint.EmbedFollow(os.Stdout, cfg, *f.graphEmbedFollow, gmaint.EmbedFollowOpts{
			Node:  *f.graphEmbedNode,
			Every: every,
			Limit: *f.graphEmbedLimit,
			Once:  *f.graphEmbedOnce,
		})
	case *f.graphRecheck != "":
		return true, gmaint.Recheck(os.Stdout, cfg, *f.graphRecheck, *f.graphRecheckN, 0)
	case *f.graphComm != "":
		return true, gmaint.Communities(os.Stdout, cfg, *f.graphComm, *f.graphFreshComm, *f.graphCarrySim)
	case *f.graphStats != "":
		return true, gstats.Run(os.Stdout, cfg, *f.graphStats, f.args)
	case *f.docProbe != "":
		// Ни графа, ни коллекции: проба читает один файл, потому cfg не нужен.
		return true, docprobe.Run(os.Stdout, *f.docProbe, f.args)
	case *f.scanRedact != "":
		// Как и проба разбора, читает один файл: cfg не нужен.
		return true, redact.RunCLI(os.Stdout, os.Stderr, *f.scanRedact, f.args)
	case *f.census != "":
		return true, census.Run(os.Stdout, cfg, *f.census, f.args)
	case *f.probes != "":
		return true, probes.Run(os.Stdout, cfg, *f.probes, f.args)
	case *f.graphStatus != "":
		name := *f.graphStatus
		if name == "all" || name == "все" {
			name = ""
		}
		return true, gmaint.Status(os.Stdout, cfg, name, *f.graphFolder, *f.graphBooks)
	}
	return false, nil
}

// warnConfig печатает замечания к файлу настроек — неизвестные ключи.
//
// Печатается при каждом запуске и до всякой работы, в том числе до
// интерфейса: опечатка в имени ключа молча оставляет умолчание, и человек
// иначе так и не узнал бы, что его настройка ни на что не влияет. В stderr,
// чтобы не портить вывод команд, который читают скрипты.
func warnConfig(w io.Writer, cfg *config.Config) {
	for _, msg := range cfg.Warnings {
		fmt.Fprintf(w, "ollchat: предупреждение: %s: %s\n", cfg.Path, msg)
	}
}

// parseEvery разбирает срок между кругами догонщика векторов.
//
// Пустая строка — «как по умолчанию», а не ноль: ноль здесь означал бы
// «без пауз», и опечатка стоила бы карты, занятой вхолостую.
func parseEvery(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0, fmt.Errorf("--graph-embed-every %q: не срок вида 30s, 10m, 1h", s)
	}
	if d < time.Second {
		return 0, fmt.Errorf("--graph-embed-every %s: слишком часто, наименьший срок — секунда", s)
	}
	return d, nil
}

func run() error {
	f := parseFlags()
	// До всякой работы: отказ должен прийти раньше, чем команда что-то тронет.
	if err := checkCommandLine(f); err != nil {
		return err
	}

	if *f.showVer {
		fmt.Println("ollchat " + buildinfo.Describe(version))
		return nil
	}

	path := configPath(*f.cfgPath, os.Getenv("OLLCHAT_CONFIG"))

	if *f.initConfig {
		if err := config.WriteTemplate(path); err != nil {
			return err
		}
		fmt.Println("Файл настроек создан: " + path)
		fmt.Println("Отредактируйте адреса серверов и запустите ollchat.")
		return nil
	}

	cfg, exists, err := config.Load(path)
	if err != nil {
		return err
	}
	if !exists {
		return fmt.Errorf("файл настроек %s не найден.\nСоздайте его командой: ollchat --init-config", path)
	}
	warnConfig(os.Stderr, cfg)

	if *f.stepsFile != "" {
		cfg.Log.StepsFile = *f.stepsFile
	}

	// Какой граф открывать — решается здесь, до первого открытия: ключ сильнее
	// настройки. Дальше по коду граф берётся по выбранному имени, и отдельно
	// протаскивать его через два десятка вызовов не нужно.
	selected := cfg.Graph.Name
	if *f.graphName != "" {
		selected = *f.graphName
	}
	// UseGraph выбирает и каталог графа, и его настройки сборки: раздел
	// [graph.<имя>] перекрывает общий [graph] по полям.
	if err := cfg.UseGraph(selected); err != nil {
		return err
	}
	if *f.graphGroups != "" {
		cfg.Graph.Groups = *f.graphGroups
	}
	if selected != "" {
		fmt.Fprintf(os.Stderr, "граф: %s (каталог %s)\n", selected, graph.DirFor(selected))
	}

	// Действия с базой знаний идут без интерфейса: обход тысяч книг занимает
	// часы, и держать ради него открытое окно незачем.
	if done, err := dispatchCLI(cfg, f); done {
		return err
	}

	// Конфиг проекта (.ollchat/config.toml в каталоге запуска) — только для
	// сеанса, после доверия человека (этап 112, решение владельца 16.10.2026).
	projectDir := "."
	if *f.workDir != "" {
		projectDir = *f.workDir
	}
	nWarn := len(cfg.Warnings)
	if err := useProjectConfig(cfg, projectDir, os.Stdin, os.Stderr, stdinIsTerminal(), config.TrustFile()); err != nil {
		return err
	}
	for _, w := range cfg.Warnings[nWarn:] {
		fmt.Fprintf(os.Stderr, "ollchat: предупреждение: %s: %s\n", cfg.ProjectPath, w)
	}

	// Рабочий каталог: флаг важнее конфига.
	root := cfg.Sandbox.Root
	if *f.workDir != "" {
		root = *f.workDir
	}
	sandbox, err := permissions.NewSandbox(root, cfg.Sandbox.AllowOutside,
		cfg.Sandbox.FollowSymlinks, cfg.Sandbox.MaxFileKB)
	if err != nil {
		return err
	}
	sandbox.SetMaxPDFMB(cfg.Sandbox.MaxPDFMB)

	ruleSet, err := permissions.Compile(cfg.Permissions.Allow, cfg.Permissions.Ask,
		cfg.Permissions.Deny, sandbox.Root())
	if err != nil {
		return err
	}
	// Класс «необратимое» (этап 112, Н5 и Т9): спрашивается и в noask.
	if err := ruleSet.SetIrreversible(cfg.Permissions.Irreversible, sandbox.Root()); err != nil {
		return err
	}
	// Защищённые файлы (этап 136, Б6): спрашивается и в auto-edit, и в noask.
	if err := ruleSet.SetProtect(cfg.Permissions.Protect, sandbox.Root()); err != nil {
		return err
	}

	mode := cfg.General.Mode
	if *f.modeFlag != "" {
		mode = *f.modeFlag
	}
	guard := permissions.NewGuard(ruleSet, sandbox, mode)
	if err := guard.SetMode(mode); err != nil {
		return err
	}
	// Сторонние серверы MCP (этап 121, Б4): allow сервера — правило
	// Fetch(mcp://<сервер>/<инструмент>) в наборе разрешённых, до первого
	// вызова модели. Сеть здесь не трогается.
	hub := mcphub.New(cfg, clientVersion())
	// Сеансы серверов MCP кончаются на выходе из run: и TUI, и ключей.
	defer closeHub(hub)
	for _, r := range hub.AllowRules() {
		rule, err := permissions.ParseRule(r, sandbox.Root())
		if err != nil {
			return fmt.Errorf("mcp.servers: %w", err)
		}
		ruleSet.AddAllow(rule)
	}
	// Ключи проверки серверов MCP (В1–В4): им нужны только серверы и права.
	if mcpKeyRequested(f) {
		return runMCPKey(f, hub, guard, cfg.Agent.PrivateEgressCheck, os.Stdout, os.Stderr)
	}
	// Копии перед правкой — путь отката write_file и edit_file (Н5):
	// .ollchat/backups/<дата>/ в каталоге запуска. Правка, копию которой не
	// сделать, — необратима и спрашивается даже в noask.
	backups := backup.New(sandbox.RealRoot(), cfg.Agent.BackupKeepDays)
	// Ключи проверки (--mcp-registry, --kb-remote-check) ничего не пишут —
	// и старых копий не убирают.
	if !*f.mcpRegistry && !*f.kbRemoteCheck {
		if n, err := backups.Prune(); err != nil {
			fmt.Fprintf(os.Stderr, "копии файлов: не удалось убрать старые: %v\n", err)
		} else if n > 0 {
			fmt.Fprintf(os.Stderr, "копии файлов: удалено дней старше %d: %d\n", cfg.Agent.BackupKeepDays, n)
		}
	}
	guard.WriteIrreversible = backups.Irreversible
	backupBeforeWrite := func(path string) error {
		_, err := backups.Save(path)
		if err != nil && guard.Mode() == permissions.ModeYolo {
			return nil // yolo: правка без копии разрешена, охранник её не остановил
		}
		return err
	}

	// База знаний открывается заранее: инструменты поиска получают её саму,
	// а не путь, и файловой системы не касаются вовсе.
	base, err := kb.OpenBase(cfg.KB.Dir)
	if err != nil {
		return fmt.Errorf("база знаний: %w", err)
	}
	defer base.Close()

	// Сервер выбирается раньше набора инструментов: пустой kb.embed_url
	// означает «тот же сервер, что для чата», и его адрес нужен уже здесь.
	// Выбор сервера: флаг важнее конфига.
	srvName := cfg.General.DefaultServer
	if *f.serverName != "" {
		srvName = *f.serverName
	}
	srv, ok := cfg.ServerByName(srvName)
	if !ok {
		return fmt.Errorf("сервер %q не описан в файле настроек %s (доступны: %v)",
			srvName, path, cfg.ServerNames())
	}

	model := srv.Model
	if *f.modelName != "" {
		model = *f.modelName
	}

	// Окно и уровни рассуждения — то, что клиент видит у сервера и модели.
	if *f.modelInfo {
		var numCtx any
		if !srv.IsOpenAI() {
			numCtx = srv.Options["num_ctx"]
		}
		return printModelInfo(os.Stdout, chatclient.New(srv), srv.Name, model, numCtx)
	}

	// Обезличивание скана с моделью: нужны сервер, модель, песочница
	// и правила — и больше ничего из того, что ниже.
	if *f.scanRedactLLM != "" {
		return runScanRedactLLM(cfg, srv, model, sandbox, guard, *f.scanRedactLLM, f.args)
	}

	// Токен Confluence на сеанс: приходит командой /confluencetoken и главнее
	// файла с переменной окружения. Держится в памяти, на диск не попадает.
	cfSession := &confluence.Session{}

	// Граф держится открытым между вызовами инструментов: в одном обмене
	// модель зовёт graph_search, graph_neighbors и graph_overview подряд,
	// и каждый вызов открывал граф заново — 11.7 с на коллекции books
	// (замер 28.08.2026). Срок простоя короткий: открытый граф стоит
	// гигабайт памяти, и держать его весь сеанс ради вопроса раз в час незачем.
	// Общая библиотека организации, если она настроена. Пустой адрес —
	// работаем с файлами, как раньше; ошибка здесь означает недоступную службу
	// или неверный ключ, и узнать об этом надо при запуске, а не на первом
	// вопросе человека.
	library, err := kbremote.FromConfig(context.Background(), cfg.KB)
	if err != nil {
		return fmt.Errorf("общая библиотека: %w", err)
	}
	// Инструмент search при общей библиотеке исполняет служба по MCP
	// (этап 121, А3): у неё он есть только там. Сеть не трогается до вызова.
	var remoteSearch tools.RemoteCaller
	if library != nil {
		if remoteSearch, err = mcphub.LibrarySearch(context.Background(), cfg.KB, clientVersion()); err != nil {
			return fmt.Errorf("общая библиотека: %w", err)
		}
	}

	// Живые числа отбора: один экземпляр на реестр инструментов и на интерфейс,
	// иначе крутилка /graph tune меняла бы поиск в диалоге, а модель искала бы
	// по-старому.
	live := tools.NewLive(gmaint.NeighborRank(cfg),
		cfg.KB.TopK, cfg.KB.MaxPerBook, cfg.KB.MinCosine, cfg.KB.SemanticWeight)

	// Положение /kb source (этап 121, Д3) — тоже один экземпляр на реестр
	// инструментов, интерфейс и подмес: переключил человек — переключилась и
	// модель. При старте — auto, если служба задана, иначе local.
	libMode := kb.NewSourceSwitch(kb.SourceLocal)
	if library != nil {
		libMode.Set(kb.SourceAuto)
	}
	if err := applyKBSource(*f.kbSource, libraryOrNil(library), libMode); err != nil {
		return err
	}

	// Кэш открытых графов один на программу: у инструментов модели и у поиска
	// в интерфейсе он общий, иначе в памяти жили бы два одинаковых графа.
	graphCache := gmaint.CacheFor(cfg, 5*time.Minute)
	summarizer, summaryOpts := gmaint.LazySummarizer(cfg)

	registry, err := tools.NewRegistry(cfg.Agent.Tools, tools.Options{
		GraphRules:           cfg.Graph.Rules(),
		KBTableBoost:         cfg.KB.TableBoost,
		KBExpandLimit:        cfg.KB.ExpandLimitOr(),
		KBDedupeCosine:       cfg.KB.DedupeCosine,
		KBAbstainGap:         cfg.KB.AbstainGap,
		KBAbstainScore:       cfg.KB.AbstainScore,
		Live:                 live,
		Library:              libraryOrNil(library),
		RemoteSearch:         remoteSearch,
		LibraryMode:          libMode,
		Sandbox:              sandbox,
		Backup:               backupBeforeWrite,
		Isolation:            tools.Isolation{Kind: cfg.Sandbox.Isolation, Network: cfg.Sandbox.IsolationNetwork, Hide: cfg.Sandbox.IsolationHide},
		BashTimeout:          cfg.Agent.BashTimeoutDuration(),
		MaxOutputKB:          cfg.Agent.MaxOutputKB,
		KB:                   base,
		KBDir:                cfg.KB.Dir,
		KBDefault:            cfg.KB.Default,
		GraphCache:           graphCache,
		Summarizer:           summarizer,
		SummaryOpts:          summaryOpts,
		GraphNeighbors:       gmaint.NeighborRank(cfg),
		GraphMinRating:       cfg.Graph.MinRating,
		GraphRelationSnippet: cfg.Graph.RelationSnippet,
		Reranker:             kbrerank.New(cfg.KB.RerankOptions()),
		RerankOpts: kb.RerankOpts{
			Candidates: cfg.KB.RerankCandidates,
			Snippet:    cfg.KB.RerankSnippet,
		},
		KBTopK:         cfg.KB.TopK,
		KBMaxPerBook:   cfg.KB.MaxPerBook,
		Semantic:       cfg.KB.Semantic,
		QueryTimeout:   cfg.KB.QueryTimeoutDuration(),
		MinCosine:      cfg.KB.MinCosine,
		SemanticWeight: cfg.KB.SemanticWeight,
		AnswerStyle:    cfg.KB.AnswerStyle,
		SearxURL:       cfg.Web.SearxngURL,
		SearxTimeout:   cfg.Web.TimeoutDuration(),
		ConfluenceURL:  cfg.Confluence.URL,
		ConfluenceToken: confluence.Resolver(cfSession, config.ExpandPath(cfg.Confluence.TokenFile),
			cfg.Confluence.TokenCmd, cfg.Confluence.TokenEnv),
		ConfluenceTimeout: cfg.Confluence.TimeoutDuration(),
		Embedder:          kbembed.New(cfg.KB.EmbedOptions(), srv.URL, srv.TimeoutDuration(), cfg.EmbedHeadersFor(srv)),
		Translator:        qtranslate.New(cfg, srv.URL, srv.Headers),
	})
	if err != nil {
		return err
	}
	// Возмущение описаний инструментов — только для замера и только с --ask:
	// в диалоге другое описание ломало бы кеш промпта (этап 112, О19).
	if *f.toolPerturb != "" {
		if *f.askQ == "" && !*f.askStdin {
			return fmt.Errorf("--tool-perturb работает только с --ask")
		}
		p, err := tools.LoadPerturbations(*f.toolPerturb)
		if err != nil {
			return fmt.Errorf("--tool-perturb: %w", err)
		}
		if err := registry.Perturb(p); err != nil {
			return fmt.Errorf("--tool-perturb: %w", err)
		}
	}
	// Инструменты сторонних серверов MCP попадают в тот же реестр (Б3).
	if err := hub.Attach(registry); err != nil {
		return err
	}
	if *f.mcpRegistry {
		return runMCPRegistry(hub, registry, os.Stdout, os.Stderr)
	}
	if *f.kbRemoteCheck {
		if library == nil { // nil-указатель в интерфейсе был бы «не nil»
			return runKBRemoteCheck(cfg, nil, hub, f.args, os.Stdout)
		}
		return runKBRemoteCheck(cfg, library, hub, f.args, os.Stdout)
	}

	logPattern, err := cfg.Log.NamePattern()
	if err != nil {
		return fmt.Errorf("log.file_pattern: %w", err)
	}
	logger := chatlog.NewFromPattern(cfg.Log.Dir, logPattern, time.Now(), cfg.Log.Enabled)
	defer logger.Close()
	stepsPattern, err := cfg.Log.StepsPattern()
	if err != nil {
		return fmt.Errorf("log.steps_file_pattern: %w", err)
	}
	steps := steplog.New(cfg.Log.Dir, stepsPattern, time.Now(), "ollchat", cfg.Log.Enabled)
	defer steps.Close()
	pruneSteps(steps, cfg)
	if err := logger.WriteSessionHeader(srv.Name, srv.URL, model); err != nil {
		fmt.Fprintln(os.Stderr, "предупреждение: не удалось писать журнал: "+err.Error())
	}

	store := session.NewStore(sessionDir())

	// Сторонние серверы MCP — диалогу и --ask --tools, не службе (её набор —
	// только встроенные, Subset) и не --ask без инструментов. Разом и с общим
	// сроком: недоступный сервер запуск не роняет и не задерживает дольше
	// mcphub.ConnectTimeout (Б3, Б5).
	headless := *f.askQ != "" || *f.askStdin || *f.askFile != ""
	if *f.serveAddr == "" && cfg.Agent.Enabled && (!headless || *f.askTools) && hub.Connectable() {
		fmt.Fprintf(os.Stderr, "подключаюсь к серверам MCP (не дольше %s)…\n", mcphub.ConnectTimeout)
		ctx, cancel := context.WithTimeout(context.Background(), mcphub.ConnectTimeout)
		hub.Connect(ctx)
		cancel()
		for _, st := range hub.Statuses() {
			if st.Enabled && !st.Library && !st.Up() {
				fmt.Fprintf(os.Stderr, "сервер MCP %s: его инструментов нет в этом сеансе (%s) — /mcp, /mcp reconnect %s\n",
					st.Name, st.Problem(), st.Name)
			}
		}
	}

	// Безголовый режим: спросить модель и напечатать ответ. Стоит здесь,
	// потому что ему нужны и сервер с моделью, и — при --tools — тот же реестр
	// инструментов и те же правила, что у диалога.
	if *f.askQ != "" || *f.askStdin || *f.askFile != "" {
		numCtx := 0
		if strings.TrimSpace(*f.askCtx) != "" {
			n, err := config.ParseTokens(*f.askCtx)
			if err != nil {
				return fmt.Errorf("--num-ctx: %w", err)
			}
			numCtx = n
		}
		return runAsk(cfg, srv, model, askOpts{
			Question:  *f.askQ,
			Questions: *f.askFile,
			Stdin:     *f.askStdin,
			Repeat:    *f.askRep,
			JSON:      *f.askJSON,
			ShowMix:   *f.askShow,

			Temperature: *f.askTemp, HasTemp: *f.askTemp >= 0,
			Seed: *f.askSeed, HasSeed: *f.askSeed >= 0,
			NumCtx: numCtx, Think: *f.askThink, Tools: *f.askTools,

			Mix: *f.askMixK, Collection: *f.askColl,
			Entities: *f.askEntities, Neighbors: *f.askNeighbors,
			SenseWeight: *f.askSense, HasSense: *f.askSense >= 0, Pool: *f.askPool,
			TopK: *f.askTopK, MaxPerBook: *f.askPerBook,
			MinCosine: *f.askMinCos, HasMinCos: *f.askMinCos >= 0,
			SemanticWeight: *f.askSemW, HasSemWeight: *f.askSemW >= 0,
			Pin: splitList(*f.askPin), FullChunks: *f.askFull, SenseSnippet: *f.askSenseSnip,
			MixOnly: *f.askMixOnly, Logprobs: *f.askLogprobs,

			registry: registry, guard: guard,
			// Подмес через общую библиотеку, свои файлы — запасным путём (этап 121).
			library: libraryOrNil(library), graphCache: graphCache, base: base,
			mode: libMode.Mode(),
		})
	}

	// Служба знаний. Стоит здесь, потому что ей нужны и библиотека, и тот же
	// реестр инструментов, что у диалога: клиент обязан получить ровно ту
	// выдачу, которую увидел бы, работая с файлами.
	if *f.serveAddr != "" {
		if err := serveSource(libraryOrNil(library), cfg.KB.ServerURL, libMode, os.Stderr); err != nil {
			return err
		}
		return runServe(cfg, *f.serveAddr, *f.serveMCP, registry, base, gmaint.CacheFor(cfg, time.Hour))
	}

	steps.Write(sessionStep(cfg, srv, model, registry))
	m := ui.New(cfg, guard, registry, logger, steps, store, srv, model)
	m.SetLive(live)             // тот же экземпляр, что у инструментов
	m.SetGraphCache(graphCache) // и тот же кэш графов
	// Общая библиотека: свой граф интерфейс не открывает, карту считает служба
	// (этап 121, А1–А2). До Init — там прогрев.
	m.SetLibrary(libraryOrNil(library))
	m.SetLibraryMode(libMode) // /kb source — тот же переключатель, что у инструментов
	m.SetMCP(hub)             // сторонние серверы MCP: /mcp (этап 121, В7)
	m.SetConfluence(cfSession)
	// Полноэкранный режим и режим мыши в Bubble Tea v2 задаются самим экраном
	// (полями AltScreen и MouseMode в Model.View), а не настройками программы:
	// мышь должна переключаться на лету, иначе текст ленты не выделить.
	p := tea.NewProgram(m)
	if _, err := p.Run(); err != nil {
		return err
	}
	return nil
}

// sessionDir возвращает каталог для сохранённых сессий.
// libraryOrNil отдаёт интерфейс или пустое значение.
//
// Прямое присваивание `*kbremote.Client` в поле интерфейса сделало бы его
// ненулевым даже при nil-указателе — известная ловушка Go, из-за которой
// проверка «библиотека настроена?» стала бы всегда истинной, а поиск ходил бы
// в никуда.
func libraryOrNil(c *kbremote.Client) kb.Library {
	if c == nil {
		return nil
	}
	return c
}

func sessionDir() string {
	if dir, err := os.UserHomeDir(); err == nil {
		return filepath.Join(dir, ".local", "share", "ollchat", "sessions")
	}
	// Без HOME — свой каталог: кеш пользователя, если он задан, иначе
	// временный с номером пользователя в имени. Прежний общий
	// /tmp/ollchat-sessions делили все пользователи машины: кто создал его
	// первым, тот и решал, кому в нём писать, и мог подложить чужим
	// сессиям свою для /resume.
	if dir, err := os.UserCacheDir(); err == nil {
		return filepath.Join(dir, "ollchat", "sessions")
	}
	return filepath.Join(os.TempDir(), fmt.Sprintf("ollchat-sessions-%d", os.Getuid()))
}

func usage() {
	fmt.Fprintf(os.Stderr, `ollchat %s — TUI-клиент и агент для Ollama

Использование:
  ollchat [флаги]

Флаги:
`, version)
	flag.PrintDefaults()
	fmt.Fprintf(os.Stderr, `
Примеры:
  ollchat --init-config           создать файл настроек
  ollchat                         запуск с сервером по умолчанию
  ollchat --ask "вопрос"          спросить модель и напечатать ответ (без интерфейса)
  ollchat --questions q.txt --json --mix graph --graph-sense 1.5 --repeat 3
                                  замер: каждый вопрос трижды при заданных числах отбора
  ollchat --server lab            запуск с указанным сервером
  ollchat --model qwen3.6:latest  запуск с указанной моделью
  ollchat --cwd ~/projects/app    песочница в другом каталоге

База знаний по книгам:
  ollchat --kb-index go /mnt/books/Go   собрать коллекцию (можно под nohup)
  ollchat --kb-sync go                  доиндексировать новое, убрать пропавшее
  ollchat --kb-years go                 проставить книгам год издания
  ollchat --kb-reanalyze go             пересобрать словесный индекс после смены правил разбора
  ollchat --kb-reindex go /путь/к/книге  перечитать книгу заново
  ollchat --kb-merge go                 уплотнить: выбросить удалённое с диска
  ollchat --kb-embed go --kb-dry-run    оценить работу по смыслам
  ollchat --kb-embed go                 посчитать смыслы (можно под nohup)
  ollchat --kb-refresh projectdocs      долить новое и сразу досчитать смыслы
  ollchat --kb-rebase books --kb-rebase-to /новый/путь --kb-dry-run
                                        перенос: переписать корень, не переиндексируя
  ollchat --graph-build books --graph-folder /AI/ --graph-limit 200
                                        собрать граф понятий по каталогу книг
  ollchat --graph-status books          состояние графа: понятия, связи, охват
  ollchat --graph-status books --graph-folder /Infosec/
                                        то же по одному каталогу: сколько осталось
  ollchat --graph-status books --graph-folder /Раздел --graph-books
                                        по книгам каталога: кусков, разобрано, осталось
  ollchat --graph-stats books -- -only rank -top 40
                                        исследовательские счёты по графу (-h — список)
  ollchat --graph-drift books           пора ли пересчитывать сообщества
  ollchat --graph-resolve books         двойники понятий: показать, ничего не меняя
  ollchat --graph-merge books --graph-merge-file verdicts.tsv
                                        склеить двойников (снимается --graph-merge-drop)
  ollchat --graph-find "как связаны RAG и граф знаний"
                                        поиск по графу: понятия, связи, цитаты
  ollchat --kb-eval-gen набор.toml --kb-seed 42
                                        собрать замерный набор для поиска
  ollchat --kb-eval набор.toml          замерить качество поиска
  ollchat --kb-list                     что уже собрано
  ollchat --kb-doctor go                проверка: пропавшие книги, сканы, повторы
  ollchat --kb-doctor all --kb-quick    то же по всем коллекциям, без сверки содержимого
`)
}

// configPath — путь к настройкам: ключ -c, иначе переменная OLLCHAT_CONFIG,
// иначе умолчание. Переменная нужна обвязке графа: её скрипты зовут ./ollchat
// десятками команд без ключей, и опытный граф на своей коллекции ведётся
// отдельным файлом настроек, не трогая настроек владельца (18.09.2026).
func configPath(flagValue, envValue string) string {
	path := flagValue
	if path == "" {
		path = envValue
	}
	if path == "" {
		path = config.DefaultPath()
	}
	return config.ExpandPath(path)
}
