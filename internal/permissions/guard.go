package permissions

import (
	"fmt"
	"sort"
	"strings"
	"sync"
)

// Режимы подтверждения (дублируют config, чтобы пакет не зависел от конфига).
const (
	ModeSafe     = "safe"
	ModeAutoEdit = "auto-edit"
	ModeNoAsk    = "noask"

	// ModeYolo — не спрашивать ничего: ни про необратимое, ни проверки хода
	// (чужой текст, предел правок). Запрет deny действует и здесь — это отказ,
	// а не вопрос.
	//
	// С 31.08.2026 по 16.10.2026 «yolo» было прежним именем noask. Когда noask
	// стал спрашивать про необратимое (этап 112, Т9), владелец вернул yolo
	// отдельным режимом (16.10.2026) — для старых конфигов смысл тот же:
	// «не спрашивать». В круг Shift+Tab он не входит: только /mode yolo,
	// конфиг или ключ запуска, чтобы не попасть в него случайным нажатием.
	ModeYolo = "yolo"
)

// NormalizeMode приводит написание режима к нынешнему имени.
//
// Пустая строка возвращается как есть: «не задано» решает вызывающий.
func NormalizeMode(mode string) string {
	switch mode {
	case "no-ask", "dont-ask", "no_ask":
		return ModeNoAsk
	}
	return mode
}

// Request — проверяемое действие.
type Request struct {
	Kind   Kind   // Read, Write, Bash, Fetch
	Target string // абсолютный путь, команда или URL
	Tool   string // имя инструмента — для сообщений пользователю

	// Fixed — цель выбрана настройкой, а не моделью.
	//
	// Подтверждение существует затем, что модель сама называет, что прочитать
	// или запустить. У поиска по книгам и графу цель всегда одна и та же —
	// каталог базы знаний из конфига, — и модель повлиять на неё не может.
	// Спрашивать про такое значит требовать подтверждения на то, что человек
	// уже разрешил, заведя базу; проверено вживую 24.08.2026: первый же вопрос
	// по книгам упирался в окно подтверждения.
	//
	// Запрет сильнее: правило deny на этот путь по-прежнему закрывает доступ.
	Fixed bool

	// External — инструмент стороннего сервера MCP (этап 121, Б4; цель —
	// mcp://<сервер>/<инструмент>, вид Fetch). Решение владельца 22.10.2026:
	// такой инструмент спрашивает и в noask; без вопроса — только правило allow,
	// написанное для MCP (цель с mcp://, в том числе allow сервера из
	// [mcp.servers.<имя>]), разрешение на сеанс, данное человеком, и режим yolo.
	// Общее `Fetch(**)` из allow его не разрешает: оно писалось для страниц
	// сети, а не для чужих инструментов. Запрет deny действует как всегда.
	External bool

	// Changed — описание или схема внешнего инструмента поменялись против
	// первого чтения за сеанс (Б5): правила allow и разрешения сеанса на него
	// больше не действуют, до перезапуска он спрашивает (в yolo — нет, запрет
	// deny — всегда). Цель не меняется намеренно: deny на неё обязан ловить.
	Changed bool
}

// Result — итог проверки.
type Result struct {
	Decision Decision
	Rule     *Rule  // сработавшее правило, если было
	Reason   string // пояснение для пользователя
	// Irreversible — действие из класса «необратимое» (irreversible.go):
	// окно подтверждения говорит об этом, и сеансовых разрешений оно не даёт.
	Irreversible bool
	// EachTime — вопрос задаётся мимо сеансовых разрешений: необратимое,
	// вычисляемое имя программы, ключ, запускающий другую. Окно подтверждения
	// не предлагает ответ «на сеанс» — он вопроса не снимет.
	EachTime bool
}

