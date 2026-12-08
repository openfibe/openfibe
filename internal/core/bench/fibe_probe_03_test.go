package bench_test

import (
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/bench"
	"github.com/openfibe/openfibe/internal/core/run"
)

func probeRes(slider run.Slider, trs ...bench.TaskResult) *bench.Result {
	return &bench.Result{Slider: slider, Tasks: trs, Summary: bench.Summarize(trs)}
}

func probeTask(id string, cands, green int, wall float64) bench.TaskResult {
	return bench.TaskResult{ID: id, Status: "READY_FOR_REVIEW", Candidates: cands, Green: green, WallSec: wall, CandidateSec: []float64{wall}}
}

func probeCheck(t *testing.T, c *bench.Comparison, metric string) bench.Check {
	t.Helper()
	for _, ch := range c.Checks {
		if ch.Metric == metric {
			return ch
		}
	}
	t.Fatalf("нет проверки %s", metric)
	return bench.Check{}
}

func TestProbeCompareTimeExactlyAtLimit(t *testing.T) {
	b := probeRes(run.SliderBalanced, probeTask("t1", 2, 1, 100))
	c := probeRes(run.SliderBalanced, probeTask("t1", 2, 1, 125))
	cmp, err := bench.Compare(b, c)
	if err != nil {
		t.Fatal(err)
	}
	if st := probeCheck(t, cmp, "median_task_sec").Status; st != bench.CheckOK {
		t.Fatalf("125 при эталоне 100 — допустимо, статус %s", st)
	}
	if !cmp.OK {
		t.Fatal("итог должен быть «без просадки»")
	}
}

func TestProbeCompareImprovementIsOK(t *testing.T) {
	b := probeRes(run.SliderBalanced, probeTask("t1", 2, 1, 100))
	c := probeRes(run.SliderBalanced, probeTask("t1", 2, 2, 10))
	cmp, err := bench.Compare(b, c)
	if err != nil {
		t.Fatal(err)
	}
	if !cmp.OK {
		t.Fatalf("улучшение не просадка: %+v", cmp.Checks)
	}
	for _, m := range []string{"pass_at_1", "pass_at_n", "judge_accept_rate", "probe_completeness", "median_task_sec", "errors"} {
		_ = probeCheck(t, cmp, m)
	}
}

func TestProbeCompareMoreErrorsIsRegression(t *testing.T) {
	bad := bench.TaskResult{ID: "t2", Error: "RED не подтвердился"}
	b := probeRes(run.SliderBalanced, probeTask("t1", 2, 1, 10), probeTask("t2", 2, 1, 10))
	c := probeRes(run.SliderBalanced, probeTask("t1", 2, 1, 10), bad)
	cmp, err := bench.Compare(b, c)
	if err != nil {
		t.Fatal(err)
	}
	if st := probeCheck(t, cmp, "errors").Status; st != bench.CheckRegression {
		t.Fatalf("errors: статус %s", st)
	}
	if cmp.OK {
		t.Fatal("итог должен быть «просадка»")
	}
	if cmp.Baseline.Errors != 0 || cmp.Current.Errors != 1 {
		t.Fatalf("errors по сторонам: %d/%d", cmp.Baseline.Errors, cmp.Current.Errors)
	}
}

func TestProbeCompareNoDataBothSides(t *testing.T) {
	b := probeRes(run.SliderBalanced, probeTask("t1", 2, 1, 10))
	c := probeRes(run.SliderBalanced, probeTask("t1", 2, 1, 10))
	cmp, err := bench.Compare(b, c)
	if err != nil {
		t.Fatal(err)
	}
	ch := probeCheck(t, cmp, "probe_completeness")
	if ch.Status != bench.CheckNoData || ch.Baseline != nil || ch.Current != nil {
		t.Fatalf("%+v", ch)
	}
	if !cmp.OK {
		t.Fatal("no_data не влияет на итог")
	}
}

func TestProbeCompareCommonOrderFollowsBaseline(t *testing.T) {
	b := probeRes(run.SliderQuality, probeTask("t3", 1, 1, 1), probeTask("t1", 1, 1, 1), probeTask("t0", 1, 1, 1))
	c := probeRes(run.SliderQuality, probeTask("t1", 1, 1, 1), probeTask("t9", 1, 1, 1), probeTask("t3", 1, 1, 1))
	cmp, err := bench.Compare(b, c)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(cmp.Common, ",") != "t3,t1" || strings.Join(cmp.OnlyBaseline, ",") != "t0" || strings.Join(cmp.OnlyCurrent, ",") != "t9" {
		t.Fatalf("common=%v only_b=%v only_c=%v", cmp.Common, cmp.OnlyBaseline, cmp.OnlyCurrent)
	}
}

func TestProbeCompareSliderErrorNamesBoth(t *testing.T) {
	_, err := bench.Compare(probeRes(run.SliderQuality, probeTask("t1", 1, 1, 1)), probeRes(run.SliderCheap, probeTask("t1", 1, 1, 1)))
	if err == nil || !strings.Contains(err.Error(), string(run.SliderQuality)) || !strings.Contains(err.Error(), string(run.SliderCheap)) {
		t.Fatalf("ошибка должна называть оба ползунка: %v", err)
	}
}
