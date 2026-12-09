package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/run"
	"github.com/openfibe/openfibe/internal/core/store"
)

// add-journal-store: флаг --class, предупреждение о сбое журнала и fibe report (design §4).

func jcSetJournal(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "j", "journal.db")
	t.Setenv("FIBE_JOURNAL", path)
	return path
}

func jcEntry(id, repo, class, model, status string) store.Entry {
	return store.Entry{
		RunID: id, TaskID: "t-" + id, Repo: repo, Class: class, EntryMode: "run", Slider: "balanced",
		Workflow: "best_of_n", LocalModel: model, GateMode: "red_green", FinalStatus: status,
		StartedAt: time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC),
	}
}

func jcUpsert(t *testing.T, path string, es ...store.Entry) {
	t.Helper()
	j := store.New(path)
	for _, e := range es {
		if err := j.Upsert(context.Background(), e); err != nil {
			t.Fatalf("Upsert: %v", err)
		}
	}
}

func jcRepo(t *testing.T) (dir, key string) {
	t.Helper()
	dir = t.TempDir()
	key, err := store.RepoKey(dir)
	if err != nil {
		t.Fatal(err)
	}
	return dir, key
}

func jcReport(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	code := cmdReport(args, &out, &errb)
	return code, out.String(), errb.String()
}

func jcCells(t *testing.T, stdout string) []store.Cell {
	t.Helper()
	var cs []store.Cell
	if err := json.Unmarshal([]byte(stdout), &cs); err != nil {
		t.Fatalf("stdout должен быть JSON-массивом ячеек: %v\n%s", err, stdout)
	}
	return cs
}

// --- fibe run --class ---

