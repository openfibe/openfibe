package chat_test

import (
	"context"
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

// chat-swarm «Проект без коммитов» и desktop-app «Согласие»: рой говорит, что нужен git,
// прогон не создаётся; после создания коммита рой доступен.
func TestSwarmNeedsGit(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for name, need := range map[string]chat.SwarmNeed{"outside": chat.NeedRepository, "no commits": chat.NeedCommit} {
		t.Run(name, func(t *testing.T) {
			st := chtNewStand(t, chtSteps(chtCalls(chtCall("s1", "start_swarm", swmCall)), chtText("понял")))
			e, _ := swmNew(t, st, false)
			e.write("go.mod", "module x\n")
			e.write(".env", "KEY=1\n")
			if need == chat.NeedCommit {
				choGit(t, e.root, "init", "-q")
			}
			id := e.create()
			sw := e.open(id).Swarm
			if sw.Needs != need || !strings.Contains(sw.Unavailable, "own copy of the project") || strings.Contains(sw.Unavailable, "HEAD") {
				t.Fatalf("needs %q: %s", sw.Needs, sw.Unavailable)
			}
			if _, err := e.svc.ProposeSwarm(ctx, id, "задача"); err == nil {
				t.Fatal("прогон предложен без коммита")
			}
			e.send(id, "сделай лимитер")
			e.ended(id, 1)
			chtContains(t, "отказ", st.all()[1].last(), "own copy of the project", `"is_error":true`)
			if runs := swmRuns(e, id); len(runs) != 0 {
				t.Fatalf("прогон записан: %+v", runs)
			}
			base, err := e.svc.SwarmBase(ctx, e.root)
			e.must(err)
			if !slices.Equal(base.Files, []string{"go.mod"}) || len(base.Left) != 1 || base.Left[0].Reason != gitx.LeftSecret {
				t.Fatalf("первый коммит: %+v", base)
			}
			ready, err := e.svc.CreateSwarmBase(ctx, e.root, base.Files)
			e.must(err)
			if ready != (chat.SwarmReady{}) {
				t.Fatalf("после создания: %+v", ready)
			}
			if r, err := e.svc.ProposeSwarm(ctx, id, "задача"); err != nil || !slices.Equal(r.Dirty, []string{".env"}) {
				t.Fatalf("прогон: %+v, %v", r, err)
			}
		})
	}
}

// Мешает не git: создавать нечего, Needs пуст.
func TestSwarmReadyOtherReason(t *testing.T) {
	t.Parallel()
	e, _ := swmNew(t, chtNewStand(t, chtOK), false)
	git := swmGit(e)
	git("rm", "-q", "--cached", "go.mod")
	git("commit", "-qm", "x")
	if r := e.svc.SwarmReady(context.Background(), e.root); r.Needs != "" || !strings.Contains(r.Unavailable, "no toolchain") {
		t.Fatalf("%+v", r)
	}
}

// desktop-app «Чужой профиль в папке»: кнопка роя не делает чужой .fibe/profiles.yaml своим.
func TestSwarmBaseForeignProfile(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, _ := swmNew(t, chtNewStand(t, chtOK), false)
	e.write("go.mod", "module x\n")
	e.load = func(repo string) (*config.Config, error) {
		cfg, err := e.config(repo)
		cfg.RepoDir, cfg.RepoExec = repo, []string{"profiles.local.base_url"}
		return cfg, err
	}
	e.restart()
	if r := e.svc.SwarmReady(ctx, e.root); r.Needs != "" || !strings.Contains(r.Unavailable, "profiles.local.base_url") {
		t.Fatalf("рой: %+v", r)
	}
	if _, err := e.svc.CreateSwarmBase(ctx, e.root, []string{"go.mod"}); err == nil || !strings.Contains(err.Error(), "profiles.local.base_url") {
		t.Fatalf("создание: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(e.root, ".git")); err == nil {
		t.Fatal("репозиторий создан")
	}
}

// Репозиторий с коммитами: закоммиченный профиль рой не выключает, как и прежде.
func TestSwarmReadyTrackedProfile(t *testing.T) {
	t.Parallel()
	e, _ := swmNew(t, chtNewStand(t, chtOK), false)
	git := swmGit(e)
	e.must(os.MkdirAll(filepath.Join(e.root, ".fibe"), 0o755))
	e.write(".fibe/profiles.yaml", "default_local: local\n")
	git("add", "-f", ".fibe/profiles.yaml")
	git("commit", "-qm", "profile")
	e.load = func(repo string) (*config.Config, error) {
		cfg, err := e.config(repo)
		cfg.RepoDir, cfg.RepoExec = repo, []string{"toolchain.setup"}
		return cfg, err
	}
	e.restart()
	if r := e.svc.SwarmReady(context.Background(), e.root); r != (chat.SwarmReady{}) {
		t.Fatalf("рой: %+v", r)
	}
}

// desktop-app «Проект без программы git», «Правка без git», «Git поставлен».
func TestChatWithoutGitProgram(t *testing.T) {
	ctx := context.Background()
	st := chtNewStand(t, chtSteps(
		chtCalls(chtCall("r1", "read_file", `{"path":"a.txt"}`), chtCall("w1", "write_file", `{"path":"a.txt","content":"new"}`)), chtText("нельзя"),
		chtCalls(chtCall("w2", "write_file", `{"path":"a.txt","content":"new"}`)), chtText("готово")))
	e, _ := swmNew(t, st, false)
	e.write("a.txt", "прежнее")
	path := os.Getenv("PATH")
	t.Setenv("PATH", t.TempDir())
	id := e.create()
	if r := e.svc.SwarmReady(ctx, e.root); r.Needs != chat.NeedGit || !strings.Contains(r.Unavailable, "not installed") {
		t.Fatalf("рой: %+v", r)
	}
	e.send(id, "поправь")
	if got := e.ended(id, 1); got.State != history.TurnDone {
		t.Fatalf("ход: %+v", got)
	}
	chtContains(t, "ответы инструментов", st.all()[1].last(), "прежнее", "git is not installed")
	if got := e.read("a.txt"); got != "прежнее" {
		t.Fatalf("файл изменён: %q", got)
	}
	if c, err := e.svc.WorkingChanges(ctx, e.root); err != nil || c.Unavailable != "git is not installed" {
		t.Fatalf("изменения: %+v, %v", c, err)
	}
	t.Setenv("PATH", path)
	e.send(id, "ещё раз")
	e.ended(id, 2)
	if got := e.read("a.txt"); got != "new" {
		t.Fatalf("после установки git: %q", got)
	}
	if _, err := os.Lstat(filepath.Join(e.root, ".git")); err == nil {
		t.Fatal("правка создала репозиторий")
	}
}
