package sandbox_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/proc"
	"github.com/openfibe/openfibe/internal/core/sandbox"
)

func probeOpts(exec func(context.Context, string, ...string) (proc.Result, error)) sandbox.Options {
	return sandbox.Options{Runtime: "podman", Image: "img:1", BuildCache: "/b", UID: 7, GID: 8, Exec: exec}
}

// Без ModCache том модулей не монтируется; podman добавляет keep-id; команда идёт после образа.
func TestProbeNoModCachePodmanOrder(t *testing.T) {
	var got []string
	var rt string
	c, err := sandbox.NewContainer(probeOpts(func(_ context.Context, name string, args ...string) (proc.Result, error) {
		rt, got = name, slices.Clone(args)
		return proc.Result{}, nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Run(context.Background(), "/w", "go", "build", "./..."); err != nil {
		t.Fatal(err)
	}
	if rt != "podman" {
		t.Fatalf("рантайм %q", rt)
	}
	joined := strings.Join(got, " ")
	if strings.Contains(joined, "/go/pkg/mod:ro") {
		t.Fatalf("том модулей не должен монтироваться: %s", joined)
	}
	if !strings.Contains(joined, "--userns keep-id") || !strings.Contains(joined, "--user 7:8") {
		t.Fatalf("нет user/userns: %s", joined)
	}
	i := slices.Index(got, "img:1")
	if i < 0 || !slices.Equal(got[i+1:], []string{"go", "build", "./..."}) {
		t.Fatalf("хвост команды: %v", got)
	}
	if got[0] != "run" {
		t.Fatalf("первый аргумент %q", got[0])
	}
}

// Код 125 — ErrRuntime со stderr; 126/127 — обычный результат; штатный запуск без rm.
func TestProbeExitCodes(t *testing.T) {
	for _, tc := range []struct {
		code    int
		wantErr bool
	}{{125, true}, {126, false}, {127, false}, {1, false}} {
		var calls int
		c, _ := sandbox.NewContainer(probeOpts(func(_ context.Context, _ string, _ ...string) (proc.Result, error) {
			calls++
			return proc.Result{ExitCode: tc.code, Stderr: []byte("boom-text")}, nil
		}))
		res, err := c.Run(context.Background(), "/w", "x")
		if tc.wantErr {
			if !errors.Is(err, sandbox.ErrRuntime) || !strings.Contains(err.Error(), "boom-text") {
				t.Fatalf("код %d: %v", tc.code, err)
			}
		} else if err != nil || res.ExitCode != tc.code {
			t.Fatalf("код %d: %v %+v", tc.code, err, res)
		}
		if calls != 1 {
			t.Fatalf("код %d: вызовов %d, rm не ожидался", tc.code, calls)
		}
	}
}

// Срок вышел: rm -f с тем же именем; 125 при таймауте — не ErrRuntime.
func TestProbeTimedOutRemovesContainer(t *testing.T) {
	var runName string
	var rm []string
	c, _ := sandbox.NewContainer(probeOpts(func(_ context.Context, _ string, args ...string) (proc.Result, error) {
		if args[0] == "run" {
			runName = args[slices.Index(args, "--name")+1]
			return proc.Result{ExitCode: 125, TimedOut: true}, nil
		}
		rm = slices.Clone(args)
		return proc.Result{}, nil
	}))
	res, err := c.Run(context.Background(), "/w", "sleep", "9")
	if errors.Is(err, sandbox.ErrRuntime) {
		t.Fatalf("при таймауте 125 не сбой рантайма: %v", err)
	}
	if !res.TimedOut {
		t.Fatalf("TimedOut потерян: %+v", res)
	}
	if !slices.Equal(rm, []string{"rm", "-f", runName}) || !strings.HasPrefix(runName, "fibe-") || len(runName) != 5+16 {
		t.Fatalf("name=%q rm=%v", runName, rm)
	}
}

func TestProbeNewContainerValidation(t *testing.T) {
	good := probeOpts(nil)
	for name, mut := range map[string]func(*sandbox.Options){
		"runtime": func(o *sandbox.Options) { o.Runtime = "lxc" },
		"image":   func(o *sandbox.Options) { o.Image = "" },
		"cache":   func(o *sandbox.Options) { o.BuildCache = "" },
	} {
		o := good
		mut(&o)
		if _, err := sandbox.NewContainer(o); err == nil {
			t.Fatalf("%s: ожидалась ошибка", name)
		}
	}
	o := good
	o.Runtime = ""
	if _, err := sandbox.NewContainer(o); err != nil {
		t.Fatalf("пустой runtime допустим: %v", err)
	}
}
