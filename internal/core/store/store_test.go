package store

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

// add-journal-store: глобальный SQLite-журнал прогонов (design §1).

var ctx = context.Background()

func tmpPath(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "data", "fibe", "journal.db")
}

func sampleEntry(runID, repo string) Entry {
	return Entry{
		RunID:              runID,
		TaskID:             "task-" + runID,
		Repo:               repo,
		Class:              "bugfix",
		EntryMode:          "run",
		Slider:             "balanced",
		Workflow:           "best_of_n",
		LocalModel:         "qwen/m",
		Jobs:               3,
		GateMode:           "red_green",
		CandidatesTotal:    3,
		CandidatesGreen:    2,
		UsedTestAuthor:     true,
		ProbesTotal:        4,
		ProbesPassed:       1,
		JudgeVerdict:       "winner",
		JudgeRejectedGreen: true,
		UsedRepair:         true,
		UsedEscalate:       true,
		FinalStatus:        "READY_FOR_REVIEW",
		LocalInTokens:      1234,
		LocalOutTokens:     567,
		PaidCalls:          2,
		WallSec:            321.5,
		StartedAt:          time.Date(2026, 12, 7, 10, 0, 0, 123456789, time.UTC),
	}
}

func mustUpsert(t *testing.T, j *Journal, e Entry) {
	t.Helper()
	if err := j.Upsert(ctx, e); err != nil {
		t.Fatalf("Upsert(%s): %v", e.RunID, err)
	}
}

func mustEntries(t *testing.T, j *Journal, repo string) []Entry {
	t.Helper()
	es, err := j.Entries(ctx, repo)
	if err != nil {
		t.Fatalf("Entries(%q): %v", repo, err)
	}
	return es
}

func mustStats(t *testing.T, j *Journal, repo string, minN int) []Cell {
	t.Helper()
	cs, err := j.Stats(ctx, repo, minN)
	if err != nil {
		t.Fatalf("Stats(%q): %v", repo, err)
	}
	return cs
}

func perm(t *testing.T, path string) os.FileMode {
	t.Helper()
	st, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	return st.Mode().Perm()
}

func assertNoFile(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("файл %s не должен существовать (stat: %v)", path, err)
	}
}

// --- классы ---

func TestClassesClosedList(t *testing.T) {
	want := []string{"bugfix", "feature", "refactor", "test", "config_docs", "perf_sec"}
	if !reflect.DeepEqual(Classes, want) {
		t.Fatalf("Classes = %v, ожидали %v", Classes, want)
	}
}

func TestValidateClass(t *testing.T) {
	for _, c := range append([]string{""}, Classes...) {
		if err := ValidateClass(c); err != nil {
			t.Fatalf("ValidateClass(%q): %v", c, err)
		}
	}
	for _, c := range []string{"docs", "Bugfix", " bugfix", "other"} {
		err := ValidateClass(c)
		if !errors.Is(err, ErrUnknownClass) {
			t.Fatalf("ValidateClass(%q) = %v, ожидали ErrUnknownClass", c, err)
		}
		for _, valid := range Classes {
			if !strings.Contains(err.Error(), valid) {
				t.Fatalf("ошибка должна перечислять допустимые классы (нет %q): %v", valid, err)
			}
		}
	}
}

// --- путь, порог, ключ репозитория ---

func TestDefaultPathFromEnv(t *testing.T) {
	want := filepath.Join(t.TempDir(), "x.db")
	t.Setenv("FIBE_JOURNAL", want)
	got, err := DefaultPath()
	if err != nil || got != want {
		t.Fatalf("DefaultPath() = %q, %v; ожидали %q", got, err, want)
	}
}

func TestDefaultPathUnderHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("FIBE_JOURNAL", "")
	t.Setenv("HOME", home)
	got, err := DefaultPath()
	if err != nil {
		t.Fatalf("DefaultPath: %v", err)
	}
	if want := filepath.Join(home, ".local", "share", "fibe", "journal.db"); got != want {
		t.Fatalf("DefaultPath() = %q, ожидали %q", got, want)
	}
}

func TestResolveMinN(t *testing.T) {
	if DefaultMinN != 10 {
		t.Fatalf("DefaultMinN = %d, ожидали 10", DefaultMinN)
	}
	for in, want := range map[int]int{0: 10, -1: 10, 1: 1, 3: 3, 25: 25} {
		if got := ResolveMinN(in); got != want {
			t.Fatalf("ResolveMinN(%d) = %d, ожидали %d", in, got, want)
		}
	}
}

