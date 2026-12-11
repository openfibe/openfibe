package snapshot

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// Write — запись пути: Entry из снимка; Entry{} — путь удаляется.
type Write struct {
	Path  string
	Entry Entry
}

// WriteResult — итог записи пути; Err nil — путь записан.
type WriteResult struct {
	Path string
	Err  error
}

// Apply пишет записи в рабочую копию: сначала удаления (на месте удалённого каталога
// может встать файл), затем запись через временный файл и rename. Ошибка пути
// не останавливает остальные. Итоги — в порядке исполнения.
func (r *Repo) Apply(ctx context.Context, writes []Write) []WriteResult {
	ordered := slices.Clone(writes)
	slices.SortStableFunc(ordered, func(a, b Write) int {
		da, db := a.Entry.Mode == "", b.Entry.Mode == ""
		switch {
		case da && !db:
			return -1
		case !da && db:
			return 1
		}
		return strings.Compare(a.Path, b.Path)
	})
	out := make([]WriteResult, 0, len(ordered))
	for _, w := range ordered {
		err := r.applyOne(ctx, w)
		if err != nil {
			err = fmt.Errorf("restore %s: %w", w.Path, err)
		}
		out = append(out, WriteResult{Path: w.Path, Err: err})
	}
	return out
}

func (r *Repo) applyOne(ctx context.Context, w Write) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	rel, err := checkPath(w.Path)
	if err != nil {
		return err
	}
	if err := r.realParents(rel); err != nil {
		return err
	}
	abs := filepath.Join(r.project, filepath.FromSlash(rel))
	if w.Entry.Mode == "" {
		if err := os.Remove(abs); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		r.pruneDirs(rel)
		return nil
	}
	res, err := r.shadow(ctx, nil, "cat-file", "blob", w.Entry.Blob)
	if err != nil {
		return err
	}
	dir := filepath.Dir(abs)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp := filepath.Join(dir, ".fibe-restore-"+randomSuffix())
	switch w.Entry.Mode {
	case "120000":
		err = os.Symlink(string(res.Stdout), tmp)
	case "100644", "100755":
		err = writeTemp(tmp, res.Stdout, filePerm(abs, w.Entry.Mode == "100755"))
	default:
		return fmt.Errorf("unsupported mode %s", w.Entry.Mode)
	}
	if err == nil {
		err = os.Rename(tmp, abs)
	}
	if err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// filePerm — права записываемого файла: прежние права файла на месте (0600 остаётся
// 0600), исполняемость — из снимка; файла не было — 0644 или 0755.
func filePerm(abs string, exec bool) os.FileMode {
	perm := os.FileMode(0o644)
	if info, err := os.Lstat(abs); err == nil && info.Mode().IsRegular() {
		perm = info.Mode().Perm()
	}
	if !exec {
		return perm &^ 0o111
	}
	if perm&0o111 == 0 {
		perm |= (perm & 0o444) >> 2
	}
	return perm
}

func writeTemp(name string, data []byte, perm os.FileMode) error {
	f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	// Права не зависят от umask.
	if err := f.Chmod(perm); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

func randomSuffix() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// realParents — ни один существующий каталог на пути к rel не ссылка: запись не уходит за корень.
func (r *Repo) realParents(rel string) error {
	cur := r.project
	parts := strings.Split(rel, "/")
	for _, part := range parts[:len(parts)-1] {
		cur = filepath.Join(cur, part)
		info, err := os.Lstat(cur)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%s is a symbolic link", strings.TrimPrefix(cur, r.project+string(filepath.Separator)))
		}
	}
	return nil
}

// pruneDirs удаляет опустевшие каталоги над rel до корня.
func (r *Repo) pruneDirs(rel string) {
	for dir := path.Dir(rel); dir != "."; dir = path.Dir(dir) {
		if os.Remove(filepath.Join(r.project, filepath.FromSlash(dir))) != nil {
			return
		}
	}
}
