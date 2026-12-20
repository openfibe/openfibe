package chat_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/chat"
	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/snapshot"
)

// rtnGit — git над теневыми репозиториями окружения; строки вывода всех.
func rtnGit(e *chtEnv, args ...string) (lines []string, failed bool) {
	e.t.Helper()
	dirs, _ := filepath.Glob(filepath.Join(filepath.Dir(e.db), "snapshots", "*.git"))
	for _, dir := range dirs {
		cmd := exec.Command("git", args...)
		cmd.Env = append(os.Environ(), "GIT_DIR="+dir)
		out, err := cmd.Output()
		if err != nil {
			failed = true
		}
		lines = append(lines, strings.Fields(string(out))...)
	}
	return lines, failed
}

func rtnRefs(e *chtEnv) []string {
	refs, _ := rtnGit(e, "for-each-ref", "--format=%(refname)", "refs/fibe/")
	return refs
}

func rtnHasPrefix(refs []string, id string) bool {
	for _, r := range refs {
		if strings.HasPrefix(r, "refs/fibe/"+id+"/") {
			return true
		}
	}
	return false
}

// rtnBefore — снимок перед первым действием диалога.
func rtnBefore(e *chtEnv, id string) string {
	e.t.Helper()
	acts, err := e.store.Actions(context.Background(), id, 0)
	if err != nil || len(acts) == 0 {
		e.t.Fatalf("действия: %+v %v", acts, err)
	}
	return acts[0].Before
}

func rtnObject(e *chtEnv, tree string) bool {
	_, failed := rtnGit(e, "cat-file", "-e", tree)
	return !failed
}

// Сценарий «Старый диалог»: снимки по сроку убраны, диалог читается, откат файлов
// недоступен с причиной; снимки свежего диалога того же проекта на месте.
func TestSnapshotsExpire(t *testing.T) {
	t.Parallel()
	e, _ := rvtEnv(t,
		chtCalls(chtCall("w1", "write_file", `{"path":"a.go","content":"a1"}`)), chtText("старый"),
		chtCalls(chtCall("w2", "write_file", `{"path":"b.go","content":"b1"}`)), chtText("свежий"),
	)
	ctx := context.Background()
	e.clock = func() time.Time { return time.Now().Add(-chat.SnapshotRetention - time.Hour) }
	e.restart()
	old := e.create()
	rvtTurn(e, old, 1, "давно", 0)
	oldBefore := rtnBefore(e, old)
	e.clock = func() time.Time { return time.Now().Add(-chat.SnapshotRetention + time.Hour) }
	e.restart()
	fresh := e.create()
	rvtTurn(e, fresh, 1, "почти месяц", 0)
	freshBefore := rtnBefore(e, fresh)
	e.clock = nil
	e.restart()
	e.must(e.svc.Cleanup(ctx))
	if refs := rtnRefs(e); rtnHasPrefix(refs, old) || !rtnHasPrefix(refs, fresh) {
		t.Errorf("ссылки: %v", refs)
	}
	if rtnObject(e, oldBefore) || !rtnObject(e, freshBefore) {
		t.Errorf("объекты: старый %v, свежий %v", rtnObject(e, oldBefore), rtnObject(e, freshBefore))
	}
	msg := rvtUser(e, old, 0)
	if st := e.open(old); len(st.Messages) != 4 {
		t.Errorf("старый диалог: %d сообщений", len(st.Messages))
	}
	pre, err := e.svc.PreviewRevert(ctx, old, msg)
	if err != nil || !strings.Contains(pre.Unavailable, "30 days") || len(pre.Files) != 0 {
		t.Errorf("превью старого: %+v %v", pre, err)
	}
	if _, err := e.svc.Revert(ctx, old, msg, history.RevertFiles, nil, nil); err == nil || !strings.Contains(err.Error(), "30 days") {
		t.Errorf("откат файлов старого: %v", err)
	}
	if _, err := e.svc.Revert(ctx, old, msg, history.RevertDialog, nil, nil); err != nil {
		t.Errorf("откат диалога старого: %v", err)
	}
	pre, err = e.svc.PreviewRevert(ctx, fresh, rvtUser(e, fresh, 0))
	if err != nil || pre.Unavailable != "" || !maps(rvtFiles(pre.Files), map[string]snapshot.PathState{"b.go": snapshot.Clean}) {
		t.Errorf("превью свежего: %+v %v", pre, err)
	}
	// Откат продлевает срок: старый диалог больше не истёк, повторная уборка ничего не ломает.
	e.must(e.svc.Cleanup(ctx))
	if x := e.open(old).Session; time.Since(x.UpdatedAt) > time.Hour {
		t.Errorf("откат не обновил время диалога: %v", x.UpdatedAt)
	}
}

