package proc_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/proc"
)

// TestLngDaemon — не тест, а процесс, отвязавшийся от команды: своя сессия,
// унаследованный stdout. Запускается командами тестов ниже.
func TestLngDaemon(t *testing.T) {
	file := os.Getenv("LNG_DAEMON")
	if file == "" {
		t.Skip("вспомогательный процесс")
	}
	if os.Getenv("LNG_SESSION") != "" {
		if _, err := syscall.Setsid(); err != nil {
			t.Fatal(err)
		}
	}
	if os.Getenv("LNG_NOTERM") != "" {
		signal.Ignore(syscall.SIGTERM)
	}
	if err := os.WriteFile(file, []byte(strconv.Itoa(os.Getpid())), 0o600); err != nil {
		t.Fatal(err)
	}
	time.Sleep(40 * time.Second)
}

// lngCommand — команда шелла, оставляющая процесс; pid ждёт его и возвращает номер.
func lngCommand(t *testing.T, session bool, rest string) (command string, pid func() int) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "pid")
	env := "LNG_DAEMON='" + file + "'"
	if session {
		env += " LNG_SESSION=1"
	}
	pid = func() int {
		for range 100 {
			if data, err := os.ReadFile(file); err == nil && len(data) > 0 {
				n, _ := strconv.Atoi(string(data))
				return n
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatal("процесс не запустился")
		return 0
	}
	t.Cleanup(func() { _ = syscall.Kill(pid(), syscall.SIGKILL) })
	wait := fmt.Sprintf("while [ ! -s '%s' ]; do sleep 0.05; done; ", file)
	return fmt.Sprintf("%s '%s' -test.run='^TestLngDaemon$' & %s%s", env, os.Args[0], wait, rest), pid
}

func lngAlive(pid int) bool {
	for range 40 {
		if errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
			return false
		}
		// В контейнере без init снятого никто не забирает: зомби — уже не живой.
		if stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid)); err == nil && strings.Contains(string(stat), ") Z ") {
			return false
		}
		time.Sleep(50 * time.Millisecond)
	}
	return true
}

// После SIGKILL группе процесс в своей сессии держит вывод, но ожидание конечно.
func TestRunStopsDespiteDetachedProcess(t *testing.T) {
	for name, run := range map[string]func(context.Context, string, []string, []byte, time.Duration, string, ...string) (proc.Result, error){
		"Run": proc.Run, "RunNoLinger": proc.RunNoLinger,
	} {
		t.Run(name, func(t *testing.T) {
			command, pid := lngCommand(t, true, "echo начало; sleep 40")
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			go func() { pid(); time.Sleep(200 * time.Millisecond); cancel() }()
			begin := time.Now()
			res, err := run(ctx, t.TempDir(), nil, nil, 300*time.Millisecond, "sh", "-c", command)
			if took := time.Since(begin); took > 15*time.Second {
				t.Errorf("ждали %s", took)
			}
			if !errors.Is(err, context.Canceled) || res.Lingered || !strings.Contains(string(res.Stdout), "начало") {
				t.Errorf("итог: %+v, %v", res, err)
			}
		})
	}
}

// Run, как и раньше, дожидается вывода фонового процесса своей группы.
func TestRunWaitsForLateOutput(t *testing.T) {
	res, err := proc.Run(context.Background(), t.TempDir(), nil, nil, 100*time.Millisecond, "sh", "-c", "(sleep 1; echo late) & echo early")
	if err != nil || res.Lingered || string(res.Stdout) != "early\nlate\n" {
		t.Errorf("итог: %+v, %v", res, err)
	}
}

// Ждут оба потока: один уже закрыт, второй ещё пишет.
func TestRunWaitsForBothStreams(t *testing.T) {
	for _, command := range []string{"(sleep 1; echo late >&2) >/dev/null &", "(sleep 1; echo late) 2>/dev/null &"} {
		res, err := proc.Run(context.Background(), t.TempDir(), nil, nil, 100*time.Millisecond, "sh", "-c", command)
		if err != nil || string(res.Stdout)+string(res.Stderr) != "late\n" {
			t.Errorf("%s: %+v, %v", command, res, err)
		}
	}
}