// Guard объединяет правила, песочницу, режим и разрешения, выданные на сеанс.
type Guard struct {
	mu      sync.Mutex
	set     *Set
	sandbox *Sandbox
	mode    string

	// granted — разрешения «всегда в этой сессии»; в конфиг не пишутся.
	granted []Rule
	// grantedTools — инструменты, разрешённые целиком до конца сеанса.
	// Правила deny и границы песочницы продолжают действовать и для них.
	grantedTools map[string]bool

	// WriteIrreversible — почему правку этого файла не откатить (копию перед
	// ней сделать нельзя: больше предела, каталог копий недоступен); пусто —
	// откатить можно. nil — копий нет вовсе, и правка считается обратимой, как
	// до 16.10.2026. Задаёт тот, кто делает копии (backup.Store.Irreversible).
	WriteIrreversible func(path string) string
}

// NewGuard создаёт охранника действий.
func NewGuard(set *Set, sb *Sandbox, mode string) *Guard {
	if mode == "" {
		mode = ModeSafe
	}
	// Имя приводится здесь, а не только в SetMode: охранника создают и из
	// конфига, и из ключа командной строки, и из тестов. Пропусти это —
	// и прежнее имя «yolo» сохранится в поле как есть, а сравнения с ним
	// перестанут срабатывать: режим окажется включённым по названию,
	// но не по действию. Ровно это и поймал TestModeAffectsOnlyAsk.
	mode = NormalizeMode(mode)
	return &Guard{set: set, sandbox: sb, mode: mode, grantedTools: map[string]bool{}}
}

// Sandbox возвращает песочницу.
func (g *Guard) Sandbox() *Sandbox { return g.sandbox }

// Set возвращает набор правил.
func (g *Guard) Set() *Set { return g.set }

// Mode возвращает текущий режим подтверждений.
func (g *Guard) Mode() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.mode
}

// SetMode меняет режим подтверждений.
func (g *Guard) SetMode(mode string) error {
	mode = NormalizeMode(mode)
	switch mode {
	case ModeSafe, ModeAutoEdit, ModeNoAsk, ModeYolo:
	default:
		return fmt.Errorf("неизвестный режим %q (ожидается safe, auto-edit, noask или yolo)", mode)
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.mode = mode
	return nil
}

// NextMode переключает режим по кругу — для клавиши Shift+Tab.
func (g *Guard) NextMode() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	switch g.mode {
	case ModeSafe:
		g.mode = ModeAutoEdit
	case ModeAutoEdit:
		g.mode = ModeNoAsk
	default:
		g.mode = ModeSafe
	}
	return g.mode
}

// Check принимает решение по действию с учётом правил, режима и разрешений сеанса.
func (g *Guard) Check(req Request) Result {
	g.mu.Lock()
	mode := g.mode
	granted := append([]Rule(nil), g.granted...)
	toolGranted := g.grantedTools[req.Tool]
	g.mu.Unlock()

	// Для bash составную команду разбираем на части: deny должен срабатывать
	// на любой из них, а сама составная команда не разрешается автоматически.
	if req.Kind == KindBash {
		return g.checkBash(req, mode, granted, toolGranted)
	}

	if r := g.set.DeniedBy(req.Kind, req.Target); r != nil {
		return Result{Decision: DecisionDeny, Rule: r,
			Reason: fmt.Sprintf("запрещено правилом %s", r.Source)}
	}
	if why := protectedDir(req, g.sandbox, nil); why != "" {
		return Result{Decision: DecisionDeny, Reason: why}
	}
	if why := envFile(req, g.envRoot()); why != "" {
		return Result{Decision: DecisionDeny, Reason: why}
	}
	// Цель, заданная настройкой, а не моделью: спрашивать не о чем.
	// Проверка идёт после deny — запрет остаётся сильнее всего.
	if req.Fixed {
		return Result{Decision: DecisionAllow,
			Reason: "цель задана настройками, а не моделью"}
	}
	if res, ok := g.protect(req, mode, nil); ok {
		return res
	}
	if res, ok := g.irreversible(req, mode, nil); ok {
		return res
	}
	if req.External {
		return g.checkExternal(req, mode, granted, toolGranted)
	}
	// Инструмент, разрешённый целиком, не спрашивает про каждую цель отдельно.
	if toolGranted {
		return Result{Decision: DecisionAllow,
			Reason: fmt.Sprintf("инструмент %s разрешён на время сеанса", req.Tool)}
	}
	for i := range granted {
		if granted[i].Match(req.Kind, req.Target) {
			return Result{Decision: DecisionAllow, Rule: &granted[i],
				Reason: "разрешено на время сеанса"}
		}
	}

	decision, rule := g.set.Check(req.Kind, req.Target)
	if decision == DecisionAllow {
		return Result{Decision: DecisionAllow, Rule: rule,
			Reason: fmt.Sprintf("разрешено правилом %s", rule.Source)}
	}
	return Result{Decision: applyMode(decision, req.Kind, mode), Rule: rule,
		Reason: reasonForMode(req.Kind, mode)}
}

