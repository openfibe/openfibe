package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/run"
)

const unsavedMarker = "Warning: run artifacts were not saved completely"

func hintReport(st run.Status) *run.RunReport {
	return &run.RunReport{
		TaskID:           "add-x",
		Status:           st,
		JudgeUnavailable: "You've hit your weekly limit",
		PaidCalls:        2,
		MaxPaidCalls:     4,
		RunDir:           filepath.Join("repo", ".fibe", "runs", "add-x"),
	}
}

func saveFailure() error {
	return fmt.Errorf("%w: %w", run.ErrSaveArtifacts, errors.New("open report.json: is a directory"))
}

func hintOutput(rep *run.RunReport, err error) string {
	var buf bytes.Buffer
	writeSelectHint(&buf, rep, err)
	return buf.String()
}

// JUDGE_UNAVAILABLE и сбой сохранения: предупреждение с числами и путём — перед подсказкой.
func TestWriteSelectHintWarnsOnSaveFailure(t *testing.T) {
	cases := map[string]error{
		"только сбой сохранения":             saveFailure(),
		"сбой сохранения, присоединённый":    errors.Join(nil, saveFailure()),
		"отмена контекста и сбой сохранения": errors.Join(fmt.Errorf("fibe select add-x прерван: %w", context.Canceled), saveFailure()),
	}
	for name, err := range cases {
		t.Run(name, func(t *testing.T) {
			rep := hintReport(run.StatusJudgeUnavailable)
			out := hintOutput(rep, err)
			lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
			if len(lines) == 0 || !strings.HasPrefix(lines[0], unsavedMarker) {
				t.Fatalf("первой должна идти строка предупреждения %q, получили:\n%s", unsavedMarker, out)
			}
			warn := lines[0]
			if !strings.Contains(warn, "2 of 4") {
				t.Fatalf("предупреждение должно называть фактическое число платных вызовов и потолок (2 из 4): %q", warn)
			}
			if !strings.Contains(warn, filepath.Join(rep.RunDir, "report.json")) {
				t.Fatalf("предупреждение должно называть путь к report.json каталога прогона: %q", warn)
			}
			iWarn, iCmd := strings.Index(out, unsavedMarker), strings.Index(out, "fibe select add-x")
			if iCmd < 0 || iWarn > iCmd {
				t.Fatalf("подсказка fibe select add-x должна идти после предупреждения:\n%s", out)
			}
			if !strings.Contains(out, "weekly limit") {
				t.Fatalf("причина отказа судьи должна остаться в выводе:\n%s", out)
			}
			if !strings.HasSuffix(out, "\n") {
				t.Fatalf("вывод должен заканчиваться переводом строки: %q", out)
			}
			if strings.Count(out, unsavedMarker) != 1 || strings.Count(out, "fibe select add-x") != 1 {
				t.Fatalf("предупреждение и подсказка печатаются по одному разу:\n%s", out)
			}
		})
	}
}

// JUDGE_UNAVAILABLE без сбоя сохранения: вывод — прежняя подсказка, без предупреждения.
func TestWriteSelectHintWithoutSaveFailure(t *testing.T) {
	rep := hintReport(run.StatusJudgeUnavailable)
	cases := map[string]error{
		"без ошибки":                 nil,
		"прерывание без сбоя записи": fmt.Errorf("fibe select add-x прерван: %w", context.Canceled),
		"посторонняя ошибка":         errors.New("сбой"),
	}
	for name, err := range cases {
		t.Run(name, func(t *testing.T) {
			out := hintOutput(rep, err)
			if out != selectHint(rep)+"\n" {
				t.Fatalf("ожидали ровно прежнюю подсказку, получили:\n%s", out)
			}
			if strings.Contains(out, "were not saved completely") {
				t.Fatalf("без сбоя сохранения предупреждения быть не должно:\n%s", out)
			}
		})
	}
}

