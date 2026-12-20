package chat

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/openfibe/openfibe/internal/core/gitx"
)

// StageInputs — отпечатки содержимого без текстов файлов. В журнал идёт только Hash.
type StageInputs struct {
	Hash  string
	files map[string][sha256.Size]byte
}

// ChangedStageFiles перечисляет в том числе удалённые файлы.
func ChangedStageFiles(before, after StageInputs) []string {
	var names []string
	for p, h := range before.files {
		if v, ok := after.files[p]; !ok || h != v {
			names = append(names, p)
		}
	}
	for p := range after.files {
		if _, ok := before.files[p]; !ok {
			names = append(names, p)
		}
	}
	slices.Sort(names)
	return names
}

// Вне репозитория правила .gitignore применяет сам Git с временным каталогом
// метаданных. Индекс проекта не трогаем и не используем как источник содержимого.
func inputPaths(ctx context.Context, root string, state gitx.State) ([]string, error) {
	env := gitx.WorktreeEnv()
	if state == gitx.StateMissing {
		return nil, gitx.ErrNotInstalled
	}
	args := []string{"--no-optional-locks"}
	if state == gitx.StateOutside {
		args = append(args, "-c", "core.excludesFile="+os.DevNull)
		dir, err := os.MkdirTemp("", "fibe-inputs-")
		if err != nil {
			return nil, fmt.Errorf("create temporary git directory: %w", err)
		}
		defer os.RemoveAll(dir)
		if _, err = gitx.Run(ctx, dir, env, nil, "init", "-q", "--bare", "--template=", "."); err != nil {
			return nil, fmt.Errorf("prepare git ignore rules: %w", err)
		}
		abs, err := filepath.Abs(root)
		if err != nil {
			return nil, fmt.Errorf("resolve input folder: %w", err)
		}
		env = append(env, "GIT_DIR="+dir, "GIT_WORK_TREE="+abs)
	}
	args = append(args, "ls-files", "-z", "--cached", "--others", "--exclude-standard")
	r, err := gitx.Run(ctx, root, env, nil, args...)
	if err != nil {
		return nil, fmt.Errorf("list stage inputs: %w", err)
	}
	// При недоступном подкаталоге ls-files может завершиться успешно с предупреждением.
	if len(r.Stderr) > 0 {
		return nil, fmt.Errorf("list stage inputs: %s", strings.TrimSpace(string(r.Stderr)))
	}
	return strings.Split(strings.TrimSuffix(string(r.Stdout), "\x00"), "\x00"), nil
}

// CaptureStageInputs читает всю копию независимо от разрешённых путей коммита.
func CaptureStageInputs(ctx context.Context, root string) (StageInputs, error) {
	state, err := gitx.StateOf(ctx, root)
	if err != nil {
		return StageInputs{}, fmt.Errorf("locate stage inputs: %w", err)
	}
	return captureStageInputs(ctx, root, state)
}

func captureStageInputs(ctx context.Context, root string, state gitx.State) (StageInputs, error) {
	return captureFiles(ctx, root, state, false)
}

// Для защиты файлов доработки учитываем и списки задач. На актуальность
// гейта и обычных этапов отметки задач по-прежнему не влияют.
func captureFiles(ctx context.Context, root string, state gitx.State, includeTasks bool) (StageInputs, error) {
	names, err := inputPaths(ctx, root, state)
	if err != nil {
		return StageInputs{}, err
	}
	dir, err := os.OpenRoot(root)
	if err != nil {
		return StageInputs{}, fmt.Errorf("open stage folder: %w", err)
	}
	defer dir.Close()
	files := make(map[string][sha256.Size]byte, len(names))
	buf := make([]byte, 64<<10)
	// Записи индекса могут указывать внутрь каталога, заменённого ссылкой.
	parents := map[string]bool{".": true}
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return StageInputs{}, err
		}
		if name == "" || (!includeTasks && strings.HasPrefix(name, "openspec/changes/") && path.Base(name) == "tasks.md") {
			continue
		}
		if !fs.ValidPath(name) {
			return StageInputs{}, fmt.Errorf("cannot snapshot nested or invalid path %q", name)
		}
		if _, ok := files[name]; ok {
			continue
		}
		parent := path.Dir(name)
		ok, err := inputDirectory(dir, parent, parents)
		if err != nil {
			return StageInputs{}, fmt.Errorf("inspect stage input directory %q: %w", parent, err)
		}
		if !ok {
			continue
		}
		info, err := dir.Lstat(filepath.FromSlash(name))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return StageInputs{}, fmt.Errorf("inspect stage input %q: %w", name, err)
		}
		if info.IsDir() {
			return StageInputs{}, fmt.Errorf("cannot snapshot directory entry %q", name)
		}
		digest, err := inputDigest(ctx, dir, filepath.FromSlash(name), info, buf)
		if err != nil {
			return StageInputs{}, fmt.Errorf("hash stage input %q: %w", name, err)
		}
		files[name] = digest
	}
	sum := sha256.New()
	for _, name := range slices.Sorted(maps.Keys(files)) {
		fmt.Fprintf(sum, "%d:%s", len(name), name)
		digest := files[name]
		sum.Write(digest[:])
	}
	return StageInputs{Hash: hex.EncodeToString(sum.Sum(nil)), files: files}, nil
}

func inputDirectory(root *os.Root, name string, cache map[string]bool) (bool, error) {
	if valid, ok := cache[name]; ok {
		return valid, nil
	}
	valid, err := inputDirectory(root, path.Dir(name), cache)
	if err != nil || !valid {
		return false, err
	}
	info, err := root.Lstat(filepath.FromSlash(name))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	cache[name] = info.IsDir()
	return cache[name], nil
}

func inputDigest(ctx context.Context, root *os.Root, name string, info fs.FileInfo, buf []byte) ([sha256.Size]byte, error) {
	var digest [sha256.Size]byte
	sum := sha256.New()
	fmt.Fprintf(sum, "%o:", info.Mode())
	switch {
	case info.Mode()&fs.ModeSymlink != 0:
		target, err := root.Readlink(name)
		if err != nil {
			return digest, err
		}
		sum.Write([]byte(target))
	case info.Mode().IsRegular():
		f, err := root.Open(name)
		if err != nil {
			return digest, err
		}
		defer f.Close()
		for {
			if err := ctx.Err(); err != nil {
				return digest, err
			}
			n, err := f.Read(buf)
			sum.Write(buf[:n])
			if err == io.EOF {
				break
			}
			if err != nil {
				return digest, err
			}
		}
	default:
		return digest, errors.New("unsupported file type")
	}
	after, err := root.Lstat(name)
	if err != nil {
		return digest, err
	}
	if !os.SameFile(info, after) || after.Mode() != info.Mode() || after.Size() != info.Size() || !after.ModTime().Equal(info.ModTime()) {
		return digest, errors.New("file changed while reading")
	}
	copy(digest[:], sum.Sum(nil))
	return digest, nil
}
