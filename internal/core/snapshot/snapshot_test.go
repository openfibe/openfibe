package snapshot_test

import (
	"bytes"
	"context"
	"crypto/sha1"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/openfibe/openfibe/internal/core/snapshot"
)

// snpGit — git в каталоге dir с чистыми настройками; падение — Fatal.
func snpGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func snpWrite(t *testing.T, root, rel string, data string, mode os.FileMode) {
	t.Helper()
	p := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(data), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, mode); err != nil {
		t.Fatal(err)
	}
}

// snpProject — репозиторий пользователя с коммитом; глобальный конфиг — свой пустой файл.
func snpProject(t *testing.T) string {
	t.Helper()
	global := filepath.Join(t.TempDir(), "gitconfig")
	if err := os.WriteFile(global, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", global)
	t.Setenv("FIBE_SNAPSHOTS", "")
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	snpGit(t, dir, "init", "-q", "-b", "main")
	snpWrite(t, dir, "a.go", "package a\n", 0o644)
	snpGit(t, dir, "add", "-A")
	snpGit(t, dir, "commit", "-qm", "init")
	return dir
}

func snpOpen(t *testing.T, project string) *snapshot.Repo {
	t.Helper()
	r, err := snapshot.Open(context.Background(), filepath.Join(t.TempDir(), "snapshots"), project)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func snpTake(t *testing.T, r *snapshot.Repo, ref string, force ...string) snapshot.Snapshot {
	t.Helper()
	s, err := r.Take(context.Background(), ref, force)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func snpEntries(t *testing.T, r *snapshot.Repo, tree string, paths ...string) map[string]snapshot.Entry {
	t.Helper()
	m, err := r.Entries(context.Background(), tree, paths)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// snpBlob — идентификатор блоба git (sha1) для данных.
func snpBlob(data string) string {
	return fmt.Sprintf("%x", sha1.Sum([]byte(fmt.Sprintf("blob %d\x00%s", len(data), data))))
}

func TestTakeKeepsBytesDespiteAttributes(t *testing.T) {
	dir := snpProject(t)
	snpWrite(t, dir, ".gitattributes", "*.txt text eol=crlf\n*.bin filter=lfs\n*.id ident\n", 0o644)
	snpWrite(t, dir, "crlf.txt", "a\r\nb\r\n", 0o644)
	snpWrite(t, dir, "lf.txt", "a\nb\n", 0o644)
	snpWrite(t, dir, "x.bin", "raw\r\n", 0o644)
	snpWrite(t, dir, "x.id", "$Id: abc $\n", 0o644)
	snpGit(t, dir, "config", "core.autocrlf", "true")
	snpGit(t, dir, "config", "filter.lfs.clean", "false")
	snpGit(t, dir, "config", "filter.lfs.required", "true")
	r := snpOpen(t, dir)
	s := snpTake(t, r, "")
	e := snpEntries(t, r, s.Tree, "crlf.txt", "lf.txt", "x.bin", "x.id")
	for p, want := range map[string]string{"crlf.txt": "a\r\nb\r\n", "lf.txt": "a\nb\n", "x.bin": "raw\r\n", "x.id": "$Id: abc $\n"} {
		if e[p].Blob != snpBlob(want) || e[p].Mode != "100644" {
			t.Errorf("%s: %+v, ждали блоб %s", p, e[p], snpBlob(want))
		}
	}
}

func TestTakeKeepsModeAndSymlinks(t *testing.T) {
	dir := snpProject(t)
	snpWrite(t, dir, "run.sh", "#!/bin/sh\n", 0o755)
	if err := os.Symlink("a.go", filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../outside", filepath.Join(dir, "out")); err != nil {
		t.Fatal(err)
	}
	snpGit(t, dir, "config", "core.fileMode", "false")
	snpGit(t, dir, "config", "core.symlinks", "false")
	r := snpOpen(t, dir)
	s := snpTake(t, r, "")
	e := snpEntries(t, r, s.Tree, "run.sh", "link", "out", "a.go")
	want := map[string]snapshot.Entry{
		"run.sh": {Mode: "100755", Blob: snpBlob("#!/bin/sh\n")},
		"link":   {Mode: "120000", Blob: snpBlob("a.go")},
		"out":    {Mode: "120000", Blob: snpBlob("../outside")},
		"a.go":   {Mode: "100644", Blob: snpBlob("package a\n")},
	}
	for p, w := range want {
		if e[p] != w {
			t.Errorf("%s: %+v, ждали %+v", p, e[p], w)
		}
	}
}

func TestTakeIgnoreRules(t *testing.T) {
	dir := snpProject(t)
	snpWrite(t, dir, ".gitignore", "dist/\n*.local.yaml\n", 0o644)
	snpWrite(t, dir, "dist/app.js", "1", 0o644)
	snpWrite(t, dir, "config.local.yaml", "secret: 1\n", 0o644)
	snpWrite(t, dir, "excluded.txt", "x", 0o644)
	snpWrite(t, dir, ".git/info/exclude", "excluded.txt\n", 0o644)
	global := filepath.Join(t.TempDir(), "ignore")
	snpWrite(t, filepath.Dir(global), "ignore", "*.swp\n", 0o644)
	snpGit(t, dir, "config", "--global", "core.excludesFile", global)
	snpWrite(t, dir, "a.go.swp", "x", 0o644)
	snpWrite(t, dir, ".fibe/runs/x/report.json", "{}", 0o644)
	snpWrite(t, dir, "new.go", "package a\n", 0o644)
	r := snpOpen(t, dir)
	s := snpTake(t, r, "")
	e := snpEntries(t, r, s.Tree, "dist/app.js", "config.local.yaml", "excluded.txt", "a.go.swp", ".fibe/runs/x/report.json", "new.go", ".gitignore")
	for _, p := range []string{"dist/app.js", "config.local.yaml", "excluded.txt", "a.go.swp", ".fibe/runs/x/report.json"} {
		if e[p].Mode != "" {
			t.Errorf("%s попал в снимок: %+v", p, e[p])
		}
	}
	for _, p := range []string{"new.go", ".gitignore"} {
		if e[p].Mode == "" {
			t.Errorf("%s не попал в снимок", p)
		}
	}
	// Инструмент правки записал игнорируемый файл — он в снимке и дальше.
	s = snpTake(t, r, "", "config.local.yaml")
	if snpEntries(t, r, s.Tree, "config.local.yaml")["config.local.yaml"].Blob != snpBlob("secret: 1\n") {
		t.Error("названный файл не попал в снимок")
	}
	snpWrite(t, dir, "config.local.yaml", "secret: 2\n", 0o644)
	s = snpTake(t, r, "")
	if snpEntries(t, r, s.Tree, "config.local.yaml")["config.local.yaml"].Blob != snpBlob("secret: 2\n") {
		t.Error("однажды взятый игнорируемый файл выпал из снимка")
	}
}

func TestTakeLargeNewFiles(t *testing.T) {
	dir := snpProject(t)
	big := strings.Repeat("x", snapshot.MaxNewFile+1)
	snpWrite(t, dir, "tracked.bin", big, 0o644)
	snpGit(t, dir, "add", "tracked.bin")
	snpGit(t, dir, "commit", "-qm", "big")
	snpWrite(t, dir, "big.bin", big, 0o644)
	snpWrite(t, dir, "edge.bin", big[:snapshot.MaxNewFile], 0o644)
	snpWrite(t, dir, "tool.bin", big, 0o644)
	r := snpOpen(t, dir)
	s := snpTake(t, r, "", "tool.bin")
	e := snpEntries(t, r, s.Tree, "tracked.bin", "big.bin", "edge.bin", "tool.bin")
	if e["big.bin"].Mode != "" || !slices.Equal(s.Skipped, []string{"big.bin"}) {
		t.Errorf("большой новый файл: %+v, пропущены %v", e["big.bin"], s.Skipped)
	}
	for _, p := range []string{"tracked.bin", "edge.bin", "tool.bin"} {
		if e[p].Mode == "" {
			t.Errorf("%s не попал в снимок", p)
		}
	}
}

func TestTakeNestedRepositories(t *testing.T) {
	dir := snpProject(t)
	snpWrite(t, dir, "vendor/empty/f.go", "x", 0o644)
	snpGit(t, filepath.Join(dir, "vendor/empty"), "init", "-q")
	snpWrite(t, dir, "vendor/full/g.go", "y", 0o644)
	snpGit(t, filepath.Join(dir, "vendor/full"), "init", "-q")
	snpGit(t, filepath.Join(dir, "vendor/full"), "add", "-A")
	snpGit(t, filepath.Join(dir, "vendor/full"), "commit", "-qm", "x")
	snpWrite(t, dir, "vendor/plain.go", "z", 0o644)
	r := snpOpen(t, dir)
	s := snpTake(t, r, "", "vendor/full/g.go")
	if !slices.Equal(s.Nested, []string{"vendor/empty/", "vendor/full/"}) {
		t.Errorf("вложенные: %v", s.Nested)
	}
	e := snpEntries(t, r, s.Tree, "vendor/empty/f.go", "vendor/full/g.go", "vendor/full", "vendor/plain.go")
	if e["vendor/empty/f.go"].Mode != "" || e["vendor/full/g.go"].Mode != "" || e["vendor/full"].Mode != "" || e["vendor/plain.go"].Mode == "" {
		t.Errorf("записи: %+v", e)
	}
}

// Снимок не меняет репозиторий пользователя: индекс, HEAD, ссылки, stash, файлы.
func TestTakeLeavesUserRepository(t *testing.T) {
	dir := snpProject(t)
	snpWrite(t, dir, "a.go", "package a // staged\n", 0o644)
	snpGit(t, dir, "add", "a.go")
	snpWrite(t, dir, "a.go", "package a // unstaged\n", 0o644)
	snpWrite(t, dir, "b.go", "package a // stash\n", 0o644)
	snpGit(t, dir, "add", "b.go")
	snpGit(t, dir, "stash", "push", "-q", "--", "b.go")
	snpWrite(t, dir, "untracked.go", "u", 0o644)
	snpGit(t, dir, "status", "--porcelain") // индекс обновлён до сравнения
	before := snpState(t, dir)
	r := snpOpen(t, dir)
	snpTake(t, r, "refs/fibe/s/1", "untracked.go")
	snpTake(t, r, "refs/fibe/s/2")
	if after := snpState(t, dir); after != before {
		t.Errorf("репозиторий пользователя изменился:\n%s\n---\n%s", before, after)
	}
	if _, err := os.Stat(filepath.Join(dir, ".git", "refs", "fibe")); !os.IsNotExist(err) {
		t.Errorf("ссылки снимков в репозитории пользователя: %v", err)
	}
}

// snpState — побайтное состояние .git пользователя без журналов и содержимое рабочих файлов.
func snpState(t *testing.T, dir string) string {
	t.Helper()
	var b strings.Builder
	err := filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		if info.IsDir() || strings.HasPrefix(rel, filepath.Join(".git", "logs")) {
			return nil
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		fmt.Fprintf(&b, "%s %v %x %d\n", rel, info.Mode(), sha1.Sum(data), info.ModTime().UnixNano())
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func TestTakeLinkedWorktreeAndPlainDirectory(t *testing.T) {
	dir := snpProject(t)
	wt := filepath.Join(t.TempDir(), "wt")
	snpGit(t, dir, "worktree", "add", "-q", wt)
	wt, _ = filepath.EvalSymlinks(wt)
	snpWrite(t, wt, "n.go", "n", 0o644)
	snpWrite(t, dir, ".git/info/exclude", "n.go\n", 0o644)
	r := snpOpen(t, wt)
	s := snpTake(t, r, "")
	e := snpEntries(t, r, s.Tree, ".git", "a.go", "n.go")
	if e[".git"].Mode != "" || e["a.go"].Mode == "" || e["n.go"].Mode != "" {
		t.Errorf("связанная рабочая копия: %+v", e)
	}
	plain := t.TempDir()
	snpWrite(t, plain, "p.txt", "p", 0o644)
	r = snpOpen(t, plain)
	s = snpTake(t, r, "")
	if snpEntries(t, r, s.Tree, "p.txt")["p.txt"].Mode == "" {
		t.Error("каталог без git: файл не в снимке")
	}
}

func TestTakeRejectsForcedOutsidePaths(t *testing.T) {
	dir := snpProject(t)
	snpWrite(t, dir, ".fibe/x", "x", 0o644)
	r := snpOpen(t, dir)
	for _, p := range []string{".git/config", ".fibe/x", ".fibe", "./.fibe", "../x", "/etc/passwd", "a/../../x"} {
		if _, err := r.Take(context.Background(), "", []string{p}); err == nil {
			t.Errorf("%s: снимок без ошибки", p)
		}
	}
	// Названный путь, которого нет (удалён инструментом), — не ошибка.
	if _, err := r.Take(context.Background(), "", []string{"gone.go"}); err != nil {
		t.Errorf("удалённый путь: %v", err)
	}
}

func TestChangesEntriesPatchHas(t *testing.T) {
	dir := snpProject(t)
	snpWrite(t, dir, "b.go", "b\n", 0o644)
	r := snpOpen(t, dir)
	one := snpTake(t, r, "refs/fibe/s/1")
	snpWrite(t, dir, "a.go", "package a\n// x\n", 0o755)
	if err := os.Remove(filepath.Join(dir, "b.go")); err != nil {
		t.Fatal(err)
	}
	snpWrite(t, dir, "dir/c.go", "c\n", 0o644)
	snpWrite(t, dir, "bin.dat", "\x00\x01", 0o644)
	two := snpTake(t, r, "refs/fibe/s/2")
	ctx := context.Background()
	ch, err := r.Changes(ctx, one.Tree, two.Tree)
	if err != nil {
		t.Fatal(err)
	}
	want := []snapshot.Change{
		{Path: "a.go", Old: snapshot.Entry{Mode: "100644", Blob: snpBlob("package a\n")}, New: snapshot.Entry{Mode: "100755", Blob: snpBlob("package a\n// x\n")}},
		{Path: "b.go", Old: snapshot.Entry{Mode: "100644", Blob: snpBlob("b\n")}},
		{Path: "bin.dat", New: snapshot.Entry{Mode: "100644", Blob: snpBlob("\x00\x01")}},
		{Path: "dir/c.go", New: snapshot.Entry{Mode: "100644", Blob: snpBlob("c\n")}},
	}
	if !slices.Equal(ch, want) {
		t.Errorf("изменения:\n%+v\nждали\n%+v", ch, want)
	}
	patch, err := r.Patch(ctx, one.Tree, two.Tree, []string{"a.go", "bin.dat"})
	if err != nil || !strings.Contains(patch, "+// x") || strings.Contains(patch, "b.go") || !strings.Contains(patch, "bin.dat") {
		t.Errorf("диф: %v\n%s", err, patch)
	}
	if ok, err := r.Has(ctx, two.Tree); !ok || err != nil {
		t.Errorf("Has: %v %v", ok, err)
	}
	if ok, err := r.Has(ctx, strings.Repeat("1", len(two.Tree))); ok || err != nil {
		t.Errorf("Has чужого: %v %v", ok, err)
	}
}

// Переменные git пользователя не уводят снимки в чужой репозиторий.
func TestTakeIgnoresUserGitEnvironment(t *testing.T) {
	dir := snpProject(t)
	r := snpOpen(t, dir)
	t.Setenv("GIT_OBJECT_DIRECTORY", filepath.Join(t.TempDir(), "missing"))
	t.Setenv("GIT_INDEX_FILE", filepath.Join(dir, ".git", "index"))
	before := snpState(t, dir)
	s, err := r.Take(context.Background(), "refs/fibe/s/1", nil)
	if err != nil {
		t.Fatal(err)
	}
	if e := snpEntries(t, r, s.Tree, "a.go"); e["a.go"].Blob != snpBlob("package a\n") {
		t.Errorf("снимок: %+v", e)
	}
	if after := snpState(t, dir); after != before {
		t.Error("репозиторий пользователя изменился")
	}
}

// Снимок со ссылкой переживает уборку теневого репозитория, без ссылки — нет.
func TestTakeRefSurvivesGC(t *testing.T) {
	dir := snpProject(t)
	root := filepath.Join(t.TempDir(), "snapshots")
	r, err := snapshot.Open(context.Background(), root, dir)
	if err != nil {
		t.Fatal(err)
	}
	snpWrite(t, dir, "kept.go", "kept", 0o644)
	kept := snpTake(t, r, "refs/fibe/s/1")
	snpWrite(t, dir, "kept.go", "lost", 0o644)
	lost := snpTake(t, r, "")
	shadow, _ := filepath.Glob(filepath.Join(root, "*.git"))
	cmd := exec.Command("git", "--git-dir="+shadow[0], "-c", "gc.reflogExpire=now", "-c", "gc.reflogExpireUnreachable=now", "gc", "-q", "--prune=now")
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("gc: %v %s", err, out)
	}
	// Индекс теневого держит последний снимок: подменяем его, чтобы дерево стало недостижимым.
	if err := os.Remove(filepath.Join(shadow[0], "index")); err != nil {
		t.Fatal(err)
	}
	cmd = exec.Command("git", "--git-dir="+shadow[0], "gc", "-q", "--prune=now")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("gc: %v %s", err, out)
	}
	ctx := context.Background()
	if ok, err := r.Has(ctx, kept.Tree); !ok || err != nil {
		t.Errorf("снимок со ссылкой: %v %v", ok, err)
	}
	if ok, err := r.Has(ctx, lost.Tree); ok || err != nil {
		t.Errorf("снимок без ссылки: %v %v", ok, err)
	}
}

// Параллельные снимки одного проекта не мешают друг другу.
func TestTakeConcurrent(t *testing.T) {
	dir := snpProject(t)
	r := snpOpen(t, dir)
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := r.Take(context.Background(), fmt.Sprintf("refs/fibe/s/%d", i), nil)
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Error(err)
		}
	}
}

// Снимки лежат вне проекта, теневой репозиторий закрыт для чужих.
func TestOpenLayout(t *testing.T) {
	dir := snpProject(t)
	root := filepath.Join(t.TempDir(), "snapshots")
	if _, err := snapshot.Open(context.Background(), root, dir); err != nil {
		t.Fatal(err)
	}
	ents, err := os.ReadDir(root)
	if err != nil || len(ents) != 1 || !strings.HasSuffix(ents[0].Name(), ".git") || len(ents[0].Name()) != 64+4 {
		t.Fatalf("раскладка: %v %v", ents, err)
	}
	for _, p := range []string{root, filepath.Join(root, ents[0].Name())} {
		if info, err := os.Stat(p); err != nil || info.Mode().Perm() != 0o700 {
			t.Errorf("%s: %v %v", p, info.Mode(), err)
		}
	}
	if out := snpGit(t, dir, "status", "--porcelain"); !bytes.Equal([]byte(out), nil) {
		t.Errorf("в проекте появились файлы: %q", out)
	}
	t.Setenv("FIBE_SNAPSHOTS", "/x/y")
	if p, err := snapshot.DefaultRoot(); p != "/x/y" || err != nil {
		t.Errorf("DefaultRoot: %s %v", p, err)
	}
}

// Проект — подкаталог репозитория: правила игнорирования выше проекта действуют,
// пути с особыми знаками исключаются буквально.
func TestTakeSubdirectoryProject(t *testing.T) {
	root := snpProject(t)
	snpWrite(t, root, ".gitignore", "dist/\n*.log\nnode_modules/\n", 0o644)
	snpWrite(t, filepath.Join(root, ".git", "info"), "exclude", "/web/tmp/\n/src/\n", 0o644)
	dir := filepath.Join(root, "web")
	snpWrite(t, dir, "a.go", "a", 0o644)
	snpWrite(t, dir, "dist/app.js", "js", 0o644)
	snpWrite(t, dir, "x.log", "log", 0o644)
	snpWrite(t, dir, "[ab].log", "log", 0o644)
	snpWrite(t, dir, "a.log.txt", "txt", 0o644)
	snpWrite(t, dir, "tmp/t.txt", "t", 0o644)
	snpWrite(t, dir, "node_modules/m/index.js", "m", 0o644)
	snpWrite(t, dir, "src/tmp/s.txt", "s", 0o644)
	r := snpOpen(t, dir)
	s := snpTake(t, r, "", "dist/forced.js")
	got := snpEntries(t, r, s.Tree, "a.go", "dist/app.js", "x.log", "[ab].log", "a.log.txt", "tmp/t.txt", "node_modules/m/index.js", "src/tmp/s.txt")
	for p, want := range map[string]bool{"a.go": true, "a.log.txt": true, "src/tmp/s.txt": true,
		"dist/app.js": false, "x.log": false, "[ab].log": false, "tmp/t.txt": false, "node_modules/m/index.js": false} {
		if (got[p].Mode != "") != want {
			t.Errorf("%s: в снимке %v, ждали %v", p, got[p].Mode != "", want)
		}
	}
	// Записанный инструментом игнорируемый файл входит.
	snpWrite(t, dir, "dist/forced.js", "f", 0o644)
	s = snpTake(t, r, "", "dist/forced.js")
	if e := snpEntries(t, r, s.Tree, "dist/forced.js", "dist/app.js"); e["dist/forced.js"].Mode == "" || e["dist/app.js"].Mode != "" {
		t.Errorf("forced: %+v", e)
	}
}