// envRoot — корень, от которого судятся пути к .env (envFile, envBash):
// настоящий корень песочницы; без песочницы "" — относительный путь
// судится от каталога процесса, элементы пути — все.
func (g *Guard) envRoot() string {
	if g.sandbox != nil {
		return g.sandbox.RealRoot()
	}
	return ""
}

// allowedPipeline проверяет, разрешена ли правилами КАЖДАЯ часть составной
// команды. Возвращает правило последней части — его показывают в объяснении.
//
// Часть, сама оказавшаяся составной, разрешения не даёт: это значит, что внутри
// неё осталось перенаправление или подстановка, которых SplitCommand не делит.
func allowedPipeline(g *Guard, cmd string, segments []string) *Rule {
	if len(segments) == 0 {
		return nil
	}
	// Разбор на части решает только вопрос РАЗРЕШЕНИЯ. Запрет разбирается
	// всегда и до этого места (bashDeny): иначе `cat x > y; rm -rf ~`
	// с небезобидной склейкой перестал бы натыкаться на deny для rm.
	if !OnlySafePipeline(cmd) {
		return nil
	}
	var last *Rule
	for _, seg := range segments {
		if IsCompound(seg) {
			return nil
		}
		decision, rule := g.set.Check(KindBash, seg)
		if decision != DecisionAllow || rule == nil || WritesSomething(seg) {
			return nil
		}
		last = rule
	}
	return last
}

