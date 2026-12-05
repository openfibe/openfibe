package run

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/executor"
)

// blockFile делает запись файла невозможной: на его месте оказывается непустой каталог.
func blockFile(t *testing.T, path string) {
	t.Helper()
	if err := os.RemoveAll(path); err != nil {
		t.Errorf("удаление %s: %v", path, err)
	}
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Errorf("каталог на месте %s: %v", path, err)
	}
	if err := os.WriteFile(filepath.Join(path, "keep"), []byte("x"), 0o644); err != nil {
		t.Errorf("файл в каталоге %s: %v", path, err)
	}
}

// assertRegularFiles проверяет, что перечисленные файлы каталога прогона записаны обычными файлами.
func assertRegularFiles(t *testing.T, runDir string, names ...string) {
	t.Helper()
	for _, name := range names {
		info, err := os.Stat(filepath.Join(runDir, name))
		if err != nil {
			t.Fatalf("файл %s должен быть записан: %v", name, err)
		}
		if !info.Mode().IsRegular() {
			t.Fatalf("%s должен быть обычным файлом, получили %s", name, info.Mode())
		}
	}
}

func assertNonEmptyFile(t *testing.T, runDir, name string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(runDir, name))
	if err != nil {
		t.Fatalf("чтение %s: %v", name, err)
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		t.Fatalf("%s не должен быть пустым", name)
	}
}

// partialSaveRun запускает прогон из трёх кандидатов; во время вызова судьи block портит каталог прогона,
// судья отвечает answer.
func partialSaveRun(t *testing.T, taskID string, block func(runDir string), answer func() executor.ExecResult) (*RunReport, error, string) {
	t.Helper()
	repoDir := initDemoRepo(t)
	runDir := runDirOf(repoDir, taskID)
	ex := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if isJudgeCall(req) {
			block(runDir)
			return answer(), nil
		}
		writeFix(req)
		return executor.ExecResult{ExitCode: 0}, nil
	}}
	spec := uxSpec(repoDir, taskID)
	spec.N = 3
	rep, err := NewEngine(ex, uxProber()).RunTask(context.Background(), spec)
	return rep, err, runDir
}

func assertNamesFile(t *testing.T, err error, name string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), name) {
		t.Fatalf("ошибка должна называть не записавшийся файл %s, получили %v", name, err)
	}
}

// Не записался c1.patch: report.json, c1.gate.log и файлы остальных кандидатов на диске,
// ошибка называет сбой сохранения и c1.patch.
func TestRunTaskPatchWriteFailureStillWritesReport(t *testing.T) {
	rep, err, runDir := partialSaveRun(t, "sp-patch",
		func(runDir string) { blockFile(t, filepath.Join(runDir, "c1.patch")) },
		func() executor.ExecResult { return judgeAnswer("winner", "B") })
	if !errors.Is(err, ErrSaveArtifacts) {
		t.Fatalf("сбой записи патча должен вернуться как сбой сохранения артефактов, получили %v", err)
	}
	assertNamesFile(t, err, "c1.patch")
	if strings.Contains(err.Error(), "report.json") {
		t.Fatalf("report.json записался и не должен называться в ошибке: %v", err)
	}
	if rep == nil || rep.Status != StatusReadyForReview || rep.PaidCalls != 1 {
		t.Fatalf("ожидали отчёт READY_FOR_REVIEW с учтённым вызовом судьи, получили %+v", rep)
	}
	if len(rep.Candidates) != 3 {
		t.Fatalf("ожидали трёх кандидатов, получили %d", len(rep.Candidates))
	}
	assertRegularFiles(t, runDir, "report.json", "c1.gate.log", "c2.patch", "c2.gate.log", "c3.patch", "c3.gate.log")
	assertNonEmptyFile(t, runDir, "c2.patch")
	assertNonEmptyFile(t, runDir, "c3.patch")
	m := readReportMap(t, runDir)
	if m["status"] != string(StatusReadyForReview) || m["paid_calls"] != float64(1) {
		t.Fatalf("report.json должен нести итоговый статус и paid_calls: status=%v paid_calls=%v", m["status"], m["paid_calls"])
	}
}

