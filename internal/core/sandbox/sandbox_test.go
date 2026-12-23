package sandbox

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/proc"
)

// add-sandbox: контейнерная среда исполнения (design §1–§4).

type sbxCall struct {
	name   string
	args   []string
	ctxErr error // состояние контекста в момент вызова
}

// sbxStub подменяет запуск команды рантайма.
type sbxStub struct {
	mu    sync.Mutex
	calls []sbxCall
	run   func(ctx context.Context, args []string) (proc.Result, error) // ответ на "run"
	other func(ctx context.Context, args []string) (proc.Result, error) // ответ на остальное
}

func (s *sbxStub) exec(ctx context.Context, name string, args ...string) (proc.Result, error) {
	s.mu.Lock()
	s.calls = append(s.calls, sbxCall{name: name, args: slices.Clone(args), ctxErr: ctx.Err()})
	s.mu.Unlock()
	if len(args) > 0 && args[0] == "run" {
		if s.run != nil {
			return s.run(ctx, args)
		}
		return proc.Result{}, nil
	}
	if s.other != nil {
		return s.other(ctx, args)
	}
	return proc.Result{}, nil
}

func (s *sbxStub) snapshot() []sbxCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.calls)
}

func sbxOptions(stub *sbxStub) Options {
	return Options{
		Runtime:    "docker",
		Image:      "golang:1.27",
		ModCache:   "/m",
		BuildCache: "/b",
		UID:        501,
		GID:        20,
		Exec:       stub.exec,
	}
}

func sbxNew(t *testing.T, opts Options) *Container {
	t.Helper()
	c, err := NewContainer(opts)
	if err != nil {
		t.Fatalf("NewContainer: %v", err)
	}
	return c
}

// sbxPair сообщает, идёт ли в args значение val сразу после флага flag.
func sbxPair(args []string, flag, val string) bool {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == flag && args[i+1] == val {
			return true
		}
	}
	return false
}

// sbxValues собирает значения всех вхождений флага flag.
func sbxValues(args []string, flag string) []string {
	var out []string
	for i := 0; i+1 < len(args); i++ {
		if args[i] == flag {
			out = append(out, args[i+1])
		}
	}
	return out
}

func sbxName(t *testing.T, args []string) string {
	t.Helper()
	names := sbxValues(args, "--name")
	if len(names) != 1 || !strings.HasPrefix(names[0], "fibe-") || len(names[0]) <= len("fibe-") {
		t.Fatalf("имя контейнера: %v", names)
	}
	return names[0]
}

func TestSbxNewContainerValidation(t *testing.T) {
	stub := &sbxStub{}
	bad := sbxOptions(stub)
	bad.Image = ""
	if _, err := NewContainer(bad); err == nil {
		t.Fatal("пустой образ должен давать ошибку")
	}
	bad = sbxOptions(stub)
	bad.BuildCache = ""
	if _, err := NewContainer(bad); err == nil {
		t.Fatal("пустой кэш сборки должен давать ошибку")
	}
	bad = sbxOptions(stub)
	bad.Runtime = "lxc"
	if _, err := NewContainer(bad); err == nil {
		t.Fatal("неизвестный рантайм должен давать ошибку")
	}
	def := sbxOptions(stub)
	def.Runtime = ""
	c := sbxNew(t, def)
	if got := c.Info(); got != (Info{Runtime: "docker", Image: "golang:1.27"}) {
		t.Fatalf("Info по умолчанию: %+v", got)
	}
}

