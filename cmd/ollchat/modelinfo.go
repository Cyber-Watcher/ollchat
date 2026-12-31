package main

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/Cyber-Watcher/ollchat/internal/chatclient"
	"github.com/Cyber-Watcher/ollchat/internal/ollama"
)

// printModelInfo печатает окно и уровни рассуждения модели тем же путём, каким
// их узнаёт интерфейс (--model-info).
func printModelInfo(w io.Writer, client chatclient.Client, server, model string, numCtx any) error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	show, err := client.Show(ctx, model)
	if err != nil {
		return err
	}
	window := "сервер не сообщил"
	if n, ok := ollama.ContextLengthFromShow(show); ok {
		window = fmt.Sprint(n)
	}
	// У Ollama сервер сообщает предел модели, а загружает её с num_ctx запроса.
	if numCtx != nil {
		window += fmt.Sprintf("\nокно запроса\t%v (num_ctx из настроек)", numCtx)
	}
	levels, def := "неизвестны", "неизвестно"
	if t := show.Thinking; t != nil {
		if len(t.Values) > 0 {
			levels = strings.Join(t.Values, ", ")
		}
		if t.Default != "" {
			def = t.Default
		}
	}
	_, err = fmt.Fprintf(w, "сервер\t%s\nмодель\t%s\nокно\t%s\nуровни\t%s\nумолчание\t%s\n",
		server, model, window, levels, def)
	return err
}
