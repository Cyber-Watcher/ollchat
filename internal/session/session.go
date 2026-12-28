// Package session хранит историю диалога и умеет сохранять её на диск.
package session

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Cyber-Watcher/ollchat/internal/fsx"
	"github.com/Cyber-Watcher/ollchat/internal/ollama"
)

// Conversation — история диалога с моделью.
type Conversation struct {
	mu       sync.Mutex
	system   string
	messages []ollama.Message
	// today — подставлять ли сегодняшнюю дату в системное сообщение.
	// Устройство и доводы — в today.go.
	today bool
	// foreign — в разговор входил чужой текст (вывод инструмента-источника).
	// Признак липкий: сжатие (/compact) заменяет ответы инструментов сводкой,
	// но пересказ чужой инструкции остаётся в ней, и пересчёт из истории
	// снимал метку, а с ней untrusted_gate (аудит 16.10.2026, находка 14).
	// Сбрасывает его только Clear.
	foreign bool
}

// New создаёт диалог с указанным системным промптом.
func New(systemPrompt string) *Conversation {
	return &Conversation{system: systemPrompt}
}

// SetSystem задаёт системный промпт. Он хранится отдельно и всегда идёт первым
// сообщением запроса, поэтому очистка истории его не затрагивает.
func (c *Conversation) SetSystem(s string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.system = s
}

// System возвращает текущий системный промпт.
func (c *Conversation) System() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.system
}

// Append добавляет сообщение в историю.
func (c *Conversation) Append(m ollama.Message) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.messages = append(c.messages, m)
}

// Messages возвращает копию истории без системного промпта.
func (c *Conversation) Messages() []ollama.Message {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]ollama.Message(nil), c.messages...)
}

// InterruptedToolResult — ответ за вызов, оставшийся без ответа: ход прерван
// (Esc, отмена), и неизвестно, успел ли инструмент что-то сделать.
const InterruptedToolResult = "Ход прерван, результата этого вызова нет. " +
	"Он мог не начаться, а мог выполниться частично или полностью: " +
	"если он что-то меняет, сначала проверь состояние и не повторяй вслепую."

// Request собирает сообщения для отправки: системный промпт плюс история.
func (c *Conversation) Request() []ollama.Message {
	return c.RequestAt(time.Now())
}

// RequestAt — то же, но с датой, заданной снаружи. Агент берёт дату один раз
// на ход: цепочка вызовов инструментов, пересёкшая полночь, иначе получала бы
// разные системные сообщения в соседних итерациях одного хода.
func (c *Conversation) RequestAt(now time.Time) []ollama.Message {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]ollama.Message, 0, len(c.messages)+1)
	if sys := c.systemFor(now); sys != "" {
		out = append(out, ollama.Message{Role: ollama.RoleSystem, Content: sys})
	}
	return appendAnswered(out, c.messages)
}

// appendAnswered дописывает историю в out, доставляя ответ каждому вызову
// инструмента, оставшемуся без него (ход прерван). Сообщение с вызовами и
// ответы на них идут вместе или не идут вовсе: на сироту сервер отвечает
// отказом на каждый следующий запрос, а модель не знает, выполнился ли вызов
// (этап 136, А1). Сама история не меняется — прерванный ход в неё не пишет.
//
// Ответ сопоставляется вызову по ID; где ID нет (Ollama), — по порядку.
func appendAnswered(out, history []ollama.Message) []ollama.Message {
	for i := 0; i < len(history); i++ {
		m := history[i]
		out = append(out, m)
		if m.Role != ollama.RoleAssistant || len(m.ToolCalls) == 0 {
			continue
		}
		answered := map[string]bool{}
		n := 0
		for i+1 < len(history) && history[i+1].Role == ollama.RoleTool {
			i++
			out = append(out, history[i])
			answered[history[i].ToolCallID] = true
			n++
		}
		for j, call := range m.ToolCalls {
			if call.ID != "" && answered[call.ID] || call.ID == "" && j < n {
				continue
			}
			out = append(out, ollama.Message{
				Role:       ollama.RoleTool,
				ToolName:   call.Function.Name,
				ToolCallID: call.ID,
				Content:    InterruptedToolResult,
			})
		}
	}
	return out
}

