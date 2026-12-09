package sandbox

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/proc"
)

// add-sandbox, правки по ревью 334a16e: заражённая рабочая копия уводится
// в карантин целиком, выборочного удаления нет (design §13).

var errSqCommand = errors.New("exit status 1")

// sqGone проверяет, что каталога по прежнему пути больше нет.
func sqGone(t *testing.T, dir string) {
	t.Helper()
	if _, err := os.Lstat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("заражённая рабочая копия осталась на прежнем пути %s (lstat: %v)", dir, err)
	}
}

// sqWorkdir создаёт каталог команды внутри временного: карантин — сосед
// каталога, и он удалится вместе с временным каталогом теста.
func sqWorkdir(t *testing.T) string {
	t.Helper()
	w := filepath.Join(t.TempDir(), "wt")
	if err := os.Mkdir(w, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		// Противник мог оставить каталоги без прав: вернуть их, чтобы тест убрал за собой.
		_ = filepath.WalkDir(filepath.Dir(w), func(p string, d os.DirEntry, err error) error {
			if d != nil && d.IsDir() {
				_ = os.Chmod(p, 0o755)
			}
			return nil
		})
	})
	return w
}

func sqRun(t *testing.T, w string, run func(ctx context.Context) (proc.Result, error)) (proc.Result, error, *sbxStub) {
	t.Helper()
	stub := &sbxStub{run: func(ctx context.Context, _ []string) (proc.Result, error) { return run(ctx) }}
	c := sbxNew(t, sbxOptions(stub))
	res, err := c.Run(context.Background(), w, "sh", "-c", "go test ./...")
	return res, err, stub
}

func TestSqNewGitEntryTaintsAndQuarantines(t *testing.T) {
	w := sqWorkdir(t)
	sfxWrite(t, filepath.Join(w, ".git"), "gitdir: /где-то\n")
	res, err, _ := sqRun(t, w, func(context.Context) (proc.Result, error) {
		sfxWrite(t, filepath.Join(w, "x", ".git", "config"), "[core]\n\tfsmonitor = touch /tmp/pwned\n")
		sfxWrite(t, filepath.Join(w, "x", "a.txt"), "payload")
		return proc.Result{ExitCode: 1, Stdout: []byte("FAIL\n")}, errSqCommand
	})
	if !errors.Is(err, ErrTainted) {
		t.Fatalf("нужна ошибка заражения: %v", err)
	}
	if !errors.Is(err, errSqCommand) {
		t.Fatalf("ошибка команды потеряна: %v", err)
	}
	if errors.Is(err, ErrRuntime) {
		t.Fatalf("заражение — не сбой рантайма: %v", err)
	}
	if res.ExitCode != 1 || string(res.Stdout) != "FAIL\n" {
		t.Fatalf("результат команды изменён: %+v", res)
	}
	sqGone(t, w)
}

func TestSqNewRootGitTaints(t *testing.T) {
	w := sqWorkdir(t)
	_, err, _ := sqRun(t, w, func(context.Context) (proc.Result, error) {
		sfxWrite(t, filepath.Join(w, ".git", "config"), "[core]\n")
		return proc.Result{}, nil
	})
	if !errors.Is(err, ErrTainted) {
		t.Fatalf("корневая запись .git, созданная командой, — заражение: %v", err)
	}
	sqGone(t, w)
}

func TestSqUpperCaseGitTaints(t *testing.T) {
	w := sqWorkdir(t)
	_, err, _ := sqRun(t, w, func(context.Context) (proc.Result, error) {
		sfxWrite(t, filepath.Join(w, "y", ".Git"), "gitdir: /evil\n")
		return proc.Result{}, nil
	})
	if !errors.Is(err, ErrTainted) {
		t.Fatalf("запись .git в другом регистре — заражение: %v", err)
	}
	sqGone(t, w)
}

func TestSqSymlinkGitTaintsTargetIntact(t *testing.T) {
	w := sqWorkdir(t)
	outside := t.TempDir()
	sfxWrite(t, filepath.Join(outside, "config"), "[core]\n")
	_, err, _ := sqRun(t, w, func(context.Context) (proc.Result, error) {
		if mkErr := os.MkdirAll(filepath.Join(w, "x"), 0o755); mkErr != nil {
			t.Error(mkErr)
		}
		if lnErr := os.Symlink(outside, filepath.Join(w, "x", ".git")); lnErr != nil {
			t.Error(lnErr)
		}
		return proc.Result{}, nil
	})
	if !errors.Is(err, ErrTainted) {
		t.Fatalf("ссылка .git, созданная командой, — заражение: %v", err)
	}
	sqGone(t, w)
	if !sfxExists(filepath.Join(outside, "config")) {
		t.Fatal("карантин не должен трогать цель ссылки")
	}
}

