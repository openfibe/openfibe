package runs_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/run"
	"github.com/openfibe/openfibe/internal/core/runs"
	"github.com/openfibe/openfibe/internal/core/selector"
	"github.com/openfibe/openfibe/internal/core/swarm"
)

// add-gui 5.5: прогоны проекта из .fibe/runs (спека desktop-app «Прогоны»).

func sum(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

type fixture struct {
	t    *testing.T
	root string
}

func newFixture(t *testing.T) *fixture {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return &fixture{t: t, root: root}
}

func (f *fixture) dir(id string) string { return filepath.Join(f.root, ".fibe", "runs", id) }

func (f *fixture) write(id, name, text string) {
	f.t.Helper()
	p := filepath.Join(f.dir(id), name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		f.t.Fatal(err)
	}
}

// report пишет прогон как его сохраняет run: report.json, task.md, патчи и логи гейта.
func (f *fixture) report(rep run.RunReport, task string, patches map[int]string, logs map[int]string) {
	f.t.Helper()
	rep.ArtifactSHA256 = map[string]string{"task.md": sum(task)}
	for i, p := range patches {
		rep.ArtifactSHA256["c"+itoa(i)+".patch"] = sum(p)
		f.write(rep.TaskID, "c"+itoa(i)+".patch", p)
	}
	for i, l := range logs {
		f.write(rep.TaskID, "c"+itoa(i)+".gate.log", l)
	}
	f.write(rep.TaskID, "task.md", task)
	data, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		f.t.Fatal(err)
	}
	f.write(rep.TaskID, "report.json", string(data))
}

func itoa(i int) string { return string(rune('0' + i)) }

const patch1 = "diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -1 +1 @@\n-a\n+b\n"
const patch2 = "diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -1 +1 @@\n-a\n+c\n"

func twoCandidates(id string, started time.Time) run.RunReport {
	return run.RunReport{
		TaskID: id, RunID: id + "-r", Status: run.StatusReadyForReview, Slider: "cheap", StartedAt: started,
		MaxPaidCalls: 1, PaidCalls: 1, LocalInTokens: 100, LocalOutTokens: 20, WallSeconds: 12.5,
		Candidates: []swarm.CandidateResult{
			{Index: 1, Model: "qwen", Family: "qwen", GatePassed: true, DiffLines: 2},
			{Index: 2, Model: "qwen", Family: "qwen", GatePassed: false, DiffLines: 2},
		},
		Probes:      &selector.ProbeMatrix{Results: map[string]map[int]string{"p_test.go": {1: "pass", 2: "fail"}}},
		Judge:       &selector.JudgeVerdict{Verdict: "c1", WinnerLabel: "c1", WinnerIndex: 1, Summary: "c1 is right"},
		WinnerIndex: 1,
	}
}

func TestListAndLoad(t *testing.T) {
	f := newFixture(t)
	now := time.Now().UTC().Truncate(time.Second)
	f.report(twoCandidates("old", now.Add(-time.Hour)), "fix the old bug\nmore", map[int]string{1: patch1, 2: patch2}, map[int]string{1: "ok\n", 2: "FAIL\n"})
	// Прогон fibe do из терминала: свой план в каталоге прогона.
	do := twoCandidates("new", now)
	do.EntryMode = "do"
	f.report(do, "add the feature", map[int]string{1: patch1, 2: patch2}, nil)
	f.write("new", "plan.json", `{"class":"feature","task":"add the feature"}`)
	ctx := context.Background()

	items, err := runs.List(ctx, f.root)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, it := range items {
		ids = append(ids, it.ID)
	}
	if !slices.Equal(ids, []string{"new", "old"}) {
		t.Fatalf("порядок: %v", ids)
	}
	old := items[1]
	if old.Task != "fix the old bug" || old.Status != run.StatusReadyForReview || old.Candidates != 2 || old.PaidCalls != 1 || old.Broken != "" || !old.StartedAt.Equal(now.Add(-time.Hour)) {
		t.Errorf("строка: %+v", old)
	}
	if items[0].EntryMode != "do" {
		t.Errorf("fibe do: %+v", items[0])
	}

	d, err := runs.Load(ctx, f.root, "new")
	if err != nil {
		t.Fatal(err)
	}
	if d.Task != "add the feature" || !strings.Contains(string(d.Plan), `"class":"feature"`) || d.Report.Judge.Summary != "c1 is right" {
		t.Errorf("подробности: %+v", d)
	}
	if d.Report.Probes.Results["p_test.go"][2] != "fail" {
		t.Errorf("зонды: %+v", d.Report.Probes)
	}
	if len(d.Candidates) != 2 || d.Candidates[0].Patch != patch1 || d.Candidates[1].Patch != patch2 || d.Candidates[0].Label != "c1" {
		t.Fatalf("кандидаты: %+v", d.Candidates)
	}
	od, err := runs.Load(ctx, f.root, "old")
	if err != nil || od.Candidates[1].GateLog != "FAIL\n" || od.Plan != nil {
		t.Errorf("лог гейта и план: %+v %v", od, err)
	}
}

