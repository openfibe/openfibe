package run

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/gate"
)

// --- хелперы add-test-author ---

const taTestFile = "calc_ta_test.go"

const taRedTest = "package demo\n\nimport \"testing\"\n\nfunc TestAddTA(t *testing.T) { if Add(2, 3) != 5 { t.Fatal(\"add\") } }\n"

// taSpec — прогон без --frozen-tests: в initDemoRepo закоммичена только calc.go,
// поэтому гейт на базе зелёный («no test files») и шаг test_author обязателен.
func taSpec(repoDir, taskID string, slider Slider) RunSpec {
	return RunSpec{
		TaskID:      taskID,
		RepoRoot:    repoDir,
		TaskPrompt:  uxTaskPrompt,
		GateCmd:     "go test -count=1 ./...",
		GateMode:    gate.ModeRedGreen,
		Slider:      slider,
		N:           2,
		GateTimeout: 60 * time.Second,
		Config:      testConfig(),
	}
}

func isTestAuthorCall(req executor.ExecRequest) bool {
	return req.Mode == executor.ModeTestOnly && strings.Contains(req.Prompt, "(test_author)") && !strings.Contains(req.Prompt, "probe_author")
}

func isProbeAuthorCall(req executor.ExecRequest) bool {
	return req.Mode == executor.ModeTestOnly && strings.Contains(req.Prompt, "probe_author")
}

// taRecorder — стаб исполнителя для прогонов с шагом test_author: записывает все запросы,
// поведение test_author задаёт ta (nil — пишет красный тест и отвечает с токенами),
// кандидаты пишут исправление writeFix, судья выбирает A, probe_author ничего не пишет.
type taRecorder struct {
	mu    sync.Mutex
	reqs  []executor.ExecRequest
	ta    func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error)
	cand  func(req executor.ExecRequest)
	judge func(req executor.ExecRequest) executor.ExecResult
}

func (r *taRecorder) Run(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
	r.mu.Lock()
	r.reqs = append(r.reqs, req)
	r.mu.Unlock()
	switch {
	case isTestAuthorCall(req):
		if r.ta != nil {
			return r.ta(ctx, req)
		}
		_ = os.WriteFile(filepath.Join(req.WorkDir, taTestFile), []byte(taRedTest), 0o644)
		return executor.ExecResult{InputTokens: 1000, OutputTokens: 77}, nil
	case isProbeAuthorCall(req):
		return executor.ExecResult{}, nil
	case isJudgeCall(req):
		if r.judge != nil {
			return r.judge(req), nil
		}
		return judgeAnswer("winner", "A"), nil
	case req.Mode == executor.ModeImplement:
		if r.cand != nil {
			r.cand(req)
		} else {
			writeFix(req)
		}
		return executor.ExecResult{}, nil
	default:
		return executor.ExecResult{ResultText: "замечаний нет"}, nil
	}
}

func (r *taRecorder) calls(pred func(executor.ExecRequest) bool) []executor.ExecRequest {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []executor.ExecRequest
	for _, q := range r.reqs {
		if pred(q) {
			out = append(out, q)
		}
	}
	return out
}

func taCalls(r *taRecorder) []executor.ExecRequest { return r.calls(isTestAuthorCall) }

func candCalls(r *taRecorder) []executor.ExecRequest {
	return r.calls(func(q executor.ExecRequest) bool { return q.Mode == executor.ModeImplement })
}

// writeNothing — test_author, не создавший ни одного файла (попытка отклоняется).
func writeNothing(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
	return executor.ExecResult{}, nil
}

// localEmptyPaidWrites — локальная попытка пуста, платная пишет красный тест.
func localEmptyPaidWrites(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
	if req.Profile.Lane == config.LanePaid {
		_ = os.WriteFile(filepath.Join(req.WorkDir, taTestFile), []byte(taRedTest), 0o644)
	}
	return executor.ExecResult{}, nil
}

func gitOut(t *testing.T, dir string, args ...string) (string, error) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func mustGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := gitOut(t, dir, args...)
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return out
}