// Len возвращает число сообщений в истории.
func (c *Conversation) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.messages)
}

// Clear очищает историю, сохраняя системный промпт, и снимает признак
// чужого текста: после /clear в разговоре его больше нет.
func (c *Conversation) Clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.messages = nil
	c.foreign = false
}

// MarkForeign отмечает, что в разговор вошёл чужой текст. Снимает отметку
// только Clear: ни Compact, ни CompactWith, ни TruncateTo её не трогают.
func (c *Conversation) MarkForeign() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.foreign = true
}

// Foreign — входил ли в разговор чужой текст с последнего Clear.
func (c *Conversation) Foreign() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.foreign
}

// Compact оставляет последние keep сообщений, отбрасывая более старые.
// Возвращает число отброшенных сообщений.
func (c *Conversation) Compact(keep int) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	cut := c.cutIndex(keep)
	c.messages = append([]ollama.Message(nil), c.messages[cut:]...)
	return cut
}

// TruncateTo оставляет первые n сообщений и возвращает, сколько отброшено
// (этап 112, Х4, /retry: откат последнего обмена целиком — вопрос, подмес,
// вызовы инструментов и их ответы, — чтобы в истории не осталось «сирот»
// assistant{tool_calls} без ответов). n вне истории ничего не меняет.
func (c *Conversation) TruncateTo(n int) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	if n < 0 || n >= len(c.messages) {
		return 0
	}
	dropped := len(c.messages) - n
	c.messages = append([]ollama.Message(nil), c.messages[:n]...)
	return dropped
}

// HasAnswer — есть ли в истории хоть один ответ модели. Автосохранение
// (этап 112, Х3) пишет файл только после первого ответа, как Pi: пустой
// сеанс или один вопрос без ответа файла не заводят.
func (c *Conversation) HasAnswer() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, m := range c.messages {
		if m.Role == ollama.RoleAssistant {
			return true
		}
	}
	return false
}

// EstimatedChars возвращает суммарную длину истории в байтах —
// основа для оценки заполнения контекста до первого ответа сервера.
func (c *Conversation) EstimatedChars() int { return c.EstimatedRequestChars(true) }

// EstimatedRequestChars — EstimatedChars, где мышление считается, только если
// оно уходит серверу (thinking): API OpenAI его в историю не берёт
// (oai.convertMessages), и у vLLM, SGLang, LiteLLM оно окна не занимает —
// с ним индикатор после сжатия показывал больше, чем есть (этап 133).
func (c *Conversation) EstimatedRequestChars(thinking bool) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := len(c.system)
	for _, m := range c.messages {
		n += len(m.Content)
		if thinking {
			n += len(m.Thinking)
		}
		for _, tc := range m.ToolCalls {
			n += len(tc.Function.Name) + len(tc.Function.ArgumentsJSON())
		}
	}
	return n
}

// ── Сохранение на диск ───────────────────────────────────────────────────────

// Saved — формат файла сохранённой сессии.
type Saved struct {
	ID       string           `json:"id"`
	SavedAt  time.Time        `json:"saved_at"`
	Server   string           `json:"server"`
	Model    string           `json:"model"`
	System   string           `json:"system"`
	Messages []ollama.Message `json:"messages"`
	// Foreign — признак чужого текста (Conversation.Foreign): сжатая сессия,
	// восстановленная из файла, иначе теряла бы его вместе с ответами
	// инструментов. Старые файлы без поля читаются как false.
	Foreign bool `json:"foreign,omitempty"`
}

// Store — каталог с сохранёнными сессиями.
type Store struct {
	dir string

	// mu и lastSeq — порядок фоновых записей (WriteSnapshot): снимок с меньшим
	// номером, пришедший позже, не затирает более новый.
	mu      sync.Mutex
	lastSeq map[string]uint64
}