// Сценарий «Повреждённый отчёт»: прогон в списке с причиной, остальные открываются.
func TestBrokenReport(t *testing.T) {
	f := newFixture(t)
	f.report(twoCandidates("good", time.Now()), "task", map[int]string{1: patch1}, nil)
	f.write("bad", "report.json", "{not json")
	f.write("going", "task.md", "still running")
	items, err := runs.List(context.Background(), f.root)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]runs.Item{}
	for _, it := range items {
		byID[it.ID] = it
	}
	if len(items) != 3 || byID["good"].Broken != "" || !strings.Contains(byID["bad"].Broken, "report.json") || !strings.Contains(byID["going"].Broken, "no report.json") {
		t.Fatalf("список: %+v", items)
	}
	if byID["going"].Task != "still running" {
		t.Errorf("задача без отчёта: %+v", byID["going"])
	}
	if _, err := runs.Load(context.Background(), f.root, "bad"); err == nil || !strings.Contains(err.Error(), "report.json") {
		t.Errorf("загрузка повреждённого: %v", err)
	}
	if _, err := runs.Load(context.Background(), f.root, "good"); err != nil {
		t.Errorf("загрузка целого: %v", err)
	}
}

func TestNoRuns(t *testing.T) {
	f := newFixture(t)
	items, err := runs.List(context.Background(), f.root)
	if err != nil || len(items) != 0 {
		t.Fatalf("%v %v", items, err)
	}
}

// Патч, не совпавший с суммой в report.json, — от другого прогона: помечается.
func TestPatchMismatch(t *testing.T) {
	f := newFixture(t)
	f.report(twoCandidates("r", time.Now()), "task", map[int]string{1: patch1, 2: patch2}, nil)
	f.write("r", "c2.patch", "something else\n")
	if err := os.Remove(filepath.Join(f.dir("r"), "c1.patch")); err != nil {
		t.Fatal(err)
	}
	d, err := runs.Load(context.Background(), f.root, "r")
	if err != nil {
		t.Fatal(err)
	}
	if d.Candidates[0].Problem == "" || d.Candidates[0].Patch != "" {
		t.Errorf("нет патча: %+v", d.Candidates[0])
	}
	if !strings.Contains(d.Candidates[1].Problem, "does not match") {
		t.Errorf("чужой патч: %+v", d.Candidates[1])
	}
}

// Repair и эскалация — отдельные кандидаты со своими файлами.
func TestRepairAndEscalation(t *testing.T) {
	f := newFixture(t)
	rep := twoCandidates("r", time.Now())
	rep.Repair = &swarm.CandidateResult{Index: 3, GatePassed: true}
	rep.Escalated = true
	rep.Escalation = &swarm.CandidateResult{Index: 4, GatePassed: true}
	f.report(rep, "task", map[int]string{1: patch1, 2: patch2}, nil)
	f.write("r", "repair1.patch", patch2)
	f.write("r", "repair1.gate.log", "repair ok\n")
	f.write("r", "escalate.patch", patch1)
	f.write("r", "escalate.gate.log", "escalate ok\n")
	// Сумма repair1.patch есть в отчёте, эскалации — нет.
	var r run.RunReport
	data, _ := os.ReadFile(filepath.Join(f.dir("r"), "report.json"))
	_ = json.Unmarshal(data, &r)
	r.ArtifactSHA256["repair1.patch"] = sum(patch2)
	data, _ = json.Marshal(r)
	f.write("r", "report.json", string(data))

	d, err := runs.Load(context.Background(), f.root, "r")
	if err != nil {
		t.Fatal(err)
	}
	var labels []string
	for _, c := range d.Candidates {
		labels = append(labels, c.Label)
	}
	if !slices.Equal(labels, []string{"c1", "c2", "repair", "escalation"}) {
		t.Fatalf("метки: %v", labels)
	}
	if d.Candidates[2].Patch != patch2 || d.Candidates[2].GateLog != "repair ok\n" || d.Candidates[3].Patch != patch1 || d.Candidates[3].Problem != "" {
		t.Errorf("repair и эскалация: %+v", d.Candidates[2:])
	}
}

// Большой лог гейта — его конец; id не выходит за каталог прогонов.
func TestLimitsAndIDs(t *testing.T) {
	f := newFixture(t)
	f.report(twoCandidates("r", time.Now()), "task", map[int]string{1: patch1}, map[int]string{1: "head\n" + strings.Repeat("x", runs.MaxLog) + "\nTAIL\n"})
	d, err := runs.Load(context.Background(), f.root, "r")
	if err != nil {
		t.Fatal(err)
	}
	c := d.Candidates[0]
	if !c.GateLogCut || len(c.GateLog) > runs.MaxLog || !strings.HasSuffix(c.GateLog, "TAIL\n") || strings.Contains(c.GateLog, "head") {
		t.Errorf("лог: cut=%v len=%d", c.GateLogCut, len(c.GateLog))
	}
	for _, id := range []string{"", ".", "..", "../r", "a/b", "/etc"} {
		if _, err := runs.Load(context.Background(), f.root, id); !errors.Is(err, runs.ErrBadID) {
			t.Errorf("id %q: %v", id, err)
		}
	}
	// Каталог прогона — ссылка наружу: не читается.
	out := t.TempDir()
	if err := os.Symlink(out, f.dir("link")); err != nil {
		t.Fatal(err)
	}
	if _, err := runs.Load(context.Background(), f.root, "link"); !errors.Is(err, runs.ErrBadID) {
		t.Errorf("ссылка: %v", err)
	}
}

