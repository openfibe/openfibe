package run

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/timing"
)

func TestSwarmTimingSlots(t *testing.T) {
	for _, c := range []struct {
		source string
		limit  int
	}{{"stand", 3}, {"model", 1}, {"fallback", 1}} {
		t.Run(c.source, func(t *testing.T) {
			t.Setenv("OPENFIBE_SWARM_DIAGNOSTICS", "1")
			repo := initDemoRepo(t)
			spec := uxSpec(repo, "measure")
			spec.Slider = SliderCheap
			spec.N = 3
			spec.GateCmd = "grep -q 'a + b' calc.go"
			if c.source == "fallback" {
				dir := filepath.Join(repo, ".fibe", "runs", spec.TaskID)
				if err := os.MkdirAll(dir, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink("unrelated", filepath.Join(dir, "timing.jsonl")); err != nil {
					t.Fatal(err)
				}
			}
			p := uxProber()
			p.res.JobsSource = c.source
			p.res.OptimalJobs = c.limit
			peak, queued := 0, 0
			all := make(chan struct{})
			spec.OnTiming = func(s *timing.Summary) {
				peak = max(peak, s.Busy)
				queued = max(queued, s.Waiting)
				if s.Busy == c.limit && s.Waiting+s.Busy == 3 {
					select {
					case <-all:
					default:
						close(all)
					}
				}
			}
			e := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
				select {
				case <-all:
				case <-time.After(8 * time.Second):
					t.Error("slot barrier timeout")
				}
				writeFix(req)
				return executor.ExecResult{Duration: time.Second}, nil
			}}
			rep, err := NewEngine(e, p).RunTask(context.Background(), spec)
			if err != nil {
				t.Fatal(err)
			}
			s := rep.Timing
			if s == nil || s.Busy != 0 || s.Waiting != 0 || s.Source != c.source || peak != c.limit || queued < 3-c.limit || s.Partial || rep.PaidCalls != 0 || len(rep.Candidates) != 3 {
				t.Fatalf("peak %d queued %d: %+v", peak, queued, s)
			}
			if (s.Log == "partial") != (c.source == "fallback") {
				t.Fatal(s.Log)
			}
			for _, a := range s.Actors {
				if a.Role == "candidate" {
					for _, phase := range []string{"slot", "executor", "gate", "waiting_slot"} {
						if _, ok := a.TotalMS[phase]; !ok {
							t.Fatalf("missing %s: %+v", phase, a)
						}
					}
				}
			}
			if readReportMap(t, rep.RunDir)["timing"] == nil {
				t.Fatal("missing report timing")
			}
		})
	}
}

func TestTimingTestAuthor(t *testing.T) {
	spec := taSpec(initDemoRepo(t), "ta-time", SliderBalanced)
	rep, err := NewEngine(&taRecorder{}, uxProber()).RunTask(context.Background(), spec)
	if err != nil {
		t.Fatal(err)
	}
	var base, red, exec bool
	for _, a := range rep.Timing.Actors {
		if a.Role == "run" {
			_, base = a.TotalMS["base_gate"]
		}
		if a.Role == "test_author" {
			_, red = a.TotalMS["red_gate"]
			_, exec = a.TotalMS["executor"]
		}
	}
	if !base || !red || !exec {
		t.Fatal(rep.Timing)
	}
}

func TestTimingReviewAfterSave(t *testing.T) {
	spec := arvSpec(initDemoRepo(t), "review-time", "glm", "gemini")
	ex := &arvExec{rest: arvSwarm}
	ex.review = func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		return arvConcerns(), nil
	}
	rep, err := NewEngine(ex, uxProber()).RunTask(t.Context(), spec)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, a := range rep.Timing.Actors {
		if a.Role == "reviewer" && a.Outcomes["executor"] == "ok" {
			n++
		}
	}
	if n != 2 {
		t.Fatal(rep.Timing)
	}
}