// userStatus — git status --porcelain без служебного каталога .fibe/ (каталог прогона
// создаётся любым fibe run и к рабочему дереву пользователя не относится).
func userStatus(t *testing.T, dir string) string {
	t.Helper()
	var keep []string
	for _, l := range strings.Split(mustGit(t, dir, "status", "--porcelain"), "\n") {
		if !strings.Contains(l, ".fibe/") {
			keep = append(keep, l)
		}
	}
	return strings.Join(keep, "\n")
}

func taBlock(t *testing.T, m map[string]any) map[string]any {
	t.Helper()
	b, ok := m["test_author"].(map[string]any)
	if !ok {
		t.Fatalf("в report.json нет блока test_author: %v", m["test_author"])
	}
	return b
}

func taAttempts(t *testing.T, m map[string]any) []map[string]any {
	t.Helper()
	raw, ok := taBlock(t, m)["attempts"].([]any)
	if !ok {
		t.Fatalf("test_author.attempts должен быть массивом, получили %#v", taBlock(t, m)["attempts"])
	}
	out := make([]map[string]any, 0, len(raw))
	for _, a := range raw {
		out = append(out, a.(map[string]any))
	}
	return out
}

func stagesOf(events []Event) []Stage {
	var out []Stage
	for _, ev := range events {
		if ev.Kind == EventStageStart {
			out = append(out, ev.Stage)
		}
	}
	return out
}

func eventCollector() (*[]Event, func(Event)) {
	var evs []Event
	return &evs, func(ev Event) { evs = append(evs, ev) }
}

// --- запуск шага: принятая локальная попытка ---

