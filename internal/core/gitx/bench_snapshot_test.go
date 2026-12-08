package gitx

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// add-fibe-bench: снимок задачи бенча без истории (design §1).

func bsnapGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func bsnapWrite(t *testing.T, dir, rel, content string) {
	t.Helper()
	p := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// bsnapSource строит репозиторий: base (x.go v1) → commit (x.go v2 + p/x_test.go) →
// future (x.go v3) и ветку dev на future; HEAD возвращается на main.
func bsnapSource(t *testing.T) (dir, base, commit string) {
	t.Helper()
	dir = t.TempDir()
	bsnapGit(t, dir, "init", "-q", "-b", "main")
	bsnapGit(t, dir, "config", "user.name", "t")
	bsnapGit(t, dir, "config", "user.email", "t@local")
	bsnapWrite(t, dir, "p/x.go", "package p\n// v1\n")
	bsnapGit(t, dir, "add", "-A")
	bsnapGit(t, dir, "commit", "-qm", "base")
	base = bsnapGit(t, dir, "rev-parse", "HEAD")
	bsnapWrite(t, dir, "p/x.go", "package p\n// v2\n")
	bsnapWrite(t, dir, "p/x_test.go", "package p\n// test v2\n")
	bsnapGit(t, dir, "add", "-A")
	bsnapGit(t, dir, "commit", "-qm", "fix")
	commit = bsnapGit(t, dir, "rev-parse", "HEAD")
	bsnapWrite(t, dir, "p/x.go", "package p\n// v3 future\n")
	bsnapGit(t, dir, "add", "-A")
	bsnapGit(t, dir, "commit", "-qm", "future secret")
	bsnapGit(t, dir, "branch", "dev")
	bsnapGit(t, dir, "tag", "v1")
	return dir, base, commit
}

func TestTaskSnapshotHasNoHistory(t *testing.T) {
	src, base, commit := bsnapSource(t)
	dst := filepath.Join(t.TempDir(), "snap")
	sha, err := NewRepo(src).TaskSnapshot(context.Background(), dst, base, commit, []string{"p/x_test.go"})
	if err != nil {
		t.Fatalf("TaskSnapshot: %v", err)
	}
	if got := bsnapGit(t, dst, "rev-parse", "HEAD"); got != sha {
		t.Fatalf("SHA снимка %s, HEAD %s", sha, got)
	}
	if n := bsnapGit(t, dst, "rev-list", "--all", "--count"); n != "1" {
		t.Fatalf("коммитов в снимке: %s", n)
	}
	branches := strings.Split(bsnapGit(t, dst, "branch", "-a"), "\n")
	if len(branches) != 1 {
		t.Fatalf("веток в снимке: %v", branches)
	}
	if tags := bsnapGit(t, dst, "tag"); tags != "" {
		t.Fatalf("теги в снимке: %q", tags)
	}
	if remotes := bsnapGit(t, dst, "remote"); remotes != "" {
		t.Fatalf("удалённые репозитории в снимке: %q", remotes)
	}
	if log := bsnapGit(t, dst, "log", "--all", "--format=%s"); strings.Contains(log, "future") || strings.Contains(log, "fix") {
		t.Fatalf("история исходного репозитория в снимке: %q", log)
	}
	if st := bsnapGit(t, dst, "status", "--porcelain"); st != "" {
		t.Fatalf("снимок не чистый: %q", st)
	}
}

func TestTaskSnapshotTestsFromCommitCodeFromBase(t *testing.T) {
	src, base, commit := bsnapSource(t)
	dst := filepath.Join(t.TempDir(), "snap")
	if _, err := NewRepo(src).TaskSnapshot(context.Background(), dst, base, commit, []string{"p/x_test.go"}); err != nil {
		t.Fatalf("TaskSnapshot: %v", err)
	}
	code, _ := os.ReadFile(filepath.Join(dst, "p/x.go"))
	if string(code) != "package p\n// v1\n" {
		t.Fatalf("код не из base: %q", code)
	}
	test, _ := os.ReadFile(filepath.Join(dst, "p/x_test.go"))
	if string(test) != "package p\n// test v2\n" {
		t.Fatalf("тест не из commit: %q", test)
	}
	if tracked := bsnapGit(t, dst, "ls-files"); !strings.Contains(tracked, "p/x_test.go") {
		t.Fatalf("тест не в коммите снимка: %q", tracked)
	}
}

func TestTaskSnapshotLeavesSourceUntouched(t *testing.T) {
	src, base, commit := bsnapSource(t)
	refsBefore := bsnapGit(t, src, "for-each-ref")
	statusBefore := bsnapGit(t, src, "status", "--porcelain")
	headBefore := bsnapGit(t, src, "rev-parse", "HEAD")
	dst := filepath.Join(t.TempDir(), "snap")
	if _, err := NewRepo(src).TaskSnapshot(context.Background(), dst, base, commit, []string{"p/x_test.go"}); err != nil {
		t.Fatalf("TaskSnapshot: %v", err)
	}
	if got := bsnapGit(t, src, "for-each-ref"); got != refsBefore {
		t.Fatalf("ссылки исходного репозитория изменились:\n%s\n---\n%s", refsBefore, got)
	}
	if got := bsnapGit(t, src, "status", "--porcelain"); got != statusBefore {
		t.Fatalf("рабочее дерево исходного репозитория изменилось: %q", got)
	}
	if got := bsnapGit(t, src, "rev-parse", "HEAD"); got != headBefore {
		t.Fatalf("HEAD исходного репозитория сдвинулся")
	}
}

func TestTaskSnapshotMissingTestPath(t *testing.T) {
	src, base, commit := bsnapSource(t)
	dst := filepath.Join(t.TempDir(), "snap")
	_, err := NewRepo(src).TaskSnapshot(context.Background(), dst, base, commit, []string{"p/gone_test.go"})
	if err == nil || !strings.Contains(err.Error(), "p/gone_test.go") {
		t.Fatalf("ожидалась ошибка с путём p/gone_test.go, получено %v", err)
	}
}

func TestTaskSnapshotMissingBase(t *testing.T) {
	src, _, commit := bsnapSource(t)
	dst := filepath.Join(t.TempDir(), "snap")
	missing := "0123456789abcdef0123456789abcdef01234567"
	_, err := NewRepo(src).TaskSnapshot(context.Background(), dst, missing, commit, []string{"p/x_test.go"})
	if err == nil || !strings.Contains(err.Error(), missing) {
		t.Fatalf("ожидалась ошибка с коммитом %s, получено %v", missing, err)
	}
}

func TestTaskSnapshotRejectsNonEmptyDst(t *testing.T) {
	src, base, commit := bsnapSource(t)
	dst := t.TempDir()
	bsnapWrite(t, dst, "keep.txt", "x")
	if _, err := NewRepo(src).TaskSnapshot(context.Background(), dst, base, commit, []string{"p/x_test.go"}); err == nil {
		t.Fatal("непустой каталог снимка должен отвергаться")
	}
	if data, _ := os.ReadFile(filepath.Join(dst, "keep.txt")); string(data) != "x" {
		t.Fatal("содержимое непустого каталога изменено")
	}
}

func TestTaskSnapshotRejectsEscapingPath(t *testing.T) {
	src, base, commit := bsnapSource(t)
	for _, p := range []string{"../x_test.go", "/etc/x_test.go", "p/../../x_test.go"} {
		dst := filepath.Join(t.TempDir(), "snap")
		if _, err := NewRepo(src).TaskSnapshot(context.Background(), dst, base, commit, []string{p}); err == nil {
			t.Fatalf("путь %q должен отвергаться", p)
		}
	}
}
