package testauthor

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/gitx"
)

// --- хелперы ---

const taskText = "Почини функцию Add: она должна складывать числа"

type stubExec struct {
	calls int32
	fn    func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error)
}

func (s *stubExec) Run(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
	atomic.AddInt32(&s.calls, 1)
	return s.fn(ctx, req)
}

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// initRepo — модуль с ошибочной Add и корректной Sub с проходящим тестом:
// гейт go test на базе зелёный.
func initRepo(t *testing.T) (repoDir, base string) {
	t.Helper()
	dir := t.TempDir()
	gitIn(t, dir, "init", "-q", "-b", "main")
	gitIn(t, dir, "config", "user.name", "test")
	gitIn(t, dir, "config", "user.email", "test@local")
	writeFile(t, filepath.Join(dir, "go.mod"), "module example.com/demo\n\ngo 1.22\n")
	writeFile(t, filepath.Join(dir, "calc.go"), "package demo\n\nfunc Add(a, b int) int { return a - b }\n")
	writeFile(t, filepath.Join(dir, "sub.go"), "package demo\n\nfunc Sub(a, b int) int { return a - b }\n")
	writeFile(t, filepath.Join(dir, "sub_test.go"), "package demo\n\nimport \"testing\"\n\nfunc TestSub(t *testing.T) { if Sub(5, 3) != 2 { t.Fatal(\"sub\") } }\n")
	writeFile(t, filepath.Join(dir, ".gitignore"), "gen/\n")
	gitIn(t, dir, "add", "-A")
	gitIn(t, dir, "commit", "-qm", "initial")
	return dir, gitIn(t, dir, "rev-parse", "HEAD")
}

func localProfile() config.Profile {
	return config.Profile{Name: "basalt", Kind: config.KindLocalStand, Family: "qwen", Lane: config.LaneFree, Model: "qwen/qwen4-35b-a3b", BaseURL: "http://127.0.0.1:8004"}
}

func paidProfile() config.Profile {
	return config.Profile{Name: "claude-sonnet", Kind: config.KindClaudeSub, Family: "claude", Lane: config.LanePaid, Model: "sonnet"}
}

func opts(repoDir, base, taskID, gateCmd string) Options {
	return Options{
		TaskID:       taskID,
		TaskPrompt:   taskText,
		BaseCommit:   base,
		Attempt:      1,
		Profile:      localProfile(),
		GateCmd:      gateCmd,
		GateTimeout:  60 * time.Second,
		AgentTimeout: 3 * time.Minute,
	}
}

const goGate = "go test -count=1 ./..."

// markerGate — гейт, который сначала создаёт файл-маркер: по нему видно, запускался ли гейт.
func markerGate(t *testing.T) (cmd, marker string) {
	marker = filepath.Join(t.TempDir(), "gate-ran")
	return fmt.Sprintf("touch %q && %s", marker, goGate), marker
}

func gateRan(marker string) bool {
	_, err := os.Stat(marker)
	return err == nil
}

// writer возвращает стаб агента, который пишет файлы в рабочую копию.
func writer(files map[string]string, res executor.ExecResult) *stubExec {
	return &stubExec{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		for rel, content := range files {
			p := filepath.Join(req.WorkDir, filepath.FromSlash(rel))
			_ = os.MkdirAll(filepath.Dir(p), 0o755)
			_ = os.WriteFile(p, []byte(content), 0o644)
		}
		return res, nil
	}}
}

const redTest = "package demo\n\nimport \"testing\"\n\nfunc TestAddTA(t *testing.T) { if Add(2, 3) != 5 { t.Fatal(\"add\") } }\n"

// assertNoWorkspaces — после Run временных рабочих копий задачи нет ни на диске, ни в git worktree list.
func assertNoWorkspaces(t *testing.T, repoDir, taskID string) {
	t.Helper()
	entries, _ := os.ReadDir(filepath.Join(repoDir, ".fibe", "wt"))
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), taskID+"-") {
			t.Fatalf("рабочая копия %s осталась после Run", e.Name())
		}
	}
	if wl := gitIn(t, repoDir, "worktree", "list"); strings.Contains(wl, taskID+"-") {
		t.Fatalf("рабочая копия осталась зарегистрированной:\n%s", wl)
	}
}

// --- принятая попытка ---