// Другой статус или нет отчёта: ни подсказки, ни предупреждения.
func TestWriteSelectHintSilentForOtherStatuses(t *testing.T) {
	for _, st := range []run.Status{run.StatusReadyForReview, run.StatusReadyForReviewUnjudged, run.StatusNeedsHuman, run.StatusInterrupted} {
		if out := hintOutput(hintReport(st), saveFailure()); out != "" {
			t.Fatalf("для статуса %s вывод должен быть пуст, получили %q", st, out)
		}
		if note := unsavedReportNote(hintReport(st), saveFailure()); note != "" {
			t.Fatalf("для статуса %s предупреждение должно быть пусто, получили %q", st, note)
		}
	}
	if out := hintOutput(nil, saveFailure()); out != "" {
		t.Fatalf("без отчёта вывод должен быть пуст, получили %q", out)
	}
	if note := unsavedReportNote(nil, saveFailure()); note != "" {
		t.Fatalf("без отчёта предупреждение должно быть пусто, получили %q", note)
	}
}

func TestUnsavedReportNote(t *testing.T) {
	rep := hintReport(run.StatusJudgeUnavailable)
	note := unsavedReportNote(rep, saveFailure())
	if !strings.HasPrefix(note, unsavedMarker) || strings.Contains(note, "\n") {
		t.Fatalf("предупреждение — одна строка, начинающаяся с %q, получили %q", unsavedMarker, note)
	}
	if !strings.Contains(note, "paid_calls") {
		t.Fatalf("предупреждение должно называть поле paid_calls для сверки: %q", note)
	}
	rep.PaidCalls, rep.MaxPaidCalls = 3, 7
	if n := unsavedReportNote(rep, saveFailure()); !strings.Contains(n, "3 of 7") {
		t.Fatalf("числа берутся из отчёта (3 из 7): %q", n)
	}
	for name, err := range map[string]error{"nil": nil, "отмена": context.Canceled, "посторонняя": errors.New("сбой")} {
		if n := unsavedReportNote(rep, err); n != "" {
			t.Fatalf("ошибка %q без сбоя сохранения не даёт предупреждения, получили %q", name, n)
		}
	}
}

// JUDGE_UNAVAILABLE вместе со сбоем сохранения: код 1 без прерывания, 130 при прерывании.
func TestRunExitCodeJudgeUnavailableWithSaveFailure(t *testing.T) {
	rep := hintReport(run.StatusJudgeUnavailable)
	if got := runExitCode(rep, saveFailure(), false); got != 1 {
		t.Fatalf("JUDGE_UNAVAILABLE + ошибка выполнения без прерывания: ожидали код 1, получили %d", got)
	}
	if got := runExitCode(rep, errors.Join(context.Canceled, saveFailure()), true); got != 130 {
		t.Fatalf("прерывание сигналом: ожидали код 130, получили %d", got)
	}
	if got := runExitCode(rep, nil, false); got != 3 {
		t.Fatalf("JUDGE_UNAVAILABLE без ошибки: ожидали код 3, получили %d", got)
	}
}

// cmdRun и cmdSelect печатают подсказку только через writeSelectHint:
// в main.go два вызова writeSelectHint(os.Stderr, rep, err), а selectHint( вне комментариев
// встречается дважды — объявление и единственный вызов внутри writeSelectHint.
func TestSelectHintIsWiredThroughWriteSelectHint(t *testing.T) {
	data, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatal(err)
	}
	var code strings.Builder
	for _, line := range strings.Split(string(data), "\n") {
		if idx := strings.Index(line, "//"); idx >= 0 {
			line = line[:idx]
		}
		code.WriteString(line)
		code.WriteString("\n")
	}
	src := code.String()
	if n := strings.Count(src, "writeSelectHint(os.Stderr, rep, err)"); n != 2 {
		t.Fatalf("ожидали два вызова writeSelectHint(os.Stderr, rep, err) (cmdRun и cmdSelect), получили %d", n)
	}
	if n := strings.Count(src, "selectHint("); n != 2 {
		t.Fatalf("selectHint( должен встречаться дважды (объявление и вызов в writeSelectHint), получили %d", n)
	}
}
