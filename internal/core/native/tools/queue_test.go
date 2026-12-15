package tools

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/toolchain"
)

// serial-commands 1.3, спека native-executor «Команда терминала в очереди».

func queueSet(t *testing.T, tc *toolchain.Toolchain, queue func(context.Context) (func(), error), timeout time.Duration) *Set {
	t.Helper()
	s, err := New(Options{Root: t.TempDir(), Mode: executor.ModeImplement, Toolchain: tc, Queue: queue, TerminalTimeout: timeout})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func queueRun(s *Set, cmd string) Result {
	in, _ := json.Marshal(map[string]string{"command": cmd})
	return s.Exec(context.Background(), "terminal", in)
}

// В очередь встают команды набора и go у набора go; остальное и отказы — без неё.
func TestTerminalQueuesProjectCommands(t *testing.T) {
	custom := &toolchain.Toolchain{Name: "custom", Commands: []string{"sh -c true", "echo"}}
	for _, tc := range []struct {
		name string
		tc   *toolchain.Toolchain
		cmd  string
		want int
	}{
		{"команда набора", custom, "echo hi", 1},
		{"git", custom, "git status", 0},
		{"ls", custom, "ls", 0},
		{"не из списка", custom, "make check", 0},
		{"путь вне копии", custom, "echo ../../x", 0},
		{"go без набора", nil, "go version", 1},
		{"go набора go", &toolchain.Toolchain{Name: "go"}, "go version", 1},
		{"своя команда набора go", &toolchain.Toolchain{Name: "go", Commands: []string{"go", "gofmt", "echo"}}, "echo hi", 1},
		{"gofmt", &toolchain.Toolchain{Name: "go", Commands: []string{"go", "gofmt"}}, "gofmt -l .", 0},
	} {
		taken, released := 0, 0
		s := queueSet(t, tc.tc, func(context.Context) (func(), error) {
			taken++
			return func() { released++ }, nil
		}, 0)
		res := queueRun(s, tc.cmd)
		if taken != tc.want || released != taken {
			t.Errorf("%s: занята %d, освобождена %d, нужно %d; %s", tc.name, taken, released, tc.want, res.Content)
		}
	}
}

// Сценарий «Команда упала или вышла по сроку» и срок команды без ожидания.
func TestTerminalQueueReleasedOnFailureAndTimeout(t *testing.T) {
	tc := &toolchain.Toolchain{Name: "custom", Commands: []string{"sleep", "false"}}
	released := 0
	s := queueSet(t, tc, func(context.Context) (func(), error) {
		time.Sleep(400 * time.Millisecond) // дольше срока команды
		return func() { released++ }, nil
	}, 300*time.Millisecond)
	if res := queueRun(s, "sleep 0.01"); res.IsError || !strings.HasPrefix(res.Content, "exit=0") {
		t.Errorf("ожидание вошло в срок команды: %+v", res)
	}
	if res := queueRun(s, "false"); !strings.HasPrefix(res.Content, "exit=1") {
		t.Errorf("false: %+v", res)
	}
	if res := queueRun(s, "sleep 20"); !res.IsError || !strings.Contains(res.Content, "timed out") {
		t.Errorf("срок: %+v", res)
	}
	if released != 3 {
		t.Errorf("освобождена %d раз из 3", released)
	}
}

func TestTerminalQueueCancelled(t *testing.T) {
	s := queueSet(t, &toolchain.Toolchain{Name: "custom", Commands: []string{"touch"}}, func(context.Context) (func(), error) { return nil, context.Canceled }, 0)
	res := queueRun(s, "touch made")
	if !res.IsError || !strings.Contains(res.Content, context.Canceled.Error()) {
		t.Errorf("отмена: %+v", res)
	}
	if ls := queueRun(s, "ls"); strings.Contains(ls.Content, "made") {
		t.Error("команда исполнилась после отмены ожидания")
	}
	if errors.Is(s.Tainted(), context.Canceled) {
		t.Error("отмена заразила набор")
	}
}

// prefer-swarm-for-code, сценарий «Новый тест кандидата»: запись — начало команды.
func TestTerminalCommandPrefixRunsAnyTest(t *testing.T) {
	s := queueSet(t, &toolchain.Toolchain{Name: "custom", Commands: []string{"echo test"}}, nil, 0)
	if res := queueRun(s, "echo test T=NewNameTest"); res.IsError || !strings.Contains(res.Content, "test T=NewNameTest") {
		t.Errorf("запуск нового теста: %+v", res)
	}
	for _, spec := range s.Specs() {
		if spec.Name == "terminal" && !strings.Contains(spec.Description, "`echo test` (each may be followed by arguments, such as the name of one test)") {
			t.Errorf("описание terminal: %s", spec.Description)
		}
	}
}