// NewStore создаёт хранилище сессий в указанном каталоге.
func NewStore(dir string) *Store { return &Store{dir: dir, lastSeq: map[string]uint64{}} }

// Dir возвращает каталог хранилища.
func (s *Store) Dir() string { return s.dir }

// Save записывает диалог в файл <id>.json. Идентификатор — время сохранения
// и случайный хвост, см. newID.
//
// Запись атомарная: сохранение, оборванное посреди файла, раньше оставляло
// обрезанный JSON, который List молча пропускал, — диалог пропадал без следа.
func (s *Store) Save(c *Conversation, server, model string) (string, error) {
	_, path, err := s.SaveAs("", c, server, model)
	return path, err
}

// SaveAs переписывает сессию id целиком; пустой id — новая сессия. Возвращает
// идентификатор и путь. Так пишет автосохранение (этап 112, Х3): один файл на
// сеанс, переписанный атомарно после каждого хода. Дозаписываемый журнал, как
// у Pi, пришлось бы чинить после обрыва (обрезать рваный хвост); у файла,
// подменяемого переименованием, рваного хвоста не бывает — на диске всегда
// либо прежний целый файл, либо новый целый.
func (s *Store) SaveAs(id string, c *Conversation, server, model string) (string, string, error) {
	if err := privateDir(s.dir); err != nil {
		return "", "", err
	}
	now := time.Now()
	if id == "" {
		var err error
		if id, err = s.newID(now); err != nil {
			return "", "", err
		}
	} else if !ValidID(id) {
		return "", "", fmt.Errorf("идентификатор сессии %q недопустим: только латиница, цифры, «_» и «-»", id)
	}
	rec := Saved{
		ID:       id,
		SavedAt:  now,
		Server:   server,
		Model:    model,
		System:   c.System(),
		Messages: c.Messages(),
		Foreign:  c.Foreign(),
	}
	data, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return "", "", err
	}
	path := filepath.Join(s.dir, id+".json")
	if err := fsx.WriteFileAtomic(path, data, 0o600); err != nil {
		return "", "", err
	}
	return id, path, nil
}

// NewID — идентификатор для новой сессии, которую будут писать снимками
// (WriteSnapshot): автосохранению нужен id до первой фоновой записи.
func (s *Store) NewID() (string, error) {
	if err := privateDir(s.dir); err != nil {
		return "", err
	}
	return s.newID(time.Now())
}

// Snapshot — запись сессии, снятая в цикле событий для записи вне его: копия
// сообщений дешева, а сериализация и запись с fsync — нет (аудит 16.10.2026,
// находка 13: при 1000 обменах одно синхронное сохранение занимало 81 мс цикла
// событий и росло с длиной сеанса).
func Snapshot(id string, c *Conversation, server, model string) Saved {
	return Saved{ID: id, SavedAt: time.Now(), Server: server, Model: model, System: c.System(),
		Messages: c.Messages(), Foreign: c.Foreign()}
}