func TestRunTaskTestAuthorLocalAccepted(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	headBefore := mustGit(t, repoDir, "rev-parse", "HEAD")
	statusBefore := userStatus(t, repoDir)

	rec := &taRecorder{}
	evs, onEvent := eventCollector()
	spec := taSpec(repoDir, "ta-local", SliderBalanced)
	spec.OnEvent = onEvent
	rep, err := NewEngine(rec, uxProber()).RunTask(context.Background(), spec)
	if err != nil {
		t.Fatalf("RunTask: %v", err)
	}
	if rep.Status != StatusReadyForReview {
		t.Fatalf("ожидали READY_FOR_REVIEW, получили %s (error=%q)", rep.Status, rep.Error)
	}

	tas := taCalls(rec)
	if len(tas) != 1 || tas[0].Profile.Lane != config.LaneFree {
		t.Fatalf("ожидали одну локальную попытку test_author, получили %d", len(tas))
	}
	if !strings.Contains(tas[0].Prompt, uxTaskPrompt) {
		t.Fatalf("test_author должен получить текст задачи:\n%s", tas[0].Prompt)
	}
	if rep.PaidCalls != 1 {
		t.Fatalf("локальная принятая попытка не тратит платных вызовов: paid_calls=%d (ожидали 1 — судья)", rep.PaidCalls)
	}

	// Отчёт.
	m := readReportMap(t, rep.RunDir)
	files, _ := taBlock(t, m)["files"].([]any)
	if len(files) != 1 || files[0] != taTestFile {
		t.Fatalf("test_author.files = %v", files)
	}
	atts := taAttempts(t, m)
	if len(atts) != 1 || atts[0]["lane"] != "free" || atts[0]["accepted"] != true {
		t.Fatalf("ожидали одну принятую попытку lane=free, получили %v", atts)
	}
	if rep.LocalInTokens != 1000 || rep.LocalOutTokens != 77 {
		t.Fatalf("токены локальной попытки должны войти в local_*_tokens: in=%d out=%d", rep.LocalInTokens, rep.LocalOutTokens)
	}

	// Замороженная база.
	if rep.FrozenSHA == "" || rep.FrozenSHA == rep.BaseSHA {
		t.Fatalf("frozen_sha должен указывать на коммит с тестом: base=%s frozen=%s", rep.BaseSHA, rep.FrozenSHA)
	}
	if names := mustGit(t, repoDir, "diff", "--name-only", rep.BaseSHA, rep.FrozenSHA); names != taTestFile {
		t.Fatalf("frozen_sha должен отличаться от base_sha ровно тестом test_author, отличается: %q", names)
	}

	// Текст задачи кандидатов, судьи и task.md.
	cands := candCalls(rec)
	if len(cands) != 2 {
		t.Fatalf("ожидали 2 кандидата, получили %d", len(cands))
	}
	for _, c := range cands {
		if !strings.Contains(c.Prompt, taTestFile) || !strings.Contains(c.Prompt, uxTaskPrompt) {
			t.Fatalf("текст задачи кандидата должен содержать задачу и путь теста test_author:\n%s", c.Prompt)
		}
	}
	judges := rec.calls(isJudgeCall)
	if len(judges) != 1 || !strings.Contains(judges[0].Prompt, taTestFile) {
		t.Fatalf("запрос судьи должен содержать путь теста test_author")
	}
	if task := readFile(t, filepath.Join(rep.RunDir, "task.md")); !strings.Contains(task, taTestFile) || !strings.HasPrefix(task, uxTaskPrompt) {
		t.Fatalf("task.md должен содержать задачу и путь теста test_author: %q", task)
	}

	// Ветка: первый (и единственный) коммит содержит тест вместе с решением.
	if rep.Branch != "fibe/ta-local" || rep.BranchCommits != 1 {
		t.Fatalf("ветка %q, коммитов %d", rep.Branch, rep.BranchCommits)
	}
	if got := mustGit(t, repoDir, "show", "fibe/ta-local:"+taTestFile); !strings.Contains(got, "TestAddTA") {
		t.Fatalf("первый коммит ветки должен содержать тест test_author")
	}
	if got := mustGit(t, repoDir, "show", "fibe/ta-local:calc.go"); !strings.Contains(got, "a + b") {
		t.Fatalf("первый коммит ветки должен содержать патч победителя")
	}

	// Артефакты попытки.
	if p := readFile(t, filepath.Join(rep.RunDir, "test_author1.patch")); !strings.Contains(p, taTestFile) {
		t.Fatalf("test_author1.patch должен содержать файл теста: %q", p)
	}
	if g := readFile(t, filepath.Join(rep.RunDir, "test_author1.gate.log")); strings.TrimSpace(g) == "" {
		t.Fatalf("test_author1.gate.log должен содержать вывод красного гейта")
	}
	if _, err := os.Stat(filepath.Join(rep.RunDir, "test_author2.patch")); err == nil {
		t.Fatalf("второй попытки не было — test_author2.patch не создаётся")
	}

	// События: test_author между preflight и swarm.
	got := stagesOf(*evs)
	want := []Stage{StagePreflight, StageTestAuthor, StageSwarm, StageJudge, StageBranch}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("порядок шагов %v, ожидали %v", got, want)
	}

	// Пользователь не затронут.
	if h := mustGit(t, repoDir, "rev-parse", "HEAD"); h != headBefore {
		t.Fatalf("HEAD пользователя изменился")
	}
	if st := userStatus(t, repoDir); st != statusBefore {
		t.Fatalf("рабочее дерево пользователя изменилось:\nдо: %q\nпосле: %q", statusBefore, st)
	}
}

func TestRunTaskTestAuthorTamperedTestDisqualifies(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	rec := &taRecorder{cand: func(req executor.ExecRequest) {
		writeFix(req)
		if strings.Contains(req.SystemAppend, "surgical") {
			_ = os.Remove(filepath.Join(req.WorkDir, taTestFile))
		}
	}}
	rep, err := NewEngine(rec, uxProber()).RunTask(context.Background(), taSpec(repoDir, "ta-tamper", SliderBalanced))
	if err != nil {
		t.Fatalf("RunTask: %v", err)
	}
	var found bool
	for _, c := range rep.Candidates {
		if c.Index == 1 {
			found = true
			if c.DQ != gate.DQTestTampered {
				t.Fatalf("кандидат, удаливший тест test_author, должен быть DQ_TEST_TAMPERED, получили %q", c.DQ)
			}
		}
	}
	if !found {
		t.Fatalf("кандидат c1 не найден в отчёте")
	}
}

// --- полосы ---

