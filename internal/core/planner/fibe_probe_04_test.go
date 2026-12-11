package planner_test

import (
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/planner"
	"github.com/openfibe/openfibe/internal/core/store"
)

const prbNoHist = "No history with sufficient data."

// Зонд: пустая история и история без Reliable дают ровно одну строку; без PrevErrors заголовка нет.
func TestProbeBuildPromptHistoryAndErrors(t *testing.T) {
	base := planner.PromptInput{Request: "ЗАДАЧА-X", Slider: "quality", StandModel: "qwen-M", OptimalJobs: 3, ConfigGateCmd: "make gate"}
	for _, h := range [][]store.Cell{nil, {}, {{Class: "bugfix", Workflow: "best_of_n", LocalModel: "thin", N: 1}}} {
		in := base
		in.History = h
		p := planner.BuildPrompt(in)
		if strings.Count(p, prbNoHist) != 1 {
			t.Fatalf("ожидалась ровно одна строка %q:\n%s", prbNoHist, p)
		}
		if strings.Contains(p, "The previous plan was rejected by the validator:") {
			t.Fatalf("без PrevErrors блока ошибок быть не должно")
		}
		for _, w := range []string{"ЗАДАЧА-X", "quality", "qwen-M", "optimal_jobs=3", "make gate", "best_of_n"} {
			if !strings.Contains(p, w) {
				t.Errorf("в промпте нет %q", w)
			}
		}
		for _, c := range store.Classes {
			if !strings.Contains(p, c) {
				t.Errorf("в промпте нет класса %q", c)
			}
		}
	}
}

// Зонд: формат строки истории и порядок блоков (история до ошибок прошлой попытки).
func TestProbeBuildPromptHistoryLineAndOrder(t *testing.T) {
	in := planner.PromptInput{
		Request: "x", Slider: "balanced",
		History: []store.Cell{
			{Class: "bugfix", Workflow: "best_of_n", LocalModel: "m1", Executor: "cli", N: 20, Reliable: true,
				Statuses: map[string]int{"READY_FOR_REVIEW": 15}, JudgeRejectedGreen: 2, Repairs: 3, Escalations: 1, AvgPaidCalls: 1.5},
			{Class: "test", Workflow: "best_of_n", LocalModel: "m-thin", N: 2},
		},
		PrevErrors: []string{`pkgs: "./zz" — нет`, "task: пусто"},
	}
	p := planner.BuildPrompt(in)
	for _, w := range []string{
		"Journal history (only cells with sufficient data):",
		"- bugfix/best_of_n/m1/cli: n=20, ready=15, rejected by judge=2, repair=3, escalation=1, avg paid=",
	} {
		if !strings.Contains(p, w) {
			t.Errorf("нет фрагмента %q:\n%s", w, p)
		}
	}
	if strings.Contains(p, "m-thin") {
		t.Errorf("ненадёжная ячейка просочилась")
	}
	h := strings.Index(p, "Journal history")
	e := strings.Index(p, "The previous plan was rejected by the validator:")
	if h < 0 || e < 0 || h > e {
		t.Fatalf("блок ошибок должен идти после истории: h=%d e=%d", h, e)
	}
	if !strings.Contains(p[e:], "./zz") || !strings.Contains(p[e:], "task: пусто") {
		t.Errorf("ошибки должны идти после заголовка")
	}
	if i := strings.Index(p, "Task:"); i < 0 || i > h {
		t.Errorf("«Задача:» должна идти раньше истории")
	}
}