func (g *Guard) checkBash(req Request, mode string, granted []Rule, toolGranted bool) Result {
	// Запрет сверяется с каждой командой, которую запустит строка: с частями
	// составной команды, подстановками, телами `sh -c` и eval, командами
	// внутри env, nice, timeout, xargs, find -exec. Раньше сверялись только
	// части, разделённые `;`, `|`, `&`, и сырой префикс строки: `/bin/rm`,
	// `\rm`, `env rm`, `echo $(rm -rf x)` проходили мимо `Bash(rm:*)`, а в
	// режиме noask и после «разрешить инструмент целиком» — без вопроса.
	verdict := g.set.bashDeny(req.Target)
	if verdict.rule != nil {
		return Result{Decision: DecisionDeny, Rule: verdict.rule,
			Reason: fmt.Sprintf("запрещено правилом %s (часть команды: %s)", verdict.rule.Source, verdict.part)}
	}
	// Строка разобрана один раз — в bashDeny; тот же разбор идёт в protectedDir
	// и irreversible (ревью, замечание 7). Под `Bash(*)` разбора нет, но туда
	// и не доходит: запрет вернулся выше.
	if why := protectedDir(req, g.sandbox, verdict.scan); why != "" {
		return Result{Decision: DecisionDeny, Reason: why}
	}
	scan := verdict.scan
	if scan == nil {
		scan = scanCommands(req.Target)
	}
	if why := envBash(scan, g.envRoot()); why != "" {
		return Result{Decision: DecisionDeny, Reason: why}
	}
	// Имя программы станет известно только при запуске (`$X -rf ~`,
	// `$(echo rm) …`, `{rm,-rf,~}`): сверить его с запретами нельзя. Решает
	// человек — в любом режиме, при любых сеансовых разрешениях и правилах
	// allow: иначе `X=rm; $X -rf ~` проходил бы в noask молча. Переменная цикла
	// с буквальными значениями (`for t in jq rg; do $t --version`) сюда не
	// попадает: её значения разобраны как команды (commandScan.loopVars).
	if verdict.unknown != "" && mode != ModeYolo {
		return Result{Decision: DecisionAsk, EachTime: true, Reason: fmt.Sprintf(
			"имя программы в «%s» станет известно только при запуске, "+
				"и сверить его с запретами нельзя: требуется подтверждение", verdict.unknown)}
	}
	// Ключ, которым разрешённая программа запускает другую (`go build
	// -toolexec=…`, `git -c core.pager=…`): названная программа уже сверена
	// с запретами выше, но решает человек — в любом режиме, при любых
	// сеансовых разрешениях и правилах allow (слово владельца 08.10.2026).
	if verdict.named != "" && mode != ModeYolo {
		return Result{Decision: DecisionAsk, EachTime: true, Reason: fmt.Sprintf(
			"ключ «%s» запускает другую программу: она сверена с запретами, "+
				"но требуется подтверждение в любом режиме, кроме yolo", verdict.named)}
	}
	if res, ok := g.protect(req, mode, verdict.scan); ok {
		return res
	}
	if res, ok := g.irreversible(req, mode, verdict.scan); ok {
		return res
	}

	segments := SplitCommand(req.Target)
	if len(segments) == 0 {
		segments = []string{req.Target}
	}

	if IsCompound(req.Target) {
		// Составная команда из разрешённых частей вопросов не стоит.
		//
		// «grep … | head -50; ls …» — это три чтения, каждое из которых
		// разрешено правилом. Спрашивать про их склейку значит спрашивать
		// про то, что человек уже разрешил, и приучать отвечать «да» не глядя.
		//
		// Условий три, и все обязательны:
		//   1. склейка безобидная — только `|`, `||`, `&&`, `;` и перевод
		//      строки (OnlySafePipeline); перенаправление, подстановка, фон
		//      и подоболочки такого разрешения не получают никогда;
		//   2. каждая часть разрешена ПРАВИЛОМ из настроек. Сеансовые
		//      разрешения («это действие до конца сеанса», «весь инструмент»)
		//      на составную команду не распространяются, как и раньше:
		//      разрешение, данное на одну строку, не должно молча
		//      расширяться на её склейки;
		//   3. ни одна часть не под deny — это проверено выше и не обходится
		//      ничем.
		if rule := allowedPipeline(g, req.Target, segments); rule != nil {
			return Result{Decision: DecisionAllow, Rule: rule,
				Reason: fmt.Sprintf("все части составной команды разрешены (%s)", rule.Source)}
		}
		// Составную команду разрешаем только явным подтверждением
		// (в режиме noask — по общему правилу режима). Разрешение инструмента
		// целиком на неё не распространяется: слишком широкий доступ.
		return Result{Decision: applyMode(DecisionAsk, KindBash, mode), EachTime: true,
			Reason: "составная команда: требуется подтверждение"}
	}

	if toolGranted {
		return Result{Decision: DecisionAllow,
			Reason: fmt.Sprintf("инструмент %s разрешён на время сеанса", req.Tool)}
	}

	for i := range granted {
		if granted[i].Match(KindBash, req.Target) {
			return Result{Decision: DecisionAllow, Rule: &granted[i],
				Reason: "разрешено на время сеанса"}
		}
	}

	decision, rule := g.set.Check(KindBash, req.Target)
	if decision == DecisionAllow && WritesSomething(req.Target) {
		// Разрешение дано читающей программе, а ключ делает её пишущей:
		// `find … -delete`, `sort -o файл`, `go build -toolexec=…`,
		// `git diff --no-index ~/.ssh/…`. Спрашиваем.
		return Result{Decision: applyMode(DecisionAsk, KindBash, mode),
			Reason: "команда разрешена, но этот её ключ пишет, читает вне проекта или запускает чужое"}
	}
	if decision == DecisionAllow {
		return Result{Decision: DecisionAllow, Rule: rule,
			Reason: fmt.Sprintf("разрешено правилом %s", rule.Source)}
	}
	return Result{Decision: applyMode(decision, KindBash, mode), Rule: rule,
		Reason: reasonForMode(KindBash, mode)}
}

