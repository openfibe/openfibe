package main

import (
	"io"
	"os"
	"strings"
	"testing"
)

func probe15Capture(t *testing.T, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stderr
	os.Stderr = w
	done := make(chan string)
	go func() {
		b, _ := io.ReadAll(r)
		done <- string(b)
	}()
	func() {
		defer func() {
			os.Stderr = old
			w.Close()
		}()
		fn()
	}()
	return <-done
}

// Проба: printUsage — ровно заданный текст справки.
func TestProbe15UsageExact(t *testing.T) {
	out := probe15Capture(t, printUsage)
	want := "Usage:\n" +
		"  fibe plan [flags] \"<task>\"    — build and validate a task plan (paid planner)\n" +
		"  fibe do   [flags] \"<task>\"    — plan + swarm run (or --plan <file>)\n" +
		"  fibe run    [flags]           — run the swarm directly, without the LLM planner\n" +
		"  fibe select [flags] <task-id> — repeat the judge selection on the artifacts in .fibe/runs/<task-id>/\n" +
		"  fibe doctor [flags]           — check the model server (/v1/models), the CLI and the gate\n" +
		"  fibe bench  [flags]           — benchmark a task set: fibe bench --tasks <jsonl> --repo <git> [--json];\n" +
		"                                  compare with a baseline: fibe bench compare <baseline> <current>\n" +
		"  fibe report [flags]           — run journal statistics by task class and model\n" +
		"  fibe skills  [flags]          — SKILL.md files found, triggers, allow_shell status\n" +
		"  fibe version                  — version, platform and Go version of this binary\n"
	if out != want {
		t.Errorf("usage mismatch:\n got: %q\nwant: %q", out, want)
	}
	if strings.Count(out, "\n") != 11 {
		t.Errorf("usage must be 11 lines, got %d", strings.Count(out, "\n"))
	}
}
