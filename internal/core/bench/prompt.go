package bench

import (
	"fmt"
	"strings"
)

// Prompt строит текст задачи для агента: шаблон experiment/best-of.sh
// с сообщением коммита без трейлеров и пометкой о падении.
func Prompt(t Task) string {
	msg := stripTrailers(t.Msg)
	failing := "the package does not build: the tests refer to something the code does not have yet"
	if t.Red != "build" {
		failing = strings.Join(t.Failing, ", ")
	}
	pkgs := strings.Join(t.Pkgs, " ")
	gate := GateCmd(t)
	return fmt.Sprintf(`A task in a Go repository: fix the code so that the tests pass.

Task description:
%s

Currently failing: %s
Packages: %s
Check (must turn green): %s

Rules:
- do not change existing *_test.go files or testdata: editing them counts as a failure;
- do not commit and do not switch branches;
- finish when the check is green, and say in two lines what you changed.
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