func TestRunTaskTestAuthorPaidFallbackAccepted(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	rec := &taRecorder{ta: localEmptyPaidWrites}
	evs, onEvent := eventCollector()
	spec := taSpec(repoDir, "ta-fallback", SliderBalanced)
	spec.OnEvent = onEvent
	rep, err := NewEngine(rec, uxProber()).RunTask(context.Background(), spec)
	if err != nil {
		t.Fatalf("RunTask: %v", err)
	}
	tas := taCalls(rec)
	if len(tas) != 2 || tas[0].Profile.Lane != config.LaneFree || tas[1].Profile.Lane != config.LanePaid {
		t.Fatalf("ожидали локальную, затем платную попытку, получили %d вызовов", len(tas))
	}
	if tas[1].Profile.Name != "claude-sonnet" {
		t.Fatalf("платная попытка — профилем платной полосы, получили %q", tas[1].Profile.Name)
	}
	if rep.PaidCalls != 2 {
		t.Fatalf("paid_calls = %d, ожидали 2 (test_author + судья)", rep.PaidCalls)
	}
	m := readReportMap(t, rep.RunDir)
	atts := taAttempts(t, m)
	if len(atts) != 2 {
		t.Fatalf("ожидали две попытки, получили %v", atts)
	}
	if atts[0]["accepted"] != false || !strings.Contains(fmt.Sprint(atts[0]["failure"]), "no new tests") || atts[0]["lane"] != "free" {
		t.Fatalf("первая попытка: %v", atts[0])
	}
	if atts[1]["accepted"] != true || atts[1]["lane"] != "paid" {
		t.Fatalf("вторая попытка: %v", atts[1])
	}
	if files, _ := taBlock(t, m)["files"].([]any); len(files) != 1 || files[0] != taTestFile {
		t.Fatalf("test_author.files = %v", files)
	}
	for _, name := range []string{"test_author1.patch", "test_author1.gate.log", "test_author2.patch", "test_author2.gate.log"} {
		if _, err := os.Stat(filepath.Join(rep.RunDir, name)); err != nil {
			t.Fatalf("артефакт попытки %s не записан: %v", name, err)
		}
	}

	// Ровно два stage_start test_author между preflight и swarm.
	st := stagesOf(*evs)
	pre, sw := -1, -1
	for i, s := range st {
		if s == StagePreflight && pre < 0 {
			pre = i
		}
		if s == StageSwarm && sw < 0 {
			sw = i
		}
	}
	if pre < 0 || sw < 0 || pre > sw {
		t.Fatalf("нет preflight/swarm в нужном порядке: %v", st)
	}
	n := 0
	for i, s := range st {
		if s == StageTestAuthor {
			if i < pre || i > sw {
				t.Fatalf("test_author вне промежутка preflight..swarm: %v", st)
			}
			n++
		}
	}
	if n != 2 {
		t.Fatalf("ожидали два события test_author, получили %d: %v", n, st)
	}
}

func TestRunTaskTestAuthorAllRejected(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	rec := &taRecorder{ta: writeNothing}
	rep, err := NewEngine(rec, uxProber()).RunTask(context.Background(), taSpec(repoDir, "ta-none", SliderBalanced))
	if err != nil {
		t.Fatalf("провал всех попыток — NEEDS_HUMAN без ошибки выполнения, получили %v", err)
	}
	if rep.Status != StatusNeedsHuman {
		t.Fatalf("ожидали NEEDS_HUMAN, получили %s", rep.Status)
	}
	if rep.PaidCalls != 1 {
		t.Fatalf("paid_calls = %d, ожидали 1 (платная попытка test_author)", rep.PaidCalls)
	}
	if n := len(candCalls(rec)); n != 0 {
		t.Fatalf("рой не должен запускаться, вызовов кандидатов: %d", n)
	}
	if n := len(rec.calls(isJudgeCall)) + len(rec.calls(isProbeAuthorCall)); n != 0 {
		t.Fatalf("судья и зонды не должны вызываться, вызовов: %d", n)
	}
	if rep.Branch != "" {
		t.Fatalf("ветка не создаётся: %q", rep.Branch)
	}
	if _, err := gitOut(t, repoDir, "rev-parse", "--verify", "refs/heads/fibe/ta-none"); err == nil {
		t.Fatalf("ветка fibe/ta-none не должна существовать")
	}
	m := readReportMap(t, rep.RunDir)
	if m["status"] != string(StatusNeedsHuman) {
		t.Fatalf("report.json: status=%v", m["status"])
	}
	atts := taAttempts(t, m)
	if len(atts) != 2 {
		t.Fatalf("report.json должен содержать обе попытки, получили %v", atts)
	}
	for i, a := range atts {
		if a["accepted"] != false || strings.TrimSpace(fmt.Sprint(a["failure"])) == "" || a["failure"] == nil {
			t.Fatalf("попытка %d должна быть отклонена с причиной: %v", i+1, a)
		}
	}
	if rep.FrozenSHA != rep.BaseSHA {
		t.Fatalf("без принятой попытки frozen_sha остаётся базовым: base=%s frozen=%s", rep.BaseSHA, rep.FrozenSHA)
	}
	if task := readFile(t, filepath.Join(rep.RunDir, "task.md")); task != uxTaskPrompt {
		t.Fatalf("без принятой попытки task.md — исходный текст задачи, получили %q", task)
	}
}