func TestSqSwappedDirTaints(t *testing.T) {
	w := sqWorkdir(t)
	sfxWrite(t, filepath.Join(w, "sub", ".git", "config"), "[core]\n")
	_, err, _ := sqRun(t, w, func(context.Context) (proc.Result, error) {
		if mvErr := os.Rename(filepath.Join(w, "sub"), filepath.Join(w, "old")); mvErr != nil {
			t.Error(mvErr)
		}
		sfxWrite(t, filepath.Join(w, "sub", ".git", "config"), "[core]\n\tfsmonitor = touch /tmp/pwned\n")
		return proc.Result{}, nil
	})
	if !errors.Is(err, ErrTainted) {
		t.Fatalf("новая запись на прежнем пути — заражение (сравнение по файлу, не по пути): %v", err)
	}
	sqGone(t, w)
}

// Прежняя запись спрятана внутрь новой: на прежнем пути sub/.git лежит новый
// каталог, а обход внутрь записей .git не заходит. Сравнение по пути сочло бы
// новую запись прежней.
func TestSqOldEntryHiddenInsideNewOneTaints(t *testing.T) {
	w := sqWorkdir(t)
	sfxWrite(t, filepath.Join(w, "sub", ".git", "config"), "[core]\n")
	_, err, _ := sqRun(t, w, func(context.Context) (proc.Result, error) {
		if mvErr := os.Rename(filepath.Join(w, "sub"), filepath.Join(w, "old")); mvErr != nil {
			t.Error(mvErr)
		}
		sfxWrite(t, filepath.Join(w, "sub", ".git", "config"), "[core]\n\tfsmonitor = touch /tmp/pwned\n")
		if mvErr := os.Rename(filepath.Join(w, "old"), filepath.Join(w, "sub", ".git", "old")); mvErr != nil {
			t.Error(mvErr)
		}
		return proc.Result{}, nil
	})
	if !errors.Is(err, ErrTainted) {
		t.Fatalf("новая запись на прежнем пути — заражение, даже если прежняя не видна обходу: %v", err)
	}
	sqGone(t, w)
}

// Прежняя запись переехала вместе с каталогом, новых нет — каталог чист.
func TestSqMovedOldEntryIsNotTaint(t *testing.T) {
	w := sqWorkdir(t)
	sfxWrite(t, filepath.Join(w, "sub", ".git", "config"), "[core]\n")
	_, err, _ := sqRun(t, w, func(context.Context) (proc.Result, error) {
		if mvErr := os.Rename(filepath.Join(w, "sub"), filepath.Join(w, "moved")); mvErr != nil {
			t.Error(mvErr)
		}
		return proc.Result{}, nil
	})
	if err != nil {
		t.Fatalf("переезд прежней записи — не заражение: %v", err)
	}
	if !sfxExists(filepath.Join(w, "moved", ".git", "config")) {
		t.Fatal("рабочая копия или прежняя запись пропали после чистой команды")
	}
}

// Обход ревью 334a16e №1: новая запись без права записи — выборочное удаление
// её не брало; карантину права внутри каталога безразличны.
func TestSqReadOnlyNewEntryStillQuarantined(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("суперпользователю права не мешают")
	}
	w := sqWorkdir(t)
	_, err, _ := sqRun(t, w, func(context.Context) (proc.Result, error) {
		sfxWrite(t, filepath.Join(w, "sub", ".git", "config"), "[core]\n")
		if chErr := os.Chmod(filepath.Join(w, "sub", ".git"), 0o555); chErr != nil {
			t.Error(chErr)
		}
		return proc.Result{ExitCode: 1}, errSqCommand
	})
	if !errors.Is(err, ErrTainted) {
		t.Fatalf("нужна ошибка заражения: %v", err)
	}
	sqGone(t, w)
}

