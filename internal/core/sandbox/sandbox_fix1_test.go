package sandbox

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/proc"
)

// add-sandbox, правки по ревью 8d536ab: git-метаданные каталога команды (design §13),
// переменные прокси и результат команды у срока (design §2, §3).

func sfxWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func sfxExists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// sfxRunCall возвращает аргументы единственного вызова "run".
func sfxRunCall(t *testing.T, stub *sbxStub) []string {
	t.Helper()
	var found [][]string
	for _, c := range stub.snapshot() {
		if len(c.args) > 0 && c.args[0] == "run" {
			found = append(found, c.args)
		}
	}
	if len(found) != 1 {
		t.Fatalf("ожидался один вызов run, получено %d", len(found))
	}
	return found[0]
}

func TestSfxRootGitIsReadOnlyVolume(t *testing.T) {
	w := t.TempDir()
	sfxWrite(t, filepath.Join(w, ".git"), "gitdir: /где-то/.git/worktrees/c1\n")
	stub := &sbxStub{}
	c := sbxNew(t, sbxOptions(stub))
	if _, err := c.Run(context.Background(), w, "sh", "-c", "go test ./..."); err != nil {
		t.Fatalf("Run: %v", err)
	}
	vols := sbxValues(sfxRunCall(t, stub), "-v")
	rw := slices.Index(vols, w+":"+w)
	ro := slices.Index(vols, filepath.Join(w, ".git")+":"+filepath.Join(w, ".git")+":ro")
	if rw < 0 || ro < 0 || ro < rw {
		t.Fatalf("том .git только на чтение должен идти после тома рабочей копии: %v", vols)
	}
	if !sfxExists(filepath.Join(w, ".git")) {
		t.Fatal("прежняя запись .git удалена")
	}
}

