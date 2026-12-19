package gitx_test

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"

	"github.com/openfibe/openfibe/internal/core/gitx"
)

func p47Repo(t *testing.T, args ...string) string {
	t.Helper()
	d := t.TempDir()
	cmd := append([]string{"init", "-q"}, args...)
	cmd = append(cmd, d)
	if out, err := exec.Command("git", cmd...).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	return d
}

// Конкурентные вызовы For для одного репозитория возвращают один указатель.
func TestProbe47ConcurrentForSamePointer(t *testing.T) {
	d := p47Repo(t)
	l := gitx.NewWorktreeLocks()
	const n = 16
	res := make([]*sync.Mutex, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			m, err := l.For(context.Background(), d)
			if err != nil {
				t.Errorf("for: %v", err)
			}
			res[i] = m
		}(i)
	}
	wg.Wait()
	for i := 1; i < n; i++ {
		if res[i] != res[0] || res[i] == nil {
			t.Fatalf("pointer mismatch at %d", i)
		}
	}
}

// Для несуществующего каталога — ошибка, не паника.
func TestProbe47MissingDir(t *testing.T) {
	l := gitx.NewWorktreeLocks()
	m, err := l.For(context.Background(), filepath.Join(t.TempDir(), "nope"))
	if err == nil || m != nil {
		t.Fatalf("expected error, got %v %v", m, err)
	}
}

// Bare-репозиторий: ключ стабилен либо ошибка *GitError.
func TestProbe47Bare(t *testing.T) {
	d := p47Repo(t, "--bare")
	l := gitx.NewWorktreeLocks()
	a, err := l.For(context.Background(), d)
	if err != nil {
		var ge *gitx.GitError
		if !errors.As(err, &ge) {
			t.Fatalf("non-GitError: %v", err)
		}
		return
	}
	b, _ := l.For(context.Background(), d)
	if a != b {
		t.Fatal("bare pointers differ")
	}
}