func TestRunTaskTestAuthorCheapNoPaid(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	rec := &taRecorder{ta: writeNothing}
	rep, err := NewEngine(rec, uxProber()).RunTask(context.Background(), taSpec(repoDir, "ta-cheap", SliderCheap))
	if err != nil {
		t.Fatalf("RunTask: %v", err)
	}
	tas := taCalls(rec)
	if len(tas) != 1 || tas[0].Profile.Lane != config.LaneFree {
		t.Fatalf("в --cheap одна локальная попытка, получили %d", len(tas))
	}
	if rep.PaidCalls != 0 {
		t.Fatalf("в --cheap paid_calls = 0, получили %d", rep.PaidCalls)
	}
	if rep.Status != StatusNeedsHuman || len(candCalls(rec)) != 0 {
		t.Fatalf("отклонённая попытка в --cheap — NEEDS_HUMAN без роя: status=%s кандидатов=%d", rep.Status, len(candCalls(rec)))
	}
	if atts := taAttempts(t, readReportMap(t, rep.RunDir)); len(atts) != 1 {
		t.Fatalf("в --cheap одна попытка в отчёте, получили %v", atts)
	}
}

func TestRunTaskTestAuthorQualityPaidOnly(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	rec := &taRecorder{}
	rep, err := NewEngine(rec, uxProber()).RunTask(context.Background(), taSpec(repoDir, "ta-quality", SliderQuality))
	if err != nil {
		t.Fatalf("RunTask: %v", err)
	}
	tas := taCalls(rec)
	if len(tas) != 1 || tas[0].Profile.Lane != config.LanePaid {
		t.Fatalf("в --quality одна платная попытка test_author, получили %d (первая lane=%v)", len(tas), func() any {
			if len(tas) > 0 {
				return tas[0].Profile.Lane
			}
			return nil
		}())
	}
	if rep.TestAuthor == nil || len(rep.TestAuthor.Attempts) != 1 || rep.TestAuthor.Attempts[0].Lane != config.LanePaid || !rep.TestAuthor.Attempts[0].Accepted {
		t.Fatalf("отчёт test_author в --quality: %+v", rep.TestAuthor)
	}
	if rep.LocalInTokens != 0 {
		t.Fatalf("токены платной попытки не входят в local_in_tokens: %d", rep.LocalInTokens)
	}
}

func TestRunTaskTestAuthorPaidAttemptCountsTowardCeiling(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	rec := &taRecorder{ta: localEmptyPaidWrites}
	spec := taSpec(repoDir, "ta-ceiling", SliderBalanced)
	spec.MaxPaidCalls = 1
	spec.ForceProbes = true
	rep, err := NewEngine(rec, uxProber()).RunTask(context.Background(), spec)
	if err != nil {
		t.Fatalf("RunTask: %v", err)
	}
	if rep.PaidCalls != 1 {
		t.Fatalf("paid_calls = %d, ожидали 1", rep.PaidCalls)
	}
	if n := len(rec.calls(isJudgeCall)) + len(rec.calls(isProbeAuthorCall)); n != 0 {
		t.Fatalf("после платной попытки test_author потолок исчерпан: судья и зонды не вызываются, вызовов %d", n)
	}
	if n := len(rec.calls(func(q executor.ExecRequest) bool {
		return q.Mode == executor.ModeImplement && q.Profile.Lane == config.LanePaid
	})); n != 0 {
		t.Fatalf("эскалация не должна выполняться, вызовов %d", n)
	}
}

