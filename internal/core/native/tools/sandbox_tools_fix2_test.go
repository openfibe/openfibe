package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/proc"
	"github.com/openfibe/openfibe/internal/core/sandbox"
)

// add-sandbox, правки по ревью 334a16e: ошибка заражения от среды — ошибка
// инструмента при любом коде выхода; после неё набор отклоняет все вызовы (design §13).

// ttaintEnv возвращает заражение на первой команде и считает вызовы.
type ttaintEnv struct {
	calls int
	exit  int
}

func (e *ttaintEnv) Run(context.Context, string, string, ...string) (proc.Result, error) {
	e.calls++
	var cmdErr error
	if e.exit != 0 {
		cmdErr = errors.New("exit status 1")
	}
	return proc.Result{ExitCode: e.exit, Stdout: []byte("вывод команды\n")},
		errors.Join(cmdErr, fmt.Errorf("%w: sub/.git", sandbox.ErrTainted))
}

func (e *ttaintEnv) Check(context.Context) error { return nil }
func (e *ttaintEnv) Info() sandbox.Info          { return sandbox.Info{Runtime: "docker", Image: "golang:1.27"} }

func TestTerminalTaintIsToolErrorEvenWithExitCode(t *testing.T) {
	for _, exit := range []int{0, 1} {
		env := &ttaintEnv{exit: exit}
		s, _ := tsbxSet(t, env)
		if s.Tainted() != nil {
			t.Fatalf("новый набор не заражён: %v", s.Tainted())
		}
		r := tsbxTerminal(t, s, "go test ./...")
		if !r.IsError || !strings.Contains(r.Content, sandbox.ErrTainted.Error()) {
			t.Fatalf("exit=%d: заражение должно быть ошибкой инструмента с её текстом: %+v", exit, r)
		}
		if !errors.Is(s.Tainted(), sandbox.ErrTainted) {
			t.Fatalf("exit=%d: набор должен запомнить заражение: %v", exit, s.Tainted())
		}
	}
}

func TestTaintedSetRejectsEveryCall(t *testing.T) {
	env := &ttaintEnv{exit: 1}
	s, root := tsbxSet(t, env)
	if err := os.WriteFile(filepath.Join(root, "f.txt"), []byte("секрет-на-машине\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tsbxTerminal(t, s, "go test ./...")

	// git на машине после заражения не запускается: ответа git в тексте нет.
	r := tsbxTerminal(t, s, "git status")
	if !r.IsError || !strings.Contains(r.Content, sandbox.ErrTainted.Error()) {
		t.Fatalf("git после заражения должен быть отклонён ошибкой заражения: %+v", r)
	}
	if strings.Contains(r.Content, "exit=") {
		t.Fatalf("git после заражения запущен: %q", r.Content)
	}
	r = tsbxTerminal(t, s, "ls")
	if !r.IsError || env.calls != 1 {
		t.Fatalf("команда после заражения ушла в среду: вызовов %d, %+v", env.calls, r)
	}
	in, _ := json.Marshal(map[string]any{"path": "f.txt"})
	r = s.Exec(context.Background(), "read_file", in)
	if !r.IsError || strings.Contains(r.Content, "секрет-на-машине") {
		t.Fatalf("read_file после заражения должен быть отклонён: %+v", r)
	}
	in, _ = json.Marshal(map[string]any{"path": "g.txt", "content": "x"})
	r = s.Exec(context.Background(), "write_file", in)
	if !r.IsError {
		t.Fatalf("write_file после заражения должен быть отклонён: %+v", r)
	}
	if _, err := os.Stat(filepath.Join(root, "g.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("write_file после заражения записал файл (stat: %v)", err)
	}
}

func TestCleanSetIsNotTainted(t *testing.T) {
	env := &tsbxEnv{}
	s, _ := tsbxSet(t, env)
	tsbxTerminal(t, s, "go version")
	if s.Tainted() != nil {
		t.Fatalf("чистая команда не заражает набор: %v", s.Tainted())
	}
}