func TestRepoKeyResolvesSymlinksAndRelative(t *testing.T) {
	base := t.TempDir()
	real := filepath.Join(base, "real")
	if err := os.Mkdir(real, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	want, err := filepath.EvalSymlinks(real)
	if err != nil {
		t.Fatal(err)
	}
	got, err := RepoKey(link)
	if err != nil || got != want {
		t.Fatalf("RepoKey(ссылка) = %q, %v; ожидали %q", got, err, want)
	}
	t.Chdir(link)
	got, err = RepoKey(".")
	if err != nil || got != want {
		t.Fatalf("RepoKey(\".\") = %q, %v; ожидали %q", got, err, want)
	}
	if _, err := RepoKey(filepath.Join(base, "нет")); err == nil {
		t.Fatalf("RepoKey несуществующего пути должен вернуть ошибку")
	}
}

// --- запись ---

func TestUpsertCreatesDirAndFileWithPrivatePerms(t *testing.T) {
	path := tmpPath(t)
	j := New(path)
	if j.Path() != path {
		t.Fatalf("Path() = %q, ожидали %q", j.Path(), path)
	}
	assertNoFile(t, path) // New не трогает диск
	mustUpsert(t, j, sampleEntry("r1", "/repo"))
	if p := perm(t, filepath.Dir(path)); p != 0o700 {
		t.Fatalf("каталог журнала: права %o, ожидали 700", p)
	}
	if p := perm(t, filepath.Dir(filepath.Dir(path))); p != 0o700 {
		t.Fatalf("промежуточный каталог журнала: права %o, ожидали 700", p)
	}
	if p := perm(t, path); p != 0o600 {
		t.Fatalf("файл журнала: права %o, ожидали 600", p)
	}
	if es := mustEntries(t, j, ""); len(es) != 1 {
		t.Fatalf("ожидали одну строку, получили %d", len(es))
	}
}

// Существующий пустой файл (версия схемы 0) доводится до схемы; права каталога и файла не меняются.
func TestUpsertIntoExistingEmptyFileKeepsPerms(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "shared")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "journal.db")
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	j := New(path)
	mustUpsert(t, j, sampleEntry("r1", "/repo"))
	if es := mustEntries(t, j, "/repo"); len(es) != 1 || es[0].RunID != "r1" {
		t.Fatalf("строка должна читаться обратно, получили %+v", es)
	}
	if p := perm(t, dir); p != 0o755 {
		t.Fatalf("права существующего каталога изменены: %o", p)
	}
	if p := perm(t, path); p != 0o644 {
		t.Fatalf("права существующего файла изменены: %o", p)
	}
}

func TestUpsertRoundTripAllFields(t *testing.T) {
	j := New(tmpPath(t))
	want := sampleEntry("r1", "/repo/a")
	want.Executor = "native" // add-journal-executor: исполнитель тоже переживает запись
	before := time.Now().UTC().Add(-time.Second)
	mustUpsert(t, j, want)
	es := mustEntries(t, j, "/repo/a")
	if len(es) != 1 {
		t.Fatalf("ожидали одну строку, получили %d", len(es))
	}
	got := es[0]
	if got.UpdatedAt.Before(before) || got.UpdatedAt.After(time.Now().UTC().Add(time.Second)) {
		t.Fatalf("UpdatedAt должен быть временем записи, получили %v", got.UpdatedAt)
	}
	if !got.StartedAt.Equal(want.StartedAt) {
		t.Fatalf("StartedAt = %v, ожидали %v", got.StartedAt, want.StartedAt)
	}
	got.UpdatedAt, got.StartedAt, want.StartedAt = time.Time{}, time.Time{}, time.Time{}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("строка после чтения:\n%+v\nожидали:\n%+v", got, want)
	}
}

