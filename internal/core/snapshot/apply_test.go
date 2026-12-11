package snapshot_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/openfibe/openfibe/internal/core/snapshot"
)

func snpRead(t *testing.T, root, rel string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, rel))
	if err != nil {
		return "<нет>"
	}
	return string(data)
}

// Apply возвращает записи снимка: содержимое, режим, ссылки, удаление и пустые каталоги.
func TestApplyRestoresEntries(t *testing.T) {
	dir := snpProject(t)
	snpWrite(t, dir, "a.go", "a\r\n0", 0o644)
	snpWrite(t, dir, "run.sh", "#!/bin/sh\n", 0o755)
	snpWrite(t, dir, "keep/k.go", "k", 0o644)
	if err := os.Symlink("a.go", filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	r := snpOpen(t, dir)
	before := snpTake(t, r, "refs/fibe/s/1")
	snpWrite(t, dir, "a.go", "changed", 0o644)
	if err := os.Chmod(filepath.Join(dir, "run.sh"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	snpWrite(t, dir, "link", "now a file", 0o644)
	if err := os.Remove(filepath.Join(dir, "keep/k.go")); err != nil {
		t.Fatal(err)
	}
	snpWrite(t, dir, "gen/deep/new.go", "new", 0o644)
	snpWrite(t, dir, "keep/other.txt", "user", 0o644)
	after := snpTake(t, r, "")
	ctx := context.Background()
	changes, err := r.Changes(ctx, before.Tree, after.Tree)
	if err != nil {
		t.Fatal(err)
	}
	var writes []snapshot.Write
	for _, c := range changes {
		if c.Path == "keep/other.txt" {
			continue
		}
		writes = append(writes, snapshot.Write{Path: c.Path, Entry: c.Old})
	}
	for _, res := range r.Apply(ctx, writes) {
		if res.Err != nil {
			t.Errorf("%s: %v", res.Path, res.Err)
		}
	}
	if got := snpRead(t, dir, "a.go"); got != "a\r\n0" {
		t.Errorf("a.go: %q", got)
	}
	if info, err := os.Stat(filepath.Join(dir, "run.sh")); err != nil || info.Mode().Perm()&0o100 == 0 {
		t.Errorf("run.sh не исполняемый: %v %v", info.Mode(), err)
	}
	if target, err := os.Readlink(filepath.Join(dir, "link")); err != nil || target != "a.go" {
		t.Errorf("link: %q %v", target, err)
	}
	if got := snpRead(t, dir, "keep/k.go"); got != "k" {
		t.Errorf("keep/k.go: %q", got)
	}
	if _, err := os.Lstat(filepath.Join(dir, "gen")); !os.IsNotExist(err) {
		t.Errorf("опустевший каталог остался: %v", err)
	}
	if got := snpRead(t, dir, "keep/other.txt"); got != "user" {
		t.Errorf("чужой файл: %q", got)
	}
	if now := snpTake(t, r, ""); func() bool {
		ch, _ := r.Changes(ctx, before.Tree, now.Tree)
		return len(ch) != 1 || ch[0].Path != "keep/other.txt"
	}() {
		t.Error("после отката снимок отличается от исходного не только чужим файлом")
	}
	// Compose собирает то же дерево из записей.
	full := map[string]snapshot.Entry{}
	for _, w := range writes {
		full[w.Path] = w.Entry
	}
	full["keep/other.txt"] = snapshot.Entry{}
	composed, err := r.Compose(ctx, after.Tree, full)
	if err != nil || composed != before.Tree {
		t.Errorf("Compose целей: %s, ждали %s (%v)", composed, before.Tree, err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if len(e.Name()) > 0 && e.Name()[0] == '.' && e.Name() != ".git" {
			t.Errorf("временный файл остался: %s", e.Name())
		}
	}
}

// Ошибка одного пути не останавливает остальные; запрещённые пути не пишутся.
func TestApplyFailuresArePerPath(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root пишет в закрытый каталог")
	}
	dir := snpProject(t)
	snpWrite(t, dir, "locked/x.go", "x0", 0o644)
	snpWrite(t, dir, "b.go", "b0", 0o644)
	r := snpOpen(t, dir)
	before := snpTake(t, r, "refs/fibe/s/1")
	e := snpEntries(t, r, before.Tree, "locked/x.go", "b.go")
	snpWrite(t, dir, "locked/x.go", "x1", 0o644)
	snpWrite(t, dir, "b.go", "b1", 0o644)
	if err := os.Chmod(filepath.Join(dir, "locked"), 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(filepath.Join(dir, "locked"), 0o755) })
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(dir, "out")); err != nil {
		t.Fatal(err)
	}
	res := r.Apply(context.Background(), []snapshot.Write{
		{Path: "locked/x.go", Entry: e["locked/x.go"]},
		{Path: "b.go", Entry: e["b.go"]},
		{Path: "out/evil.go", Entry: e["b.go"]},
		{Path: ".git/hooks/pre-commit", Entry: e["b.go"]},
		{Path: ".fibe/x", Entry: e["b.go"]},
		{Path: "../escape.go", Entry: e["b.go"]},
	})
	got := map[string]bool{}
	for _, x := range res {
		got[x.Path] = x.Err != nil
	}
	want := map[string]bool{"locked/x.go": true, "b.go": false, "out/evil.go": true, ".git/hooks/pre-commit": true, ".fibe/x": true, "../escape.go": true}
	for p, failed := range want {
		if v, ok := got[p]; !ok || v != failed {
			t.Errorf("%s: ошибка %v (есть %v), ждали %v", p, v, ok, failed)
		}
	}
	if snpRead(t, dir, "b.go") != "b0" || snpRead(t, dir, "locked/x.go") != "x1" {
		t.Errorf("файлы: b.go %q, locked/x.go %q", snpRead(t, dir, "b.go"), snpRead(t, dir, "locked/x.go"))
	}
	if _, err := os.Stat(filepath.Join(outside, "evil.go")); !os.IsNotExist(err) {
		t.Error("запись ушла по ссылке за корень")
	}
	if _, err := os.Stat(filepath.Join(dir, ".git", "hooks", "pre-commit")); !os.IsNotExist(err) {
		t.Error("запись в .git")
	}
}

// Файл на месте каталога: удаления идут раньше записи; неудачная запись не оставляет временного файла.
func TestApplyDirectoryBecomesFile(t *testing.T) {
	dir := snpProject(t)
	snpWrite(t, dir, "x", "file", 0o644)
	snpWrite(t, dir, "y", "file", 0o644)
	r := snpOpen(t, dir)
	before := snpTake(t, r, "refs/fibe/s")
	e := snpEntries(t, r, before.Tree, "x", "y")
	for _, p := range []string{"x", "y"} {
		if err := os.Remove(filepath.Join(dir, p)); err != nil {
			t.Fatal(err)
		}
	}
	snpWrite(t, dir, "x/inner.go", "dialog", 0o644)
	snpWrite(t, dir, "y/user.go", "user", 0o644)
	res := r.Apply(context.Background(), []snapshot.Write{{Path: "x", Entry: e["x"]}, {Path: "x/inner.go"}, {Path: "y", Entry: e["y"]}})
	failed := map[string]bool{}
	for _, x := range res {
		failed[x.Path] = x.Err != nil
	}
	if failed["x"] || failed["x/inner.go"] || !failed["y"] {
		t.Errorf("итоги: %+v", res)
	}
	if snpRead(t, dir, "x") != "file" || snpRead(t, dir, "y/user.go") != "user" {
		t.Errorf("x %q, y/user.go %q", snpRead(t, dir, "x"), snpRead(t, dir, "y/user.go"))
	}
	left, _ := filepath.Glob(filepath.Join(dir, ".fibe-restore-*"))
	if len(left) != 0 {
		t.Errorf("временные файлы: %v", left)
	}
}

// Удаление пути, которого уже нет, — не ошибка; каталог пользователя не удаляется.
func TestApplyDeleteMissingAndKeepUserDirectory(t *testing.T) {
	dir := snpProject(t)
	r := snpOpen(t, dir)
	snpWrite(t, dir, "d/mine.go", "m", 0o644)
	snpWrite(t, dir, "d/user.go", "u", 0o644)
	res := r.Apply(context.Background(), []snapshot.Write{{Path: "d/mine.go"}, {Path: "gone.go"}})
	for _, x := range res {
		if x.Err != nil {
			t.Errorf("%s: %v", x.Path, x.Err)
		}
	}
	if snpRead(t, dir, "d/user.go") != "u" || snpRead(t, dir, "d/mine.go") != "<нет>" {
		t.Error("удаление задело чужое или не удалило своё")
	}
}

// Права файла на месте сохраняются: закрытый 0600 файл откат не открывает.
func TestApplyKeepsPermissions(t *testing.T) {
	dir := snpProject(t)
	snpWrite(t, dir, "secret.env", "old", 0o600)
	snpWrite(t, dir, "tool.sh", "#!/bin/sh\n", 0o700)
	snpWrite(t, dir, "plain.go", "p", 0o640)
	r := snpOpen(t, dir)
	before := snpTake(t, r, "refs/fibe/s/1")
	e := snpEntries(t, r, before.Tree, "secret.env", "tool.sh", "plain.go")
	snpWrite(t, dir, "secret.env", "new", 0o600)
	snpWrite(t, dir, "tool.sh", "changed", 0o600) // исполняемость потеряна
	snpWrite(t, dir, "plain.go", "q", 0o750)      // стал исполняемым
	snpTake(t, r, "")
	var writes []snapshot.Write
	for _, p := range []string{"secret.env", "tool.sh", "plain.go"} {
		writes = append(writes, snapshot.Write{Path: p, Entry: e[p]})
	}
	for _, res := range r.Apply(context.Background(), writes) {
		if res.Err != nil {
			t.Fatal(res.Err)
		}
	}
	for p, want := range map[string]os.FileMode{"secret.env": 0o600, "tool.sh": 0o700, "plain.go": 0o640} {
		info, err := os.Stat(filepath.Join(dir, p))
		if err != nil || info.Mode().Perm() != want {
			t.Errorf("%s: %v %v, ждали %v", p, info.Mode().Perm(), err, want)
		}
	}
	// Нового файла не было — права по умолчанию.
	if err := os.Remove(filepath.Join(dir, "secret.env")); err != nil {
		t.Fatal(err)
	}
	r.Apply(context.Background(), writes[:1])
	if info, err := os.Stat(filepath.Join(dir, "secret.env")); err != nil || info.Mode().Perm() != 0o644 {
		t.Errorf("новый файл: %v %v", info.Mode().Perm(), err)
	}
}