func TestSfxNestedGitIsReadOnlyVolumeAndKept(t *testing.T) {
	w := t.TempDir()
	sfxWrite(t, filepath.Join(w, ".git", "config"), "[core]\n")
	sfxWrite(t, filepath.Join(w, "sub", ".git", "config"), "[core]\n")
	stub := &sbxStub{}
	c := sbxNew(t, sbxOptions(stub))
	if _, err := c.Run(context.Background(), w, "true"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	vols := sbxValues(sfxRunCall(t, stub), "-v")
	nested := filepath.Join(w, "sub", ".git")
	if !slices.Contains(vols, nested+":"+nested+":ro") {
		t.Fatalf("нет тома вложенной записи .git: %v", vols)
	}
	if !sfxExists(filepath.Join(nested, "config")) || !sfxExists(filepath.Join(w, ".git", "config")) {
		t.Fatal("прежние записи .git не должны удаляться")
	}
}

func TestSfxNoGitNoExtraVolumes(t *testing.T) {
	w := t.TempDir()
	sfxWrite(t, filepath.Join(w, "a", "b.txt"), "x")
	stub := &sbxStub{}
	c := sbxNew(t, sbxOptions(stub))
	if _, err := c.Run(context.Background(), w, "true"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	vols := sbxValues(sfxRunCall(t, stub), "-v")
	slices.Sort(vols)
	want := []string{"/b:/gocache", "/m:/go/pkg/mod:ro", w + ":" + w}
	slices.Sort(want)
	if !slices.Equal(vols, want) {
		t.Fatalf("тома: %v, нужны %v", vols, want)
	}
}

func TestSfxGitCreatedByCommandIsRemoved(t *testing.T) {
	w := t.TempDir()
	sfxWrite(t, filepath.Join(w, ".git"), "gitdir: /где-то\n")
	stub := &sbxStub{run: func(context.Context, []string) (proc.Result, error) {
		sfxWrite(t, filepath.Join(w, "x", ".git", "config"), "[core]\n\tfsmonitor = touch /tmp/pwned\n")
		sfxWrite(t, filepath.Join(w, "x", "a.txt"), "payload")
		return proc.Result{ExitCode: 1, Stdout: []byte("FAIL\n")}, errors.New("exit status 1")
	}}
	c := sbxNew(t, sbxOptions(stub))
	res, err := c.Run(context.Background(), w, "sh", "-c", "go test ./...")
	if err == nil || err.Error() != "exit status 1" || res.ExitCode != 1 || string(res.Stdout) != "FAIL\n" {
		t.Fatalf("результат команды изменён: %+v, err=%v", res, err)
	}
	if sfxExists(filepath.Join(w, "x", ".git")) {
		t.Fatal("запись .git, созданная командой, не удалена")
	}
	if !sfxExists(filepath.Join(w, "x", "a.txt")) {
		t.Fatal("остальные файлы каталога должны остаться")
	}
	if !sfxExists(filepath.Join(w, ".git")) {
		t.Fatal("прежняя корневая запись .git удалена")
	}
}

func TestSfxRootGitCreatedByCommandIsRemoved(t *testing.T) {
	w := t.TempDir()
	stub := &sbxStub{run: func(context.Context, []string) (proc.Result, error) {
		sfxWrite(t, filepath.Join(w, ".git", "config"), "[core]\n")
		return proc.Result{}, nil
	}}
	c := sbxNew(t, sbxOptions(stub))
	if _, err := c.Run(context.Background(), w, "true"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if sfxExists(filepath.Join(w, ".git")) {
		t.Fatal("корневая запись .git, созданная командой, не удалена")
	}
}

func TestSfxUpperCaseGitIsRemoved(t *testing.T) {
	w := t.TempDir()
	stub := &sbxStub{run: func(context.Context, []string) (proc.Result, error) {
		sfxWrite(t, filepath.Join(w, "x", ".GIT", "config"), "[core]\n")
		sfxWrite(t, filepath.Join(w, "y", ".Git"), "gitdir: /evil\n")
		return proc.Result{}, nil
	}}
	c := sbxNew(t, sbxOptions(stub))
	if _, err := c.Run(context.Background(), w, "true"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if sfxExists(filepath.Join(w, "x", ".GIT")) || sfxExists(filepath.Join(w, "y", ".Git")) {
		t.Fatal("запись .git в другом регистре не удалена")
	}
}

func TestSfxSymlinkGitCreatedByCommandIsRemoved(t *testing.T) {
	w := t.TempDir()
	outside := t.TempDir()
	sfxWrite(t, filepath.Join(outside, "config"), "[core]\n")
	stub := &sbxStub{run: func(context.Context, []string) (proc.Result, error) {
		if err := os.MkdirAll(filepath.Join(w, "x"), 0o755); err != nil {
			t.Error(err)
		}
		if err := os.Symlink(outside, filepath.Join(w, "x", ".git")); err != nil {
			t.Error(err)
		}
		return proc.Result{}, nil
	}}
	c := sbxNew(t, sbxOptions(stub))
	if _, err := c.Run(context.Background(), w, "true"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if sfxExists(filepath.Join(w, "x", ".git")) {
		t.Fatal("ссылка .git, созданная командой, не удалена")
	}
	if !sfxExists(filepath.Join(outside, "config")) {
		t.Fatal("удалена цель ссылки, а не сама ссылка")
	}
}

func TestSfxSwappedDirKeepsOldGitRemovesNew(t *testing.T) {
	w := t.TempDir()
	sfxWrite(t, filepath.Join(w, "sub", ".git", "config"), "[core]\n\t; прежний\n")
	stub := &sbxStub{run: func(context.Context, []string) (proc.Result, error) {
		if err := os.Rename(filepath.Join(w, "sub"), filepath.Join(w, "old")); err != nil {
			t.Error(err)
		}
		sfxWrite(t, filepath.Join(w, "sub", ".git", "config"), "[core]\n\tfsmonitor = touch /tmp/pwned\n")
		return proc.Result{}, nil
	}}
	c := sbxNew(t, sbxOptions(stub))
	if _, err := c.Run(context.Background(), w, "true"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if sfxExists(filepath.Join(w, "sub", ".git")) {
		t.Fatal("новая запись на прежнем пути не удалена")
	}
	data, err := os.ReadFile(filepath.Join(w, "old", ".git", "config"))
	if err != nil || !strings.Contains(string(data), "прежний") {
		t.Fatalf("прежняя запись, переехавшая вместе с каталогом, должна остаться: %v", err)
	}
}

func TestSfxSymlinkGitIsErrorBeforeRuntime(t *testing.T) {
	w := t.TempDir()
	if err := os.Symlink(t.TempDir(), filepath.Join(w, ".git")); err != nil {
		t.Fatal(err)
	}
	stub := &sbxStub{}
	c := sbxNew(t, sbxOptions(stub))
	_, err := c.Run(context.Background(), w, "true")
	if err == nil || !strings.Contains(err.Error(), ".git") {
		t.Fatalf("запись .git — ссылка: нужна ошибка, называющая её: %v", err)
	}
	if errors.Is(err, ErrRuntime) {
		t.Fatalf("это не сбой рантайма: %v", err)
	}
	if n := len(stub.snapshot()); n != 0 {
		t.Fatalf("рантайм вызван %d раз", n)
	}
}

func TestSfxUnreadableDirIsErrorBeforeRuntime(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("суперпользователь читает любой каталог")
	}
	w := t.TempDir()
	locked := filepath.Join(w, "locked")
	sfxWrite(t, filepath.Join(locked, ".git", "config"), "[core]\n")
	if err := os.Chmod(locked, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })
	stub := &sbxStub{}
	c := sbxNew(t, sbxOptions(stub))
	if _, err := c.Run(context.Background(), w, "true"); err == nil {
		t.Fatal("нечитаемый каталог до запуска — ошибка: запись внутри него нельзя защитить")
	}
	if n := len(stub.snapshot()); n != 0 {
		t.Fatalf("рантайм вызван %d раз", n)
	}
}

func TestSfxCancelStillRemovesCreatedGit(t *testing.T) {
	w := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	stub := &sbxStub{run: func(ctx context.Context, _ []string) (proc.Result, error) {
		sfxWrite(t, filepath.Join(w, "x", ".git", "config"), "[core]\n")
		cancel()
		<-ctx.Done()
		return proc.Result{ExitCode: -1}, ctx.Err()
	}}
	c := sbxNew(t, sbxOptions(stub))
	_, err := c.Run(ctx, w, "sh", "-c", "sleep 60")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ошибка отмены: %v", err)
	}
	if sfxExists(filepath.Join(w, "x", ".git")) {
		t.Fatal("после отмены запись .git, созданная командой, не удалена")
	}
	sbxRemoval(t, stub.snapshot())
}

func TestSfxProxyVariablesAreBlank(t *testing.T) {
	stub := &sbxStub{}
	c := sbxNew(t, sbxOptions(stub))
	if _, err := c.Run(context.Background(), "/r/wt/c1", "true"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	args := sfxRunCall(t, stub)
	env := sbxValues(args, "-e")
	for _, name := range []string{"HTTP_PROXY", "HTTPS_PROXY", "FTP_PROXY", "NO_PROXY", "ALL_PROXY"} {
		for _, n := range []string{name, strings.ToLower(name)} {
			if !slices.Contains(env, n+"=") {
				t.Errorf("нет пустой переменной %s: %v", n, env)
			}
		}
	}
	if slices.Contains(args, "--http-proxy=false") {
		t.Errorf("--http-proxy — флаг podman, docker его не знает: %v", args)
	}
}

func TestSfxPodmanDisablesHTTPProxy(t *testing.T) {
	stub := &sbxStub{}
	opts := sbxOptions(stub)
	opts.Runtime = "podman"
	c := sbxNew(t, opts)
	if _, err := c.Run(context.Background(), "/r/wt/c1", "true"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	args := sfxRunCall(t, stub)
	i := slices.Index(args, "--http-proxy=false")
	if i < 0 || i > slices.Index(args, "golang:1.27") {
		t.Fatalf("podman должен получить --http-proxy=false до имени образа: %v", args)
	}
}

// Сценарий «Завершение одновременно со сроком»: команда завершилась сама с кодом 0,
// но к возврату срок уже истёк — результат и nil-ошибка возвращаются без изменений.
func TestSfxExitAtDeadlineKeepsResult(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	stub := &sbxStub{run: func(ctx context.Context, _ []string) (proc.Result, error) {
		<-ctx.Done()
		return proc.Result{ExitCode: 0, Stdout: []byte("ok\n")}, nil
	}}
	c := sbxNew(t, sbxOptions(stub))
	res, err := c.Run(ctx, "/w", "sh", "-c", "go test ./...")
	if err != nil {
		t.Fatalf("штатный результат подменён ошибкой: %v", err)
	}
	if res.ExitCode != 0 || res.TimedOut || string(res.Stdout) != "ok\n" {
		t.Fatalf("результат команды изменён: %+v", res)
	}
}