// Судья недоступен и не записался c1.patch: report.json на диске несёт JUDGE_UNAVAILABLE и учтённый вызов.
func TestRunTaskJudgeUnavailablePatchWriteFailureStillWritesReport(t *testing.T) {
	rep, err, runDir := partialSaveRun(t, "sp-ju",
		func(runDir string) { blockFile(t, filepath.Join(runDir, "c1.patch")) },
		func() executor.ExecResult { return rateLimited(rateLimitText) })
	if !errors.Is(err, ErrSaveArtifacts) {
		t.Fatalf("сбой записи патча должен вернуться как сбой сохранения артефактов, получили %v", err)
	}
	assertNamesFile(t, err, "c1.patch")
	if rep == nil || rep.Status != StatusJudgeUnavailable || rep.PaidCalls != 1 {
		t.Fatalf("ожидали отчёт JUDGE_UNAVAILABLE с учтённым вызовом судьи, получили %+v", rep)
	}
	assertRegularFiles(t, runDir, "report.json", "c2.patch", "c3.patch")
	m := readReportMap(t, runDir)
	if m["status"] != string(StatusJudgeUnavailable) || m["paid_calls"] != float64(1) {
		t.Fatalf("report.json должен нести JUDGE_UNAVAILABLE и paid_calls=1: status=%v paid_calls=%v", m["status"], m["paid_calls"])
	}
}

// Не записался c2.gate.log: report.json и c2.patch на диске, ошибка называет c2.gate.log.
func TestRunTaskGateLogWriteFailureStillWritesReport(t *testing.T) {
	rep, err, runDir := partialSaveRun(t, "sp-log",
		func(runDir string) { blockFile(t, filepath.Join(runDir, "c2.gate.log")) },
		func() executor.ExecResult { return judgeAnswer("winner", "B") })
	if !errors.Is(err, ErrSaveArtifacts) {
		t.Fatalf("сбой записи лога гейта должен вернуться как сбой сохранения артефактов, получили %v", err)
	}
	assertNamesFile(t, err, "c2.gate.log")
	if rep == nil || rep.Status != StatusReadyForReview {
		t.Fatalf("ожидали отчёт READY_FOR_REVIEW, получили %+v", rep)
	}
	assertRegularFiles(t, runDir, "report.json", "c1.patch", "c1.gate.log", "c2.patch", "c3.patch", "c3.gate.log")
	if m := readReportMap(t, runDir); m["status"] != string(StatusReadyForReview) {
		t.Fatalf("report.json должен нести итоговый статус, получили %v", m["status"])
	}
}

// Не записались и c1.patch, и report.json: ошибка называет оба файла, остальные файлы записаны.
func TestRunTaskSeveralWriteFailuresAreAllNamed(t *testing.T) {
	rep, err, runDir := partialSaveRun(t, "sp-both",
		func(runDir string) {
			blockFile(t, filepath.Join(runDir, "c1.patch"))
			blockFile(t, filepath.Join(runDir, "report.json"))
		},
		func() executor.ExecResult { return judgeAnswer("winner", "B") })
	if !errors.Is(err, ErrSaveArtifacts) {
		t.Fatalf("сбои записи должны вернуться как сбой сохранения артефактов, получили %v", err)
	}
	assertNamesFile(t, err, "c1.patch")
	assertNamesFile(t, err, "report.json")
	if rep == nil || rep.Status != StatusReadyForReview || rep.PaidCalls != 1 {
		t.Fatalf("статус возвращённого отчёта определяется исходом прогона, получили %+v", rep)
	}
	assertRegularFiles(t, runDir, "c1.gate.log", "c2.patch", "c2.gate.log", "c3.patch", "c3.gate.log")
}
