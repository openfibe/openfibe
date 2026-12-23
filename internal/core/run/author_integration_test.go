package run

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
)

const broken31 = `package demo
import "testing"
func policy(profile string, paths []string, value string){}
func TestRun(t *testing.T){
 second:=Start()
}
func TestMore(t *testing.T){
 policy("a",nil,nil)
 turnA:=Start()
 if Add(2,3)!=5 {t.Fatal("add")}
}
`
const broken28 = `package demo
import "testing"
type req struct{Ok bool}
func TestRun(t *testing.T){
 reqs:=[]req{{Start()}}
 if Add(2,3)!=5 {t.Fatalf("%q",reqs)}
}
`

func TestAuthorCorrection(t *testing.T) {
	for _, name := range []string{"28", "31", "explicit", "spent", "budget", "rejected", "again", "free", "third", "cheap", "quality", "interrupt", "cancelGate", "cancelRecheck", "missing", "same"} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("GOPROXY", "off")
			t.Setenv("GOFLAGS", "-trimpath=false")
			t.Setenv("GOWORK", "off")
			dir := initDemoRepo(t)
			spec := taSpec(dir, "broken", SliderBalanced)
			spec.N = 3
			spec.MaxPaidCalls = 3
			spec.GateCmd = "go vet ./... && go test -count=1 ./..."
			if name == "cheap" {
				spec.Slider = SliderCheap
			}
			if name == "quality" {
				spec.Slider = SliderQuality
			}
			explicit := name == "explicit" || name == "spent" || name == "budget" || name == "free" || name == "missing" || name == "same" || name == "interrupt" || name == "cancelGate"
			if explicit {
				for _, id := range []string{"gpt-6.1-terra", "gpt-6.3-astra"} {
					p := spec.Config.Profiles["claude-sonnet"]
					p.Name = id
					p.Model = id
					spec.Config.Profiles[id] = p
				}
				spec.Config.Modes.Balanced = &config.ModeSettings{TestAuthor: "gpt-6.1-terra", Orchestrator: "gpt-6.3-astra"}
				if name == "same" {
					spec.Config.Modes.Balanced.Orchestrator = "gpt-6.1-terra"
				}
				if name == "missing" {
					spec.Config.Modes.Balanced.Orchestrator = "none"
				}
				if name == "free" {
					m := "basalt"
					spec.ReserveModel = &m
				}
				if name == "explicit" {
					spec.ForceProbes = true
				}
				if name == "budget" {
					spec.MaxPaidCalls = 2
				}
			}
			if name == "third" {
				spec.MaxPaidCalls = 1
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			rechecking := false
			done := 0
			spec.OnEvent = func(e Event) {
				if e.Kind == EventStageStart && e.Stage == StageRecheck {
					rechecking = true
				}
				if rechecking && e.Kind == EventCandidateDone {
					done++
				}
				if rechecking && name == "cancelRecheck" && e.Kind == EventCandidateGate {
					cancel()
				}
			}
			rec := &taRecorder{cand: func(q executor.ExecRequest) {
				err := os.WriteFile(filepath.Join(q.WorkDir, "calc.go"), []byte("package demo\nfunc Start()bool{return true}\nfunc Add(a,b int)int{return a+b}\n"), 0644)
				if err != nil {
					t.Error(err)
				}
			}}
			calls := 0
			rec.ta = func(ctx context.Context, q executor.ExecRequest) (executor.ExecResult, error) {
				calls++
				code := broken31
				if name == "28" {
					code = broken28
				}
				if calls == 1 && (name == "spent" || name == "third") {
					return executor.ExecResult{IsError: true}, nil
				}
				if calls == 2 && name == "spent" && !strings.Contains(q.Prompt, "agent unavailable") {
					t.Error(q.Prompt)
				}
				if calls > 1 && name != "spent" && (name != "third" || calls > 2) {
					if strings.Contains(q.Prompt, frozenTestsNote) || strings.Contains(q.Prompt, "func Start()") {
						t.Error(q.Prompt)
					}
					if name != "28" {
						for _, s := range []string{"declared and not used: second", "declared and not used: turnA", "cannot use nil as string value in argument to policy"} {
							if strings.Count(q.Prompt, s) != 1 {
								t.Error(q.Prompt)
								break
							}
						}
					}
					code = strings.NewReplacer("second:=", "", "turnA:=", "", "nil,nil", "nil,\"\"", "%q", "%+v").Replace(code)
					if name == "rejected" {
						code = strings.Replace(code, "t.Fatal", "println", 1)
					}
					if name == "again" {
						code = strings.Replace(code, "if Add", "other:=1\nif Add", 1)
					}
					if name == "interrupt" {
						cancel()
					}
					if name == "cancelGate" {
						specFile := filepath.Join(dir, ".fibe", "wt", "broken-test-author2-gate")
						go func() {
							for ctx.Err() == nil {
								if _, err := os.Stat(specFile); err == nil {
									cancel()
									return
								}
								time.Sleep(time.Millisecond)
							}
						}()
					}
				}
				return executor.ExecResult{InputTokens: 11, OutputTokens: 7}, os.WriteFile(filepath.Join(q.WorkDir, "run_test.go"), []byte(code), 0644)
			}
			rep, err := NewEngine(rec, uxProber()).RunTask(ctx, spec)
			if rep == nil {
				t.Fatal(err)
			}
			if rep.Repair != nil || rep.Escalated {
				t.Fatalf("%s %v %s %+v", rep.Status, err, rep.Candidates[0].GateOutput, rep.TestAuthor.Errors)
			}
			if name == "interrupt" || name == "cancelGate" || name == "cancelRecheck" {
				if rep.Status != StatusInterrupted || err == nil || len(rep.Candidates) != 3 {
					t.Fatal(rep.Status, err)
				}
				if name != "cancelRecheck" && (rep.PaidCalls != 2 || len(rep.TestAuthor.Attempts) != 1) {
					t.Fatal(rep.PaidCalls, rep.TestAuthor)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			a := rep.TestAuthor
			if a == nil || len(a.Errors) == 0 {
				t.Fatal(rep.Error, rep.Candidates)
			}
			if name == "spent" || name == "budget" || name == "missing" || name == "rejected" || name == "again" {
				if rep.Status != StatusNeedsHuman || !strings.Contains(rep.Error, "run_test.go:") || rep.Judge != nil || calls > 2 || a.Rechecked {
					t.Fatal(rep.Status, rep.Error, calls)
				}
				if name == "again" && (!strings.Contains(rep.Error, "other") || strings.Contains(a.Errors[0].Message, "other")) {
					t.Fatal(rep.Error)
				}
				if (name == "budget" || name == "missing") && (calls != 1 || rep.PaidCalls != 1) {
					t.Fatal(calls, rep.PaidCalls)
				}
				return
			}
			last := a.Attempts[len(a.Attempts)-1]
			if !a.Rechecked || !last.Accepted || !last.Fix || last.Fallback != explicit || done != len(rep.Candidates) || len(candCalls(rec)) != len(rep.Candidates) {
				t.Fatal(rep.Error, done, a)
			}
			if name == "third" {
				if last.Attempt != 3 || last.Lane != config.LaneFree || rep.PaidCalls != 1 {
					t.Fatal(last, rep.PaidCalls)
				}
				return
			}
			if name == "explicit" && (rep.PaidCalls != 3 || last.Model != "gpt-6.3-astra" || rep.ProbesUnavailable == "" || rep.Probes != nil) {
				t.Fatal(last, rep.ProbesUnavailable, rep.PaidCalls)
			}
			if name == "free" && last.Lane != config.LaneFree {
				t.Fatal(last)
			}
			if name == "28" && rep.PaidCalls != 1 {
				t.Fatal(rep.PaidCalls)
			}
			if rep.WinnerIndex == 0 {
				t.Fatal(rep.Status, rep.Error)
			}
			for _, ext := range []string{"patch", "gate.log"} {
				if _, err := os.Stat(filepath.Join(rep.RunDir, fmt.Sprintf("test_author%d.%s", last.Attempt, ext))); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}
