package tools

import "sync/atomic"

// Предел вывода инструмента считается от окна модели (этап 136, Б14). Один
// общий agent.max_output_kb на любом окне не годится: 64 КБ — это десятки
// тысяч токенов, и на окне 32768 такой вывод не помещается вместе с системным
// сообщением и описаниями инструментов (замер 28.12: верных ответов 3 из 9 при
// 64 КБ против 9 из 9 при 16 КБ).
const (
	// tokensPerOutputKB — сколько токенов окна приходится на 1 КБ вывода:
	// окну 32768 достаётся 16 КБ, окну 8192 — 4 КБ.
	tokensPerOutputKB = 2048
	// minOutputKB — меньше не режем: в 4 КБ ещё видны начало и конец вывода.
	minOutputKB = 4
)

// outputWindow — окно модели, общее для реестра и всех его инструментов:
// Options они держат копиями, а окно меняется посреди сеанса.
type outputWindow struct{ tokens atomic.Int64 }

// windowLimited — инструмент не из этого пакета (внешний, MCP), который режет
// свой вывод сам и должен знать предел реестра.
type windowLimited interface {
	UseOutputLimit(limit func() int)
}

// SetWindow сообщает инструментам окно модели в токенах; 0 — неизвестно, и
// тогда действует agent.max_output_kb как есть.
func (r *Registry) SetWindow(tokens int) { r.opts.window.tokens.Store(int64(tokens)) }

// outputLimit — предел вывода одного вызова в байтах. agent.max_output_kb
// остаётся потолком: окно предел только уменьшает.
func (o Options) outputLimit() int {
	kb := o.MaxOutputKB
	if o.window != nil {
		if tokens := int(o.window.tokens.Load()); tokens > 0 {
			kb = min(kb, max(minOutputKB, tokens/tokensPerOutputKB))
		}
	}
	return kb * 1024
}
