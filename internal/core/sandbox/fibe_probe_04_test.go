package sandbox_test

import (
	"context"
	"slices"
	"testing"

	"github.com/openfibe/openfibe/internal/core/proc"
	"github.com/openfibe/openfibe/internal/core/sandbox"
)

func pbRun(t *testing.T, rt string) []string {
	t.Helper()
	var got []string
	c, err := sandbox.NewContainer(sandbox.Options{Runtime: rt, Image: "i", BuildCache: "/b",
		Exec: func(_ context.Context, _ string, args ...string) (proc.Result, error) {
			if len(args) > 0 && args[0] == "run" {
				got = slices.Clone(args)
			}
			return proc.Result{}, nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Run(context.Background(), "/w", "true"); err != nil {
		t.Fatal(err)
	}
	return got
}

func TestProbeProxyEnvAndPodmanFlag(t *testing.T) {
	names := []string{"HTTP_PROXY", "HTTPS_PROXY", "FTP_PROXY", "NO_PROXY", "ALL_PROXY",
		"http_proxy", "https_proxy", "ftp_proxy", "no_proxy", "all_proxy"}
	for _, rt := range []string{"docker", "podman"} {
		got := pbRun(t, rt)
		for _, n := range names {
			if !slices.Contains(got, n+"=") {
				t.Errorf("%s: нет -e %s=", rt, n)
			}
		}
		if has := slices.Contains(got, "--http-proxy=false"); has != (rt == "podman") {
			t.Errorf("%s: --http-proxy=false присутствует=%v", rt, has)
		}
	}
}

// Успешный выход команды при уже отменённом контексте не заменяется ошибкой контекста.
func TestProbeNilErrorNotReplacedByContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	c, _ := sandbox.NewContainer(sandbox.Options{Image: "i", BuildCache: "/b",
		Exec: func(context.Context, string, ...string) (proc.Result, error) {
			return proc.Result{}, nil
		}})
	if _, err := c.Run(ctx, "/w", "true"); err != nil {
		t.Fatalf("ожидалась nil-ошибка: %v", err)
	}
}
