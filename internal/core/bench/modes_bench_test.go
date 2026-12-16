package bench

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/run"
)

// add-gui 3.0: действующие параметры режима в bench.json (spec run-modes).

func TestBenchRecordsMode(t *testing.T) {
	src, base, commit := brunSource(t)
	opts := brunOpts(t, src)
	opts.N = 0
	two := 2
	opts.Config = &config.Config{DefaultLocal: "basalt", DefaultPaid: "sonnet", Modes: config.Modes{Balanced: &config.ModeSettings{Candidates: &two}}}
	res, err := Run(context.Background(), &brunStub{}, brunTasks(base, commit, "t1"), opts)
	if err != nil {
		t.Fatal(err)
	}
	want := config.Mode{Name: "balanced", Local: "basalt", Paid: "sonnet", Candidates: 2, MaxPaidCalls: 5, Probes: config.ProbesAlways}
	if res.Mode == nil || !reflect.DeepEqual(*res.Mode, want) {
		t.Fatalf("mode: %+v", res.Mode)
	}
	data, err := os.ReadFile(filepath.Join(opts.OutDir, ResultFile))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil || m["mode"].(map[string]any)["candidates"] != 2.0 {
		t.Fatalf("bench.json: %s %v", data, err)
	}
	// -n сильнее режима; у cheap зонды не включаются.
	opts = brunOpts(t, src)
	opts.Slider = run.SliderCheap
	res, err = Run(context.Background(), &brunStub{}, brunTasks(base, commit, "t1"), opts)
	if err != nil || res.Mode.Candidates != 3 || res.Mode.Probes != "" || res.Mode.MaxPaidCalls != 1 {
		t.Fatalf("cheap: %+v %v", res.Mode, err)
	}
}

// Разные параметры при том же ползунке: сравнение идёт и называет отличия;
// файл без параметров — как прежде.
func TestCompareModeWarnings(t *testing.T) {
	base := bcmpResult(run.SliderBalanced, bcmpTR("a", 3, 1, 10))
	cur := bcmpResult(run.SliderBalanced, bcmpTR("a", 2, 1, 10))
	c, err := Compare(base, cur)
	if err != nil || len(c.Warnings) != 0 {
		t.Fatalf("без параметров: %+v %v", c, err)
	}
	base.Mode = &config.Mode{Name: "balanced", Local: "s", Paid: "p", Candidates: 3, MaxPaidCalls: 5, Probes: "always"}
	c, err = Compare(base, cur)
	if err != nil || len(c.Warnings) != 0 {
		t.Fatalf("параметры только у эталона: %+v %v", c, err)
	}
	m := *base.Mode
	m.Candidates, m.Paid = 2, "q"
	cur.Mode = &m
	c, err = Compare(base, cur)
	if err != nil || len(c.Checks) == 0 {
		t.Fatalf("сравнение: %+v %v", c, err)
	}
	got := strings.Join(c.Warnings, "\n")
	if len(c.Warnings) != 2 || !strings.Contains(got, "candidates differs: baseline 3, current 2") || !strings.Contains(got, "paid differs: baseline p, current q") {
		t.Fatalf("предупреждения: %q", c.Warnings)
	}
}

// Отличия judge и planner называет compare (codex-subscription 3.2).
func TestCompareJudgePlannerWarnings(t *testing.T) {
	base := bcmpResult(run.SliderBalanced, bcmpTR("a", 1, 1, 10))
	base.Mode = &config.Mode{Name: "balanced", Local: "s", Paid: "p", Judge: "gpt", Planner: "gpt"}
	cur := bcmpResult(run.SliderBalanced, bcmpTR("a", 1, 1, 10))
	m := *base.Mode
	m.Judge, m.Planner = "", ""
	cur.Mode = &m
	c, err := Compare(base, cur)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(c.Warnings, "\n")
	if len(c.Warnings) != 2 || !strings.Contains(got, "judge differs: baseline gpt, current ") || !strings.Contains(got, "planner differs: baseline gpt, current ") {
		t.Fatalf("предупреждения: %q", c.Warnings)
	}
	// Одинаковые judge и planner — предупреждений нет.
	cur.Mode = base.Mode
	c, err = Compare(base, cur)
	if err != nil || len(c.Warnings) != 0 {
		t.Fatalf("одинаковые параметры: %+v %v", c.Warnings, err)
	}
}