// Удаление диалога убирает его снимки и не трогает снимки другого диалога.
func TestDeleteRemovesSnapshots(t *testing.T) {
	t.Parallel()
	e, a := rvtEnv(t,
		chtCalls(chtCall("w1", "write_file", `{"path":"a.go","content":"a1"}`)), chtText("1"),
		chtCalls(chtCall("w2", "write_file", `{"path":"b.go","content":"b1"}`)), chtText("2"),
	)
	ctx := context.Background()
	rvtTurn(e, a, 1, "раз", 0)
	b := e.create()
	rvtTurn(e, b, 1, "два", 0)
	before := rtnBefore(e, a)
	e.must(e.svc.Delete(ctx, a))
	if refs := rtnRefs(e); rtnHasPrefix(refs, a) || !rtnHasPrefix(refs, b) {
		t.Errorf("ссылки: %v", refs)
	}
	if rtnObject(e, before) {
		t.Error("объекты удалённого диалога остались")
	}
	pre, err := e.svc.PreviewRevert(ctx, b, rvtUser(e, b, 0))
	if err != nil || !maps(rvtFiles(pre.Files), map[string]snapshot.PathState{"b.go": snapshot.Clean}) {
		t.Errorf("превью другого: %+v %v", pre, err)
	}
}

// Уборка находит снимки проекта, которого уже нет.
func TestCleanupProjectGone(t *testing.T) {
	t.Parallel()
	e := chtNew(t, chtNewStand(t, chtSteps(chtCalls(chtCall("w1", "write_file", `{"path":"c.go","content":"c1"}`)), chtText("ок"))), nil)
	ctx := context.Background()
	gone := filepath.Join(t.TempDir(), "proj")
	e.must(os.Mkdir(gone, 0o755))
	e.clock = func() time.Time { return time.Now().Add(-chat.SnapshotRetention - time.Hour) }
	e.restart()
	x, err := e.svc.Create(ctx, gone)
	if err != nil {
		t.Fatal(err)
	}
	rvtTurn(e, x.ID, 1, "давно", 0)
	if refs := rtnRefs(e); !rtnHasPrefix(refs, x.ID) {
		t.Fatalf("ссылок нет: %v", refs)
	}
	e.must(os.RemoveAll(gone))
	e.clock = nil
	e.restart()
	e.must(e.svc.Cleanup(ctx))
	if refs := rtnRefs(e); rtnHasPrefix(refs, x.ID) {
		t.Errorf("ссылки остались: %v", refs)
	}
	if _, err := os.Stat(gone); !os.IsNotExist(err) {
		t.Errorf("проект появился снова: %v", err)
	}
	if st := e.open(x.ID); len(st.Messages) != 4 {
		t.Errorf("диалог: %d сообщений", len(st.Messages))
	}
	// Убирать нечего — git gc не запускается: лишний объект остаётся.
	dirs, _ := filepath.Glob(filepath.Join(filepath.Dir(e.db), "snapshots", "*.git"))
	cmd := exec.Command("git", "hash-object", "-w", "--stdin")
	cmd.Env = append(os.Environ(), "GIT_DIR="+dirs[0])
	cmd.Stdin = strings.NewReader("лишний")
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	e.must(e.svc.Cleanup(ctx))
	if !rtnObject(e, strings.TrimSpace(string(out))) {
		t.Error("повторная уборка запустила gc")
	}
}

// Удаление диалога без снимков не создаёт теневого репозитория.
func TestDeleteWithoutSnapshots(t *testing.T) {
	t.Parallel()
	e, id := rvtEnv(t, chtText("ок"))
	rvtTurn(e, id, 1, "раз", 0)
	e.must(e.svc.Delete(context.Background(), id))
	if dirs, _ := filepath.Glob(filepath.Join(filepath.Dir(e.db), "snapshots", "*.git")); len(dirs) != 0 {
		t.Errorf("создан теневой репозиторий: %v", dirs)
	}
}

