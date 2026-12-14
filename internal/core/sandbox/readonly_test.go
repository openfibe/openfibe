package sandbox

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/proc"
)

// Песочница команд диалога (chat-permissions): копия только на чтение,
// секреты закрыты пустыми, без сети, без обхода .git и карантина.

func roSetup(t *testing.T, stub *sbxStub) (*Container, string, []string) {
	t.Helper()
	opts := sbxOptions(stub)
	opts.BuildCache = filepath.Join(t.TempDir(), "sandbox", "gocache")
	c := sbxNew(t, opts)
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("KEY=1"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, ".ssh"), 0o700); err != nil {
		t.Fatal(err)
	}
	return c, dir, []string{filepath.Join(dir, ".env"), filepath.Join(dir, ".ssh")}
}

func TestReadOnlyArgs(t *testing.T) {
	var masks []string
	stub := &sbxStub{}
	c, dir, hide := roSetup(t, stub)
	stub.run = func(_ context.Context, args []string) (proc.Result, error) {
		for _, v := range sbxValues(args, "-v") {
			parts := strings.Split(v, ":")
			if len(parts) == 3 && slices.Contains(hide, parts[1]) {
				masks = append(masks, parts[0])
				fi, err := os.Stat(parts[0])
				if err != nil {
					t.Errorf("заглушка %s: %v", parts[0], err)
					continue
				}
				src, _ := os.Stat(parts[1])
				if fi.IsDir() != src.IsDir() || (!fi.IsDir() && fi.Size() != 0) {
					t.Errorf("заглушка %s не того вида или не пуста", parts[0])
				}
				if parts[2] != "ro" {
					t.Errorf("заглушка на запись: %s", v)
				}
			}
		}
		// Код в контейнере «создал» .git: у копии только на чтение так не
		// бывает, но и карантина быть не должно.
		return proc.Result{}, os.MkdirAll(filepath.Join(dir, "sub", ".git"), 0o700)
	}
	if _, err := c.ReadOnly(dir, hide).Run(context.Background(), dir, "sh", "-c", "cat .env"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	args := stub.snapshot()[0].args
	vols := sbxValues(args, "-v")
	if !slices.Contains(vols, dir+":"+dir+":ro") || slices.Contains(vols, dir+":"+dir) {
		t.Errorf("копия не только на чтение: %v", vols)
	}
	if !sbxPair(args, "--network", "none") {
		t.Errorf("сеть: %v", args)
	}
	if len(masks) != 2 {
		t.Fatalf("заглушки: %v из %v", masks, vols)
	}
	for _, m := range masks {
		if _, err := os.Stat(m); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("заглушка %s осталась: %v", m, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, ".env")); err != nil {
		t.Errorf("копия ушла в карантин: %v", err)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, ".env")); string(got) != "KEY=1" {
		t.Errorf(".env изменился: %q", got)
	}
	// Общий кэш сборки не монтируется: команда без вопроса не пишет в кэш,
	// которому верят сборки роя; свой кэш — в памяти на время команды.
	for _, v := range vols {
		if strings.HasPrefix(v, c.buildCache) {
			t.Errorf("общий кэш сборки смонтирован: %s", v)
		}
	}
	tmpfs := sbxValues(args, "--tmpfs")
	if len(tmpfs) != 2 || !strings.HasPrefix(tmpfs[0], "/gocache:") || tmpfs[1] != "/tmp:rw,exec,mode=1777" {
		t.Errorf("кэш сборки и /tmp в памяти: %v", tmpfs)
	}
	// Записи .git отдельно не монтируются: копия и так только на чтение.
	for _, v := range vols {
		if strings.Contains(v, ".git") {
			t.Errorf("монтирование .git: %s", v)
		}
	}
}

// Остановка хода снимает контейнер, как у прогона.
func TestReadOnlyCancelRemovesContainer(t *testing.T) {
	stub := &sbxStub{run: func(ctx context.Context, _ []string) (proc.Result, error) {
		<-ctx.Done()
		return proc.Result{}, ctx.Err()
	}}
	c, dir, hide := roSetup(t, stub)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _ = c.ReadOnly(dir, hide).Run(ctx, dir, "sh", "-c", "sleep 100")
	sbxRemoval(t, stub.snapshot())
}

// Рантайм не запустил контейнер — ошибка называет рантайм.
func TestReadOnlyRuntimeError(t *testing.T) {
	stub := &sbxStub{run: func(context.Context, []string) (proc.Result, error) {
		return proc.Result{ExitCode: 125}, nil
	}}
	c, dir, hide := roSetup(t, stub)
	_, err := c.ReadOnly(dir, hide).Run(context.Background(), dir, "sh", "-c", "true")
	if !errors.Is(err, ErrRuntime) || !strings.Contains(err.Error(), "docker") {
		t.Errorf("ошибка: %v", err)
	}
}

// Путь заглушки вне смонтированного каталога: секрет закрыть нечем — отказ без запуска.
func TestReadOnlyHideOutsideDir(t *testing.T) {
	stub := &sbxStub{}
	c, dir, _ := roSetup(t, stub)
	other := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(other, []byte("KEY=1"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := c.ReadOnly(dir, []string{other}).Run(context.Background(), dir, "sh", "-c", "cat .env")
	if err == nil || !strings.Contains(err.Error(), "outside") {
		t.Errorf("ошибка: %v", err)
	}
	if n := len(stub.snapshot()); n != 0 {
		t.Errorf("контейнер запущен %d раз", n)
	}
}

// Заглушку не проверить (нет прав на каталог) — отказ, а не запуск без неё.
func TestReadOnlyHideUnreadable(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root читает любой каталог")
	}
	stub := &sbxStub{}
	c, dir, hide := roSetup(t, stub)
	locked := filepath.Join(dir, "locked")
	if err := os.Mkdir(locked, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(locked, ".env"), []byte("KEY=1"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o700) })
	hide = append(hide, filepath.Join(locked, ".env"))
	if _, err := c.ReadOnly(dir, hide).Run(context.Background(), dir, "sh", "-c", "true"); err == nil {
		t.Error("ошибки нет")
	}
	if n := len(stub.snapshot()); n != 0 {
		t.Errorf("контейнер запущен %d раз", n)
	}
}

// Секреты искали от другого корня, чем смонтирован: список заглушек к копии
// не относится — отказ без запуска.
func TestReadOnlyRootMismatch(t *testing.T) {
	stub := &sbxStub{}
	c, dir, _ := roSetup(t, stub)
	_, err := c.ReadOnly(t.TempDir(), nil).Run(context.Background(), dir, "sh", "-c", "cat .env")
	if err == nil || !strings.Contains(err.Error(), "mounted directory") {
		t.Errorf("ошибка: %v", err)
	}
	if n := len(stub.snapshot()); n != 0 {
		t.Errorf("контейнер запущен %d раз", n)
	}
}
