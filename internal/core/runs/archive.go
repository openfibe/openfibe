package runs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// ArchiveManifest сверяет все файлы известных прогонов, в том числе без отчёта.
// При заданном dst одновременно создаёт копию в новом закрытом каталоге.
func ArchiveManifest(ctx context.Context, root string, ids map[string]bool, dst string) (string, error) {
	sum := sha256.New()
	dir, err := os.OpenRoot(root)
	if err != nil {
		return "", err
	}
	defer dir.Close()
	if st, e := dir.Lstat(".fibe"); errors.Is(e, os.ErrNotExist) {
		return hex.EncodeToString(sum.Sum(nil)), nil
	} else if e != nil || !st.IsDir() {
		return "", errors.New("check .fibe directory")
	}
	hashes := map[string]string{}
	reports := map[string]bool{}
	err = fs.WalkDir(dir.FS(), ".fibe", func(path string, d fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if path == ".fibe" || path == ".fibe/runs" || path == ".fibe/wt" {
			if !d.IsDir() {
				return fmt.Errorf("unexpected file: %s", path)
			}
			return nil
		}
		suffix, ok := strings.CutPrefix(path, ".fibe/runs/")
		id, file, _ := strings.Cut(suffix, "/")
		if !ok || !ids[id] || d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("unowned file or link: %s", path)
		}
		if d.IsDir() {
			fmt.Fprintf(sum, "dir %q\n", path)
			if dst != "" {
				return os.MkdirAll(filepath.Join(dst, path), 0700)
			}
			return nil
		}
		info, e := d.Info()
		if e != nil {
			return e
		}
		if !info.Mode().IsRegular() || file == "" {
			return fmt.Errorf("unexpected run file %s", path)
		}
		in, e := dir.Open(path)
		if e != nil {
			return e
		}
		defer in.Close()
		check, e := in.Stat()
		if e != nil || !os.SameFile(info, check) {
			return fmt.Errorf("run file changed: %s", path)
		}
		h := sha256.New()
		var writer io.Writer = h
		var out *os.File
		if dst != "" {
			out, e = os.OpenFile(filepath.Join(dst, path), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if e != nil {
				return e
			}
			writer = io.MultiWriter(h, out)
		}
		n, e := io.Copy(writer, in)
		if out != nil {
			e = errors.Join(e, out.Sync(), out.Close())
		}
		if e != nil || n != info.Size() {
			return errors.Join(e, fmt.Errorf("archive run file %s", path))
		}
		hashes[suffix] = hex.EncodeToString(h.Sum(nil))
		fmt.Fprintf(sum, "%q %d %s\n", path, n, hashes[suffix])
		if file == "report.json" {
			reports[id] = true
		}
		return nil
	})
	if err != nil {
		return "", fmt.Errorf("inspect run artifacts: %w", err)
	}
	for id := range reports {
		detail, e := Load(ctx, root, id)
		if e != nil {
			return "", e
		}
		if detail.Report.TaskID != "" && detail.Report.TaskID != id {
			return "", fmt.Errorf("report belongs to another run: %s", id)
		}
		for file, want := range detail.Report.ArtifactSHA256 {
			if want == "" || hashes[id+"/"+file] != want {
				return "", fmt.Errorf("checksum mismatch for run %s file %s", id, file)
			}
		}
	}
	return hex.EncodeToString(sum.Sum(nil)), nil
}