func TestCmdRunUnknownClassIsUsageError(t *testing.T) {
	path := jcSetJournal(t)
	repo := t.TempDir()
	code, stderr := captureStderr(t, func() int {
		return cmdRun([]string{"--repo", repo, "--prompt", "задача", "--class", "docs"})
	})
	if code != 2 {
		t.Fatalf("неизвестный класс — код 2, получили %d\n%s", code, stderr)
	}
	for _, c := range store.Classes {
		if !strings.Contains(stderr, c) {
			t.Fatalf("ошибка должна перечислять допустимые классы (нет %q):\n%s", c, stderr)
		}
	}
	if _, err := os.Stat(filepath.Join(repo, ".fibe")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("каталог .fibe не должен создаваться (stat: %v)", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("файл журнала не должен создаваться (stat: %v)", err)
	}
}

// --- предупреждение о сбое журнала ---

func TestJournalNote(t *testing.T) {
	if got := journalNote(&run.RunReport{}); got != "" {
		t.Fatalf("без сбоя журнала строки нет, получили %q", got)
	}
	got := journalNote(&run.RunReport{JournalError: "диск полон"})
	if got != "Внимание: запись в журнал не удалась: диск полон" {
		t.Fatalf("journalNote = %q", got)
	}
}

func TestJournalErrorInJSONReport(t *testing.T) {
	raw, err := json.Marshal(&run.RunReport{JournalError: "диск полон"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"journal_error":"диск полон"`) {
		t.Fatalf("JSON-отчёт должен содержать journal_error: %s", raw)
	}
	raw, _ = json.Marshal(&run.RunReport{})
	if strings.Contains(string(raw), "journal_error") {
		t.Fatalf("без сбоя поле journal_error не выводится: %s", raw)
	}
}

// --- fibe report ---

func TestCmdReportMissingJournalIsEmpty(t *testing.T) {
	path := jcSetJournal(t)
	dir, _ := jcRepo(t)
	code, stdout, stderr := jcReport(t, "--repo", dir)
	if code != 0 || !strings.Contains(stdout+stderr, "журнал пуст") && !strings.Contains(stdout+stderr, "Журнал пуст") {
		t.Fatalf("пустой журнал: код %d, вывод %q / %q", code, stdout, stderr)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("fibe report не должен создавать файл журнала (stat: %v)", err)
	}
	code, stdout, _ = jcReport(t, "--repo", dir, "--json")
	if code != 0 || stdout != "[]\n" {
		t.Fatalf("пустой журнал с --json: код %d, stdout %q, ожидали \"[]\\n\"", code, stdout)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("fibe report --json не должен создавать файл журнала (stat: %v)", err)
	}
}

func TestCmdReportFiltersByRepoAndAll(t *testing.T) {
	path := jcSetJournal(t)
	dirA, keyA := jcRepo(t)
	_, keyB := jcRepo(t)
	jcUpsert(t, path,
		jcEntry("a1", keyA, "bugfix", "M", "READY_FOR_REVIEW"),
		jcEntry("a2", keyA, "bugfix", "M", "NEEDS_HUMAN"),
		jcEntry("a3", keyA, "", "M", "READY_FOR_REVIEW"),
		jcEntry("b1", keyB, "feature", "M", "READY_FOR_REVIEW"),
	)
	code, stdout, stderr := jcReport(t, "--repo", dirA, "--json")
	if code != 0 {
		t.Fatalf("код %d: %s", code, stderr)
	}
	cs := jcCells(t, stdout)
	if len(cs) != 2 || cs[0].Class != "bugfix" || cs[0].Workflow != "best_of_n" || cs[0].LocalModel != "M" || cs[0].N != 2 || cs[1].Class != "" || cs[1].N != 1 {
		t.Fatalf("ячейки репозитория A: %+v", cs)
	}
	code, stdout, _ = jcReport(t, "--all", "--json")
	total := 0
	for _, c := range jcCells(t, stdout) {
		total += c.N
	}
	if code != 0 || total != 4 {
		t.Fatalf("--all должен учитывать все четыре строки: код %d, всего %d", code, total)
	}
}

func TestCmdReportDefaultRepoIsCwd(t *testing.T) {
	path := jcSetJournal(t)
	dir, key := jcRepo(t)
	jcUpsert(t, path, jcEntry("a1", key, "bugfix", "M", "READY_FOR_REVIEW"))
	t.Chdir(dir)
	code, stdout, _ := jcReport(t, "--json")
	if cs := jcCells(t, stdout); code != 0 || len(cs) != 1 || cs[0].N != 1 {
		t.Fatalf("по умолчанию --repo . : код %d, ячейки %+v", code, cs)
	}
}

func TestCmdReportTextTable(t *testing.T) {
	path := jcSetJournal(t)
	dir, key := jcRepo(t)
	e1 := jcEntry("r1", key, "feature", "qwen/M", "READY_FOR_REVIEW")
	e1.JudgeRejectedGreen, e1.PaidCalls, e1.WallSec = true, 3, 100
	e2 := jcEntry("r2", key, "feature", "qwen/M", "NEEDS_HUMAN")
	e2.PaidCalls, e2.WallSec = 1, 300
	e3 := jcEntry("r3", key, "", "qwen/M", "READY_FOR_REVIEW")
	jcUpsert(t, path, e1, e2, e3)

	code, stdout, stderr := jcReport(t, "--repo", dir)
	if code != 0 {
		t.Fatalf("код %d: %s", code, stderr)
	}
	for _, want := range []string{"feature", "класс не указан", "qwen/M", "1 (50%)", "мало данных", path} {
		if !strings.Contains(stdout, want) {
			t.Fatalf("таблица должна содержать %q:\n%s", want, stdout)
		}
	}
}

func TestCmdReportReliableMarker(t *testing.T) {
	path := jcSetJournal(t)
	dir, key := jcRepo(t)
	for i := 0; i < 10; i++ {
		jcUpsert(t, path, jcEntry(fmt.Sprintf("r%d", i), key, "bugfix", "M", "READY_FOR_REVIEW"))
	}
	code, stdout, _ := jcReport(t, "--repo", dir)
	if code != 0 || strings.Contains(stdout, "мало данных") {
		t.Fatalf("ячейка из 10 строк — без пометки «мало данных»: код %d\n%s", code, stdout)
	}
	code, stdout, _ = jcReport(t, "--repo", dir, "--json")
	if cs := jcCells(t, stdout); code != 0 || len(cs) != 1 || !cs[0].Reliable {
		t.Fatalf("reliable при N=10: %+v", cs)
	}
}

func TestCmdReportMinNFromConfig(t *testing.T) {
	path := jcSetJournal(t)
	dir, key := jcRepo(t)
	if err := os.MkdirAll(filepath.Join(dir, ".fibe"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".fibe", "profiles.yaml"), []byte("journal_min_n: 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	jcUpsert(t, path, jcEntry("r1", key, "bugfix", "M", "READY_FOR_REVIEW"), jcEntry("r2", key, "bugfix", "M", "READY_FOR_REVIEW"))
	code, stdout, stderr := jcReport(t, "--repo", dir, "--json")
	if cs := jcCells(t, stdout); code != 0 || len(cs) != 1 || !cs[0].Reliable {
		t.Fatalf("journal_min_n: 2 и две строки — reliable: код %d, %+v, %s", code, cs, stderr)
	}
}

func TestCmdReportUsageErrors(t *testing.T) {
	jcSetJournal(t)
	dir, _ := jcRepo(t)
	for _, args := range [][]string{
		{"--repo", dir, "--all"},
		{"--no-such-flag"},
		{"лишний"},
	} {
		if code, _, _ := jcReport(t, args...); code != 2 {
			t.Fatalf("fibe report %v — ошибка использования, код 2, получили %d", args, code)
		}
	}
}

func TestCmdReportBadRepoIsError(t *testing.T) {
	jcSetJournal(t)
	if code, _, stderr := jcReport(t, "--repo", filepath.Join(t.TempDir(), "нет")); code != 1 || !strings.Contains(stderr, "fibe report") {
		t.Fatalf("несуществующий --repo — код 1 с ошибкой fibe report, получили %d: %s", code, stderr)
	}
}

func TestCmdReportSchemaTooNewIsError(t *testing.T) {
	path := jcSetJournal(t)
	dir, key := jcRepo(t)
	jcUpsert(t, path, jcEntry("r1", key, "bugfix", "M", "READY_FOR_REVIEW"))
	// Подменяем версию схемы на более новую через сам драйвер SQLite.
	setNewerSchema(t, path)
	code, stdout, stderr := jcReport(t, "--repo", dir, "--json")
	if code != 1 || stdout != "" || !strings.Contains(stderr, fmt.Sprintf("knows %d", store.SchemaVersion)) {
		t.Fatalf("база новее — код 1, пустой stdout и ошибка с номерами версий: код %d, stdout %q, stderr %q", code, stdout, stderr)
	}
}

func TestUsageListsReport(t *testing.T) {
	_, stderr := captureStderr(t, func() int { printUsage(); return 0 })
	if !strings.Contains(stderr, "fibe report") {
		t.Fatalf("справка должна называть fibe report:\n%s", stderr)
	}
}

// setNewerSchema ставит базе номер схемы на единицу больше известного этой версии fibe.
func setNewerSchema(t *testing.T, path string) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(fmt.Sprintf("PRAGMA user_version = %d", store.SchemaVersion+1)); err != nil {
		t.Fatal(err)
	}
}
