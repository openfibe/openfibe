package chat

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/gitx"
)

func TestLocalChoiceScope(t *testing.T) {
	paths := []string{"History.tsx", "style.css", "Settings.tsx", "README.md", "auth.tsx", "test.css", "History.test.tsx"}
	for _, c := range []struct {
		kind  string
		files []string
		ok    bool
	}{
		{"style", paths[:2], true}, {"label", paths[:1], true}, {"docs", paths[3:4], true},
		{"style", paths[2:4], false}, {"ordinary", paths[:1], false}, {"style", paths[4:5], false},
		{"style", paths[5:6], false}, {"label", paths[6:], false}, {"style", []string{"../History.tsx"}, false},
		{"style", []string{"History.tsx", "Settings.tsx"}, false},
	} {
		if (localScope(localChoice{Files: c.files, Kind: c.kind, Safe: true, Reason: "test"}, paths) == nil) != c.ok {
			t.Error(c)
		}
	}
}

func TestLocalSubproject(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	for _, p := range []string{"go.mod", "ui/package.json", "ui/package-lock.json", "ui/History.tsx", "lib/package.json", "lib/style.css"} {
		file := filepath.Join(root, p)
		if err := os.MkdirAll(filepath.Dir(file), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte("{}"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"init", "-q"}, {"add", "."}, {"-c", "user.email=t@example.org", "-c", "user.name=t", "commit", "-qm", "init"}} {
		res, err := gitx.Run(ctx, root, gitx.WorktreeEnv(), nil, args...)
		if err != nil || res.ExitCode != 0 {
			t.Fatal(err, string(res.Stderr))
		}
	}
	cfg := &config.Config{}
	tc, checks, err := localChecks(ctx, root, "HEAD", cfg, []string{"ui/History.tsx"}, "scripts/check-go.sh")
	if err != nil || tc.Dir != "ui" || !slices.Equal(checks, []string{"scripts/check-go.sh", "cd './ui' && npm ci --no-audit --no-fund", "cd './ui' && npm test"}) {
		t.Fatal(err, checks)
	}
	cfg.GateCmd = "exit 42"
	_, checks, err = localChecks(ctx, root, "HEAD", cfg, []string{"ui/History.tsx"}, "")
	if err != nil || !slices.Contains(checks, cfg.GateCmd) {
		t.Fatal(err, checks)
	}
	if _, _, err = localChecks(ctx, root, "HEAD", cfg, []string{"ui/History.tsx", "lib/style.css"}, ""); err == nil {
		t.Fatal("cross-project route")
	}
}

// Подмена исходника между предварительной сверкой и установкой либо смена прав до восстановления.
func TestLocalExchangeConflict(t *testing.T) {
	for _, kind := range []string{"editor", "permissions", "restart"} {
		t.Run(kind, func(t *testing.T) {
			root := t.TempDir()
			const name = "History.css"
			a := history.LocalAttempt{Files: []string{name}, ExchangeDir: "local-apply-test", Permissions: map[string]uint32{name: 0644}, BeforeFiles: map[string]string{name: treeToken("initial")}, AfterFiles: map[string]string{name: treeToken("checked")}}
			if err := os.MkdirAll(filepath.Join(root, ".fibe", a.ExchangeDir), 0700); err != nil {
				t.Fatal(err)
			}
			dst, src := filepath.Join(root, name), filepath.Join(root, "prepared")
			for path, data := range map[string]string{dst: "initial", src: "checked"} {
				if err := os.WriteFile(path, []byte(data), 0644); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(path, 0644); err != nil {
					t.Fatal(err)
				}
			}
			want := "initial"
			if kind == "editor" {
				want = "external"
				if err := os.WriteFile(dst, []byte(want), 0644); err != nil {
					t.Fatal(err)
				}
			}
			err := swapLocalFile(root, src, dst, a, 0)
			if (err != nil) != (kind == "editor") {
				t.Fatal(err)
			}
			if kind == "permissions" {
				want = "checked"
				if err := os.Chmod(dst, 0600); err != nil {
					t.Fatal(err)
				}
			}
			err = rollbackExchange(root, a)
			if (err != nil) != (kind == "permissions") {
				t.Fatal(err)
			}
			data, err := os.ReadFile(dst)
			if err != nil || string(data) != want {
				t.Fatal(err, string(data))
			}
			if kind == "permissions" {
				fi, err := os.Stat(dst)
				if err != nil || fi.Mode().Perm() != 0600 {
					t.Fatal(err, fi)
				}
			}
		})
	}
}

func TestLocalExchangeUnsupported(t *testing.T) {
	if err := probeLocalExchange(t.TempDir(), func(int) error { return os.ErrPermission }, localMount); err == nil {
		t.Fatal("unsupported exchange accepted")
	}
}
func TestLocalRetryBeforeExchange(t *testing.T) {
	root := t.TempDir()
	name := "History.css"
	path := filepath.Join(root, name)
	if err := os.WriteFile(path, []byte("base"), 0600); err != nil {
		t.Fatal(err)
	}
	a := history.LocalAttempt{Files: []string{name}, BeforeFiles: map[string]string{name: treeToken("base")}, ExchangeDir: "local-apply-test"}
	if err := os.MkdirAll(filepath.Join(root, ".fibe", a.ExchangeDir), 0700); err != nil {
		t.Fatal(err)
	}
	if err := swapLocalFile(root, filepath.Join(root, "missing"), path, a, 0); err == nil || exchanged(root, a) || retryApplyState(t.Context(), root, a) != "ready" {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if retryApplyState(t.Context(), root, a) != "stale" {
		t.Fatal("changed file permitted")
	}
}

func TestLocalExchangeCollisionAndMount(t *testing.T) {
	root := t.TempDir()
	sub := filepath.Join(root, "ui")
	if err := os.Mkdir(sub, 0700); err != nil {
		t.Fatal(err)
	}
	name := "ui/History.css"
	target := filepath.Join(root, name)
	if err := os.WriteFile(target, []byte("base"), 0600); err != nil {
		t.Fatal(err)
	}
	mount := func(path string) (uint64, error) {
		if path == sub {
			return 2, nil
		}
		return 1, nil
	}
	if err := probeLocalExchange(root, probeSwap, mount, name); err == nil {
		t.Fatal("different mount accepted")
	}
	a := history.LocalAttempt{Files: []string{name}, ExchangeDir: "local-apply-test"}
	_, foreign := exchangePaths(root, a, 0)
	if err := os.MkdirAll(filepath.Dir(foreign), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(foreign, []byte("foreign"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := swapLocalFile(root, target, target, a, 0); err == nil || exchanged(root, a) {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(foreign); err != nil || string(data) != "foreign" {
		t.Fatal(err, string(data))
	}
}

func TestLocalIndexGuard(t *testing.T) {
	root := t.TempDir()
	ctx := t.Context()
	git := func(args ...string) bool {
		res, err := gitx.Run(ctx, root, gitx.WorktreeEnv(), nil, args...)
		return err == nil && res.ExitCode == 0
	}
	if !git("init", "-q") || !git("-c", "user.name=test", "-c", "user.email=t@test", "commit", "--allow-empty", "-qm", "init") {
		t.Fatal("init")
	}
	guard, err := guardLocalIndex(ctx, root, "local-apply-test", userHead(ctx, root))
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(root, "file"), []byte("new"), 0600); err != nil {
		t.Fatal(err)
	}
	if git("add", "file") {
		t.Fatal("index not protected")
	}
	if err = guard.release(); err != nil {
		t.Fatal(err)
	}
	if !git("add", "file") {
		t.Fatal("lock survived release")
	}
}

func TestLocalProbeDirectoryReplacement(t *testing.T) {
	root, other := t.TempDir(), t.TempDir()
	for _, file := range []string{"old", "new", "link"} {
		if err := os.WriteFile(filepath.Join(other, file), []byte("user"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	swap := func(fd int) error {
		if err := probeSwap(fd); err != nil {
			t.Fatal(err)
		}
		dirs, err := filepath.Glob(filepath.Join(root, ".exchange-*"))
		if err != nil || len(dirs) != 1 {
			t.Fatal(dirs, err)
		}
		if err := os.Rename(dirs[0], filepath.Join(root, "moved")); err != nil {
			t.Fatal(err)
		}
		return os.Symlink(other, dirs[0])
	}
	if err := probeLocalExchange(root, swap, localMount); err == nil {
		t.Fatal("moved probe went unnoticed")
	}
	for _, file := range []string{"old", "new", "link"} {
		if data, err := os.ReadFile(filepath.Join(other, file)); err != nil || string(data) != "user" {
			t.Fatal(file, err)
		}
	}
}

func TestLocalReadOnlyTarget(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("privileged writer")
	}
	root := t.TempDir()
	parent := filepath.Join(root, "ui")
	if err := os.Mkdir(parent, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(parent, "History.css"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(parent, 0555); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if e := os.Chmod(parent, 0700); e != nil {
			t.Error(e)
		}
	}()
	if err := probeLocalExchange(root, probeSwap, localMount, "ui/History.css"); err == nil {
		t.Fatal("accepted read-only target")
	}
}

func TestLocalPartialLock(t *testing.T) {
	p := localIndex{lock: filepath.Join(t.TempDir(), "index.lock"), marker: "OpenFibe local-apply-test"}
	if err := p.acquire(func(w io.Writer, s string) (int, error) { return io.WriteString(w, s[:2]) }); err == nil {
		t.Fatal("short write accepted")
	}
	if _, err := os.Lstat(p.lock); !os.IsNotExist(err) {
		t.Fatal("partial lock")
	}
	if err := p.acquire(io.WriteString); err != nil {
		t.Fatal(err)
	}
	if err := p.release(); err != nil {
		t.Fatal(err)
	}
}
