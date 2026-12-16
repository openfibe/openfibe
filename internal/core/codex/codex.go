// Package codex запускает программу codex для моделей ChatGPT по подписке:
// проверка входа (Status), окружение запуска (Env); исполнитель и клиент
// app-server добавляются следующими задачами change'а codex-subscription.
package codex

import "strings"

// Env возвращает окружение без ключей API (design §5): процесс codex не должен
// знать ключи, иначе подписка подменится счётом API.
func Env(src []string) []string {
	out := make([]string, 0, len(src))
	for _, kv := range src {
		if k, _, _ := strings.Cut(kv, "="); k == "OPENAI_API_KEY" || k == "CODEX_API_KEY" {
			continue
		}
		out = append(out, kv)
	}
	return out
}