func TestRunAcceptsRedTest(t *testing.T) {
	repoDir, base := initRepo(t)
	var seen executor.ExecRequest
	ex := &stubExec{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		seen = req
		if req.WorkDir == repoDir {
			t.Errorf("агент должен работать во временной рабочей копии, а не в репозитории пользователя")
		}
		writeFile(t, filepath.Join(req.WorkDir, "calc_ta_test.go"), redTest)
		return executor.ExecResult{InputTokens: 700, OutputTokens: 90}, nil
	}}
	o := opts(repoDir, base, "ta-ok", goGate)
	a, err := Run(context.Background(), gitx.NewRepo(repoDir), ex, o)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !a.Accepted || a.Failure != "" {
		t.Fatalf("попытка с красным тестом должна быть принята: accepted=%v failure=%q", a.Accepted, a.Failure)
	}
	if !reflect.DeepEqual(a.Files, []string{"calc_ta_test.go"}) {
		t.Fatalf("Files = %v", a.Files)
	}
	if len(a.IgnoredFiles) != 0 {
		t.Fatalf("IgnoredFiles = %v, ожидали пусто", a.IgnoredFiles)
	}
	if a.Attempt != 1 || a.Lane != config.LaneFree || a.ProfileName != "basalt" || a.Family != "qwen" || a.Model != "qwen/qwen4-35b-a3b" {
		t.Fatalf("метаданные попытки: %+v", a)
	}
	if a.InputTokens != 700 || a.OutputTokens != 90 {
		t.Fatalf("токены попытки: in=%d out=%d", a.InputTokens, a.OutputTokens)
	}
	if a.CommitSHA == "" || a.CommitSHA == base {
		t.Fatalf("CommitSHA = %q", a.CommitSHA)
	}
	if got := gitIn(t, repoDir, "rev-parse", a.CommitSHA+"^"); got != base {
		t.Fatalf("родитель коммита тестов %s, ожидали базу %s", got, base)
	}
	if names := gitIn(t, repoDir, "diff", "--name-only", base, a.CommitSHA); names != "calc_ta_test.go" {
		t.Fatalf("коммит тестов должен менять только calc_ta_test.go, меняет %q", names)
	}
	if !strings.Contains(a.Patch, "calc_ta_test.go") || !strings.Contains(a.Patch, "TestAddTA") {
		t.Fatalf("Patch должен содержать файл теста:\n%s", a.Patch)
	}
	if strings.TrimSpace(a.GateOutput) == "" {
		t.Fatalf("GateOutput должен содержать вывод красного гейта")
	}
	if a.DurationSec < 0 {
		t.Fatalf("DurationSec = %v", a.DurationSec)
	}

	// Запрос агенту.
	if seen.Mode != executor.ModeTestOnly {
		t.Fatalf("Mode = %q, ожидали test_only", seen.Mode)
	}
	if !reflect.DeepEqual(seen.Profile, o.Profile) {
		t.Fatalf("Profile в запросе: %+v", seen.Profile)
	}
	if seen.Timeout != o.AgentTimeout {
		t.Fatalf("Timeout = %v, ожидали срок агента %v", seen.Timeout, o.AgentTimeout)
	}
	if !strings.Contains(seen.Prompt, "(test_author)") || !strings.Contains(seen.Prompt, taskText) {
		t.Fatalf("промпт должен содержать маркер (test_author) и текст задачи:\n%s", seen.Prompt)
	}
	if strings.Contains(seen.Prompt, "probe_author") {
		t.Fatalf("промпт test_author не должен содержать probe_author:\n%s", seen.Prompt)
	}

	// Пользователь не затронут, рабочих копий не осталось.
	if got := gitIn(t, repoDir, "rev-parse", "HEAD"); got != base {
		t.Fatalf("HEAD пользователя изменился")
	}
	if st := gitIn(t, repoDir, "status", "--porcelain"); st != "" {
		t.Fatalf("рабочее дерево пользователя изменилось: %q", st)
	}
	assertNoWorkspaces(t, repoDir, "ta-ok")
}

func TestRunAcceptsMissingSymbol(t *testing.T) {
	repoDir, base := initRepo(t)
	ex := writer(map[string]string{
		"mul_test.go": "package demo\n\nimport \"testing\"\n\nfunc TestMul(t *testing.T) { if Mul(2, 3) != 6 { t.Fatal(\"mul\") } }\n",
	}, executor.ExecResult{})
	a, err := Run(context.Background(), gitx.NewRepo(repoDir), ex, opts(repoDir, base, "ta-sym", goGate))
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !a.Accepted {
		t.Fatalf("ссылка на ещё не существующий символ — допустимый RED, failure=%q", a.Failure)
	}
	assertNoWorkspaces(t, repoDir, "ta-sym")
}

