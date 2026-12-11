package native

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/executor"
)

// Ход агента: ответ модели — токены и окно, начало инструмента — имя и цель.
func TestProgress(t *testing.T) {
	_, srv := newFakeModel(t,
		fakeOK(fakeMessage("tool_use", `{"input_tokens":100,"cache_read_input_tokens":20,"cache_creation_input_tokens":3,"output_tokens":7}`,
			fakeToolUse("t1", "grep", `{"pattern":"func","path":"a"}`), fakeToolUse("t2", "terminal", `{"command":"ls a"}`))),
		fakeOK(fakeMessage("tool_use", `{"input_tokens":200,"output_tokens":5}`, fakeToolUse("t3", "attempt_completion", `{"result":"ок"}`))))
	req := testRequest(t, srv)
	req.Profile.ContextWindow = 5000
	var got []executor.AgentProgress
	req.OnProgress = func(p executor.AgentProgress) { got = append(got, p) }
	res, err := testExecutor().Run(context.Background(), req)
	if err != nil || res.IsError {
		t.Fatalf("Run: %+v, %v", res, err)
	}
	first := executor.AgentProgress{ContextUsed: 130, Window: 5000, InputTokens: 123, OutputTokens: 7}
	second := executor.AgentProgress{ContextUsed: 205, Window: 5000, InputTokens: 323, OutputTokens: 12}
	with := func(p executor.AgentProgress, tool, target string) executor.AgentProgress {
		p.Tool, p.Target = tool, target
		return p
	}
	want := []executor.AgentProgress{first, with(first, "grep", "func a"), with(first, "terminal", "ls a"), second, with(second, "attempt_completion", "")}
	if len(got) != len(want) {
		t.Fatalf("событий %d: %+v", len(got), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("событие %d: %+v, нужно %+v", i, got[i], want[i])
		}
	}
}

// Без окна в профиле — окно, по которому исполнитель сжимает историю.
func TestProgressDefaultWindow(t *testing.T) {
	_, srv := newFakeModel(t, fakeOK(fakeMessage("end_turn", "", fakeText("ок"))))
	req := testRequest(t, srv)
	window := 0
	req.OnProgress = func(p executor.AgentProgress) { window = p.Window }
	if _, err := testExecutor().Run(context.Background(), req); err != nil || window != defaultContextWindow {
		t.Errorf("окно %d, %v", window, err)
	}
}

func TestProgressCountsCondensations(t *testing.T) {
	read := func(id, usage string) fakeReply {
		return fakeOK(fakeMessage("tool_use", usage, fakeToolUse(id, "read_file", `{"path":"big.txt"}`)))
	}
	low, high := `{"input_tokens":1,"output_tokens":1}`, `{"input_tokens":900,"output_tokens":1}`
	_, srv := newFakeModel(t, read("t1", low), read("t2", low), read("t3", low), read("t4", high), fakeOK(fakeMessage("end_turn", "", fakeText("ок"))))
	req := testRequest(t, srv)
	req.Profile.ContextWindow = 1000
	if err := os.WriteFile(filepath.Join(req.WorkDir, "big.txt"), []byte(strings.Repeat("x", 9000)), 0o600); err != nil {
		t.Fatal(err)
	}
	var got []int
	req.OnProgress = func(p executor.AgentProgress) { got = append(got, p.Condensations) }
	if _, err := testExecutor().Run(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if got[0] != 0 || got[len(got)-1] != 1 {
		t.Errorf("сжатия по шагам: %v", got)
	}
}

func TestToolTarget(t *testing.T) {
	for input, want := range map[string]string{
		`{"path":"a.go","content":"ТЕЛО"}`: "a.go",
		`{"command":"go test ./..."}`:      "go test ./...",
		`{"pattern":"*.go"}`:               "*.go",
		`{"pattern":"x","path":"d"}`:       "x d",
		`{"name":"lint"}`:                  "lint",
		`{"questions":[]}`:                 "",
		`[`:                                "",
		`{"path":5}`:                       "",
	} {
		if got := ToolTarget(json.RawMessage(input)); got != want {
			t.Errorf("%s: %q, нужно %q", input, got, want)
		}
	}
}
