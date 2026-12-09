package run

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/swarm"
)

// add-full-transcript: файл полного транскрипта кандидата в каталоге прогона.

const (
	ftRaw  = `{"messages":["сжатый"]}`
	ftFull = `{"messages":["полный"]}`
)

// ftCheckFile требует файл с заданным содержимым и правами 0600.
func ftCheckFile(t *testing.T, path, want string) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%s: %v", filepath.Base(path), err)
	}
	if string(b) != want {
		t.Fatalf("%s: содержимое %q, ожидали %q", filepath.Base(path), b, want)
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := fi.Mode().Perm(); perm != 0o600 {
		t.Fatalf("%s: права %o, ожидали 600", filepath.Base(path), perm)
	}
}

// Сценарии «Полный транскрипт рядом со сжатым» и «Повторный выбор не трогает транскрипты»:
// рой переносит FullOutput исполнителя, прогон пишет cN.full.json, fibe select файлы не меняет.
func TestFullTranscriptSavedNextToRaw(t *testing.T) {
	repoDir := initDemoRepo(t)
	ex := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if isJudgeCall(req) {
			return rateLimited(rateLimitText), nil
		}
		writeFix(req)
		return executor.ExecResult{ExitCode: 0, RawOutput: []byte(ftRaw), FullOutput: []byte(ftFull)}, nil
	}}
	rep, err := NewEngine(ex, uxProber()).RunTask(context.Background(), uxSpec(repoDir, "ft-save"))
	if err != nil {
		t.Fatalf("RunTask: %v", err)
	}
	if rep.Status != StatusJudgeUnavailable {
		t.Fatalf("предпосылка: статус %s", rep.Status)
	}
	if len(rep.Candidates) != 2 {
		t.Fatalf("предпосылка: кандидатов %d", len(rep.Candidates))
	}
	for _, name := range []string{"c1", "c2"} {
		ftCheckFile(t, filepath.Join(rep.RunDir, name+".raw.json"), ftRaw)
		ftCheckFile(t, filepath.Join(rep.RunDir, name+".full.json"), ftFull)
	}

	sel := &selectExec{answer: func() executor.ExecResult { return judgeAnswer("winner", "A") }}
	srep, err := NewEngine(sel, uxProber()).SelectTask(context.Background(), selectSpec(repoDir, "ft-save"))
	if err != nil {
		t.Fatalf("SelectTask: %v", err)
	}
	if srep.Status != StatusReadyForReview {
		t.Fatalf("ожидали READY_FOR_REVIEW, получили %s", srep.Status)
	}
	for _, name := range []string{"c1", "c2"} {
		ftCheckFile(t, filepath.Join(rep.RunDir, name+".raw.json"), ftRaw)
		ftCheckFile(t, filepath.Join(rep.RunDir, name+".full.json"), ftFull)
	}
}

// Сценарий «Права поверх старого файла»: новый полный транскрипт не наследует права 0644.
func TestFullTranscriptOwnerOnlyOnRerun(t *testing.T) {
	rep := &RunReport{RunDir: t.TempDir(), Candidates: []swarm.CandidateResult{{Index: 1, RawOutput: []byte(ftRaw), FullOutput: []byte(ftFull)}}}
	path := filepath.Join(rep.RunDir, "c1.full.json")
	if err := os.WriteFile(path, []byte("старый полный транскрипт, он длиннее нового"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := saveArtifacts(rep); err != nil {
		t.Fatalf("saveArtifacts: %v", err)
	}
	ftCheckFile(t, path, ftFull)
	ftCheckFile(t, filepath.Join(rep.RunDir, "c1.raw.json"), ftRaw)
}

// Сценарии «Прогон без сжатия поверх старого файла» и «Файлы, которых нет в новом прогоне»:
// устаревший cN.full.json удаляется только у кандидата с RawOutput; кандидат без RawOutput
// и номер, которого в прогоне нет, файлов не теряют.
func TestFullTranscriptStaleRemoved(t *testing.T) {
	rep := &RunReport{RunDir: t.TempDir(), Candidates: []swarm.CandidateResult{
		{Index: 1, RawOutput: []byte(ftRaw)},
		{Index: 2},
	}}
	for _, name := range []string{"c1.full.json", "c2.full.json", "c2.raw.json", "c3.full.json"} {
		if err := os.WriteFile(filepath.Join(rep.RunDir, name), []byte("прошлый прогон"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := saveArtifacts(rep); err != nil {
		t.Fatalf("saveArtifacts: %v", err)
	}
	if _, err := os.Stat(filepath.Join(rep.RunDir, "c1.full.json")); !os.IsNotExist(err) {
		t.Fatalf("устаревший c1.full.json должен быть удалён (err=%v)", err)
	}
	ftCheckFile(t, filepath.Join(rep.RunDir, "c1.raw.json"), ftRaw)
	ftCheckFile(t, filepath.Join(rep.RunDir, "c2.full.json"), "прошлый прогон")
	ftCheckFile(t, filepath.Join(rep.RunDir, "c2.raw.json"), "прошлый прогон")
	// Номера, которого в этом прогоне нет, сохранение не касается (как c3.patch).
	ftCheckFile(t, filepath.Join(rep.RunDir, "c3.full.json"), "прошлый прогон")
}

// Сценарий «Сбой записи»: сбой записи полного транскрипта не становится ошибкой сохранения.
func TestFullTranscriptWriteFailureIgnored(t *testing.T) {
	rep := &RunReport{RunDir: t.TempDir(), Candidates: []swarm.CandidateResult{{Index: 1, RawOutput: []byte(ftRaw), FullOutput: []byte(ftFull)}}}
	// Непустой каталог на месте файла: ни удалить, ни записать.
	if err := os.MkdirAll(filepath.Join(rep.RunDir, "c1.full.json", "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := saveArtifacts(rep); err != nil {
		t.Fatalf("сбой записи c1.full.json не должен возвращаться: %v", err)
	}
	ftCheckFile(t, filepath.Join(rep.RunDir, "c1.raw.json"), ftRaw)
	if _, err := os.Stat(filepath.Join(rep.RunDir, "report.json")); err != nil {
		t.Fatalf("report.json должен быть записан: %v", err)
	}
}