// WriteSnapshot пишет снимок с порядковым номером seq (растёт у вызывающего).
// Снимок старее уже записанного для того же id пропускается: фоновые записи
// могут обогнать друг друга, а на диске должен остаться самый свежий.
func (s *Store) WriteSnapshot(rec Saved, seq uint64) error {
	if !ValidID(rec.ID) {
		return fmt.Errorf("идентификатор сессии %q недопустим: только латиница, цифры, «_» и «-»", rec.ID)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if seq < s.lastSeq[rec.ID] {
		return nil
	}
	s.lastSeq[rec.ID] = seq
	if err := privateDir(s.dir); err != nil {
		return err
	}
	data, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	return fsx.WriteFileAtomic(filepath.Join(s.dir, rec.ID+".json"), data, 0o600)
}

// newID — идентификатор нового сохранения: время до секунды, как раньше,
// и случайный хвост.
//
// Одного времени мало: два /save за одну секунду — из двух окон tmux или
// подряд из одного — получали одно имя, и второе молча затирало первое.
// Хвост случайный, а не счётчик, потому что сохраняют и разные процессы,
// а проверка «имя свободно» между ними не договорится.
func (s *Store) newID(now time.Time) (string, error) {
	stamp := now.Format("2006-01-02_150405")
	for range 100 {
		var b [3]byte
		_, _ = rand.Read(b[:]) // crypto/rand не возвращает ошибок с Go 1.24
		id := stamp + "-" + hex.EncodeToString(b[:])
		if _, err := os.Lstat(filepath.Join(s.dir, id+".json")); errors.Is(err, os.ErrNotExist) {
			return id, nil
		}
	}
	return "", fmt.Errorf("не нашлось свободного имени сессии в %s", s.dir)
}

// privateDir создаёт каталог сессий закрытым от чужих (0700) и закрывает
// уже существующий.
//
// В сессии лежит весь диалог: вопросы, ответы, прочитанные моделью файлы,
// вывод команд. Каталог создавался 0755, и имена сессий видели все; а там,
// где он не наш, закрыть его не выйдет — и это повод отказаться, а не писать
// диалог туда, где его может подменить хозяин каталога.
func privateDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	info, err := os.Stat(dir)
	if err != nil {
		return err
	}
	if perm := info.Mode().Perm(); perm&0o077 != 0 {
		if err := os.Chmod(dir, 0o700); err != nil {
			return fmt.Errorf("каталог сессий %s открыт другим (%o), а закрыть его не удалось: %w", dir, perm, err)
		}
	}
	return nil
}

// List возвращает сохранённые сессии, начиная с самых свежих.
func (s *Store) List() ([]Saved, error) {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []Saved
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		rec, err := s.load(filepath.Join(s.dir, e.Name()))
		if err != nil {
			continue // повреждённый файл не должен ломать список
		}
		out = append(out, *rec)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].SavedAt.After(out[j].SavedAt) })
	return out, nil
}

func (s *Store) load(path string) (*Saved, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var rec Saved
	if err := json.Unmarshal(data, &rec); err != nil {
		return nil, fmt.Errorf("разбор сессии %s: %w", path, err)
	}
	// Идентификатор — имя файла, а не поле внутри него: подложенный или
	// скопированный с другой машины файл с `"id":"../x"` или с чужим id
	// выводил автосохранение за каталог либо затирал чужую сессию
	// (аудит 16.10.2026, находка 5; каталог сессий будет ходить между
	// машинами, как и этот проект).
	rec.ID = strings.TrimSuffix(filepath.Base(path), ".json")
	return &rec, nil
}

// ValidID — идентификатор сессии пригоден как имя файла: только латиница,
// цифры, «_» и «-». Всё прочее (`..`, разделители, пробелы) — отказ.
func ValidID(id string) bool {
	if id == "" {
		return false
	}
	for _, r := range id {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-') {
			return false
		}
	}
	return true
}

// Load восстанавливает сессию по идентификатору. Пустой id — самая свежая сессия.
func (s *Store) Load(id string) (*Saved, error) {
	if id != "" && !ValidID(id) {
		return nil, fmt.Errorf("идентификатор сессии %q недопустим: только латиница, цифры, «_» и «-»", id)
	}
	if id == "" {
		list, err := s.List()
		if err != nil {
			return nil, err
		}
		if len(list) == 0 {
			return nil, fmt.Errorf("сохранённых сессий нет")
		}
		return &list[0], nil
	}
	return s.load(filepath.Join(s.dir, id+".json"))
}

// Restore заполняет диалог сохранёнными сообщениями.
func (c *Conversation) Restore(rec *Saved) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.system = rec.System
	c.messages = append([]ollama.Message(nil), rec.Messages...)
	c.foreign = rec.Foreign
}