func TestUpsertReplacesRowKeepingStartedAt(t *testing.T) {
	j := New(tmpPath(t))
	first := sampleEntry("r1", "/repo")
	first.FinalStatus = "JUDGE_UNAVAILABLE"
	first.JudgeVerdict = ""
	first.PaidCalls = 1
	mustUpsert(t, j, first)
	firstUpdated := mustEntries(t, j, "")[0].UpdatedAt

	second := first
	second.FinalStatus = "READY_FOR_REVIEW"
	second.JudgeVerdict = "winner"
	second.PaidCalls = 2
	second.StartedAt = first.StartedAt.Add(time.Hour)
	mustUpsert(t, j, second)

	es := mustEntries(t, j, "")
	if len(es) != 1 {
		t.Fatalf("строка с тем же run_id должна заменяться, получили %d строк", len(es))
	}
	got := es[0]
	if got.FinalStatus != "READY_FOR_REVIEW" || got.JudgeVerdict != "winner" || got.PaidCalls != 2 {
		t.Fatalf("поля не обновлены: %+v", got)
	}
	if !got.StartedAt.Equal(first.StartedAt) {
		t.Fatalf("started_at существующей строки должен сохраниться: %v, ожидали %v", got.StartedAt, first.StartedAt)
	}
	if got.UpdatedAt.Before(firstUpdated) {
		t.Fatalf("updated_at не должен уменьшаться: %v < %v", got.UpdatedAt, firstUpdated)
	}
}

func TestUpsertEmptyPathIsError(t *testing.T) {
	if err := New("").Upsert(ctx, sampleEntry("r1", "/repo")); err == nil {
		t.Fatalf("пустой путь журнала должен давать ошибку")
	}
}

func TestUpsertPathInsideRegularFileIsError(t *testing.T) {
	file := filepath.Join(t.TempDir(), "plain")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := New(filepath.Join(file, "sub", "journal.db")).Upsert(ctx, sampleEntry("r1", "/repo")); err == nil {
		t.Fatalf("путь внутри обычного файла должен давать ошибку")
	}
}

func TestConcurrentUpsertsAreNotLost(t *testing.T) {
	path := tmpPath(t)
	var wg sync.WaitGroup
	errs := make(chan error, 40)
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			j := New(path) // отдельный Journal на горутину — как отдельные процессы fibe
			for i := 0; i < 10; i++ {
				if err := j.Upsert(ctx, sampleEntry(fmt.Sprintf("g%d-%d", g, i), "/repo")); err != nil {
					errs <- err
				}
			}
		}(g)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("конкурентная запись: %v", err)
	}
	if es := mustEntries(t, New(path), "/repo"); len(es) != 40 {
		t.Fatalf("ожидали 40 строк, получили %d", len(es))
	}
}

// --- версия схемы ---

func setUserVersion(t *testing.T, path string, v int) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(fmt.Sprintf("PRAGMA user_version = %d", v)); err != nil {
		t.Fatal(err)
	}
}

func TestSchemaTooNewIsNotTouched(t *testing.T) {
	path := tmpPath(t)
	j := New(path)
	mustUpsert(t, j, sampleEntry("r1", "/repo"))
	newer := SchemaVersion + 1
	setUserVersion(t, path, newer)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	assertTooNew := func(what string, err error) {
		t.Helper()
		if !errors.Is(err, ErrSchemaTooNew) {
			t.Fatalf("%s: ожидали ErrSchemaTooNew, получили %v", what, err)
		}
		if msg := err.Error(); !strings.Contains(msg, fmt.Sprintf("schema version %d", newer)) || !strings.Contains(msg, fmt.Sprintf("knows %d", SchemaVersion)) {
			t.Fatalf("%s: ошибка должна называть оба номера: %v", what, err)
		}
	}
	assertTooNew("Upsert", j.Upsert(ctx, sampleEntry("r2", "/repo")))
	_, err = j.Entries(ctx, "")
	assertTooNew("Entries", err)
	_, err = j.Stats(ctx, "", 10)
	assertTooNew("Stats", err)

	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatalf("файл базы более новой версии изменён")
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		assertNoFile(t, path+suffix)
	}
}

// --- чтение ---

func TestReadMissingFileDoesNotCreateIt(t *testing.T) {
	path := tmpPath(t)
	j := New(path)
	if es, err := j.Entries(ctx, ""); err != nil || es != nil {
		t.Fatalf("Entries без файла = %v, %v; ожидали nil, nil", es, err)
	}
	if cs, err := j.Stats(ctx, "", 10); err != nil || cs != nil {
		t.Fatalf("Stats без файла = %v, %v; ожидали nil, nil", cs, err)
	}
	assertNoFile(t, path)
	assertNoFile(t, filepath.Dir(path))
}