// protect — вопрос о правке защищённого файла (permissions.protect): каждый
// раз и в любом режиме, кроме yolo. ok == false — решают обычные правила.
func (g *Guard) protect(req Request, mode string, scan *commandScan) (Result, bool) {
	if mode == ModeYolo {
		return Result{}, false
	}
	why := g.set.protectedWhy(req, g.envRoot(), scan)
	if why == "" {
		return Result{}, false
	}
	return Result{Decision: DecisionAsk, EachTime: true, Reason: why}, true
}

// irreversible — решение для действия класса «необратимое» (Н5, Т9): вопрос
// в любом режиме, кроме yolo, мимо правил allow и сеансовых разрешений.
// ok == false — действие обратимо, решают обычные правила.
// scan — готовый разбор строки bash из checkBash; nil — разобрать заново.
func (g *Guard) irreversible(req Request, mode string, scan *commandScan) (Result, bool) {
	root := ""
	if g.sandbox != nil {
		root = g.sandbox.RealRoot()
	}
	why, inline := g.set.irreversibleBy(req.Kind, req.Target, root, scan)
	if why == "" && req.Kind == KindWrite && g.WriteIrreversible != nil {
		why = g.WriteIrreversible(req.Target)
	}
	if why == "" {
		return Result{}, false
	}
	if mode == ModeYolo {
		return Result{Decision: DecisionAllow, Irreversible: true, Reason: "режим yolo: без вопроса (" + why + ")"}, true
	}
	// Код в строке — не действие из списка, а строка, которую не разобрать: в
	// noask без вопроса (слово владельца 24.11.2026). Необратимое по правилу и
	// встроенное (sed -i, git push, «>» в файл) спрашивается и в noask.
	if inline && mode == ModeNoAsk {
		return Result{Decision: DecisionAllow, Irreversible: true, Reason: "режим noask: без вопроса (" + why + ")"}, true
	}
	return Result{Decision: DecisionAsk, Irreversible: true, EachTime: true,
		Reason: why + " — откат дольше 10 минут или невозможен: спрашивается каждый раз"}, true
}

// applyMode превращает «спросить» в «разрешить» там, где это допускает режим.
// Решение «запрещено» режимом не меняется никогда.
func applyMode(d Decision, kind Kind, mode string) Decision {
	if d != DecisionAsk {
		return d
	}
	switch mode {
	case ModeNoAsk, ModeYolo:
		return DecisionAllow
	case ModeAutoEdit:
		if kind == KindWrite {
			return DecisionAllow
		}
	}
	return DecisionAsk
}

func reasonForMode(kind Kind, mode string) string {
	switch mode {
	case ModeNoAsk:
		return "режим noask: подтверждение не запрашивается"
	case ModeYolo:
		return "режим yolo: подтверждения выключены"
	case ModeAutoEdit:
		if kind == KindWrite {
			return "режим auto-edit: правка файлов без подтверждения"
		}
	}
	return "требуется подтверждение"
}

// mcpTarget — начало цели инструмента стороннего сервера MCP.
const mcpTarget = "mcp://"