func TestRunAcceptsPaidProfile(t *testing.T) {
	repoDir, base := initRepo(t)
	ex := writer(map[string]string{"calc_ta_test.go": redTest}, executor.ExecResult{})
	o := opts(repoDir, base, "ta-paid", goGate)
	o.Profile = paidProfile()
	o.Attempt = 2
	a, err := Run(context.Background(), gitx.NewRepo(repoDir), ex, o)
	if err != nil || !a.Accepted {
		t.Fatalf("Run: err=%v accepted=%v failure=%q", err, a.Accepted, a.Failure)
	}
	if a.Attempt != 2 || a.Lane != config.LanePaid || a.ProfileName != "claude-sonnet" || a.Family != "claude" {
		t.Fatalf("метаданные платной попытки: %+v", a)
	}
}

// --- что учитывается ---

func TestRunIgnoresNonNewTestChanges(t *testing.T) {
	repoDir, base := initRepo(t)
	ex := writer(map[string]string{
		// Правка исходника «чинит» Add: если бы она попала в проверку, гейт стал бы зелёным.
		"calc.go":         "package demo\n\nfunc Add(a, b int) int { return a + b }\n",
		"sub_test.go":     "package demo\n\nimport \"testing\"\n\nfunc TestSub(t *testing.T) {}\n",
		"helper.go":       "package demo\n\nfunc helper() {}\n",
		"calc_ta_test.go": redTest,
		"testdata/in.txt": "2 3\n",
	}, executor.ExecResult{})
	a, err := Run(context.Background(), gitx.NewRepo(repoDir), ex, opts(repoDir, base, "ta-ign", goGate))
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !a.Accepted {
		t.Fatalf("отброшенные правки не участвуют в проверке RED — попытка должна быть принята, failure=%q", a.Failure)
	}
	if !reflect.DeepEqual(a.Files, []string{"calc_ta_test.go", "testdata/in.txt"}) {
		t.Fatalf("Files = %v", a.Files)
	}
	if !reflect.DeepEqual(a.IgnoredFiles, []string{"calc.go", "helper.go", "sub_test.go"}) {
		t.Fatalf("IgnoredFiles = %v", a.IgnoredFiles)
	}
	names := gitIn(t, repoDir, "diff", "--name-only", base, a.CommitSHA)
	if names != "calc_ta_test.go\ntestdata/in.txt" {
		t.Fatalf("коммит тестов должен содержать только новые тестовые файлы, содержит:\n%s", names)
	}
	assertNoWorkspaces(t, repoDir, "ta-ign")
}

func TestRunDeletedBaseFileIsIgnored(t *testing.T) {
	repoDir, base := initRepo(t)
	ex := &stubExec{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		_ = os.Remove(filepath.Join(req.WorkDir, "sub_test.go"))
		writeFile(t, filepath.Join(req.WorkDir, "calc_ta_test.go"), redTest)
		return executor.ExecResult{}, nil
	}}
	a, err := Run(context.Background(), gitx.NewRepo(repoDir), ex, opts(repoDir, base, "ta-del", goGate))
	if err != nil || !a.Accepted {
		t.Fatalf("Run: err=%v accepted=%v failure=%q", err, a.Accepted, a.Failure)
	}
	if !reflect.DeepEqual(a.IgnoredFiles, []string{"sub_test.go"}) {
		t.Fatalf("удаление файла базы — в IgnoredFiles, получили %v", a.IgnoredFiles)
	}
	if out := gitIn(t, repoDir, "show", a.CommitSHA+":sub_test.go"); !strings.Contains(out, "TestSub") {
		t.Fatalf("удалённый агентом файл базы должен остаться в коммите тестов")
	}
}

// --- отказы ---

func TestRunRejectsNoNewTests(t *testing.T) {
	repoDir, base := initRepo(t)
	gateCmd, marker := markerGate(t)
	a, err := Run(context.Background(), gitx.NewRepo(repoDir), writer(nil, executor.ExecResult{}), opts(repoDir, base, "ta-none", gateCmd))
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if a.Accepted || !strings.Contains(a.Failure, "новых тестов нет") {
		t.Fatalf("без новых тестов — отказ «новых тестов нет», получили accepted=%v failure=%q", a.Accepted, a.Failure)
	}
	if gateRan(marker) {
		t.Fatalf("без новых тестов гейт не запускается")
	}
	if a.CommitSHA != "" {
		t.Fatalf("у отклонённой попытки нет CommitSHA: %q", a.CommitSHA)
	}
	assertNoWorkspaces(t, repoDir, "ta-none")
}