func TestSbxRunArgs(t *testing.T) {
	t.Setenv("SECRET_TOKEN", "x")
	stub := &sbxStub{}
	c := sbxNew(t, sbxOptions(stub))
	if _, err := c.Run(context.Background(), "/r/wt/c1", "sh", "-c", "go test ./..."); err != nil {
		t.Fatalf("Run: %v", err)
	}
	calls := stub.snapshot()
	if len(calls) != 1 {
		t.Fatalf("ожидался один вызов рантайма, получено %d: %+v", len(calls), calls)
	}
	call := calls[0]
	if call.name != "docker" || len(call.args) == 0 || call.args[0] != "run" {
		t.Fatalf("команда рантайма: %s %v", call.name, call.args)
	}
	args := call.args
	for _, flag := range []string{"--rm", "--init"} {
		if !slices.Contains(args, flag) {
			t.Errorf("нет %s: %v", flag, args)
		}
	}
	for _, p := range [][2]string{
		{"--network", "none"},
		{"--pull", "never"},
		{"--pids-limit", "4096"},
		{"--label", "fibe.sandbox=1"},
		{"--cap-drop", "ALL"},
		{"--security-opt", "no-new-privileges"},
		{"--user", "501:20"},
		{"--workdir", "/r/wt/c1"},
	} {
		if !sbxPair(args, p[0], p[1]) {
			t.Errorf("нет %s %s: %v", p[0], p[1], args)
		}
	}
	if slices.Contains(args, "--userns") {
		t.Errorf("docker не должен получать --userns: %v", args)
	}
	sbxName(t, args)

	vols := sbxValues(args, "-v")
	slices.Sort(vols)
	wantVols := []string{"/b:/gocache", "/m:/go/pkg/mod:ro", "/r/wt/c1:/r/wt/c1"}
	if !slices.Equal(vols, wantVols) {
		t.Errorf("тома: %v, нужны %v", vols, wantVols)
	}
	// Временный каталог go (сборка тестов, компоновка) — в памяти: в слое
	// контейнера он ложится на диск рантайма, десятки МБ на каждый гейт.
	if tmpfs := sbxValues(args, "--tmpfs"); !slices.Contains(tmpfs, "/tmp:rw,exec,mode=1777") {
		t.Errorf("/tmp не в памяти: %v", tmpfs)
	}

	env := sbxValues(args, "-e")
	for _, want := range []string{"HOME=/tmp", "GOPROXY=off", "GOFLAGS=-buildvcs=false -trimpath", "GOTOOLCHAIN=local", "GOCACHE=/gocache", "GOMODCACHE=/go/pkg/mod"} {
		if !slices.Contains(env, want) {
			t.Errorf("нет переменной %s: %v", want, env)
		}
	}
	for _, a := range args {
		if strings.Contains(a, "SECRET_TOKEN") {
			t.Errorf("окружение fibe попало в команду рантайма: %q", a)
		}
	}

	tail := []string{"golang:1.27", "sh", "-c", "go test ./..."}
	if len(args) < len(tail) || !slices.Equal(args[len(args)-len(tail):], tail) {
		t.Errorf("хвост команды: %v, нужен %v", args, tail)
	}
}