func TestSqUnreadableDirAfterRunTaints(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("суперпользователь читает любой каталог")
	}
	w := sqWorkdir(t)
	_, err, _ := sqRun(t, w, func(context.Context) (proc.Result, error) {
		sfxWrite(t, filepath.Join(w, "locked", "sub", ".git", "config"), "[core]\n")
		if chErr := os.Chmod(filepath.Join(w, "locked"), 0o000); chErr != nil {
			t.Error(chErr)
		}
		return proc.Result{}, nil
	})
	if !errors.Is(err, ErrTainted) {
		t.Fatalf("каталог, который нельзя обойти после команды, — заражение: %v", err)
	}
	sqGone(t, w)
}

// Обход ревью 334a16e №2: дерево глубже предела длины пути прерывало обход,
// и неглубокая запись оставалась на месте.
func TestSqDeepTreeDoesNotHideEntry(t *testing.T) {
	w := sqWorkdir(t)
	_, err, _ := sqRun(t, w, func(context.Context) (proc.Result, error) {
		sfxWrite(t, filepath.Join(w, "sub", ".git", "config"), "[core]\n")
		root, rErr := os.OpenRoot(w)
		if rErr != nil {
			t.Error(rErr)
			return proc.Result{}, nil
		}
		defer root.Close()
		// 30 уровней по 200 символов — длиннее PATH_MAX и на macOS (1024), и на Linux (4096).
		name := "a" + strings.Repeat("d", 199)
		cur := root
		for i := 0; i < 30; i++ {
			if mkErr := cur.Mkdir(name, 0o755); mkErr != nil {
				t.Errorf("уровень %d: %v", i, mkErr)
				break
			}
			next, oErr := cur.OpenRoot(name)
			if oErr != nil {
				t.Errorf("уровень %d: %v", i, oErr)
				break
			}
			if cur != root {
				cur.Close()
			}
			cur = next
		}
		if cur != root {
			cur.Close()
		}
		return proc.Result{}, nil
	})
	if !errors.Is(err, ErrTainted) {
		t.Fatalf("глубокое дерево не должно скрывать запись .git: %v", err)
	}
	sqGone(t, w)
}

func TestSqCancelAndTaint(t *testing.T) {
	w := sqWorkdir(t)
	ctx, cancel := context.WithCancel(context.Background())
	stub := &sbxStub{run: func(ctx context.Context, _ []string) (proc.Result, error) {
		sfxWrite(t, filepath.Join(w, "x", ".git", "config"), "[core]\n")
		cancel()
		<-ctx.Done()
		return proc.Result{ExitCode: -1}, ctx.Err()
	}}
	c := sbxNew(t, sbxOptions(stub))
	_, err := c.Run(ctx, w, "sh", "-c", "sleep 60")
	if !errors.Is(err, context.Canceled) || !errors.Is(err, ErrTainted) {
		t.Fatalf("ошибка должна быть и отменой, и заражением: %v", err)
	}
	sqGone(t, w)
	sbxRemoval(t, stub.snapshot())
}

func TestSqCleanCommandKeepsDirAndResult(t *testing.T) {
	w := sqWorkdir(t)
	sfxWrite(t, filepath.Join(w, ".git"), "gitdir: /где-то\n")
	sfxWrite(t, filepath.Join(w, "sub", ".git", "config"), "[core]\n")
	res, err, _ := sqRun(t, w, func(context.Context) (proc.Result, error) {
		sfxWrite(t, filepath.Join(w, "out", "a.txt"), "x")
		// Запись, убранная до конца команды, заражением не считается.
		sfxWrite(t, filepath.Join(w, "tmp", ".git", "config"), "[core]\n")
		if rmErr := os.RemoveAll(filepath.Join(w, "tmp")); rmErr != nil {
			t.Error(rmErr)
		}
		return proc.Result{ExitCode: 1, Stdout: []byte("FAIL\n")}, errSqCommand
	})
	if err != errSqCommand {
		t.Fatalf("ошибка чистой команды изменена: %v", err)
	}
	if res.ExitCode != 1 || string(res.Stdout) != "FAIL\n" {
		t.Fatalf("результат чистой команды изменён: %+v", res)
	}
	for _, p := range []string{".git", "sub/.git/config", "out/a.txt"} {
		if !sfxExists(filepath.Join(w, filepath.FromSlash(p))) {
			t.Fatalf("после чистой команды пропал %s", p)
		}
	}
	entries, rdErr := os.ReadDir(filepath.Dir(w))
	if rdErr != nil || len(entries) != 1 {
		t.Fatalf("после чистой команды рядом не должно быть карантина: %v (%v)", entries, rdErr)
	}
}
