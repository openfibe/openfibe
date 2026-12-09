package sandbox_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/sandbox"
)

func probeVar(env []string, name string) (string, bool) {
	val, ok := "", false
	for _, kv := range env {
		if k, v, _ := strings.Cut(kv, "="); k == name {
			val, ok = v, true
		}
	}
	return val, ok
}

func probeDirs(t *testing.T) (user, ws string) {
	t.Helper()
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	user = filepath.Join(tmp, "user")
	ws = filepath.Join(user, ".fibe", "wt", "c1")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	return user, ws
}

// go.work в самом каталоге не считается «выше».
func TestProbeGoWorkAboveExcludesDir(t *testing.T) {
	_, ws := probeDirs(t)
	if err := os.WriteFile(filepath.Join(ws, "go.work"), []byte("go 1.22\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if sandbox.GoWorkAbove(ws) {
		t.Fatal("go.work в самом каталоге принят за вышестоящий")
	}
}

// go.work выше найден на любой глубине.
func TestProbeGoWorkAboveFindsAncestor(t *testing.T) {
	user, ws := probeDirs(t)
	if sandbox.GoWorkAbove(ws) {
		t.Fatal("go.work не должно быть")
	}
	if err := os.WriteFile(filepath.Join(user, "go.work"), []byte("go 1.22\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !sandbox.GoWorkAbove(ws) {
		t.Fatal("go.work над каталогом не найден")
	}
}

// go.work в каталоге (даже не файл) — GOWORK не задаётся, выше он или нет.
func TestProbeHostEnvGoWorkInDirNotOverridden(t *testing.T) {
	user, ws := probeDirs(t)
	if err := os.WriteFile(filepath.Join(user, "go.work"), []byte("go 1.22\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(ws, "go.work"), 0o755); err != nil {
		t.Fatal(err)
	}
	if v, ok := probeVar(sandbox.HostEnv(ws), "GOWORK"); ok {
		t.Fatalf("GOWORK=%q задан при go.work в каталоге", v)
	}
}

// Потолок git: чужое значение первым, наш каталог последним; PWD — как передан.
func TestProbeHostEnvCeilingOrderAndPWD(t *testing.T) {
	_, ws := probeDirs(t)
	t.Setenv("GIT_CEILING_DIRECTORIES", "/srv/x")
	env := sandbox.HostEnv(ws)
	v, _ := probeVar(env, "GIT_CEILING_DIRECTORIES")
	list := filepath.SplitList(v)
	if len(list) != 2 || list[0] != "/srv/x" || list[1] != filepath.Dir(ws) {
		t.Fatalf("GIT_CEILING_DIRECTORIES=%q", v)
	}
	if p, _ := probeVar(env, "PWD"); p != ws {
		t.Fatalf("PWD=%q", p)
	}
}
