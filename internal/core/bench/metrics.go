package bench

import (
	"sort"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/run"
)

// TaskResult — результат одной задачи бенча в bench.json.
type TaskResult struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	Error  string `json:"error,omitempty"`
	RunDir string `json:"run_dir"`
	// Кандидаты и метрики — только локальная полоса (Lane == free);
	// repair и эскалация в кандидаты не входят.
	Candidates   int       `json:"candidates"`
	Green        int       `json:"green"`
	DQ           int       `json:"dq"`
	TimedOut     int       `json:"timed_out"`
	CandidateSec []float64 `json:"candidate_sec"`
	// JudgeVerdict — вердикт судьи; JudgeAccepted — «winner» с winner_index > 0.
	JudgeVerdict   string  `json:"judge_verdict,omitempty"`
	JudgeAccepted  bool    `json:"judge_accepted"`
	ProbesTotal    int     `json:"probes_total"`
	ProbesPassed   int     `json:"probes_passed"`
	WallSec        float64 `json:"wall_sec"`
	PaidCalls      int     `json:"paid_calls"`
	LocalInTokens  int     `json:"local_in_tokens"`
	LocalOutTokens int     `json:"local_out_tokens"`
}

// NewTaskResult строит результат задачи из отчёта движка и ошибки (ошибка
// подготовки снимка или RunTask). Если отчёт есть, его поля переносятся.
func NewTaskResult(id string, rep *run.RunReport, err error) TaskResult {
	tr := TaskResult{ID: id}
	if err != nil {
		tr.Error = err.Error()
	}
	if rep == nil {
		return tr
	}
	tr.Status = string(rep.Status)
	tr.RunDir = rep.RunDir
	for _, c := range rep.Candidates {
		if c.Lane != config.LaneFree {
			continue
		}
		tr.Candidates++
		tr.CandidateSec = append(tr.CandidateSec, c.Duration.Seconds())
		if c.GatePassed && c.DQ == "" {
			tr.Green++
		}
		if c.DQ != "" {
			tr.DQ++
		}
		if c.TimedOut {
			tr.TimedOut++
		}
	}
	// Синтетический вердикт --cheap (Unjudged) — не решение судьи: без него
	// judge_accept_rate дешёвого прогона всегда был бы 1.
	if rep.Judge != nil && !rep.Judge.Unjudged {
		tr.JudgeVerdict = rep.Judge.Verdict
		tr.JudgeAccepted = rep.Judge.Verdict == "winner" && rep.Judge.WinnerIndex > 0
	}
	// Платный кандидат без согласия судьи: вердикт судьи не приписываем,
	// при отказе судьи фиксируем all_incomplete.
	if rep.PaidPick != "" {
		tr.JudgeAccepted = false
		tr.JudgeVerdict = ""
		if rep.PaidPick == run.PaidPickJudgeRejected {
			tr.JudgeVerdict = "all_incomplete"
		}
	}
	// Зонды считаются как в journalEntry: всего зондов и pass победителя.
	if rep.Probes != nil {
		tr.ProbesTotal = len(rep.Probes.FileNames)
		if rep.WinnerIndex > 0 {
			for _, f := range rep.Probes.FileNames {
				if rep.Probes.Results[f][rep.WinnerIndex] == "pass" {
					tr.ProbesPassed++
				}
			}
		}
	}
	tr.WallSec = rep.WallSeconds
	tr.PaidCalls = rep.PaidCalls
	tr.LocalInTokens = rep.LocalInTokens
	tr.LocalOutTokens = rep.LocalOutTokens
	return tr
}

// Summary — сводка бенча (требование «Сводка бенча»); доли без значения — omitempty.
type Summary struct {
	Tasks              int      `json:"tasks"`
	Errors             int      `json:"errors"`
	Candidates         int      `json:"candidates"`
	Green              int      `json:"green"`
	PassAt1            *float64 `json:"pass_at_1,omitempty"`
	PassAtN            *float64 `json:"pass_at_n,omitempty"`
	DQ                 int      `json:"dq"`
	TimedOut           int      `json:"timed_out"`
	Judged             int      `json:"judged"`
	JudgeAccepted      int      `json:"judge_accepted"`
	JudgeAcceptRate    *float64 `json:"judge_accept_rate,omitempty"`
	ProbesTotal        int      `json:"probes_total"`
	ProbesPassed       int      `json:"probes_passed"`
	ProbeCompleteness  *float64 `json:"probe_completeness,omitempty"`
	MedianTaskSec      *float64 `json:"median_task_sec,omitempty"`
	MedianCandidateSec *float64 `json:"median_candidate_sec,omitempty"`
	PaidCalls          int      `json:"paid_calls"`
}

// Summarize считает сводку по задачам без error; tasks — их число, errors — число остальных.
func Summarize(results []TaskResult) Summary {
	s := Summary{}
	var greens, walls []float64
	var candSecs []float64
	for _, tr := range results {
		if tr.Error != "" {
			s.Errors++
			continue
		}
		s.Tasks++
		s.Candidates += tr.Candidates
		s.Green += tr.Green
		s.DQ += tr.DQ
		s.TimedOut += tr.TimedOut
		s.Judged += boolInt(tr.JudgeVerdict != "")
		s.JudgeAccepted += boolInt(tr.JudgeAccepted)
		s.ProbesTotal += tr.ProbesTotal
		s.ProbesPassed += tr.ProbesPassed
		s.PaidCalls += tr.PaidCalls
		walls = append(walls, tr.WallSec)
		candSecs = append(candSecs, tr.CandidateSec...)
		if tr.Green > 0 {
			greens = append(greens, 1)
		}
	}
	s.PassAt1 = ratio(s.Green, s.Candidates)
	s.PassAtN = ratio(len(greens), s.Tasks)
	s.JudgeAcceptRate = ratio(s.JudgeAccepted, s.Judged)
	s.ProbeCompleteness = ratio(s.ProbesPassed, s.ProbesTotal)
	s.MedianTaskSec = median(walls)
	s.MedianCandidateSec = median(candSecs)
	return s
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// ratio — доля num/den; нулевой знаменатель даёт отсутствие значения.
func ratio(num, den int) *float64 {
	if den == 0 {
		return nil
	}
	v := float64(num) / float64(den)
	return &v
}

// median — медиана отсортированного набора; чётное число — среднее двух средних;
// пустой набор — отсутствие значения.
func median(values []float64) *float64 {
	if len(values) == 0 {
		return nil
	}
	sorted := append([]float64(nil), values...)
	sort.Float64s(sorted)
	mid := len(sorted) / 2
	var v float64
	if len(sorted)%2 == 1 {
		v = sorted[mid]
	} else {
		v = (sorted[mid-1] + sorted[mid]) / 2
	}
	return &v
}