func TestReadEmptyFileIsEmpty(t *testing.T) {
	path := filepath.Join(t.TempDir(), "journal.db")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	j := New(path)
	if es, err := j.Entries(ctx, ""); err != nil || len(es) != 0 {
		t.Fatalf("Entries пустого файла = %v, %v", es, err)
	}
	if cs, err := j.Stats(ctx, "", 10); err != nil || len(cs) != 0 {
		t.Fatalf("Stats пустого файла = %v, %v", cs, err)
	}
	if st, _ := os.Stat(path); st.Size() != 0 {
		t.Fatalf("чтение не должно менять пустой файл, размер %d", st.Size())
	}
}

func TestEntriesFilterByRepoInStartOrder(t *testing.T) {
	j := New(tmpPath(t))
	t0 := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	add := func(id, repo string, shift time.Duration) {
		e := sampleEntry(id, repo)
		e.StartedAt = t0.Add(shift)
		mustUpsert(t, j, e)
	}
	add("late-a", "/a", 3*time.Hour)
	add("b1", "/b", time.Hour)
	add("early-a", "/a", time.Minute)
	ids := func(es []Entry) []string {
		var out []string
		for _, e := range es {
			out = append(out, e.RunID)
		}
		return out
	}
	if got := ids(mustEntries(t, j, "/a")); !reflect.DeepEqual(got, []string{"early-a", "late-a"}) {
		t.Fatalf("Entries(/a) = %v", got)
	}
	if got := ids(mustEntries(t, j, "")); !reflect.DeepEqual(got, []string{"early-a", "b1", "late-a"}) {
		t.Fatalf("Entries(всех) = %v", got)
	}
}

// --- сводка ---

func cellEntry(id, repo, class, model, status string) Entry {
	e := sampleEntry(id, repo)
	e.Class, e.LocalModel, e.FinalStatus = class, model, status
	e.JudgeRejectedGreen, e.UsedRepair, e.UsedEscalate = false, false, false
	return e
}

func TestStatsGroupsByRepoClassWorkflowModel(t *testing.T) {
	j := New(tmpPath(t))
	mustUpsert(t, j, cellEntry("a1", "/A", "bugfix", "M", "READY_FOR_REVIEW"))
	mustUpsert(t, j, cellEntry("a2", "/A", "bugfix", "M", "NEEDS_HUMAN"))
	mustUpsert(t, j, cellEntry("a3", "/A", "", "M", "READY_FOR_REVIEW"))
	mustUpsert(t, j, cellEntry("b1", "/B", "bugfix", "M", "READY_FOR_REVIEW"))

	cs := mustStats(t, j, "/A", 10)
	if len(cs) != 2 {
		t.Fatalf("для /A ожидали две ячейки, получили %+v", cs)
	}
	if cs[0].Class != "bugfix" || cs[0].Workflow != "best_of_n" || cs[0].LocalModel != "M" || cs[0].N != 2 {
		t.Fatalf("первая ячейка: %+v", cs[0])
	}
	if cs[1].Class != "" || cs[1].N != 1 {
		t.Fatalf("вторая ячейка (класс не указан) идёт последней: %+v", cs[1])
	}
	all := mustStats(t, j, "", 10)
	total := 0
	for _, c := range all {
		total += c.N
	}
	if total != 4 || len(all) != 2 || all[0].N != 3 {
		t.Fatalf("сводка по всем репозиториям: %+v", all)
	}
}

