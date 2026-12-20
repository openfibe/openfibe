package chat_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/chat"
	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/gitx"
)

func readyWrite(t *testing.T, dir, name, content string) {
	t.Helper()
	file := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(file), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
}

func readyGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	args = append([]string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgSign=false"}, args...)
	res, err := gitx.Run(t.Context(), dir, gitx.WorktreeEnv(), nil, args...)
	if err != nil {
		t.Fatalf("git %v: %v %s", args, err, res.Stderr)
	}
	return strings.TrimSpace(string(res.Stdout))
}

func readyCapture(t *testing.T, root string) chat.StageInputs {
	t.Helper()
	in, err := chat.CaptureStageInputs(t.Context(), root)
	if err != nil || len(in.Hash) != 64 {
		t.Fatalf("снимок: %+v %v", in, err)
	}
	return in
}

func TestReadinessContent(t *testing.T) {
	t.Parallel()
	for _, repo := range []bool{true, false} {
		root := t.TempDir()
		write := func(p, v string) { readyWrite(t, root, p, v) }
		git := func(a ...string) string { return readyGit(t, root, a...) }
		if repo {
			git("init", "-q")
		}
		write(".gitignore", "*.tmp\n!keep.tmp\n")
		write("x", "old")
		write("keep.tmp", "old")
		write("src/a\nb", "x")
		target := filepath.Join(t.TempDir(), "outside")
		writeTarget := func(v string) { readyWrite(t, filepath.Dir(target), "outside", v) }
		writeTarget("a")
		if err := os.Symlink(target, filepath.Join(root, "link")); err != nil {
			t.Fatal(err)
		}
		a := readyCapture(t, root)
		if repo {
			git("add", "-A")
			git("commit", "-qm", "base")
		}
		writeTarget("b")
		write("result.tmp", "ignored")
		write("openspec/changes/archive/c/tasks.md", "[x]")
		if readyCapture(t, root).Hash != a.Hash {
			t.Fatal("лишнее изменение входа")
		}
		write("keep.tmp", "new")
		write("tasks.md", "other")
		write("src/a\nb", "y")
		if err := os.Remove(filepath.Join(root, "x")); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(filepath.Join(root, "link")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("missing", filepath.Join(root, "link")); err != nil {
			t.Fatal(err)
		}
		b := readyCapture(t, root)
		if got := chat.ChangedStageFiles(a, b); !slices.Equal(got, []string{"keep.tmp", "link", "src/a\nb", "tasks.md", "x"}) {
			t.Fatal(got)
		}
		if repo {
			git("add", "-A")
			if readyCapture(t, root).Hash != b.Hash {
				t.Fatal("индекс изменил вход")
			}
			git("commit", "-qm", "edit")
			if readyCapture(t, root).Hash != b.Hash {
				t.Fatal("коммит изменил вход")
			}
			git("add", "-f", "result.tmp")
			c := readyCapture(t, root)
			write("result.tmp", "tracked")
			if readyCapture(t, root).Hash == c.Hash {
				t.Fatal("отслеживаемый файл пропущен")
			}
		} else if _, err := os.Stat(filepath.Join(root, ".git")); !os.IsNotExist(err) {
			t.Fatal("создан .git")
		}
	}
}

func readyJSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func readyPolicy(stage config.Stage, base string) chat.TaskPolicyData {
	return chat.TaskPolicyData{BaseSHA: base, Profile: config.StageProfile{Stages: []config.Stage{stage}}}
}

func readyEval(t *testing.T, root string, p chat.TaskPolicyData, attempts []history.StageAttempt, want string) chat.TaskReadiness {
	t.Helper()
	task := history.Task{ID: 1, SessionID: "s", Policy: history.TaskPolicy{Version: 2, Profile: "local", Policy: readyJSON(t, p), Paths: []string{"src"}}}
	out, err := chat.EvaluateTask(t.Context(), root, task, attempts, func(path string) bool { return strings.HasSuffix(path, "_test.go") })
	if err != nil || out.Status != want {
		t.Fatalf("ждали %s: %+v %v", want, out, err)
	}
	return out
}

func readyPass(t *testing.T, stage config.Stage, hash string) history.StageAttempt {
	code := 0
	return history.StageAttempt{ID: 1, SessionID: "s", TaskID: 1, Version: 1, StageID: stage.ID, State: "passed",
		Request: readyJSON(t, chat.StageRequest{Stage: stage, DefinitionHash: chat.StageDefinitionHash(stage), BeforeHash: hash}),
		Result:  readyJSON(t, chat.StageResult{Outcome: "exit", ExitCode: &code, AfterHash: hash})}
}

func TestReadinessDecisiveAttempt(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	stage := config.Stage{ID: "full", Command: []string{"check", "all"}}
	p := readyPolicy(stage, "")
	h := readyCapture(t, root).Hash
	pass := readyPass(t, stage, h)
	one := []history.StageAttempt{pass}
	if r := readyEval(t, root, p, one, "Complete"); r.ChecksUnavailable == "" {
		t.Fatal(r)
	}
	for _, state := range []string{"cancelled", "interrupted", "denied", "launch_error", "timeout", "exit"} {
		a := pass
		a.ID = 2
		a.State = state
		code := 1
		if state == "exit" || state == "launch_error" {
			a.State = "failed"
		}
		a.Result = readyJSON(t, chat.StageResult{Outcome: state, ExitCode: &code, AfterHash: h})
		want := "Complete"
		if state == "timeout" || state == "exit" {
			want = "Incomplete"
		}
		readyEval(t, root, p, []history.StageAttempt{a, pass}, want)
	}
	for _, mutate := range []func(*history.StageAttempt){
		func(a *history.StageAttempt) { a.Version = 3 }, func(a *history.StageAttempt) { a.TaskID++ }, func(a *history.StageAttempt) { a.SessionID = "other" },
		func(a *history.StageAttempt) {
			a.Result = readyJSON(t, chat.StageResult{Outcome: "exit", AfterHash: h})
		},
		func(a *history.StageAttempt) {
			a.Request = readyJSON(t, chat.StageRequest{Stage: config.Stage{ID: "full", Command: []string{"subset"}}, DefinitionHash: chat.StageDefinitionHash(stage), BeforeHash: h})
		},
	} {
		a := pass
		mutate(&a)
		readyEval(t, root, p, []history.StageAttempt{a}, "Incomplete")
	}
	p.Profile.Stages[0].TimeoutMin = 20
	readyEval(t, root, p, one, "Incomplete")
	p = readyPolicy(stage, "")
	readyWrite(t, root, "coverage", "output")
	changed := pass
	code := 0
	changed.Result = readyJSON(t, chat.StageResult{Outcome: "exit", ExitCode: &code, AfterHash: readyCapture(t, root).Hash, ChangedFiles: []string{"coverage"}})
	r := readyEval(t, root, p, []history.StageAttempt{changed}, "Incomplete")
	if !slices.Contains(r.Stages[0].ChangedFiles, "coverage") {
		t.Fatal(r)
	}
	readyEval(t, root, p, one, "Incomplete")
	if err := os.Remove(filepath.Join(root, "coverage")); err != nil {
		t.Fatal(err)
	}
	readyEval(t, root, p, one, "Complete")
	p.Profile.RequireFullRules = true
	p.Profile.Stages = append(p.Profile.Stages, config.Stage{ID: "other", Command: []string{"other"}})
	r = readyEval(t, root, p, nil, "Blocked")
	if len(r.Reasons) < 3 || len(r.Stages) != 2 {
		t.Fatal(r)
	}
}

func TestReadinessCommits(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	git := func(a ...string) string { return readyGit(t, root, a...) }
	write := func(p, v string) { readyWrite(t, root, p, v) }
	commit := func() { git("add", "-A"); git("commit", "-qm", "update") }
	git("init", "-q", "-b", "task")
	write("src/main_test.go", "test")
	write("src/check", "cmd")
	write("docs/foo", "orig")
	commit()
	base := git("rev-parse", "HEAD")
	stage := config.Stage{ID: "build", Command: []string{"./check"}, Dir: "src"}
	p := readyPolicy(stage, base)
	check := func(want string, extra ...string) chat.TaskReadiness {
		t.Helper()
		pass := readyPass(t, stage, readyCapture(t, root).Hash)
		r := readyEval(t, root, p, []history.StageAttempt{pass}, want)
		if !slices.Equal(r.ExtraPaths, extra) {
			t.Fatalf("лишние пути: %q, ожидались %q", r.ExtraPaths, extra)
		}
		return r
	}
	check("Complete")
	git("switch", "-qc", "dev")
	write("docs/dev", "theirs")
	commit()
	git("switch", "-q", "task")
	git("merge", "--ff-only", "dev")
	check("Incomplete", "docs/dev")
	git("reset", "--hard", base)
	write("src/local", "ours")
	commit()
	git("merge", "-qm", "merge", "dev")
	check("Complete")
	write("src2/file", "extra")
	commit()
	write("src/local", "second")
	commit()
	check("Incomplete", "src2/file")
	git("rm", "src2/file")
	commit()
	check("Complete")
	git("mv", "docs/foo", "src/foo")
	commit()
	check("Incomplete", "docs/foo")
	git("mv", "src/foo", "docs/foo")
	git("rm", "src/main_test.go")
	write("src/check", "updated")
	commit()
	r := check("Complete")
	if !slices.Equal(r.ChangedChecks, []string{"src/check", "src/main_test.go"}) {
		t.Fatal(r)
	}
	write("outside", "loose")
	write("docs/foo", "changed")
	r = check("Complete")
	if !slices.Equal(r.UncommittedOutside, []string{"docs/foo", "outside"}) {
		t.Fatal(r)
	}
	pass := readyPass(t, stage, readyCapture(t, root).Hash)
	write("openspec/changes/x/tasks.md", "[x]")
	git("add", "openspec")
	git("commit", "-qm", "plan")
	r = readyEval(t, root, p, []history.StageAttempt{pass}, "Incomplete")
	if r.Stages[0].Status != "Complete" || !slices.Equal(r.ExtraPaths, []string{"openspec/changes/x/tasks.md"}) {
		t.Fatal(r)
	}
}

func TestReadinessConflictAndRebase(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	git := func(a ...string) string { return readyGit(t, dir, a...) }
	write := func(name, v string) { readyWrite(t, dir, name, v); git("add", "-A"); git("commit", "-qm", v) }
	git("init", "-q", "-b", "task")
	write("x", "original")
	initial := git("rev-parse", "HEAD")
	git("switch", "-qc", "dev")
	write("x", "theirs")
	git("switch", "-q", "task")
	write("x", "ours")
	base := git("rev-parse", "HEAD")
	res, err := gitx.Run(t.Context(), dir, gitx.WorktreeEnv(), nil, "-c", "user.name=t", "-c", "user.email=t@t", "merge", "dev")
	if err == nil || res.ExitCode != 1 {
		t.Fatalf("конфликт: %v %s", err, res.Stderr)
	}
	write("x", "resolution")
	stage := config.Stage{ID: "ok", Command: []string{"cmd"}}
	p := readyPolicy(stage, base)
	r := readyEval(t, dir, p, nil, "Incomplete")
	if !slices.Equal(r.ExtraPaths, []string{"x"}) {
		t.Fatal(r)
	}
	git("reset", "--hard", base)
	write("src/x", "local")
	git("rebase", "--onto", "dev", base)
	if r := readyEval(t, dir, p, nil, "Blocked"); r.BaseSHA != base {
		t.Fatal(r)
	}
	p.BaseSHA = ""
	readyEval(t, dir, p, nil, "Blocked")
	p.BaseSHA = initial
	readyEval(t, dir, p, nil, "Incomplete")
}

func TestReadinessServiceRevert(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	e, id := rvtEnv(t, chtCalls(chtTerminal("edit", "printf a1 > a.go")), chtText("done"))
	check := func(want string) {
		t.Helper()
		r, err := e.svc.TaskReadiness(ctx, id)
		if err != nil || r.Status != want {
			t.Fatalf("ожидался %s: %+v %v", want, r, err)
		}
	}
	check("Unassessed")
	stage := config.Stage{ID: "full", Command: []string{"never-execute"}}
	data := readyPolicy(stage, "")
	policy := history.TaskPolicy{Profile: "local", Policy: readyJSON(t, data)}
	task, err := e.store.CreateTask(ctx, id, "job", policy)
	e.must(err)
	pass := readyPass(t, stage, readyCapture(t, e.root).Hash)
	pass.SessionID = id
	pass.TaskID = task.ID
	a, err := e.store.StartStageAttempt(ctx, pass)
	e.must(err)
	e.must(e.store.FinishStageAttempt(ctx, id, a.ID, pass.State, pass.Result))
	check("Complete")
	policy.Paths = []string{"a.go"}
	_, err = e.store.ReviseTask(ctx, id, task.ID, policy)
	e.must(err)
	check("Complete")
	rvtTurn(e, id, 1, "edit", 1)
	check("Incomplete")
	msg := rvtUser(e, id, 0)
	pre, err := e.svc.PreviewRevert(ctx, id, msg)
	e.must(err)
	_, err = e.svc.Revert(ctx, id, msg, history.RevertAll, pre.Files, nil)
	e.must(err)
	check("Complete")
	_, err = e.svc.Unrevert(ctx, id, nil)
	e.must(err)
	check("Incomplete")
	e.write("a.go", "a0")
	check("Complete")
	a, err = e.store.StartStageAttempt(ctx, history.StageAttempt{SessionID: id, TaskID: task.ID, Version: 2, StageID: stage.ID, Request: pass.Request})
	e.must(err)
	e.must(e.store.FinishStageAttempt(ctx, id, a.ID, "timeout", readyJSON(t, chat.StageResult{Outcome: "timeout"})))
	check("Incomplete")
}

func TestReadinessReviewJournal(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	git := func(a ...string) string { return readyGit(t, dir, a...) }
	stage := config.Stage{ID: "review", Review: &config.ReviewStage{Reviewers: []string{"a", "b"}}}
	p := readyPolicy(stage, "").WithRemote("server", "branch")
	p.AllowExternal = true
	readyEval(t, dir, p, nil, "Blocked")
	git("init", "-q")
	readyWrite(t, dir, "src/main", "v")
	git("add", "-A")
	git("commit", "-qm", "init")
	head := git("rev-parse", "HEAD")
	p.BaseSHA = head
	if p.WithRemote("other", "branch").AllowExternal || p.WithRemote("server", "other").AllowExternal || p.WithProfile(p.Profile).BaseSHA != head {
		t.Fatal("смена разрешений")
	}
	request := chat.StageRequest{Stage: stage, DefinitionHash: chat.StageDefinitionHash(stage), Base: head, SHA: head, RemoteURL: p.RemoteURL, Branch: p.Branch}
	row := func(id int64, q chat.StageRequest, v chat.StageResult) history.StageAttempt {
		return history.StageAttempt{ID: id, SessionID: "s", TaskID: 1, Version: 2, StageID: q.Stage.ID, Request: readyJSON(t, q), Result: readyJSON(t, v), State: "passed"}
	}
	approval := func(id int64, name string) history.StageAttempt {
		q := request
		q.Reviewer, q.Model, q.Family = name, name, name
		return row(id, q, chat.StageResult{Outcome: "passed", ResponseModel: name, PushSHA: head, Reviews: []chat.StageReview{{SHA: head, Reviewer: name, Verdict: "approve", Severities: []string{"Minor"}}}})
	}
	push := row(1, request, chat.StageResult{Outcome: "push", PushSHA: head})
	a, b := approval(2, "a"), approval(3, "b")
	check := func(want string, rows ...history.StageAttempt) chat.StageReadiness {
		return readyEval(t, dir, p, rows, want).Stages[0]
	}
	fake := row(1, request, chat.StageResult{Outcome: "push", PushSHA: head, Reviews: []chat.StageReview{{Reviewer: "a", SHA: head, Verdict: "approve"}, {Reviewer: "b", SHA: head, Verdict: "approve"}}})
	if s := check("Incomplete", fake); len(s.MissingReviewers) != 2 || s.Calls != 0 {
		t.Fatal(s)
	}
	if s := check("Incomplete", push, a); !slices.Equal(s.MissingReviewers, []string{"b"}) {
		t.Fatal(s)
	}
	check("Complete", push, a, b)
	check("Incomplete", a, b)
	for _, severity := range []string{"Critical", "Important", "unknown"} {
		bad := a
		var v chat.StageResult
		if err := json.Unmarshal(a.Result, &v); err != nil {
			t.Fatal(err)
		}
		v.Reviews[0].Severities = []string{severity}
		bad.Result = readyJSON(t, v)
		check("Incomplete", push, bad, b)
		if severity != "unknown" {
			check("Incomplete", push, bad, b, approval(4, "a"))
		}
	}
	changed := request
	changed.Stage = config.Stage{ID: "review", Review: &config.ReviewStage{Reviewers: []string{"c", "d"}}}
	changed.DefinitionHash = chat.StageDefinitionHash(changed.Stage)
	latest := row(4, changed, chat.StageResult{Outcome: "push", PushSHA: "other"})
	latest.State = "failed"
	check("Incomplete", push, a, b, latest)
	denied := b
	denied.State = "blocked"
	check("Blocked", push, a, denied)
	git("commit", "--allow-empty", "-qm", "new")
	check("Incomplete", push, a, b)
}

func TestReadinessBoundaries(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	root := t.TempDir()
	if r, err := chat.EvaluateTask(ctx, filepath.Join(root, "missing"), history.Task{}, nil, nil); err != nil || r.Status != chat.Unassessed {
		t.Fatal(r, err)
	}
	stage := config.Stage{ID: "full", Command: []string{"check", "a", "bc"}}
	other := config.Stage{ID: "full", Command: []string{"check", "ab", "c"}}
	if chat.StageDefinitionHash(stage) == chat.StageDefinitionHash(other) {
		t.Fatal("граница аргументов потеряна")
	}
	p := readyPolicy(stage, "")
	p.Profile.RequireFullRules = true
	readyWrite(t, root, "AGENTS.md", strings.Repeat("x", 65537))
	r := readyEval(t, root, p, nil, "Blocked")
	if !strings.Contains(strings.Join(r.Reasons, " "), "truncated") {
		t.Fatal(r)
	}
	readyWrite(t, root, "AGENTS.md", "private rule")
	h := readyCapture(t, root).Hash
	a := readyPass(t, stage, h)
	denied := a
	denied.ID = 2
	denied.State = "denied"
	denied.Result = readyJSON(t, chat.StageResult{Outcome: "denied", Reason: "grant permission"})
	r = readyEval(t, root, p, []history.StageAttempt{denied}, "Blocked")
	if strings.Contains(string(readyJSON(t, r)), "private rule") || !strings.Contains(r.Stages[0].Reason, "grant permission") {
		t.Fatal(r)
	}
	readyEval(t, root, p, []history.StageAttempt{a, denied}, "Complete")
	running := a
	running.ID = 2
	running.State = "running"
	running.Result = nil
	readyEval(t, root, p, []history.StageAttempt{a, running}, "Incomplete")
	if err := os.Chmod(filepath.Join(root, "AGENTS.md"), 0755); err != nil {
		t.Fatal(err)
	}
	readyEval(t, root, p, []history.StageAttempt{a}, "Incomplete")
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := chat.CaptureStageInputs(cancelled, root); err == nil {
		t.Fatal("отмена не прервала снимок")
	}
}

func TestReadinessNoStageSideEffects(t *testing.T) {
	t.Parallel()
	e := chtNew(t, chtNewStand(t, chtSteps()), nil)
	git := func(a ...string) string { return readyGit(t, e.root, a...) }
	git("init", "-q")
	e.write("go.mod", "module sample\n")
	e.write("a_test.go", "file")
	git("add", "-A")
	git("commit", "-qm", "base")
	id := e.create()
	p := readyPolicy(config.Stage{ID: "check", Command: []string{"touch", "must-not-exist"}}, git("rev-parse", "HEAD"))
	_, err := e.store.CreateTask(t.Context(), id, "test", history.TaskPolicy{Profile: "local", Policy: readyJSON(t, p)})
	e.must(err)
	e.write("a_test.go", "modified")
	e.write("outside", "staged")
	git("add", "outside")
	before := git("write-tree")
	r, err := e.svc.TaskReadiness(t.Context(), id)
	if err != nil || r.Status != chat.Incomplete || !slices.Equal(r.ChangedChecks, []string{"a_test.go"}) || r.ChecksUnavailable != "" {
		t.Fatal(r, err)
	}
	if git("write-tree") != before {
		t.Fatal("индекс изменён")
	}
	if _, err := os.Stat(filepath.Join(e.root, "must-not-exist")); !os.IsNotExist(err) {
		t.Fatal("команда запущена")
	}
}

func TestTaskScopeSubdirectory(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	git := func(args ...string) string { return readyGit(t, dir, args...) }
	git("init", "-q")
	readyWrite(t, dir, "src/file", "old")
	git("add", ".")
	git("commit", "-qm", "base")
	base := git("rev-parse", "HEAD")
	readyWrite(t, dir, "src/file", "new")
	readyWrite(t, dir, "docs/other", "out")
	git("add", ".")
	git("commit", "-qm", "mixed")
	stage := config.Stage{ID: "test", Command: []string{"go", "version"}}
	root := filepath.Join(dir, "src")
	p := readyPolicy(stage, base)
	task := history.Task{ID: 1, SessionID: "s", Policy: history.TaskPolicy{Version: 2, Profile: "local", Policy: readyJSON(t, p), Paths: []string{"."}}}
	r, err := chat.EvaluateTask(t.Context(), root, task, []history.StageAttempt{readyPass(t, stage, readyCapture(t, root).Hash)}, nil)
	if err != nil || r.Status != chat.Incomplete || !slices.Equal(r.ExtraPaths, []string{"../docs/other"}) {
		t.Fatal(r, err)
	}
}

func TestTaskAutomaticMergeSameFile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	git := func(args ...string) string { return readyGit(t, dir, args...) }
	write := func(text string) { readyWrite(t, dir, "shared", text); git("add", "."); git("commit", "-qm", "change") }
	git("init", "-qb", "task")
	write("a\nb\nc\nd\ne\n")
	git("switch", "-qc", "dev")
	write("a\nb\nc\nd\nnew\n")
	git("switch", "-q", "task")
	write("old\nb\nc\nd\ne\n")
	base := git("rev-parse", "HEAD")
	git("merge", "-qm", "auto", "dev")
	stage := config.Stage{ID: "test", Command: []string{"go", "version"}}
	readyEval(t, dir, readyPolicy(stage, base), []history.StageAttempt{readyPass(t, stage, readyCapture(t, dir).Hash)}, chat.Complete)
}