// --- когда шаг не запускается ---

func TestRunTaskTestAuthorSkippedOnRedBase(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	// Коммитим красный тест: база красная, --frozen-tests не нужны.
	mustGit(t, repoDir, "add", "calc_test.go")
	mustGit(t, repoDir, "commit", "-qm", "red test")
	rec := &taRecorder{}
	rep, err := NewEngine(rec, uxProber()).RunTask(context.Background(), taSpec(repoDir, "ta-red", SliderBalanced))
	if err != nil {
		t.Fatalf("RunTask: %v", err)
	}
	if n := len(taCalls(rec)); n != 0 {
		t.Fatalf("при красной базе test_author не вызывается, вызовов %d", n)
	}
	if rep.TestAuthor != nil {
		t.Fatalf("при красной базе блока test_author нет: %+v", rep.TestAuthor)
	}
	if _, ok := readReportMap(t, rep.RunDir)["test_author"]; ok {
		t.Fatalf("в report.json не должно быть ключа test_author")
	}
	if _, err := os.Stat(filepath.Join(rep.RunDir, "test_author1.patch")); err == nil {
		t.Fatalf("test_author1.patch не создаётся, если шаг не выполнялся")
	}
	if len(candCalls(rec)) != 2 {
		t.Fatalf("рой должен запускаться от базы, кандидатов: %d", len(candCalls(rec)))
	}
	for _, c := range candCalls(rec) {
		if c.Prompt != uxTaskPrompt {
			t.Fatalf("без шага test_author текст задачи кандидата не меняется: %q", c.Prompt)
		}
	}
	if task := readFile(t, filepath.Join(rep.RunDir, "task.md")); task != uxTaskPrompt {
		t.Fatalf("без шага test_author task.md не меняется: %q", task)
	}
}

func TestRunTaskTestAuthorSkippedWithFrozenTests(t *testing.T) {
	repoDir := initDemoRepo(t)
	rec := &taRecorder{}
	spec := uxSpec(repoDir, "ta-frozen")
	spec.GateCmd = "true"
	rep, err := NewEngine(rec, uxProber()).RunTask(context.Background(), spec)
	if !errors.Is(err, gate.ErrBaseGreen) || rep != nil {
		t.Fatalf("зелёная база с --frozen-tests — ошибка ErrBaseGreen без отчёта, получили rep=%v err=%v", rep, err)
	}
	if n := len(rec.calls(func(executor.ExecRequest) bool { return true })); n != 0 {
		t.Fatalf("агенты не вызываются, вызовов %d", n)
	}
}

func TestRunTaskTestAuthorSkippedInRegression(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	rec := &taRecorder{}
	spec := taSpec(repoDir, "ta-regr", SliderBalanced)
	spec.GateMode = gate.ModeRegression
	rep, err := NewEngine(rec, uxProber()).RunTask(context.Background(), spec)
	if err != nil {
		t.Fatalf("RunTask: %v", err)
	}
	if n := len(taCalls(rec)); n != 0 {
		t.Fatalf("в regression test_author не вызывается, вызовов %d", n)
	}
	if rep.TestAuthor != nil {
		t.Fatalf("в regression блока test_author нет")
	}
}

// --- прерывание ---

func TestRunTaskTestAuthorInterruptedDuringPaidAttempt(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	rec := &taRecorder{ta: func(c context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if req.Profile.Lane == config.LanePaid {
			cancel()
			return executor.ExecResult{}, fmt.Errorf("выполнение агента прервано: %w", c.Err())
		}
		return executor.ExecResult{}, nil
	}}
	rep, err := NewEngine(rec, uxProber()).RunTask(ctx, taSpec(repoDir, "ta-int-paid", SliderBalanced))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ожидали ошибку прерывания, получили %v", err)
	}
	if rep == nil || rep.Status != StatusInterrupted {
		t.Fatalf("ожидали отчёт INTERRUPTED, получили %+v", rep)
	}
	if rep.PaidCalls != 1 {
		t.Fatalf("начатая платная попытка учитывается: paid_calls=%d", rep.PaidCalls)
	}
	if n := len(candCalls(rec)); n != 0 {
		t.Fatalf("рой не запускается, кандидатов %d", n)
	}
	m := readReportMap(t, rep.RunDir)
	if m["status"] != string(StatusInterrupted) {
		t.Fatalf("report.json: status=%v", m["status"])
	}
	atts := taAttempts(t, m)
	if len(atts) != 1 || atts[0]["lane"] != "free" {
		t.Fatalf("прерванная платная попытка не записывается, ожидали только локальную: %v", atts)
	}
}