// checkExternal — решение для инструмента стороннего сервера MCP (Request.External),
// после запрета, защищённого и необратимого — их Check уже проверил.
//
// Отличия от прочих действий вида Fetch (решение владельца 22.10.2026, этап 121):
// «спросить» режим noask не снимает — снимает только yolo; правило allow
// засчитывается лишь написанное для MCP (шаблон начинается с mcp://), чтобы
// общее разрешение страниц сети не раздало чужие инструменты молча; у
// инструмента с поменявшимся описанием (Changed) разрешения не действуют вовсе.
func (g *Guard) checkExternal(req Request, mode string, granted []Rule, toolGranted bool) Result {
	if mode == ModeYolo {
		return Result{Decision: DecisionAllow, Reason: reasonForMode(req.Kind, mode)}
	}
	if req.Changed {
		return Result{Decision: DecisionAsk,
			Reason: "описание или схема инструмента сервера MCP поменялись за сеанс — до перезапуска он спрашивает"}
	}
	if toolGranted {
		return Result{Decision: DecisionAllow,
			Reason: fmt.Sprintf("инструмент %s разрешён на время сеанса", req.Tool)}
	}
	for i := range granted {
		if granted[i].Match(req.Kind, req.Target) {
			return Result{Decision: DecisionAllow, Rule: &granted[i],
				Reason: "разрешено на время сеанса"}
		}
	}
	for i := range g.set.allow {
		r := &g.set.allow[i]
		if strings.HasPrefix(r.Pattern, mcpTarget) && r.Match(req.Kind, req.Target) {
			return Result{Decision: DecisionAllow, Rule: r,
				Reason: fmt.Sprintf("разрешено правилом %s", r.Source)}
		}
	}
	var rule *Rule
	for i := range g.set.ask {
		if g.set.ask[i].Match(req.Kind, req.Target) {
			rule = &g.set.ask[i]
			break
		}
	}
	reason := "инструмент стороннего сервера MCP — требуется подтверждение"
	if mode == ModeNoAsk {
		reason = "инструмент стороннего сервера MCP спрашивает и в noask: без вопроса — только allow сервера или yolo"
	}
	return Result{Decision: DecisionAsk, Rule: rule, Reason: reason}
}

// GrantSession выдаёт разрешение на время сеанса по ответу «всегда разрешать».
// Действие под правилом deny разрешить нельзя.
func (g *Guard) GrantSession(kind Kind, target string) error {
	if r := g.set.DeniedBy(kind, target); r != nil {
		return fmt.Errorf("действие запрещено правилом %s и не может быть разрешено", r.Source)
	}
	rule, err := sessionRule(kind, target, g.sandbox)
	if err != nil {
		return err
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.granted = append(g.granted, rule)
	return nil
}

// GrantedRules возвращает разрешения, выданные на время сеанса.
func (g *Guard) GrantedRules() []Rule {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]Rule(nil), g.granted...)
}

// GrantSessionTool разрешает инструмент целиком до конца сеанса: он перестаёт
// спрашивать подтверждение на каждую цель.
//
// Это не отключает защиту: правила deny проверяются раньше и продолжают
// действовать, песочница ограничивает пути, а составные команды bash
// по-прежнему требуют подтверждения.
func (g *Guard) GrantSessionTool(tool string) error {
	if strings.TrimSpace(tool) == "" {
		return fmt.Errorf("не указано имя инструмента")
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.grantedTools[tool] = true
	return nil
}

// ToolGranted сообщает, разрешён ли инструмент целиком на время сеанса.
func (g *Guard) ToolGranted(tool string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.grantedTools[tool]
}

// GrantedTools возвращает список инструментов, разрешённых на время сеанса.
func (g *Guard) GrantedTools() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	out := make([]string, 0, len(g.grantedTools))
	for name := range g.grantedTools {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// sessionRule строит правило для ответа «всегда разрешать».
// Для bash берётся имя программы с любыми аргументами, для путей — конкретный файл.
func sessionRule(kind Kind, target string, sb *Sandbox) (Rule, error) {
	switch kind {
	case KindBash:
		name := CommandName(target)
		if name == "" {
			return Rule{}, fmt.Errorf("не удалось определить имя команды в %q", target)
		}
		return ParseRule(fmt.Sprintf("Bash(%s:*)", name), sb.Root())
	case KindFetch:
		return ParseRule(fmt.Sprintf("Fetch(%s)", target), sb.Root())
	default:
		return ParseRule(fmt.Sprintf("%s(%s)", kind, target), sb.Root())
	}
}
