package main

import (
	"io"
	"os"
	"strings"
	"testing"
	"unicode"

	"github.com/openfibe/openfibe/internal/core/run"
	"github.com/openfibe/openfibe/internal/core/sandbox"
	"github.com/openfibe/openfibe/internal/core/selector"
	"github.com/openfibe/openfibe/internal/core/stand"
	"github.com/openfibe/openfibe/internal/core/swarm"
)

func probe16Capture(t *testing.T, f **os.File, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := *f
	*f = w
	done := make(chan string)
	go func() {
		b, _ := io.ReadAll(r)
		done <- string(b)
	}()
	func() {
		defer func() {
			*f = old
			w.Close()
		}()
		fn()
	}()
	return <-done
}

func probe16HasCyrillic(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Cyrillic, r) {
			return true
		}
	}
	return false
}

// Проба: сводка прогона и тексты флагов/ошибок команд — по-английски.
func TestProbe16SummaryAndCommandMessages(t *testing.T) {
	rep := &run.RunReport{
		TaskID: "t1", Status: run.StatusReadyForReview, Slider: run.SliderCheap, WallSeconds: 2.25,
		Sandbox:        &sandbox.Info{Runtime: "docker", Image: "img"},
		Stand:          &stand.ProbeResult{ModelID: "m", Family: "f", OptimalJobs: 4, Warning: "slow"},
		RepairError:    "bad",
		Escalated:      true,
		Judge:          &selector.JudgeVerdict{Verdict: "pick", WinnerIndex: 2, Summary: "ok"},
		AuthorFamily:   "qwen",
		AdvisoryCritic: "hm",
		Branch:         "fibe/t1", BranchCommits: 2, PaidCalls: 1, RunDir: "/d",
		Candidates: []swarm.CandidateResult{},
	}
	out := probe16Capture(t, &os.Stdout, func() { printRunSummary(rep) })
	for _, w := range []string{
		"Task: t1 | Status: READY_FOR_REVIEW | Slider: cheap | Time: 2.2 s\n",
		"sandbox: docker img\n",
		"Local model: m (family=f, optimal_jobs=4)\n",
		"Warning: slow\n",
		"  repair(1): error: bad\n",
		"  escalate(1): not run (paid call budget exhausted)\n",
		"Judge: verdict=pick winner=#2 (ok)\n",
		"Winner author: family=qwen\n",
		"Advisory critic (no veto): hm\n",
		"Branch: fibe/t1 (commits: 2) | Paid calls: 1 | Artifacts: /d\n",
	} {
		if !strings.Contains(out, w) {
			t.Errorf("summary lacks %q in:\n%s", w, out)
		}
	}
	if probe16HasCyrillic(out) {
		t.Errorf("summary contains Cyrillic:\n%s", out)
	}

	type negCase struct {
		fn   func() int
		want string
	}
	for _, c := range []negCase{
		{func() int { return cmdDoctor([]string{"--gate-timeout", "-5"}) }, "fibe doctor: --gate-timeout must not be negative: -5\n"},
		{func() int { return cmdRun([]string{"--gate-timeout", "-5"}) }, "fibe run: --gate-timeout must not be negative: -5\n"},
	} {
		var code int
		o := probe16Capture(t, &os.Stderr, func() { code = c.fn() })
		if code != 2 || !strings.Contains(o, c.want) {
			t.Errorf("got code %d out %q, want %q", code, o, c.want)
		}
	}
	helps := map[string]func() int{
		"doctor": func() int { return cmdDoctor([]string{"-h"}) },
		"run":    func() int { return cmdRun([]string{"-h"}) },
		"select": func() int { return cmdSelect([]string{"-h"}) },
	}
	for name, fn := range helps {
		o := probe16Capture(t, &os.Stderr, func() { fn() })
		if o == "" || probe16HasCyrillic(o) {
			t.Errorf("%s -h: empty or Cyrillic output: %q", name, o)
		}
	}
	o := probe16Capture(t, &os.Stderr, func() { cmdDoctor([]string{"-h"}) })
	if !strings.Contains(o, "gate timeout in minutes (0 — gate_timeout_min from the config, otherwise 5)") {
		t.Errorf("doctor -h lacks gate-timeout description: %q", o)
	}
}
