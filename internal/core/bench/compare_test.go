package bench

import (
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/run"
)

// add-fibe-bench: сравнение с эталоном (design §8).

func bcmpResult(slider run.Slider, trs ...TaskResult) *Result {
	return &Result{Slider: slider, Tasks: trs, Summary: Summarize(trs)}
}

// bcmpTR — задача с заданными кандидатами/зелёными и временем; судья принял, если green > 0.
func bcmpTR(id string, cands, green int, wall float64) TaskResult {
	verdict := "all_incomplete"
	if green > 0 {
		verdict = "winner"
	}
	return TaskResult{ID: id, Status: "READY_FOR_REVIEW", Candidates: cands, Green: green,
		JudgeVerdict: verdict, JudgeAccepted: green > 0, WallSec: wall, CandidateSec: []float64{wall}}
}

func bcmpCheck(t *testing.T, c *Comparison, metric string) Check {
	t.Helper()
	for _, ch := range c.Checks {
		if ch.Metric == metric {
			return ch
		}
	}
	t.Fatalf("нет проверки %s в %+v", metric, c.Checks)
	return Check{}
}

func TestCompareChecksOrder(t *testing.T) {
	b := bcmpResult(run.SliderBalanced, bcmpTR("t1", 2, 1, 100))
	c, err := Compare(b, b)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, ch := range c.Checks {
		got = append(got, ch.Metric)
	}
	want := "pass_at_1,pass_at_n,judge_accept_rate,probe_completeness,median_task_sec,errors"
	if strings.Join(got, ",") != want {
		t.Fatalf("проверки %v, ожидались %s", got, want)
	}
	if !c.OK {
		t.Fatalf("одинаковые результаты — без просадки: %+v", c.Checks)
	}
	if ch := bcmpCheck(t, c, "probe_completeness"); ch.Status != CheckNoData {
		t.Fatalf("зондов нет — нет данных: %+v", ch)
	}
}

func TestComparePass1Regression(t *testing.T) {
	// эталон: pass@1 = 2/4 = 0.5; текущий: 2/5 = 0.4; pass@N, судья, время равны.
	b := bcmpResult(run.SliderBalanced, bcmpTR("t1", 2, 1, 100), bcmpTR("t2", 2, 1, 100))
	cur := bcmpResult(run.SliderBalanced, bcmpTR("t1", 3, 1, 100), bcmpTR("t2", 2, 1, 100))
	c, err := Compare(b, cur)
	if err != nil {
		t.Fatal(err)
	}
	if ch := bcmpCheck(t, c, "pass_at_1"); ch.Status != CheckRegression {
		t.Fatalf("pass_at_1: %+v", ch)
	}
	if c.OK {
		t.Fatal("итог должен быть «просадка»")
	}
	if ch := bcmpCheck(t, c, "pass_at_n"); ch.Status != CheckOK {
		t.Fatalf("pass_at_n: %+v", ch)
	}
}

func TestCompareTimeTolerance(t *testing.T) {
	b := bcmpResult(run.SliderBalanced, bcmpTR("t1", 2, 1, 100))
	c, err := Compare(b, bcmpResult(run.SliderBalanced, bcmpTR("t1", 2, 1, 120)))
	if err != nil {
		t.Fatal(err)
	}
	if !c.OK {
		t.Fatalf("120 с против 100 с — в допуске: %+v", c.Checks)
	}
	c, err = Compare(b, bcmpResult(run.SliderBalanced, bcmpTR("t1", 2, 1, 130)))
	if err != nil {
		t.Fatal(err)
	}
	if ch := bcmpCheck(t, c, "median_task_sec"); ch.Status != CheckRegression || c.OK {
		t.Fatalf("130 с против 100 с — просадка: %+v", ch)
	}
}