// Превью ждёт замка рабочей копии: уборка снимков под тем же замком не удалит его деревья.
func TestPreviewWaitsForCopy(t *testing.T) {
	t.Parallel()
	e, a := rvtEnv(t,
		chtCalls(chtCall("w1", "write_file", `{"path":"a.go","content":"a1"}`)), chtText("1"),
		chtCalls(chtTerminal("t1", "touch started.txt && sleep 1 && touch done.txt")), chtText("2"),
	)
	ctx := context.Background()
	rvtTurn(e, a, 1, "раз", 0)
	b := e.create()
	e.send(b, "команда")
	p := e.card(b, 1)
	e.must(e.svc.Decide(ctx, b, p.ID, chat.Decision{Allow: true}))
	// После решения цикл берёт замок копии заново: превью — когда команда уже идёт.
	for start := time.Now(); ; time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(e.path("started.txt")); err == nil {
			break
		}
		if time.Since(start) > chtWait {
			t.Fatal("команда не началась")
		}
	}
	if _, err := e.svc.PreviewRevert(ctx, a, rvtUser(e, a, 0)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(e.path("done.txt")); err != nil {
		t.Errorf("превью не ждало команду другого диалога: %v", err)
	}
	e.ended(b, 1)
}

// Сбой уборки объектов не мешает удалению: ссылки убраны, ошибка названа.
func TestDeletePruneFails(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("root пишет в закрытый каталог")
	}
	e, a := rvtEnv(t, chtCalls(chtCall("w1", "write_file", `{"path":"a.go","content":"a1"}`)), chtText("1"))
	ctx := context.Background()
	rvtTurn(e, a, 1, "раз", 0)
	objects, _ := filepath.Glob(filepath.Join(filepath.Dir(e.db), "snapshots", "*.git", "objects"))
	if len(objects) != 1 {
		t.Fatalf("объекты: %v", objects)
	}
	var dirs []string
	e.must(filepath.WalkDir(objects[0], func(p string, d os.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			dirs = append(dirs, p)
		}
		return err
	}))
	for _, d := range dirs {
		e.must(os.Chmod(d, 0o555))
	}
	t.Cleanup(func() {
		for _, d := range dirs {
			_ = os.Chmod(d, 0o755)
		}
	})
	err := e.svc.Delete(ctx, a)
	if err == nil || !strings.Contains(err.Error(), "chat deleted") {
		t.Errorf("удаление: %v", err)
	}
	if _, err := e.store.Session(ctx, a); err == nil {
		t.Error("диалог остался")
	}
	if refs := rtnRefs(e); rtnHasPrefix(refs, a) {
		t.Errorf("ссылки: %v", refs)
	}
}

// Диалог, оживший, пока уборка ждала замка рабочей копии, своих снимков не теряет.
// Порядок держат сигналы, а не время: команда занимает замок, пока тест её не отпустит.
func TestCleanupSkipsRevived(t *testing.T) {
	t.Parallel()
	signals := t.TempDir()
	started, release := filepath.Join(signals, "started"), filepath.Join(signals, "release")
	e, _ := rvtEnv(t,
		chtCalls(chtCall("w1", "write_file", `{"path":"a.go","content":"a1"}`)), chtText("старый"),
		chtCalls(chtTerminal("t1", fmt.Sprintf("touch '%s' && until [ -e '%s' ]; do sleep 0.02; done && touch done.txt", started, release))), chtText("команда"),
	)
	ctx := context.Background()
	e.clock = func() time.Time { return time.Now().Add(-chat.SnapshotRetention - time.Hour) }
	e.restart()
	old := e.create()
	rvtTurn(e, old, 1, "давно", 0)
	e.clock = nil
	// Срок хранения уборка читает сразу после списка диалогов.
	var cleaning atomic.Bool
	listed := make(chan struct{}, 1)
	e.options = func(o *chat.Options) {
		o.App = func() (config.AppSettings, error) {
			if cleaning.Load() {
				select {
				case listed <- struct{}{}:
				default:
				}
			}
			return config.AppSettings{}, nil
		}
	}
	e.restart()
	busy := e.create()
	e.send(busy, "команда")
	p := e.card(busy, 1)
	e.must(e.svc.Decide(ctx, busy, p.ID, chat.Decision{Allow: true}))
	defer os.WriteFile(release, nil, 0o644) // при провале теста команда не остаётся ждать
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if _, err := os.Stat(started); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("команда не началась")
		}
	}
	cleaning.Store(true)
	done := make(chan error, 1)
	go func() { done <- e.svc.Cleanup(ctx) }()
	select {
	case <-listed:
	case err := <-done:
		t.Fatalf("уборка не дождалась замка: %v", err)
	}
	if _, err := e.svc.Revert(ctx, old, rvtUser(e, old, 0), history.RevertDialog, nil, nil); err != nil {
		t.Fatal(err)
	}
	e.must(os.WriteFile(release, nil, 0o644))
	e.must(<-done)
	if refs := rtnRefs(e); !rtnHasPrefix(refs, old) {
		t.Errorf("снимки ожившего диалога убраны: %v", refs)
	}
	e.ended(busy, 1)
}