func TestSbxRunWithoutModCache(t *testing.T) {
	stub := &sbxStub{}
	opts := sbxOptions(stub)
	opts.ModCache = ""
	c := sbxNew(t, opts)
	if _, err := c.Run(context.Background(), "/w", "go", "version"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	for _, v := range sbxValues(stub.snapshot()[0].args, "-v") {
		if strings.Contains(v, ":/go/pkg/mod") {
			t.Fatalf("том кэша модулей без ModCache: %q", v)
		}
	}
}

func TestSbxPodmanUserns(t *testing.T) {
	stub := &sbxStub{}
	opts := sbxOptions(stub)
	opts.Runtime = "podman"
	c := sbxNew(t, opts)
	if _, err := c.Run(context.Background(), "/w", "go", "version"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	call := stub.snapshot()[0]
	if call.name != "podman" {
		t.Fatalf("рантайм: %q", call.name)
	}
	if !sbxPair(call.args, "--userns", "keep-id") {
		t.Fatalf("нет --userns keep-id: %v", call.args)
	}
	if got := c.Info(); got.Runtime != "podman" {
		t.Fatalf("Info: %+v", got)
	}
}

func TestSbxUniqueNames(t *testing.T) {
	stub := &sbxStub{}
	c := sbxNew(t, sbxOptions(stub))
	for range 2 {
		if _, err := c.Run(context.Background(), "/w", "go", "version"); err != nil {
			t.Fatalf("Run: %v", err)
		}
	}
	calls := stub.snapshot()
	if a, b := sbxName(t, calls[0].args), sbxName(t, calls[1].args); a == b {
		t.Fatalf("имена контейнеров совпали: %s", a)
	}
}

// sbxRemoval проверяет, что вторым вызовом ушло принудительное удаление того же контейнера
// на неотменённом контексте.
func sbxRemoval(t *testing.T, calls []sbxCall) {
	t.Helper()
	if len(calls) != 2 {
		t.Fatalf("ожидались run и rm, получено %d вызовов: %+v", len(calls), calls)
	}
	name := sbxName(t, calls[0].args)
	rm := calls[1]
	if rm.name != "docker" || !slices.Equal(rm.args, []string{"rm", "-f", name}) {
		t.Fatalf("команда удаления: %s %v, нужна rm -f %s", rm.name, rm.args, name)
	}
	if rm.ctxErr != nil {
		t.Fatalf("удаление вызвано на отменённом контексте: %v", rm.ctxErr)
	}
}

func TestSbxTimeoutRemovesContainer(t *testing.T) {
	stub := &sbxStub{run: func(ctx context.Context, _ []string) (proc.Result, error) {
		<-ctx.Done()
		return proc.Result{TimedOut: true, ExitCode: -1}, ctx.Err()
	}}
	c := sbxNew(t, sbxOptions(stub))
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	res, err := c.Run(ctx, "/w", "sh", "-c", "sleep 60")
	if !res.TimedOut {
		t.Fatalf("признак истёкшего срока потерян: %+v, err=%v", res, err)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("ошибка срока: %v", err)
	}
	sbxRemoval(t, stub.snapshot())
}

func TestSbxCancelRemovesContainer(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	stub := &sbxStub{run: func(ctx context.Context, _ []string) (proc.Result, error) {
		cancel()
		<-ctx.Done()
		return proc.Result{ExitCode: -1}, ctx.Err()
	}}
	c := sbxNew(t, sbxOptions(stub))
	_, err := c.Run(ctx, "/w", "sh", "-c", "sleep 60")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ошибка отмены: %v", err)
	}
	if errors.Is(err, ErrRuntime) {
		t.Fatalf("отмена не должна выдаваться за сбой рантайма: %v", err)
	}
	sbxRemoval(t, stub.snapshot())
}

func TestSbxNormalExitNoRemoval(t *testing.T) {
	stub := &sbxStub{run: func(context.Context, []string) (proc.Result, error) {
		return proc.Result{Stdout: []byte("ok\n")}, nil
	}}
	c := sbxNew(t, sbxOptions(stub))
	res, err := c.Run(context.Background(), "/w", "go", "version")
	if err != nil || string(res.Stdout) != "ok\n" {
		t.Fatalf("результат: %+v, err=%v", res, err)
	}
	if calls := stub.snapshot(); len(calls) != 1 {
		t.Fatalf("при штатном завершении удаление не нужно: %+v", calls)
	}
}

func TestSbxExit125IsRuntimeError(t *testing.T) {
	stub := &sbxStub{run: func(context.Context, []string) (proc.Result, error) {
		return proc.Result{ExitCode: 125, Stderr: []byte("docker: no such image: golang:1.27")}, errors.New("exit status 125")
	}}
	c := sbxNew(t, sbxOptions(stub))
	_, err := c.Run(context.Background(), "/w", "sh", "-c", "go test ./...")
	if !errors.Is(err, ErrRuntime) {
		t.Fatalf("код 125 должен быть ErrRuntime: %v", err)
	}
	if !strings.Contains(err.Error(), "no such image") {
		t.Fatalf("в ошибке нет текста рантайма: %v", err)
	}
}

func TestSbxExit1IsCommandResult(t *testing.T) {
	exitErr := errors.New("exit status 1")
	stub := &sbxStub{run: func(context.Context, []string) (proc.Result, error) {
		return proc.Result{ExitCode: 1, Stdout: []byte("FAIL\n")}, exitErr
	}}
	c := sbxNew(t, sbxOptions(stub))
	res, err := c.Run(context.Background(), "/w", "sh", "-c", "go test ./...")
	if errors.Is(err, ErrRuntime) {
		t.Fatalf("код 1 — результат команды, не сбой рантайма: %v", err)
	}
	if !errors.Is(err, exitErr) || res.ExitCode != 1 || string(res.Stdout) != "FAIL\n" {
		t.Fatalf("результат команды изменён: %+v, err=%v", res, err)
	}
	if calls := stub.snapshot(); len(calls) != 1 {
		t.Fatalf("лишние вызовы рантайма: %+v", calls)
	}
}

func TestSbxCheck(t *testing.T) {
	stub := &sbxStub{}
	c := sbxNew(t, sbxOptions(stub))
	if err := c.Check(context.Background()); err != nil {
		t.Fatalf("Check при наличии образа: %v", err)
	}
	calls := stub.snapshot()
	if len(calls) != 1 || calls[0].name != "docker" || !slices.Equal(calls[0].args, []string{"image", "inspect", "golang:1.27"}) {
		t.Fatalf("команда проверки: %+v", calls)
	}

	missing := &sbxStub{other: func(context.Context, []string) (proc.Result, error) {
		return proc.Result{ExitCode: 1, Stderr: []byte("Error: No such image")}, errors.New("exit status 1")
	}}
	c = sbxNew(t, sbxOptions(missing))
	err := c.Check(context.Background())
	if err == nil {
		t.Fatal("отсутствующий образ должен давать ошибку")
	}
	for _, want := range []string{"golang:1.27", "docker pull golang:1.27"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("в ошибке нет %q: %v", want, err)
		}
	}
}

func TestSbxHost(t *testing.T) {
	var env Env = Host{}
	res, err := env.Run(context.Background(), t.TempDir(), "sh", "-c", "echo hi")
	if err != nil || string(res.Stdout) != "hi\n" {
		t.Fatalf("Host.Run: %+v, err=%v", res, err)
	}
	if err := env.Check(context.Background()); err != nil {
		t.Fatalf("Host.Check: %v", err)
	}
	if got := env.Info(); got != (Info{}) {
		t.Fatalf("Host.Info: %+v", got)
	}
	var _ Env = (*Container)(nil)
}