// Не каталоги в .fibe/runs — не прогоны; неверный plan.json не отдаётся; большой патч назван.
func TestOddFiles(t *testing.T) {
	f := newFixture(t)
	f.report(twoCandidates("r", time.Now()), "title\r\nbody", map[int]string{1: strings.Repeat("+x\n", runs.MaxPatch/3+1), 2: patch2}, nil)
	f.write("r", "plan.json", "{broken")
	if err := os.WriteFile(filepath.Join(f.root, ".fibe", "runs", "notes.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(f.dir("r"), f.dir("alias")); err != nil {
		t.Fatal(err)
	}
	items, err := runs.List(context.Background(), f.root)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].ID != "r" || items[0].Task != "title" {
		t.Fatalf("список: %+v", items)
	}
	d, err := runs.Load(context.Background(), f.root, "r")
	if err != nil {
		t.Fatal(err)
	}
	if d.Plan != nil {
		t.Errorf("неверный план: %q", d.Plan)
	}
	if c := d.Candidates[0]; c.Patch != "" || !strings.Contains(c.Problem, "too large") {
		t.Errorf("большой патч: problem=%q len=%d", c.Problem, len(c.Patch))
	}
}

// Ревью этапа 5: файлы прогона — ссылки (в чужом репозитории report.json может
// указывать на /dev/zero или чужой файл) не читаются; огромный report.json назван.
func TestLinkedAndHugeRunFiles(t *testing.T) {
	f := newFixture(t)
	f.report(twoCandidates("r", time.Now()), "task", map[int]string{1: patch1, 2: patch2}, map[int]string{1: "log"})
	out := t.TempDir()
	outside := func(name, text string) string {
		p := filepath.Join(out, name)
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	link := func(target, name string) {
		p := filepath.Join(f.dir("r"), name)
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		if err := os.Symlink(target, p); err != nil {
			t.Fatal(err)
		}
	}
	link(outside("plan.json", `{"secret":1}`), "plan.json")
	link(outside("task.md", "secret task"), "task.md")
	link(outside("c1.patch", patch1), "c1.patch")
	link(outside("c1.gate.log", "secret log"), "c1.gate.log")
	d, err := runs.Load(context.Background(), f.root, "r")
	if err != nil {
		t.Fatal(err)
	}
	if d.Plan != nil || d.Task != "" || d.Candidates[0].Patch != "" || d.Candidates[0].Problem == "" || d.Candidates[0].GateLog != "" {
		t.Errorf("прочитано по ссылке: plan=%q task=%q c1=%+v", d.Plan, d.Task, d.Candidates[0])
	}
	if d.Candidates[1].Patch != patch2 {
		t.Errorf("обычный патч: %q", d.Candidates[1].Patch)
	}
	data, err := os.ReadFile(filepath.Join(f.dir("r"), "report.json"))
	if err != nil {
		t.Fatal(err)
	}
	link(outside("report.json", string(data)), "report.json")
	if _, err := runs.Load(context.Background(), f.root, "r"); err == nil {
		t.Error("отчёт по ссылке прочитан")
	}
	if items, err := runs.List(context.Background(), f.root); err != nil || len(items) != 1 || items[0].Broken == "" {
		t.Errorf("список с отчётом по ссылке: %+v %v", items, err)
	}
	// Канал вместо task.md не открывается: открытие ждало бы пишущего вечно.
	if err := os.Remove(filepath.Join(f.dir("r"), "report.json")); err != nil {
		t.Fatal(err)
	}
	f.write("r", "report.json", string(data))
	if err := os.Remove(filepath.Join(f.dir("r"), "task.md")); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("mkfifo", filepath.Join(f.dir("r"), "task.md")).CombinedOutput(); err != nil {
		t.Fatalf("mkfifo: %v %s", err, out)
	}
	done := make(chan error, 1)
	go func() { _, err := runs.Load(context.Background(), f.root, "r"); done <- err }()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("прогон с каналом: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("открытие канала зависло")
	}
	if err := os.Remove(filepath.Join(f.dir("r"), "report.json")); err != nil {
		t.Fatal(err)
	}
	f.write("r", "report.json", `{"task_id":"r","pad":"`+strings.Repeat("x", runs.MaxReport)+`"}`)
	if _, err := runs.Load(context.Background(), f.root, "r"); err == nil || !strings.Contains(err.Error(), "too large") {
		t.Errorf("огромный отчёт: %v", err)
	}
}
