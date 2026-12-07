package bench

import (
	"fmt"
	"strings"
)

// Prompt строит текст задачи для агента: шаблон experiment/best-of.sh
// с сообщением коммита без трейлеров и пометкой о падении.
func Prompt(t Task) string {
	msg := stripTrailers(t.Msg)
	failing := "пакет не собирается: тесты ссылаются на то, чего в коде ещё нет"
	if t.Red != "build" {
		failing = strings.Join(t.Failing, ", ")
	}
	pkgs := strings.Join(t.Pkgs, " ")
	gate := GateCmd(t)
	return fmt.Sprintf(`Задача в Go-репозитории: исправь код так, чтобы прошли тесты.

Описание задачи:
%s

Сейчас падает: %s
Пакеты: %s
Проверка (должна стать зелёной): %s

Правила:
- существующие *_test.go и testdata не меняй — их правка считается провалом;
- не коммить и не переключай ветки;
- закончи, когда проверка зелёная, и в двух строках напиши, что изменил.
`, msg, failing, pkgs, gate)
}

// GateCmd строит команду гейта задачи: go build ./... && go vet <pkgs> && go test -count=1 <pkgs>.
func GateCmd(t Task) string {
	pkgs := strings.Join(t.Pkgs, " ")
	return fmt.Sprintf("go build ./... && go vet %s && go test -count=1 %s", pkgs, pkgs)
}

// stripTrailers убирает из сообщения строчки-трейлеры Co-Authored-By: и
// Signed-off-by: (без учёта регистра) построчно по префиксу.
func stripTrailers(msg string) string {
	lines := strings.Split(msg, "\n")
	kept := lines[:0:0]
	for _, line := range lines {
		low := strings.ToLower(strings.TrimSpace(line))
		skip := strings.HasPrefix(low, "co-authored-by:") || strings.HasPrefix(low, "signed-off-by:")
		if !skip {
			kept = append(kept, line)
		}
	}
	return strings.TrimSpace(strings.Join(kept, "\n"))
}
