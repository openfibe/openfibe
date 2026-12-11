package tools_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/native/tools"
)

// chgLog — обёртка действий теста: пишет порядок событий, может отказать.
type chgLog struct {
	events []string
	refuse bool
}

func (l *chgLog) change(_ context.Context, path string, do func() tools.Result) tools.Result {
	l.events = append(l.events, "до "+path)
	if l.refuse {
		return tools.Result{Content: "snapshot failed", IsError: true}
	}
	res := do()
	l.events = append(l.events, "после "+path)
	return res
}

func chgExec(t *testing.T, s *tools.Set, name string, input any) tools.Result {
	t.Helper()
	raw, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	return s.Exec(context.Background(), name, raw)
}

// Обёртка — вокруг каждой записи и команды, способной изменить копию.
func TestChangeWrapsMutations(t *testing.T) {
	root := t.TempDir()
	aprWrite(t, filepath.Join(root, "a.go"), "package a\n")
	log := &chgLog{}
	h := &aprHuman{answer: tools.Decision{Allow: true}}
	s := aprSet(t, root, h, func(o *tools.Options) {
		o.Change = log.change
		o.Approve = func(ctx context.Context, req tools.ApprovalRequest) (tools.Decision, error) {
			log.events = append(log.events, "вопрос")
			return h.approve(ctx, req)
		}
	})
	steps := []struct {
		name  string
		input any
		want  []string
	}{
		{"write_file", map[string]string{"path": "dir/../new.go", "content": "x"}, []string{"до new.go", "после new.go"}},
		{"edit_file", map[string]string{"path": filepath.Join(root, "a.go"), "old_string": "a", "new_string": "b"}, []string{"до a.go", "после a.go"}},
		{"terminal", map[string]string{"command": "go version"}, []string{"до ", "после "}},
		{"terminal", map[string]string{"command": "touch x.txt"}, []string{"вопрос", "до ", "после "}},
		{"terminal", map[string]string{"command": "rm new.go"}, []string{"до ", "после "}},
		{"terminal", map[string]string{"command": "ls"}, nil},
		{"terminal", map[string]string{"command": "git status"}, nil},
		{"read_file", map[string]string{"path": "a.go"}, nil},
		{"grep", map[string]string{"pattern": "b"}, nil},
	}
	for _, st := range steps {
		log.events = nil
		res := chgExec(t, s, st.name, st.input)
		if !slices.Equal(log.events, st.want) {
			t.Errorf("%s %v: события %q, ждали %q (%s)", st.name, st.input, log.events, st.want, res.Content)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "x.txt")); err != nil {
		t.Errorf("команда с согласия не исполнена: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "new.go")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("rm своего файла не исполнен: %v", err)
	}
}

// Отказ обёртки: действие не исполняется, модель получает причину.
func TestChangeRefusalStopsAction(t *testing.T) {
	root := t.TempDir()
	aprWrite(t, filepath.Join(root, "a.go"), "package a\n")
	log := &chgLog{refuse: true}
	s := aprSet(t, root, &aprHuman{answer: tools.Decision{Allow: true}}, func(o *tools.Options) { o.Change = log.change })
	for _, c := range []struct {
		name  string
		input any
	}{
		{"write_file", map[string]string{"path": "new.go", "content": "x"}},
		{"edit_file", map[string]string{"path": "a.go", "old_string": "a", "new_string": "b"}},
		{"terminal", map[string]string{"command": "touch x.txt"}},
		{"terminal", map[string]string{"command": "go env -w GOFLAGS=-x"}},
	} {
		res := chgExec(t, s, c.name, c.input)
		if !res.IsError || !strings.Contains(res.Content, "snapshot failed") {
			t.Errorf("%s: %+v", c.name, res)
		}
	}
	if data, _ := os.ReadFile(filepath.Join(root, "a.go")); string(data) != "package a\n" {
		t.Errorf("a.go изменён: %q", data)
	}
	for _, p := range []string{"new.go", "x.txt"} {
		if _, err := os.Stat(filepath.Join(root, p)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s появился", p)
		}
	}
}

// Отклонённая команда и отказ проверки входа обёртку не зовут; в режиме чтения её нет.
func TestChangeNotCalledWithoutAction(t *testing.T) {
	root := t.TempDir()
	log := &chgLog{}
	s := aprSet(t, root, &aprHuman{answer: tools.Decision{Allow: false}}, func(o *tools.Options) { o.Change = log.change })
	chgExec(t, s, "terminal", map[string]string{"command": "touch x.txt"})
	chgExec(t, s, "write_file", map[string]string{"path": "../out.go", "content": "x"})
	chgExec(t, s, "write_file", map[string]string{"path": ".env", "content": "x"})
	if len(log.events) != 0 {
		t.Errorf("события: %q", log.events)
	}
	ro, err := tools.New(tools.Options{Root: root, Mode: executor.ModeReadOnly, Change: log.change})
	if err != nil {
		t.Fatal(err)
	}
	chgExec(t, ro, "terminal", map[string]string{"command": "cat x"})
	if len(log.events) != 0 {
		t.Errorf("режим чтения: %q", log.events)
	}
}