func TestRunRejectsTestdataOnly(t *testing.T) {
	repoDir, base := initRepo(t)
	ex := writer(map[string]string{"testdata/in.txt": "2 3\n"}, executor.ExecResult{})
	a, err := Run(context.Background(), gitx.NewRepo(repoDir), ex, opts(repoDir, base, "ta-td", goGate))
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if a.Accepted || !strings.Contains(a.Failure, "новых тестов нет") {
		t.Fatalf("только testdata без *_test.go — отказ «новых тестов нет», получили accepted=%v failure=%q", a.Accepted, a.Failure)
	}
}

func TestRunRejectsGitignoredTest(t *testing.T) {
	repoDir, base := initRepo(t)
	ex := writer(map[string]string{"gen/x_test.go": redTest}, executor.ExecResult{})
	a, err := Run(context.Background(), gitx.NewRepo(repoDir), ex, opts(repoDir, base, "ta-gi", goGate))
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if a.Accepted || !strings.Contains(a.Failure, "новых тестов нет") {
		t.Fatalf("тест под .gitignore не учитывается — отказ «новых тестов нет», получили accepted=%v failure=%q", a.Accepted, a.Failure)
	}
}

func TestRunRejectsSyntaxError(t *testing.T) {
	repoDir, base := initRepo(t)
	gateCmd, marker := markerGate(t)
	ex := writer(map[string]string{
		"calc_ta_test.go": redTest,
		"pkg/bad_test.go": "package pkg\n\nfunc TestBad(t *testing.T) {\n",
	}, executor.ExecResult{})
	a, err := Run(context.Background(), gitx.NewRepo(repoDir), ex, opts(repoDir, base, "ta-syn", gateCmd))
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if a.Accepted || !strings.Contains(a.Failure, "синтаксическая ошибка") || !strings.Contains(a.Failure, "pkg/bad_test.go") {
		t.Fatalf("синтаксическая ошибка — отказ с путём файла, получили accepted=%v failure=%q", a.Accepted, a.Failure)
	}
	if gateRan(marker) {
		t.Fatalf("при синтаксической ошибке гейт не запускается")
	}
	assertNoWorkspaces(t, repoDir, "ta-syn")
}

func TestRunRejectsGreenTest(t *testing.T) {
	repoDir, base := initRepo(t)
	ex := writer(map[string]string{
		"sub_more_test.go": "package demo\n\nimport \"testing\"\n\nfunc TestSubMore(t *testing.T) { if Sub(9, 4) != 5 { t.Fatal(\"sub\") } }\n",
	}, executor.ExecResult{})
	a, err := Run(context.Background(), gitx.NewRepo(repoDir), ex, opts(repoDir, base, "ta-green", goGate))
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if a.Accepted || !strings.Contains(a.Failure, "не падают") {
		t.Fatalf("зелёный тест — отказ «не падают», получили accepted=%v failure=%q", a.Accepted, a.Failure)
	}
	if a.CommitSHA != "" {
		t.Fatalf("у отклонённой попытки нет CommitSHA: %q", a.CommitSHA)
	}
	if strings.TrimSpace(a.GateOutput) == "" {
		t.Fatalf("GateOutput заполняется, когда гейт отработал")
	}
	assertNoWorkspaces(t, repoDir, "ta-green")
}

func TestRunRejectsGateTimeout(t *testing.T) {
	repoDir, base := initRepo(t)
	ex := writer(map[string]string{"calc_ta_test.go": redTest}, executor.ExecResult{})
	o := opts(repoDir, base, "ta-slow", "sleep 5")
	o.GateTimeout = 300 * time.Millisecond
	start := time.Now()
	a, err := Run(context.Background(), gitx.NewRepo(repoDir), ex, o)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if elapsed := time.Since(start); elapsed >= 5*time.Second {
		t.Fatalf("гейт должен сниматься по сроку, прошло %v", elapsed)
	}
	if a.Accepted || !strings.Contains(a.Failure, "срок") || !strings.Contains(a.Failure, "300ms") {
		t.Fatalf("истёкший срок гейта — отказ со сроком, получили accepted=%v failure=%q", a.Accepted, a.Failure)
	}
	assertNoWorkspaces(t, repoDir, "ta-slow")
}

