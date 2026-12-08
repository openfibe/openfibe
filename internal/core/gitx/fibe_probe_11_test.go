package gitx_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/gitx"
)

func probeGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func probeWrite(t *testing.T, dir, rel, body string) {
	t.Helper()
	p := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// probeSrc: base (a.go) → commit (+ deep/n/new_test.go); есть тег и ветка.
func probeSrc(t *testing.T) (dir, base, commit string) {
	t.Helper()
	dir = t.TempDir()
	probeGit(t, dir, "init", "-q", "-b", "main")
	probeGit(t, dir, "config", "user.name", "t")
	probeGit(t, dir, "config", "user.email", "t@local")
	probeWrite(t, dir, "a.go", "package a\n")
	probeGit(t, dir, "add", "-A")
	probeGit(t, dir, "commit", "-qm", "base")
	base = probeGit(t, dir, "rev-parse", "HEAD")
	probeGit(t, dir, "tag", "v1")
	probeWrite(t, dir, "deep/n/new_test.go", "package n\n// from commit\n")
	probeGit(t, dir, "add", "-A")
	probeGit(t, dir, "commit", "-qm", "fix")
	commit = probeGit(t, dir, "rev-parse", "HEAD")
	probeGit(t, dir, "branch", "dev")
	return
}

func TestProbeTaskSnapshotNewFileAndMetadata(t *testing.T) {
	src, base, commit := probeSrc(t)
	dst := filepath.Join(t.TempDir(), "repo") // не существует
	sha, err := gitx.NewRepo(src).TaskSnapshot(context.Background(), dst, base, commit, []string{"deep/n/new_test.go"})
	if err != nil {
		t.Fatal(err)
	}
	if head := probeGit(t, dst, "rev-parse", "HEAD"); head != sha {
		t.Fatalf("SHA %s != HEAD %s", sha, head)
	}
	body, err := os.ReadFile(filepath.Join(dst, "deep/n/new_test.go"))
	if err != nil || !strings.Contains(string(body), "from commit") {
		t.Fatalf("тест из commit не записан: %v %q", err, body)
	}
	fi, err := os.Stat(filepath.Join(dst, "deep/n/new_test.go"))
	if err != nil || fi.Mode().Perm() != 0o644 {
		t.Fatalf("права: %v %v", fi, err)
	}
	if n := probeGit(t, dst, "rev-list", "--all", "--count"); n != "1" {
		t.Fatalf("коммитов %s", n)
	}
	if tags := probeGit(t, dst, "tag"); tags != "" {
		t.Fatalf("теги в снимке: %q", tags)
	}
	if rem := probeGit(t, dst, "remote"); rem != "" {
		t.Fatalf("remote в снимке: %q", rem)
	}
	if an := probeGit(t, dst, "log", "-1", "--format=%an"); an != "openfibe" {
		t.Fatalf("автор %q", an)
	}
	if st := probeGit(t, dst, "status", "--porcelain"); st != "" {
		t.Fatalf("дерево грязное: %q", st)
	}
}

func TestProbeTaskSnapshotNoOverlayPathsAndEmptyDst(t *testing.T) {
	src, base, commit := probeSrc(t)
	dst := t.TempDir() // существует и пуст
	if _, err := gitx.NewRepo(src).TaskSnapshot(context.Background(), dst, base, commit, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dst, "deep")); !os.IsNotExist(err) {
		t.Fatalf("без overlay файлов из commit быть не должно: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dst, "a.go")); err != nil {
		t.Fatal(err)
	}
}

func TestProbeTaskSnapshotMissingPathErrorNamesPath(t *testing.T) {
	src, base, commit := probeSrc(t)
	dst := filepath.Join(t.TempDir(), "s")
	_, err := gitx.NewRepo(src).TaskSnapshot(context.Background(), dst, base, commit, []string{"deep/n/gone_test.go"})
	if err == nil || !strings.Contains(err.Error(), "gone_test.go") {
		t.Fatalf("ошибка должна называть путь: %v", err)
	}
}

func TestProbeTaskSnapshotUnsafePathsRejected(t *testing.T) {
	src, base, commit := probeSrc(t)
	root := t.TempDir()
	for i, p := range []string{"/etc/passwd", "../x_test.go", "a/../../x"} {
		d := filepath.Join(root, string(rune('a'+i)))
		if _, err := gitx.NewRepo(src).TaskSnapshot(context.Background(), d, base, commit, []string{p}); err == nil {
			t.Errorf("путь %q должен отвергаться", p)
		}
	}
}
