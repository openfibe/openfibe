package snapshot

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/openfibe/openfibe/internal/core/gitx"
)

// Existing — теневой репозиторий проекта, если он уже есть; самого проекта может
// уже не быть (тогда путь берётся как есть). Нового репозитория не создаёт.
func Existing(root, project string) (*Repo, bool, error) {
	abs, err := filepath.Abs(project)
	if err != nil {
		return nil, false, fmt.Errorf("absolute path %q: %w", project, err)
	}
	resolved, err := resolveGone(abs)
	if err != nil {
		return nil, false, fmt.Errorf("project path %q: %w", abs, err)
	}
	sum := sha256.Sum256([]byte(resolved))
	r := &Repo{project: resolved, gitDir: filepath.Join(root, hex.EncodeToString(sum[:])+".git")}
	if _, err := os.Stat(filepath.Join(r.gitDir, "HEAD")); errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	} else if err != nil {
		return nil, false, fmt.Errorf("check snapshot repository: %w", err)
	}
	return r, true, nil
}

// resolveGone раскрывает ссылки в пути, части которого уже нет: раскрывается
// ближайший существующий предок, остаток дописывается как есть.
func resolveGone(abs string) (string, error) {
	var rest []string
	for p := abs; ; p = filepath.Dir(p) {
		resolved, err := filepath.EvalSymlinks(p)
		if err == nil {
			return filepath.Join(append([]string{resolved}, rest...)...), nil
		}
		if !errors.Is(err, os.ErrNotExist) || filepath.Dir(p) == p {
			return "", err
		}
		rest = append([]string{filepath.Base(p)}, rest...)
	}
}

// bare — git только над теневым репозиторием, из его каталога: проекта может не быть.
func (r *Repo) bare(ctx context.Context, stdin []byte, args ...string) error {
	res, err := gitx.Run(ctx, r.gitDir, cleanEnv("GIT_DIR="+r.gitDir), stdin, args...)
	if err != nil {
		return fmt.Errorf("git %s: %w (%s)", args[0], err, strings.TrimSpace(string(res.Stderr)))
	}
	return nil
}

// Forget убирает ссылки снимков под prefix (refs/fibe/…/) и возвращает их число;
// объекты остаются до Prune.
func (r *Repo) Forget(ctx context.Context, prefix string) (int, error) {
	if !strings.HasPrefix(prefix, "refs/fibe/") || !strings.HasSuffix(prefix, "/") || len(prefix) == len("refs/fibe/") {
		return 0, fmt.Errorf("forget snapshots: prefix %q is not refs/fibe/<name>/", prefix)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	res, err := gitx.Run(ctx, r.gitDir, cleanEnv("GIT_DIR="+r.gitDir), nil, "for-each-ref", "--format=%(refname)", prefix)
	if err != nil {
		return 0, fmt.Errorf("forget snapshots: %w (%s)", err, strings.TrimSpace(string(res.Stderr)))
	}
	refs := strings.Fields(string(res.Stdout))
	if len(refs) == 0 {
		return 0, nil
	}
	var in bytes.Buffer
	for _, ref := range refs {
		fmt.Fprintf(&in, "delete %s\n", ref)
	}
	if err := r.bare(ctx, in.Bytes(), "update-ref", "--stdin"); err != nil {
		return 0, fmt.Errorf("forget snapshots: %w", err)
	}
	return len(refs), nil
}

// Prune удаляет объекты, недостижимые из ссылок и индекса теневого репозитория.
// Под мьютексом Repo: снимок, ещё не получивший ссылку, не пропадёт.
func (r *Repo) Prune(ctx context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.bare(ctx, nil, "gc", "--prune=now", "--quiet"); err != nil {
		return fmt.Errorf("prune snapshots: %w", err)
	}
	return nil
}

// Size — байты файлов теневого репозитория; нет репозитория — 0.
func (r *Repo) Size() (int64, error) {
	var n int64
	err := filepath.WalkDir(r.gitDir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type().IsRegular() {
			info, err := d.Info()
			if err != nil {
				return err
			}
			n += info.Size()
		}
		return nil
	})
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("measure snapshots: %w", err)
	}
	return n, nil
}

// Remove удаляет теневой репозиторий целиком; проект не трогает. Под мьютексом
// Repo, как Prune: снимок в процессе не пишет в удаляемый каталог.
func (r *Repo) Remove() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := os.RemoveAll(r.gitDir); err != nil {
		return fmt.Errorf("remove snapshots: %w", err)
	}
	return nil
}
