package files

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/openfibe/openfibe/internal/core/gitx"
)

// maxWalk — сколько файлов просматривает поиск в папке вне git.
const maxWalk = 50000

// outside — проект вне репозитория git или программы git нет: дерево и поиск
// обходятся без неё.
func outside(ctx context.Context, root string) (bool, error) {
	st, err := gitx.StateOf(ctx, root)
	if err != nil {
		return false, err
	}
	return st == gitx.StateOutside || st == gitx.StateMissing, nil
}

// noisePaths — какие из путей лежат в каталоге зависимостей или кэша.
func noisePaths(paths []string) []bool {
	out := make([]bool, len(paths))
	for i, p := range paths {
		out[i] = slices.ContainsFunc(strings.Split(p, "/"), gitx.IsNoiseDir)
	}
	return out
}

// Walk — обычные файлы папки root вне git, не больше limit, по имени: без .git, .fibe и
// каталогов зависимостей. Ссылки не проходятся, нечитаемый каталог пропускается.
func Walk(ctx context.Context, root string, limit int) ([]string, error) {
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, fmt.Errorf("walk project: %w", err)
	}
	var out []string
	err = filepath.WalkDir(realRoot, func(p string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			if p == realRoot {
				return err
			}
			return nil
		}
		if d.IsDir() {
			if n := d.Name(); p != realRoot && (n == ".git" || n == ".fibe" || gitx.IsNoiseDir(n)) {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(realRoot, p)
		if err != nil {
			return err
		}
		if out = append(out, filepath.ToSlash(rel)); len(out) == limit {
			return fs.SkipAll
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("walk project: %w", err)
	}
	slices.Sort(out)
	return out, nil
}

// grepWalk — Grep обходом папки: файлы больше MaxView и двоичные пропускаются.
func grepWalk(ctx context.Context, root, query string, caseSensitive bool) (Matches, error) {
	paths, err := Walk(ctx, root, maxWalk)
	if err != nil {
		return Matches{}, fmt.Errorf("search: %w", err)
	}
	out := Matches{Truncated: len(paths) == maxWalk}
	fold := func(s string) string { return s }
	if !caseSensitive {
		fold = strings.ToLower
	}
	want := fold(query)
	for _, p := range paths {
		if ctx.Err() != nil {
			return Matches{}, ctx.Err()
		}
		full := filepath.Join(root, filepath.FromSlash(p))
		if info, err := os.Lstat(full); err != nil || !info.Mode().IsRegular() || info.Size() > MaxView {
			continue
		}
		data, err := os.ReadFile(full)
		if err != nil || bytes.IndexByte(data[:min(len(data), binarySniff)], 0) >= 0 {
			continue
		}
		n, found := 0, 0
		for line := range strings.SplitSeq(string(data), "\n") {
			n++
			if !strings.Contains(fold(line), want) {
				continue
			}
			if len(line) > MaxMatchText {
				line = string(cutRunes([]byte(line[:MaxMatchText]))) + "…"
			}
			if out.Matches = append(out.Matches, Match{Path: p, Line: n, Text: line}); len(out.Matches) > MaxMatches {
				out.Matches, out.Truncated = out.Matches[:MaxMatches], true
				return out, nil
			}
			if found++; found == MaxPerFile {
				out.Truncated = true
				break
			}
		}
	}
	return out, nil
}