// Команда вышла сама, а процесс в своей сессии работает дальше: итог — сразу, код и вывод на месте.
func TestRunNoLingerLeavesDaemon(t *testing.T) {
	command, pid := lngCommand(t, true, "echo готово")
	before := runtime.NumGoroutine()
	begin := time.Now()
	res, err := proc.RunNoLinger(context.Background(), t.TempDir(), nil, nil, 300*time.Millisecond, "sh", "-c", command)
	if took := time.Since(begin); took > 15*time.Second {
		t.Errorf("ждали %s", took)
	}
	if err != nil || res.ExitCode != 0 || res.TimedOut || !res.Lingered || !strings.Contains(string(res.Stdout), "готово") {
		t.Errorf("итог: %+v, %v", res, err)
	}
	if err := syscall.Kill(pid(), 0); err != nil {
		t.Errorf("отвязавшийся процесс снят: %v", err)
	}
	for range 40 {
		if runtime.NumGoroutine() <= before {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Errorf("чтение вывода не закончилось: горутин %d, было %d", runtime.NumGoroutine(), before)
}

// Фоновый процесс той же группы, державший вывод, снимается.
func TestRunNoLingerStopsBackgroundGroup(t *testing.T) {
	command, pid := lngCommand(t, false, "echo готово")
	res, err := proc.RunNoLinger(context.Background(), t.TempDir(), nil, nil, 300*time.Millisecond, "sh", "-c", command)
	if err != nil || !res.Lingered || !strings.Contains(string(res.Stdout), "готово") {
		t.Errorf("итог: %+v, %v", res, err)
	}
	if lngAlive(pid()) {
		t.Error("фоновый процесс остался")
	}
}

func TestRunNoLingerKeepsExitCode(t *testing.T) {
	res, err := proc.RunNoLinger(context.Background(), t.TempDir(), nil, nil, 0, "sh", "-c", "echo a; echo b >&2; exit 5")
	if err == nil || res.ExitCode != 5 || res.Lingered || string(res.Stdout) != "a\n" || string(res.Stderr) != "b\n" {
		t.Errorf("итог: %+v, %v", res, err)
	}
}

// Ненулевой код команды не прячет фоновый процесс: он снят, код и вывод на месте.
func TestRunNoLingerStopsBackgroundGroupOnFailure(t *testing.T) {
	command, pid := lngCommand(t, false, "echo готово; exit 5")
	res, err := proc.RunNoLinger(context.Background(), t.TempDir(), nil, nil, 300*time.Millisecond, "sh", "-c", command)
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || res.ExitCode != 5 || !res.Lingered || !strings.Contains(string(res.Stdout), "готово") {
		t.Errorf("итог: %+v, %v", res, err)
	}
	if lngAlive(pid()) {
		t.Error("фоновый процесс остался")
	}
}

// Остановка, пришедшая, пока ждут вывод вышедшей команды, снимает и процесс, глухой к SIGTERM.
func TestRunNoLingerStopDuringOutputWait(t *testing.T) {
	for _, code := range []string{"0", "5"} {
		t.Run(code, func(t *testing.T) {
			t.Setenv("LNG_NOTERM", "1")
			command, pid := lngCommand(t, false, "exit "+code)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			go func() { pid(); time.Sleep(700 * time.Millisecond); cancel() }()
			res, err := proc.RunNoLinger(ctx, t.TempDir(), nil, nil, 2*time.Second, "sh", "-c", command)
			if !errors.Is(err, context.Canceled) || res.Lingered {
				t.Errorf("итог: %+v, %v", res, err)
			}
			if lngAlive(pid()) {
				t.Error("фоновый процесс остался")
			}
		})
	}
}