func TestTaskCommandRestoresEarlierContent(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	readyWrite(t, root, "TestX", "A")
	h := readyCapture(t, root).Hash
	st := config.Stage{ID: "full", Command: []string{"go", "test", "-run", "TestX"}}
	p := readyPolicy(st, "")
	pass := readyPass(t, st, h)
	restored := readyPass(t, st, "B")
	restored.ID = 2
	restored.State = "failed"
	code := 0
	restored.Result = readyJSON(t, chat.StageResult{Outcome: "exit", ExitCode: &code, AfterHash: h, ChangedFiles: []string{"TestX"}})
	got := readyEval(t, root, p, []history.StageAttempt{pass, restored}, chat.Incomplete)
	if got.Stages[0].AttemptID != 2 || len(got.Stages[0].ChangedFiles) != 1 {
		t.Fatal(got)
	}
	pass.ID = 3
	readyEval(t, root, p, []history.StageAttempt{restored, pass}, chat.Complete)
	git := func(a ...string) string { return readyGit(t, root, a...) }
	git("init", "-q")
	git("add", ".")
	git("commit", "-qm", "init")
	p.BaseSHA = git("rev-parse", "HEAD")
	readyWrite(t, root, "TestX", "B")
	if v := readyEval(t, root, p, nil, chat.Incomplete); len(v.ChangedChecks) != 0 {
		t.Fatal(v)
	}
}
