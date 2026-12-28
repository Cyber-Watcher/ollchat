package config

import (
	"fmt"

	"github.com/Cyber-Watcher/ollchat/internal/ollama"
)

// ThinkSetting — ключ think сервера (этап 135): true, false или имя уровня
// ("low"). Пусто — ключ не задан, решает сервер.
type ThinkSetting string

// UnmarshalTOML принимает и логическое значение (прежние конфиги), и строку.
func (t *ThinkSetting) UnmarshalTOML(v any) error {
	switch x := v.(type) {
	case bool:
		*t = ollama.ThinkOff
		if x {
			*t = ollama.ThinkOn
		}
	case string:
		*t = ThinkSetting(ollama.NormalizeThink(x))
	default:
		return fmt.Errorf("think: ждали true, false или имя уровня, получили %v", v)
	}
	return nil
}