func TestRunRejectsAgentUnavailable(t *testing.T) {
	cases := map[string]executor.ExecResult{
		"флаг ошибки": {ExitCode: 1, IsError: true, ResultText: "You've hit your weekly limit"},
		"таймаут":     {TimedOut: true},
	}
	for name, res := range cases {
		t.Run(name, func(t *testing.T) {
			repoDir, base := initRepo(t)
			gateCmd, marker := markerGate(t)
			ex := writer(map[string]string{"calc_ta_test.go": redTest}, res)
			o := opts(repoDir, base, "ta-unav", gateCmd)
			o.Profile = paidProfile()
			a, err := Run(context.Background(), gitx.NewRepo(repoDir), ex, o)
			if err != nil {
				t.Fatalf("отказ агента — отклонённая попытка, не ошибка: %v", err)
			}
			if a.Accepted || !strings.Contains(a.Failure, "агент недоступен") {
				t.Fatalf("ожидали отказ «агент недоступен», получили accepted=%v failure=%q", a.Accepted, a.Failure)
			}
			if gateRan(marker) {
				t.Fatalf("при отказе агента гейт не запускается")
			}
			assertNoWorkspaces(t, repoDir, "ta-unav")
		})
	}
}

func TestRunRejectsUnavailableReasonTruncatedByRunes(t *testing.T) {
	repoDir, base := initRepo(t)
	long := strings.Repeat("ж", 1000)
	ex := writer(nil, executor.ExecResult{IsError: true, ResultText: long})
	a, err := Run(context.Background(), gitx.NewRepo(repoDir), ex, opts(repoDir, base, "ta-long", goGate))
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if strings.Contains(a.Failure, long[:len(long)/2]) {
		t.Fatalf("причина отказа должна обрезаться, длина %d", len([]rune(a.Failure)))
	}
	if !strings.Contains(a.Failure, "жжж") {
		t.Fatalf("начало причины должно сохраниться: %q", a.Failure)
	}
	if !utf8.ValidString(a.Failure) {
		t.Fatalf("причина должна остаться валидным UTF-8")
	}
}

func TestRunRejectsExecError(t *testing.T) {
	repoDir, base := initRepo(t)
	ex := &stubExec{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		return executor.ExecResult{}, errors.New("стенд не отвечает")
	}}
	a, err := Run(context.Background(), gitx.NewRepo(repoDir), ex, opts(repoDir, base, "ta-exec", goGate))
	if err != nil {
		t.Fatalf("ошибка запуска агента без отмены — отклонённая попытка, не ошибка: %v", err)
	}
	if a.Accepted || !strings.Contains(a.Failure, "запуск агента") || !strings.Contains(a.Failure, "стенд не отвечает") {
		t.Fatalf("ожидали отказ «запуск агента: …», получили accepted=%v failure=%q", a.Accepted, a.Failure)
	}
	assertNoWorkspaces(t, repoDir, "ta-exec")
}

// --- отмена ---

func TestRunCanceledDuringAgent(t *testing.T) {
	repoDir, base := initRepo(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ex := &stubExec{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		writeFile(t, filepath.Join(req.WorkDir, "calc_ta_test.go"), redTest)
		cancel()
		return executor.ExecResult{}, fmt.Errorf("выполнение агента прервано: %w", ctx.Err())
	}}
	_, err := Run(ctx, gitx.NewRepo(repoDir), ex, opts(repoDir, base, "ta-cancel", goGate))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("отмена во время агента — ошибка с context.Canceled, получили %v", err)
	}
	assertNoWorkspaces(t, repoDir, "ta-cancel")
}

func TestRunCanceledDuringGate(t *testing.T) {
	repoDir, base := initRepo(t)
	marker := filepath.Join(t.TempDir(), "gate-started")
	gateCmd := fmt.Sprintf("touch %q && sleep 10", marker)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		deadline := time.Now().Add(30 * time.Second)
		for time.Now().Before(deadline) {
			if _, err := os.Stat(marker); err == nil {
				cancel()
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
	}()
	ex := writer(map[string]string{"calc_ta_test.go": redTest}, executor.ExecResult{})
	o := opts(repoDir, base, "ta-cgate", gateCmd)
	o.GateTimeout = time.Minute
	start := time.Now()
	a, err := Run(ctx, gitx.NewRepo(repoDir), ex, o)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("отмена во время гейта — ошибка с context.Canceled, получили %v (attempt=%+v)", err, a)
	}
	if a.Accepted {
		t.Fatalf("прерванная попытка не принимается")
	}
	if elapsed := time.Since(start); elapsed >= 10*time.Second {
		t.Fatalf("гейт должен сниматься по отмене, прошло %v", elapsed)
	}
	assertNoWorkspaces(t, repoDir, "ta-cgate")
}