func TestStatsCountsAndAverages(t *testing.T) {
	j := New(tmpPath(t))
	e1 := cellEntry("r1", "/A", "feature", "M", "READY_FOR_REVIEW")
	e1.JudgeRejectedGreen, e1.UsedRepair, e1.PaidCalls, e1.WallSec = true, true, 3, 100
	e2 := cellEntry("r2", "/A", "feature", "M", "NEEDS_HUMAN")
	e2.UsedEscalate, e2.PaidCalls, e2.WallSec = true, 1, 300
	mustUpsert(t, j, e1)
	mustUpsert(t, j, e2)

	cs := mustStats(t, j, "/A", 10)
	if len(cs) != 1 {
		t.Fatalf("ожидали одну ячейку, получили %+v", cs)
	}
	c := cs[0]
	if c.N != 2 || c.JudgeRejectedGreen != 1 || c.Repairs != 1 || c.Escalations != 1 {
		t.Fatalf("счётчики ячейки: %+v", c)
	}
	if c.AvgPaidCalls != 2 || c.AvgWallSec != 200 {
		t.Fatalf("средние: paid=%v wall=%v, ожидали 2 и 200", c.AvgPaidCalls, c.AvgWallSec)
	}
	if !reflect.DeepEqual(c.Statuses, map[string]int{"READY_FOR_REVIEW": 1, "NEEDS_HUMAN": 1}) {
		t.Fatalf("statuses: %v", c.Statuses)
	}
}

func TestStatsReliableThreshold(t *testing.T) {
	j := New(tmpPath(t))
	for i := 0; i < 9; i++ {
		mustUpsert(t, j, cellEntry(fmt.Sprintf("x%d", i), "/A", "bugfix", "M", "READY_FOR_REVIEW"))
	}
	for i := 0; i < 10; i++ {
		mustUpsert(t, j, cellEntry(fmt.Sprintf("y%d", i), "/A", "feature", "M", "READY_FOR_REVIEW"))
	}
	cs := mustStats(t, j, "/A", 10)
	if len(cs) != 2 || cs[0].Class != "bugfix" || cs[0].N != 9 || cs[0].Reliable {
		t.Fatalf("ячейка из 9 строк должна быть ненадёжной: %+v", cs)
	}
	if cs[1].Class != "feature" || cs[1].N != 10 || !cs[1].Reliable {
		t.Fatalf("ячейка из 10 строк должна быть надёжной: %+v", cs)
	}
	if cs := mustStats(t, j, "/A", 9); !cs[0].Reliable {
		t.Fatalf("при пороге 9 ячейка из 9 строк надёжна: %+v", cs[0])
	}
}

func TestStatsCellOrder(t *testing.T) {
	j := New(tmpPath(t))
	mustUpsert(t, j, cellEntry("1", "/A", "weird", "M", "READY_FOR_REVIEW"))
	mustUpsert(t, j, cellEntry("2", "/A", "", "M", "READY_FOR_REVIEW"))
	mustUpsert(t, j, cellEntry("3", "/A", "perf_sec", "M", "READY_FOR_REVIEW"))
	mustUpsert(t, j, cellEntry("4", "/A", "bugfix", "Z", "READY_FOR_REVIEW"))
	mustUpsert(t, j, cellEntry("5", "/A", "bugfix", "B", "READY_FOR_REVIEW"))
	var got []string
	for _, c := range mustStats(t, j, "/A", 10) {
		got = append(got, c.Class+"/"+c.LocalModel)
	}
	want := []string{"bugfix/B", "bugfix/Z", "perf_sec/M", "/M", "weird/M"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("порядок ячеек %v, ожидали %v", got, want)
	}
}

func TestCellJSONFieldNames(t *testing.T) {
	raw, err := json.Marshal(Cell{Statuses: map[string]int{}})
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	var keys []string
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	want := []string{"avg_paid_calls", "avg_wall_sec", "class", "escalations", "executor", "judge_rejected_green", "local_model", "n", "reliable", "repairs", "statuses", "workflow"}
	if !reflect.DeepEqual(keys, want) {
		t.Fatalf("поля JSON ячейки %v, ожидали %v", keys, want)
	}
}

func TestEntryJSONFieldNames(t *testing.T) {
	raw, err := json.Marshal(Entry{})
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	want := []string{"run_id", "task_id", "repo", "class", "entry_mode", "slider", "workflow", "local_model", "executor", "jobs", "gate_mode", "candidates_total", "candidates_green", "used_test_author", "probes_total", "probes_passed", "judge_verdict", "judge_rejected_green", "used_repair", "used_escalate", "final_status", "local_in_tokens", "local_out_tokens", "paid_calls", "wall_sec", "started_at", "updated_at"}
	if len(m) != len(want) {
		t.Fatalf("у строки %d полей JSON, ожидали %d: %v", len(m), len(want), m)
	}
	for _, k := range want {
		if _, ok := m[k]; !ok {
			t.Fatalf("в JSON строки нет поля %q", k)
		}
	}
}
