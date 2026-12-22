package bench

import (
	"errors"
	"fmt"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/run"
)

// CheckStatus — статус одной проверки сравнения.
type CheckStatus string

const (
	CheckOK         CheckStatus = "ok"
	CheckRegression CheckStatus = "regression"
	CheckNoData     CheckStatus = "no_data"
)

// Метрики проверок сравнения.
const (
	MetricPassAt1           = "pass_at_1"
	MetricPassAtN           = "pass_at_n"
	MetricJudgeAcceptRate   = "judge_accept_rate"
	MetricProbeCompleteness = "probe_completeness"
	MetricMedianTaskSec     = "median_task_sec"
	MetricErrors            = "errors"
)

// Check — одна проверка порога: значение эталона и текущее, статус и правило.
type Check struct {
	Metric   string      `json:"metric"`
	Baseline *float64    `json:"baseline"`
	Current  *float64    `json:"current"`
	Status   CheckStatus `json:"status"`
	Rule     string      `json:"rule"`
}

// Comparison — результат сравнения с эталоном по общим задачам.
type Comparison struct {
	Common       []string `json:"common"`
	OnlyBaseline []string `json:"only_baseline"`
	OnlyCurrent  []string `json:"only_current"`
	Baseline     Summary  `json:"baseline"`
	Current      Summary  `json:"current"`
	Checks       []Check  `json:"checks"`
	OK           bool     `json:"ok"`
	// Warnings — отличия параметров режима эталона и текущего результата:
	// сравнение идёт, но цифры могут быть несравнимы.
	Warnings []string `json:"warnings,omitempty"`
}

// modeWarnings называет отличия параметров режима; у файла без них — ничего.
func modeWarnings(base, cur *config.Mode) []string {
	if base == nil || cur == nil {
		return nil
	}
	var out []string
	diff := func(name string, b, c any) {
		if b != c {
			out = append(out, fmt.Sprintf("mode parameter %s differs: baseline %v, current %v", name, b, c))
		}
	}
	diff("local", base.Local, cur.Local)
	diff("paid", base.Paid, cur.Paid)
	diff("candidates", base.Candidates, cur.Candidates)
	diff("max_paid_calls", base.MaxPaidCalls, cur.MaxPaidCalls)
	diff("probes", base.Probes, cur.Probes)
	diff("judge", base.Judge, cur.Judge)
	diff("planner", base.Planner, cur.Planner)
	for _, role := range []string{"candidate", "paid_candidate", "judge", "escalation", "probe_author"} {
		diff("effort."+role, base.Effort[role], cur.Effort[role])
	}
	return out
}

// CheckSlider проверяет, что эталон прогнан на том же ползунке, что и прогон.
func CheckSlider(baseline *Result, slider run.Slider) error {
	if baseline == nil {
		return errors.New("baseline is missing")
	}
	if baseline.Slider != slider {
		return fmt.Errorf("slider differs: baseline %q, run %q", baseline.Slider, slider)
	}
	return nil
}

// Compare сравнивает текущий результат с эталоном по задачам, общим для обеих
// сторон: сводки пересчитываются по общим задачам, проверки идут в порядке
// pass_at_1, pass_at_n, judge_accept_rate, probe_completeness, median_task_sec, errors.
func Compare(baseline, current *Result) (*Comparison, error) {
	if baseline == nil || current == nil {
		return nil, errors.New("baseline and current result are required")
	}
	if baseline.Slider != current.Slider {
		return nil, fmt.Errorf("slider differs: baseline %q, current %q", baseline.Slider, current.Slider)
	}
	curByID := make(map[string]TaskResult, len(current.Tasks))
	for _, tr := range current.Tasks {
		curByID[tr.ID] = tr
	}
	c := &Comparison{Warnings: modeWarnings(baseline.Mode, current.Mode)}
	var baseTasks, curTasks []TaskResult
	for _, tr := range baseline.Tasks {
		if cur, ok := curByID[tr.ID]; ok {
			c.Common = append(c.Common, tr.ID)
			baseTasks = append(baseTasks, tr)
			curTasks = append(curTasks, cur)
			continue
		}
		c.OnlyBaseline = append(c.OnlyBaseline, tr.ID)
	}
	commonSet := make(map[string]bool, len(c.Common))
	for _, id := range c.Common {
		commonSet[id] = true
	}
	for _, tr := range current.Tasks {
		if !commonSet[tr.ID] {
			c.OnlyCurrent = append(c.OnlyCurrent, tr.ID)
		}
	}
	if len(c.Common) == 0 {
		return nil, errors.New("no common tasks")
	}
	c.Baseline = Summarize(baseTasks)
	c.Current = Summarize(curTasks)
	c.Checks = []Check{
		ratioCheck(MetricPassAt1, c.Baseline.PassAt1, c.Current.PassAt1, "not below the baseline"),
		ratioCheck(MetricPassAtN, c.Baseline.PassAtN, c.Current.PassAtN, "not below the baseline"),
		ratioCheck(MetricJudgeAcceptRate, c.Baseline.JudgeAcceptRate, c.Current.JudgeAcceptRate, "not below the baseline"),
		ratioCheck(MetricProbeCompleteness, c.Baseline.ProbeCompleteness, c.Current.ProbeCompleteness, "not below the baseline"),
		timeCheck(c.Baseline.MedianTaskSec, c.Current.MedianTaskSec),
		errorsCheck(float64(c.Baseline.Errors), float64(c.Current.Errors)),
	}
	c.OK = true
	for _, ch := range c.Checks {
		if ch.Status == CheckRegression {
			c.OK = false
			break
		}
	}
	return c, nil
}

// ratioCheck — доля «не ниже эталона»; значения нет хотя бы с одной стороны — no_data.
func ratioCheck(metric string, base, cur *float64, rule string) Check {
	return thresholdCheck(metric, base, cur, rule, func(b, c float64) bool { return c >= b })
}

func timeCheck(base, cur *float64) Check {
	return thresholdCheck(MetricMedianTaskSec, base, cur, "not above the baseline × 1.25", func(b, c float64) bool { return c <= b*1.25 })
}

func errorsCheck(base, cur float64) Check {
	return thresholdCheck(MetricErrors, &base, &cur, "not above the baseline", func(b, c float64) bool { return c <= b })
}

// thresholdCheck строит проверку: no_data при отсутствии значения хотя бы с одной
// стороны, иначе ok или regression по правилу pass.
func thresholdCheck(metric string, base, cur *float64, rule string, pass func(b, c float64) bool) Check {
	ch := Check{Metric: metric, Baseline: base, Current: cur, Rule: rule}
	switch {
	case base == nil || cur == nil:
		ch.Status = CheckNoData
	case pass(*base, *cur):
		ch.Status = CheckOK
	default:
		ch.Status = CheckRegression
	}
	return ch
}
