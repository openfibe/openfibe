// Пакет bench прогоняет набор задач бенчмарка через настоящий движок
// (run.Engine.RunTask) и сравнивает результат с эталоном.
package bench

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/openfibe/openfibe/internal/core/run"
)

// Task — задача набора бенчмарка в формате mine-tasks.sh (JSONL).
type Task struct {
	ID       string   `json:"id"`
	Commit   string   `json:"commit"`
	Base     string   `json:"base"`
	Msg      string   `json:"msg"`
	Tests    []string `json:"tests"`
	Srcs     []string `json:"srcs"`
	Pkgs     []string `json:"pkgs"`
	Red      string   `json:"red"`
	Failing  []string `json:"failing"`
	FixLines int      `json:"fix_lines"`
}

var (
	// shaRe — 7–40 строчных шестнадцатеричных символов; pkgRe — путь пакета вида ./пакет.
	shaRe = regexp.MustCompile(`^[0-9a-f]{7,40}$`)
	pkgRe = regexp.MustCompile(`^\./[A-Za-z0-9_./-]*$`)
)

// LoadTasks читает набор задач из JSONL: пустые строки пропускаются,
// незнакомые поля игнорируются; недопустимая задача или повтор id отвергает
// набор целиком, ошибка называет номер строки (с 1).
func LoadTasks(r io.Reader) ([]Task, error) {
	var tasks []Task
	seen := map[string]int{}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	n := 0
	for sc.Scan() {
		n++
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var t Task
		if err := json.Unmarshal([]byte(line), &t); err != nil {
			return nil, fmt.Errorf("line %d: parse task: %w", n, err)
		}
		if err := validateTask(t); err != nil {
			return nil, fmt.Errorf("line %d: %w", n, err)
		}
		if prev, ok := seen[t.ID]; ok {
			return nil, fmt.Errorf("line %d: duplicate task identifier %q (first seen on line %d)", n, t.ID, prev)
		}
		seen[t.ID] = n
		tasks = append(tasks, t)
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("read task set: %w", err)
	}
	return tasks, nil
}

// validateTask проверяет задачу по требованию «Проверка задачи бенча».
func validateTask(t Task) error {
	if err := run.ValidateTaskID(t.ID); err != nil {
		return err
	}
	if !shaRe.MatchString(t.Commit) {
		return fmt.Errorf("invalid commit %q: expected 7–40 lower-case hexadecimal characters", t.Commit)
	}
	if !shaRe.MatchString(t.Base) {
		return fmt.Errorf("invalid base %q: expected 7–40 lower-case hexadecimal characters", t.Base)
	}
	if len(t.Tests) == 0 {
		return errors.New("empty test list")
	}
	for _, p := range t.Tests {
		if filepath.IsAbs(p) || strings.HasPrefix(p, "/") {
			return fmt.Errorf("absolute test path %q", p)
		}
		if filepath.ToSlash(filepath.Clean(p)) != p {
			return fmt.Errorf("unclean test path %q", p)
		}
		if hasDotDot(p) {
			return fmt.Errorf("test path %q leaves the repository root", p)
		}
	}
	if len(t.Pkgs) == 0 {
		return errors.New("empty package list")
	}
	for _, p := range t.Pkgs {
		if !pkgRe.MatchString(p) {
			return fmt.Errorf("invalid package %q: expected a path like ./package", p)
		}
		if hasDotDot(p) {
			return fmt.Errorf("package %q leaves the repository root", p)
		}
	}
	if t.Red != "test" && t.Red != "build" {
		return fmt.Errorf("invalid red %q: expected test or build", t.Red)
	}
	return nil
}

// hasDotDot — есть ли в пути компонент «..» (для ./... компоненты «...» разрешены).
func hasDotDot(p string) bool {
	for _, comp := range strings.Split(filepath.ToSlash(p), "/") {
		if comp == ".." {
			return true
		}
	}
	return false
}