func TestRunTaskTestAuthorInterruptedDuringLocalAttempt(t *testing.T) {
	repoDir := initDemoRepo(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	rec := &taRecorder{ta: func(c context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		cancel()
		return executor.ExecResult{}, fmt.Errorf("выполнение агента прервано: %w", c.Err())
	}}
	rep, err := NewEngine(rec, uxProber()).RunTask(ctx, taSpec(repoDir, "ta-int-local", SliderBalanced))
	if !errors.Is(err, context.Canceled) || rep == nil || rep.Status != StatusInterrupted {
		t.Fatalf("ожидали INTERRUPTED и ошибку прерывания, получили rep=%+v err=%v", rep, err)
	}
	if rep.PaidCalls != 0 {
		t.Fatalf("paid_calls = %d, ожидали 0", rep.PaidCalls)
	}
	if n := len(taCalls(rec)); n != 1 {
		t.Fatalf("платная попытка не выполняется после прерывания, попыток %d", n)
	}
	atts := taAttempts(t, readReportMap(t, rep.RunDir))
	if len(atts) != 0 {
		t.Fatalf("прерванная попытка не записывается, attempts=%v", atts)
	}
}

func TestRunTaskTestAuthorInterruptedDuringAttemptGate(t *testing.T) {
	repoDir := initDemoRepo(t)
	marker := filepath.Join(t.TempDir(), "ta-gate-started")
	spec := taSpec(repoDir, "ta-int-gate", SliderBalanced)
	// На базе (без теста test_author) гейт зелёный; на проверке попытки — ждёт отмены.
	spec.GateCmd = fmt.Sprintf("if [ -f %s ]; then touch %q; sleep 20; fi; go test -count=1 ./...", taTestFile, marker)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		deadline := time.Now().Add(60 * time.Second)
		for time.Now().Before(deadline) {
			if _, err := os.Stat(marker); err == nil {
				cancel()
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
	}()
	rec := &taRecorder{}
	start := time.Now()
	rep, err := NewEngine(rec, uxProber()).RunTask(ctx, spec)
	if !errors.Is(err, context.Canceled) || rep == nil || rep.Status != StatusInterrupted {
		t.Fatalf("ожидали INTERRUPTED и ошибку прерывания, получили rep=%+v err=%v", rep, err)
	}
	if elapsed := time.Since(start); elapsed >= 20*time.Second {
		t.Fatalf("гейт попытки должен сниматься по отмене, прошло %v", elapsed)
	}
	if rep.TestAuthor != nil {
		for _, a := range rep.TestAuthor.Attempts {
			if a.Accepted {
				t.Fatalf("прерванная попытка не принимается")
			}
		}
	}
	if n := len(candCalls(rec)); n != 0 {
		t.Fatalf("рой не запускается, кандидатов %d", n)
	}
}

// --- текст задачи для зондов, судьи, repair и эскалации ---

func TestRunTaskTestAuthorPromptReachesProbesAndJudge(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	rec := &taRecorder{}
	spec := taSpec(repoDir, "ta-probes", SliderBalanced)
	spec.ForceProbes = true
	if _, err := NewEngine(rec, uxProber()).RunTask(context.Background(), spec); err != nil {
		t.Fatalf("RunTask: %v", err)
	}
	probes := rec.calls(isProbeAuthorCall)
	if len(probes) != 1 || !strings.Contains(probes[0].Prompt, taTestFile) {
		t.Fatalf("запрос probe_author должен содержать путь теста test_author (вызовов %d)", len(probes))
	}
	judges := rec.calls(isJudgeCall)
	if len(judges) == 0 || !strings.Contains(judges[0].Prompt, taTestFile) {
		t.Fatalf("запрос судьи должен содержать путь теста test_author")
	}
}

func TestRunTaskTestAuthorPromptReachesRepairAndEscalate(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	// Кандидаты, repair и эскалация ничего не меняют — всё красное.
	rec := &taRecorder{cand: func(executor.ExecRequest) {}}
	rep, err := NewEngine(rec, uxProber()).RunTask(context.Background(), taSpec(repoDir, "ta-repair", SliderBalanced))
	if err != nil {
		t.Fatalf("RunTask: %v", err)
	}
	if rep.Repair == nil || !rep.Escalated {
		t.Fatalf("ожидали repair(1) и эскалацию: repair=%v escalated=%v", rep.Repair != nil, rep.Escalated)
	}
	var repairSeen, escSeen bool
	for _, q := range candCalls(rec) {
		if !strings.Contains(q.Prompt, taTestFile) {
			t.Fatalf("каждый запрос исполнителя кода должен содержать путь теста test_author:\n%s", q.Prompt)
		}
		if q.Profile.Lane == config.LanePaid {
			escSeen = true
		} else if strings.Contains(q.Prompt, "Findings of the previous check") {
			repairSeen = true
		}
	}
	if !repairSeen || !escSeen {
		t.Fatalf("не найдены запросы repair(1)=%v и escalate(1)=%v", repairSeen, escSeen)
	}
}

// --- повторный выбор ---

func TestSelectTaskAfterTestAuthorBuildsBranchWithTest(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	rec := &taRecorder{judge: func(executor.ExecRequest) executor.ExecResult { return rateLimited(rateLimitText) }}
	rep, err := NewEngine(rec, uxProber()).RunTask(context.Background(), taSpec(repoDir, "ta-select", SliderBalanced))
	if err != nil {
		t.Fatalf("RunTask: %v", err)
	}
	if rep.Status != StatusJudgeUnavailable {
		t.Fatalf("ожидали JUDGE_UNAVAILABLE, получили %s", rep.Status)
	}
	rec2 := &taRecorder{}
	sel, err := NewEngine(rec2, uxProber()).SelectTask(context.Background(), SelectSpec{
		RepoRoot: repoDir,
		TaskID:   "ta-select",
		Config:   testConfig(),
	})
	if err != nil {
		t.Fatalf("SelectTask: %v", err)
	}
	if sel.Branch != "fibe/ta-select" {
		t.Fatalf("ожидали ветку fibe/ta-select, получили %q (status=%s error=%q)", sel.Branch, sel.Status, sel.Error)
	}
	if got := mustGit(t, repoDir, "show", "fibe/ta-select:"+taTestFile); !strings.Contains(got, "TestAddTA") {
		t.Fatalf("первый коммит ветки после fibe select должен содержать тест test_author")
	}
	judges := rec2.calls(isJudgeCall)
	if len(judges) != 1 || !strings.Contains(judges[0].Prompt, taTestFile) {
		t.Fatalf("судья fibe select получает текст задачи из task.md с путём теста test_author")
	}
}

// --- системный сбой шага ---

func TestRunTaskTestAuthorSystemFailure(t *testing.T) {
	skipIfRoot(t)
	repoDir := initDemoRepo(t)
	// Остаток на месте рабочей копии попытки, который нельзя удалить: git worktree add падает.
	sub := filepath.Join(repoDir, ".fibe", "wt", "ta-sys-test-author1", "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "f"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(sub, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(sub, 0o755) })

	rec := &taRecorder{}
	rep, err := NewEngine(rec, uxProber()).RunTask(context.Background(), taSpec(repoDir, "ta-sys", SliderBalanced))
	if err == nil {
		t.Fatalf("системный сбой шага test_author — ошибка выполнения")
	}
	if !strings.Contains(err.Error(), "test_author") {
		t.Fatalf("ошибка должна называть шаг test_author: %v", err)
	}
	if rep == nil || rep.Status != StatusNeedsHuman {
		t.Fatalf("ожидали отчёт NEEDS_HUMAN, получили %+v", rep)
	}
	if n := len(candCalls(rec)); n != 0 {
		t.Fatalf("рой не запускается, кандидатов %d", n)
	}
	m := readReportMap(t, rep.RunDir)
	if m["status"] != string(StatusNeedsHuman) || !strings.Contains(fmt.Sprint(m["error"]), "test_author") {
		t.Fatalf("report.json: status=%v error=%v", m["status"], m["error"])
	}
}
