package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/planner"
)

// add-plan-and-do: ошибки использования fibe plan / fibe do, исполнение невалидного --plan (design §5).

func pcRun(t *testing.T, fn func([]string, *bytes.Buffer, *bytes.Buffer) int, args ...string) (int, string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	code := fn(args, &out, &errb)
	return code, out.String(), errb.String()
}

func pcPlan(args []string, out, errb *bytes.Buffer) int { return cmdPlan(args, out, errb) }
func pcDo(args []string, out, errb *bytes.Buffer) int   { return cmdDo(args, out, errb) }

func pcWritePlan(t *testing.T, p planner.Saved) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "plan.json")
	raw, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func pcSaved() planner.Saved {
	return planner.Saved{
		Plan: planner.Plan{
			Class: "bugfix", Workflow: "best_of_n", GateMode: "red_green",
			Pkgs: []string{"./nodir"}, Task: "ЗАДАЧА-РОЯ", Rationale: "обоснование",
		},
		TaskID: "pc", Slider: "balanced", PaidCalls: 1, Request: "починить",
	}
}

func TestCmdPlanWithoutTextIsUsageError(t *testing.T) {
	jcSetJournal(t)
	repo := t.TempDir()
	if code, _, stderr := pcRun(t, pcPlan, "--repo", repo); code != 2 || !strings.Contains(stderr, "fibe plan") {
		t.Fatalf("fibe plan без текста — код 2, получили %d: %s", code, stderr)
	}
	if code, _, _ := pcRun(t, pcPlan, "--repo", repo, "--no-such-flag", "x"); code != 2 {
		t.Fatalf("неизвестный флаг — код 2, получили %d", code)
	}
	if _, err := os.Stat(filepath.Join(repo, ".fibe")); err == nil {
		t.Fatalf("ошибка использования не должна создавать .fibe")
	}
}

func TestCmdDoUsageErrors(t *testing.T) {
	jcSetJournal(t)
	repo := t.TempDir()
	plan := pcWritePlan(t, pcSaved())
	spec := filepath.Join(t.TempDir(), "task.md")
	if err := os.WriteFile(spec, []byte("задача"), 0o644); err != nil {
		t.Fatal(err)
	}
	for name, args := range map[string][]string{
		"без текста и --plan": {"--repo", repo},
		"--plan и текст":      {"--repo", repo, "--plan", plan, "починить"},
		"--plan и --spec":     {"--repo", repo, "--plan", plan, "--spec", spec},
		"неизвестный флаг":    {"--repo", repo, "--no-such-flag"},
	} {
		if code, _, stderr := pcRun(t, pcDo, args...); code != 2 {
			t.Fatalf("%s: ожидали код 2, получили %d: %s", name, code, stderr)
		}
	}
}

func TestCmdDoUnreadablePlanFile(t *testing.T) {
	jcSetJournal(t)
	repo := t.TempDir()
	broken := filepath.Join(t.TempDir(), "broken.json")
	if err := os.WriteFile(broken, []byte("{не json"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{filepath.Join(t.TempDir(), "нет.json"), broken} {
		if code, _, stderr := pcRun(t, pcDo, "--repo", repo, "--plan", path); code != 1 || !strings.Contains(stderr, "fibe do") {
			t.Fatalf("нечитаемый план %s — код 1, получили %d: %s", path, code, stderr)
		}
	}
}

func TestCmdDoInvalidSavedPlanStartsNothing(t *testing.T) {
	jcSetJournal(t)
	repo := t.TempDir()
	code, _, stderr := pcRun(t, pcDo, "--repo", repo, "--plan", pcWritePlan(t, pcSaved()))
	if code != 1 || !strings.Contains(stderr, "./nodir") {
		t.Fatalf("невалидный сохранённый план — код 1 с ошибкой о пакете, получили %d: %s", code, stderr)
	}
	if _, err := os.Stat(filepath.Join(repo, ".fibe", "runs")); err == nil {
		t.Fatalf("прогон не должен начинаться")
	}
}

func TestPlanSummary(t *testing.T) {
	s := pcSaved()
	s.Pkgs = []string{"./calc"}
	got := planSummary(&s)
	for _, want := range []string{"pc", "bugfix", "best_of_n", "red_green", "go build ./... && go vet ./calc && go test -count=1 ./calc", "ЗАДАЧА-РОЯ", "обоснование", "1"} {
		if !strings.Contains(got, want) {
			t.Fatalf("сводка плана должна содержать %q:\n%s", want, got)
		}
	}
}

func TestUsageListsPlanAndDo(t *testing.T) {
	_, stderr := captureStderr(t, func() int { printUsage(); return 0 })
	for _, want := range []string{"fibe plan", "fibe do"} {
		if !strings.Contains(stderr, want) {
			t.Fatalf("справка должна называть %s:\n%s", want, stderr)
		}
	}
}