func TestCompareDifferentTaskSets(t *testing.T) {
	b := bcmpResult(run.SliderBalanced, bcmpTR("t1", 2, 0, 100), bcmpTR("t2", 2, 2, 100))
	cur := bcmpResult(run.SliderBalanced, bcmpTR("t2", 2, 2, 100), bcmpTR("t3", 2, 0, 100))
	c, err := Compare(b, cur)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(c.Common, ",") != "t2" || strings.Join(c.OnlyBaseline, ",") != "t1" || strings.Join(c.OnlyCurrent, ",") != "t3" {
		t.Fatalf("наборы: общие %v, эталон %v, текущий %v", c.Common, c.OnlyBaseline, c.OnlyCurrent)
	}
	if c.Baseline.Tasks != 1 || c.Current.Tasks != 1 || !c.OK {
		t.Fatalf("сводки по общим задачам: %+v / %+v, ok=%v", c.Baseline, c.Current, c.OK)
	}
}

func TestCompareErrorsOnCommonTasks(t *testing.T) {
	bad := TaskResult{ID: "t3", Error: "сбой"}
	b := bcmpResult(run.SliderBalanced, bcmpTR("t1", 2, 1, 100))
	cur := bcmpResult(run.SliderBalanced, bcmpTR("t1", 2, 1, 100), bad)
	c, err := Compare(b, cur)
	if err != nil {
		t.Fatal(err)
	}
	if ch := bcmpCheck(t, c, "errors"); ch.Status != CheckOK || c.Current.Errors != 0 {
		t.Fatalf("ошибка вне общих задач не считается: %+v", ch)
	}
	b2 := bcmpResult(run.SliderBalanced, bcmpTR("t1", 2, 1, 100), bcmpTR("t3", 2, 1, 100))
	c, err = Compare(b2, cur)
	if err != nil {
		t.Fatal(err)
	}
	if ch := bcmpCheck(t, c, "errors"); ch.Status != CheckRegression || c.OK {
		t.Fatalf("новая ошибка на общей задаче — просадка: %+v", ch)
	}
}

func TestCompareSliderMismatch(t *testing.T) {
	b := bcmpResult(run.SliderBalanced, bcmpTR("t1", 2, 1, 100))
	cur := bcmpResult(run.SliderCheap, bcmpTR("t1", 2, 1, 100))
	_, err := Compare(b, cur)
	if err == nil || !strings.Contains(err.Error(), string(run.SliderBalanced)) || !strings.Contains(err.Error(), string(run.SliderCheap)) {
		t.Fatalf("ошибка должна называть оба ползунка: %v", err)
	}
	if err := CheckSlider(b, run.SliderCheap); err == nil {
		t.Fatal("CheckSlider должен отвергать другой ползунок")
	}
	if err := CheckSlider(b, run.SliderBalanced); err != nil {
		t.Fatalf("CheckSlider на том же ползунке: %v", err)
	}
}

func TestCompareNoCommonTasks(t *testing.T) {
	b := bcmpResult(run.SliderBalanced, bcmpTR("t1", 2, 1, 100))
	cur := bcmpResult(run.SliderBalanced, bcmpTR("t2", 2, 1, 100))
	if _, err := Compare(b, cur); err == nil || !strings.Contains(err.Error(), "нет общих задач") {
		t.Fatalf("ожидалась ошибка «нет общих задач»: %v", err)
	}
}

func TestCompareJudgeNoDataOneSide(t *testing.T) {
	b := bcmpResult(run.SliderBalanced, bcmpTR("t1", 2, 1, 100))
	tr := bcmpTR("t1", 2, 1, 100)
	tr.JudgeVerdict, tr.JudgeAccepted = "", false
	c, err := Compare(b, bcmpResult(run.SliderBalanced, tr))
	if err != nil {
		t.Fatal(err)
	}
	ch := bcmpCheck(t, c, "judge_accept_rate")
	if ch.Status != CheckNoData || ch.Baseline == nil || ch.Current != nil {
		t.Fatalf("judge_accept_rate: %+v", ch)
	}
	if !c.OK {
		t.Fatalf("нет данных не влияет на итог: %+v", c.Checks)
	}
}
