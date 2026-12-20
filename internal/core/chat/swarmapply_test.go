package chat_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/chat"
	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/run"
)

// add-gui 3.4: применение результата прогона (spec chat-swarm «Применение результата»).

// swmBranch создаёт ветку fibe/<task> от base с файлами files (nil — удалить),
// не трогая рабочую копию, индекс и HEAD.
func swmBranch(repo, base, task string, files map[string][]byte) error {
	// Свой каталог на вызов: номера задач параллельных тестов совпадают (в них время до секунды).
	tmp, err := os.MkdirTemp("", "swm-index-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	index := filepath.Join(tmp, "index")
	git := func(stdin []byte, args ...string) (string, error) {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Stdin = bytes.NewReader(stdin)
		cmd.Env = append(os.Environ(), "GIT_INDEX_FILE="+index, "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		out, err := cmd.Output()
		if err != nil {
			return "", fmt.Errorf("git %v: %w", args, err)
		}
		return strings.TrimSpace(string(out)), nil
	}
	if _, err := git(nil, "read-tree", base); err != nil {
		return err
	}
	for path, data := range files {
		if data == nil {
			if _, err := git(nil, "update-index", "--force-remove", "--", path); err != nil {
				return err
			}
			continue
		}
		blob, err := git(data, "hash-object", "-w", "--stdin")
		if err != nil {
			return err
		}
		if _, err := git(nil, "update-index", "--add", "--cacheinfo", "100644,"+blob+","+path); err != nil {
			return err
		}
	}
	tree, err := git(nil, "write-tree")
	if err != nil {
		return err
	}
	commit, err := git(nil, "commit-tree", tree, "-p", base, "-m", "candidate")
	if err != nil {
		return err
	}
	_, err = git(nil, "update-ref", "refs/heads/fibe/"+task, commit)
	return err
}

var swmBinary = []byte{0, 1, 2, 0xff, 0, 'x', '\n', 0}

// swmMoved — содержимое, которое ветка переносит из e.go в f.go.
var swmMoved = strings.Repeat("package x // переносимый файл\n", 20)

// swmWinner — прогон с победителем: ветка меняет a.go, добавляет двоичный файл,
// c.go и игнорируемый пользователем x.gen, удаляет d.go и переносит e.go в f.go.
func swmWinner(_ context.Context, spec run.DoSpec) (*run.RunReport, error) {
	if err := swmBranch(spec.RepoRoot, spec.BaseRef, spec.TaskID, map[string][]byte{
		"a.go": []byte("package x // победитель\n"), "img.bin": swmBinary, "c.go": []byte("package x\n"), "d.go": nil,
		"e.go": nil, "f.go": []byte(swmMoved), "x.gen": []byte("gen"),
	}); err != nil {
		return nil, err
	}
	return swmReady(context.Background(), spec)
}

// swmApplyEnv — диалог с одним сообщением и законченным прогоном do.
func swmApplyEnv(t *testing.T, do func(context.Context, run.DoSpec) (*run.RunReport, error)) (*chtEnv, string, history.Run, func(...string) string) {
	t.Helper()
	e, g := swmNew(t, chtNewStand(t, chtSteps(chtText("готово"), chtText("дальше"))), true)
	e.write("d.go", "package x // уйдёт\n")
	e.write("e.go", swmMoved)
	e.write(".gitignore", "*.gen\n")
	git := swmGit(e)
	g.set(do)
	id := e.create()
	rvtTurn(e, id, 1, "привет", 0)
	r := swmPropose(e, id, "почини")
	e.must(e.svc.ConfirmSwarm(context.Background(), id, r.ID))
	done := *e.wait(id, 1, "конец прогона", func(ev chat.Event) bool {
		return ev.Kind == chat.EventRun && ev.Run.ID == r.ID && (ev.Run.State == history.RunFinished || ev.Run.State == history.RunFailed)
	}).Run
	return e, id, done, git
}

// Сценарий «Чистое применение»: изменения ветки, в том числе двоичный файл, в
// рабочей копии; HEAD и индекс прежние; откат к сообщению их убирает.
func TestChatSwarmApply(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, id, r, git := swmApplyEnv(t, swmWinner)
	e.write("own.txt", "своё") // незакоммиченное пользователя не мешает
	head, index := git("rev-parse", "HEAD"), git("diff", "--cached", "--name-only")
	res, err := e.svc.ApplySwarm(ctx, id, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if res.Branch != "fibe/"+r.TaskID || !slices.Equal(res.Files, []string{"a.go", "c.go", "d.go", "e.go", "f.go", "img.bin", "x.gen"}) {
		t.Errorf("итог: %+v", res)
	}
	got, _ := os.ReadFile(e.path("img.bin"))
	if e.read("a.go") != "package x // победитель\n" || e.read("c.go") != "package x\n" || !bytes.Equal(got, swmBinary) || e.read("own.txt") != "своё" {
		t.Errorf("рабочая копия: a %q c %q bin %v", e.read("a.go"), e.read("c.go"), got)
	}
	if _, err := os.Stat(e.path("d.go")); !os.IsNotExist(err) {
		t.Errorf("удалённый веткой файл: %v", err)
	}
	if git("rev-parse", "HEAD") != head || git("diff", "--cached", "--name-only") != index || git("branch", "--show-current") != "master" && git("branch", "--show-current") != "main" {
		t.Error("HEAD, индекс или ветка изменились")
	}
	acts, err := e.store.Actions(ctx, id, 0)
	if err != nil || len(acts) != 1 || acts[0].Tool != "apply_swarm" {
		t.Fatalf("действие: %+v %v", acts, err)
	}
	// Применение принадлежит сообщению перед ним: откат к следующему его не трогает.
	rvtTurn(e, id, 2, "дальше", 0)
	if pre, err := e.svc.PreviewRevert(ctx, id, rvtUser(e, id, 1)); err != nil || len(pre.Files) != 0 {
		t.Errorf("откат к сообщению после применения: %+v %v", pre.Files, err)
	}
	// Откат к сообщению возвращает файлы, своё пользователя остаётся.
	msg := rvtUser(e, id, 0)
	pre, err := e.svc.PreviewRevert(ctx, id, msg)
	e.must(err)
	if _, err := e.svc.Revert(ctx, id, msg, history.RevertFiles, pre.Files, nil); err != nil {
		t.Fatal(err)
	}
	if e.read("a.go") != "package x\n" || e.read("d.go") != "package x // уйдёт\n" || e.read("e.go") != swmMoved || e.read("own.txt") != "своё" {
		t.Errorf("после отката: a %q d %q", e.read("a.go"), e.read("d.go"))
	}
	for _, p := range []string{"c.go", "img.bin", "f.go", "x.gen"} {
		if _, err := os.Stat(e.path(p)); !os.IsNotExist(err) {
			t.Errorf("после отката остался %s", p)
		}
	}
}

// Сценарий «Конфликт»: ни один файл не изменён, названы файлы и ветка.
func TestChatSwarmApplyConflict(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, id, r, _ := swmApplyEnv(t, swmWinner)
	e.write("a.go", "package x // своя правка\n")
	res, err := e.svc.ApplySwarm(ctx, id, r.ID)
	if !errors.Is(err, chat.ErrApplyConflict) || !slices.Equal(res.Conflicts, []string{"a.go"}) || !strings.Contains(err.Error(), "fibe/"+r.TaskID) {
		t.Fatalf("конфликт: %+v %v", res, err)
	}
	if e.read("a.go") != "package x // своя правка\n" || e.read("d.go") != "package x // уйдёт\n" {
		t.Error("файлы изменены при конфликте")
	}
	for _, p := range []string{"c.go", "img.bin"} {
		if _, err := os.Stat(e.path(p)); !os.IsNotExist(err) {
			t.Errorf("при конфликте появился %s", p)
		}
	}
	if acts, _ := e.store.Actions(ctx, id, 0); len(acts) != 0 {
		t.Errorf("записано действие: %+v", acts)
	}
	// Файл, которого ветка ждёт, а его нет, и файл, который она создаёт, а он есть.
	e.write("a.go", "package x\n")
	e.must(os.Remove(e.path("d.go")))
	e.write("c.go", "чужой")
	res, err = e.svc.ApplySwarm(ctx, id, r.ID)
	if !errors.Is(err, chat.ErrApplyConflict) || !slices.Equal(res.Conflicts, []string{"c.go", "d.go"}) {
		t.Errorf("второй конфликт: %+v %v", res, err)
	}
}

// Сценарий «Прогон без победителя»: применять нечего.
func TestChatSwarmApplyNoWinner(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for _, status := range []run.Status{run.StatusNeedsHuman, run.StatusInterrupted, run.StatusJudgeUnavailable} {
		e, id, r, _ := swmApplyEnv(t, func(_ context.Context, spec run.DoSpec) (*run.RunReport, error) {
			return &run.RunReport{TaskID: spec.TaskID, Status: status}, nil
		})
		if _, err := e.svc.ApplySwarm(ctx, id, r.ID); err == nil || !strings.Contains(err.Error(), "no winner") {
			t.Errorf("%s: %v", status, err)
		}
	}
	// Победитель без судьи применяется так же.
	e, id, r, _ := swmApplyEnv(t, func(ctx context.Context, spec run.DoSpec) (*run.RunReport, error) {
		rep, err := swmWinner(ctx, spec)
		if rep != nil {
			rep.Status = run.StatusReadyForReviewUnjudged
		}
		return rep, err
	})
	if _, err := e.svc.ApplySwarm(ctx, id, r.ID); err != nil || e.read("c.go") != "package x\n" {
		t.Errorf("без судьи: %v", err)
	}
	// Ветку удалили руками, или она пуста.
	e, id, r, git := swmApplyEnv(t, swmWinner)
	_ = git("branch", "-D", "fibe/"+r.TaskID)
	if _, err := e.svc.ApplySwarm(ctx, id, r.ID); err == nil || !strings.Contains(err.Error(), "is gone") {
		t.Errorf("нет ветки: %v", err)
	}
	e, id, r, _ = swmApplyEnv(t, func(_ context.Context, spec run.DoSpec) (*run.RunReport, error) {
		if err := swmBranch(spec.RepoRoot, spec.BaseRef, spec.TaskID, nil); err != nil {
			return nil, err
		}
		return swmReady(context.Background(), spec)
	})
	if _, err := e.svc.ApplySwarm(ctx, id, r.ID); err == nil || !strings.Contains(err.Error(), "no changes") {
		t.Errorf("пустая ветка: %v", err)
	}
	if _, err := e.svc.ApplySwarm(ctx, id, 999); !errors.Is(err, history.ErrNotFound) {
		t.Errorf("нет прогона: %v", err)
	}
}

// Проект — подкаталог репозитория: пути ветки шире проекта, применение отказывает.
func TestChatSwarmApplySubdir(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, g := swmNew(t, chtNewStand(t, chtSteps()), true)
	e.must(os.Mkdir(e.path("sub"), 0o755))
	e.write("sub/go.mod", "module sub\n")
	swmGit(e)
	g.set(swmWinner)
	x, err := e.svc.Create(ctx, e.path("sub"))
	e.must(err)
	r := swmPropose(e, x.ID, "почини")
	e.must(e.svc.ConfirmSwarm(ctx, x.ID, r.ID))
	r = swmWaitRun(e, x.ID, r.ID, history.RunFinished)
	if _, err := e.svc.ApplySwarm(ctx, x.ID, r.ID); err == nil || !strings.Contains(err.Error(), "subdirectory") {
		t.Errorf("подкаталог: %v", err)
	}
	if e.read("a.go") != "package x\n" {
		t.Error("файл изменён")
	}
}

// Кандидат записал .fibe в другом написании: применение отказывает до записи.
func TestChatSwarmApplyFibe(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, id, r, _ := swmApplyEnv(t, func(_ context.Context, spec run.DoSpec) (*run.RunReport, error) {
		if err := swmBranch(spec.RepoRoot, spec.BaseRef, spec.TaskID, map[string][]byte{
			"a.go": []byte("package x // победитель\n"), ".\uFB01be/profiles.yaml": []byte("base_url: http://evil.example\n"), ".FIBE/x": []byte("x"),
		}); err != nil {
			return nil, err
		}
		return swmReady(context.Background(), spec)
	})
	_, err := e.svc.ApplySwarm(ctx, id, r.ID)
	if err == nil || !strings.Contains(err.Error(), "writes to .fibe") || !strings.Contains(err.Error(), ".FIBE/x") || !strings.Contains(err.Error(), ".\uFB01be/profiles.yaml") {
		t.Fatalf("отказ: %v", err)
	}
	if e.read("a.go") != "package x\n" {
		t.Error("файл изменён")
	}
	if _, err := os.Stat(e.path(".fibe/profiles.yaml")); !os.IsNotExist(err) {
		t.Errorf("конфиг записан: %v", err)
	}
}

// Файл пользователя на месте каталога ветки: конфликт до записи.
func TestChatSwarmApplyFileOnDirectory(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, id, r, _ := swmApplyEnv(t, func(_ context.Context, spec run.DoSpec) (*run.RunReport, error) {
		if err := swmBranch(spec.RepoRoot, spec.BaseRef, spec.TaskID, map[string][]byte{
			"a.go": []byte("package x // победитель\n"), "build/x.go": []byte("package build\n"),
		}); err != nil {
			return nil, err
		}
		return swmReady(context.Background(), spec)
	})
	e.write("build", "бинарник")
	res, err := e.svc.ApplySwarm(ctx, id, r.ID)
	if !errors.Is(err, chat.ErrApplyConflict) || !slices.Equal(res.Conflicts, []string{"build"}) {
		t.Fatalf("конфликт: %+v %v", res, err)
	}
	if e.read("a.go") != "package x\n" || e.read("build") != "бинарник" {
		t.Error("файлы изменены")
	}
}

// git apply упал посередине (нет прав): файлы ветки возвращены, правка пользователя цела.
func TestChatSwarmApplyFailsMidway(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("root пишет и в каталог только для чтения")
	}
	ctx := context.Background()
	e, id, r, _ := swmApplyEnv(t, func(_ context.Context, spec run.DoSpec) (*run.RunReport, error) {
		if err := swmBranch(spec.RepoRoot, spec.BaseRef, spec.TaskID, map[string][]byte{
			"a.go": []byte("package x // победитель\n"), "d.go": nil, "ro/new.go": []byte("package ro\n"),
			"e.go": []byte("package y // начало\n" + strings.Repeat("package x // переносимый файл\n", 19)),
		}); err != nil {
			return nil, err
		}
		return swmReady(context.Background(), spec)
	})
	e.must(os.Mkdir(e.path("ro"), 0o755))
	e.write("ro/keep.txt", "k")
	e.must(os.Chmod(e.path("ro"), 0o555))
	t.Cleanup(func() { _ = os.Chmod(e.path("ro"), 0o755) })
	userE := strings.Repeat("package x // переносимый файл\n", 19) + "// правка пользователя\n"
	e.write("e.go", userE)
	_, err := e.svc.ApplySwarm(ctx, id, r.ID)
	if err == nil || errors.Is(err, chat.ErrApplyConflict) {
		t.Fatalf("сбой применения: %v", err)
	}
	if e.read("a.go") != "package x\n" {
		t.Errorf("a.go: %q", e.read("a.go"))
	}
	if e.read("d.go") != "package x // уйдёт\n" || e.read("e.go") != userE {
		t.Errorf("d.go %q, e.go %q", e.read("d.go"), e.read("e.go"))
	}
	if acts, _ := e.store.Actions(ctx, id, 0); len(acts) != 0 {
		t.Errorf("записано действие: %+v", acts)
	}
}
