package gitx

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Замороженные тесты change'а exact-candidate-tree, круг fix3 (ревью 6faa871).

const ehUser = "[user]\n\tname = t\n\temail = t@example.invalid\n"

const ehDriver = "[filter \"up\"]\n\tclean = tr a-z A-Z\n\tsmudge = tr A-Z a-z\n"

// ehRepo — репозиторий с файлом a.dat и пустым e.dat. Команда фильтра —
// в настройках пользователя (global) или в .git/config, имя фильтра —
// в .gitattributes коммита или в .git/info/attributes (info).
func ehRepo(t *testing.T, global, info bool) string {
	t.Helper()
	if global {
		ocUserConfig(t, ehUser+ehDriver)
	} else {
		ocUserConfig(t, ehUser)
	}
	dir := ocRepo(t, map[string]string{"x.go": "package x\n"})
	if !global {
		ocGit(t, dir, "config", "filter.up.clean", "tr a-z A-Z")
		ocGit(t, dir, "config", "filter.up.smudge", "tr A-Z a-z")
	}
	attrs := filepath.Join(dir, ".gitattributes")
	if info {
		attrs = filepath.Join(dir, ".git", "info", "attributes")
	}
	ocWrite(t, attrs, "*.dat filter=up\n*_test.go filter=up\n", 0o644)
	ocWrite(t, filepath.Join(dir, "a.dat"), "one\n", 0o644)
	ocWrite(t, filepath.Join(dir, "e.dat"), "", 0o644)
	// runGit, а не ocGit: нужны настройки пользователя.
	runGit(t, dir, "add", "-A")
	runGit(t, dir, "commit", "-qm", "filter")
	if got := runGit(t, dir, "show", "HEAD:a.dat"); got != "ONE" {
		t.Fatalf("фильтр не сработал: %q", got)
	}
	return dir
}

// ehEdits — правки кандидата, после которых в патче был бы файл под фильтром.
var ehEdits = map[string]string{
	"новый файл":        "new dir/n.dat",
	"дописанный пустой": "e.dat",
	"изменённый":        "a.dat",
}

// Сценарий «Правка файла, чей фильтр снимок не знает».
func TestSnapshotRefusesUnknownFilter(t *testing.T) {
	for where, info := range map[string]bool{"команда в .git/config": false, "имя в info/attributes": true} {
		for name, file := range ehEdits {
			t.Run(where+"/"+name, func(t *testing.T) {
				dir := ehRepo(t, info, info)
				_, ws := etWorkspace(t, dir, "eh", true, "HEAD")
				ocWrite(t, filepath.Join(ws.Path, "x.go"), "package x\n\nvar a = 1\n", 0o644)
				ocWrite(t, filepath.Join(ws.Path, file), "secret\n", 0o644)
				diff, err := ws.Diff(context.Background())
				if !errors.Is(err, ErrDiffFailed) {
					t.Fatalf("ожидали ErrDiffFailed, получили %v, патч:\n%s", err, diff.Patch)
				}
				if diff.Patch != "" {
					t.Errorf("патч не пуст:\n%s", diff.Patch)
				}
				if msg := err.Error(); !strings.Contains(msg, file) || !strings.Contains(msg, `"up"`) {
					t.Errorf("ошибка не называет файл и фильтр: %v", err)
				}
			})
		}
	}
}

// ehBranch снимает дифф победителя и возвращает содержимое file в ветке.
func ehBranch(t *testing.T, dir string, repo *Repo, ws *Workspace, file string) string {
	t.Helper()
	diff := etDiff(t, ws)
	branch, _, err := repo.CreateResultBranch(context.Background(), ResultBranchOptions{
		TaskID: "eh", BaseCommit: "HEAD", FrozenBase: "HEAD", WinnerPatch: diff.Patch, CommitMsg: "m",
	})
	if err != nil {
		t.Fatal(err)
	}
	return ocGit(t, dir, "show", branch+":"+file)
}

// Сценарии «Фильтр, который снимок знает» и «Та же правка в связанной копии».
func TestKnownFilterReachesBranch(t *testing.T) {
	for where, isolated := range map[string]bool{"снимок, общий фильтр": true, "связанная копия, свой фильтр": false} {
		for name, file := range ehEdits {
			t.Run(where+"/"+name, func(t *testing.T) {
				dir := ehRepo(t, isolated, false)
				repo, ws := etWorkspace(t, dir, "eh", isolated, "HEAD")
				ocWrite(t, filepath.Join(ws.Path, file), "secret\n", 0o644)
				if got := ehBranch(t, dir, repo, ws, file); got != "SECRET" {
					t.Errorf("%s в ветке: %q", file, got)
				}
			})
		}
	}
}

// Имя фильтра назначил сам кандидат: снимок знает команду — дифф снимается,
// не знает — отказ.
func TestSnapshotFilterNamedByCandidate(t *testing.T) {
	for _, global := range []bool{true, false} {
		dir := ehRepo(t, global, false)
		repo, ws := etWorkspace(t, dir, "eh", true, "HEAD")
		ocWrite(t, filepath.Join(ws.Path, "sub", ".gitattributes"), "*.key filter=up\n", 0o644)
		ocWrite(t, filepath.Join(ws.Path, "sub", "k.key"), "secret\n", 0o644)
		if global {
			if got := ehBranch(t, dir, repo, ws, "sub/k.key"); got != "SECRET" {
				t.Errorf("sub/k.key в ветке: %q", got)
			}
			continue
		}
		if diff, err := ws.Diff(context.Background()); !errors.Is(err, ErrDiffFailed) || !strings.Contains(err.Error(), "sub/k.key") {
			t.Errorf("ожидали отказ с именем файла, получили %v, патч:\n%s", err, diff.Patch)
		}
	}
}

// Удалённый файл открытого текста в ветку не приносит: отказа быть не должно.
func TestSnapshotDeletesFilteredFile(t *testing.T) {
	dir := ehRepo(t, false, false)
	_, ws := etWorkspace(t, dir, "eh", true, "HEAD")
	if err := os.Remove(filepath.Join(ws.Path, "e.dat")); err != nil {
		t.Fatal(err)
	}
	if diff := etDiff(t, ws); !strings.Contains(diff.Patch, "deleted file") {
		t.Errorf("патч:\n%s", diff.Patch)
	}
}

// Имя фильтра без команды — не фильтр.
func TestSnapshotFilterWithoutCommand(t *testing.T) {
	ocUserConfig(t, "")
	dir := ocRepo(t, map[string]string{".gitattributes": "*.dat filter=none\n*.txt filter\n*.md -filter\n", "a.dat": "one\n", "b.txt": "b\n", "c.md": "c\n", "d.go": "d\n"})
	ocWrite(t, filepath.Join(dir, ".git", "info", "attributes"), "d.go filter=none\n", 0o644)
	_, ws := etWorkspace(t, dir, "eh", true, "HEAD")
	for _, name := range []string{"a.dat", "b.txt", "c.md", "d.go"} {
		ocWrite(t, filepath.Join(ws.Path, name), "two\n", 0o644)
	}
	if diff := etDiff(t, ws); strings.Count(diff.Patch, "+two") != 4 {
		t.Errorf("патч:\n%s", diff.Patch)
	}
}

// Фильтр задан одной командой process, как у git-lfs.
func TestSnapshotRefusesUnknownProcessFilter(t *testing.T) {
	ocUserConfig(t, "")
	dir := ocRepo(t, map[string]string{".gitattributes": "*.dat filter=px\n", "a.dat": "one\n"})
	_, ws := etWorkspace(t, dir, "eh", true, "HEAD")
	ocGit(t, dir, "config", "filter.px.process", "cat")
	ocWrite(t, filepath.Join(ws.Path, "a.dat"), "two\n", 0o644)
	if diff, err := ws.Diff(context.Background()); !errors.Is(err, ErrDiffFailed) || !strings.Contains(err.Error(), `"px"`) {
		t.Errorf("ожидали отказ с именем фильтра, получили %v, патч:\n%s", err, diff.Patch)
	}
}

// Сценарий «Зонд под фильтром».
func TestProbePassesUserFilter(t *testing.T) {
	dir := ehRepo(t, false, false)
	repo, ws := etWorkspace(t, dir, "eh", false, "HEAD")
	ocWrite(t, filepath.Join(ws.Path, "x.go"), "package x\n\nvar a = 1\n", 0o644)
	branch, _, err := repo.CreateResultBranch(context.Background(), ResultBranchOptions{
		TaskID: "eh", BaseCommit: "HEAD", FrozenBase: "HEAD", WinnerPatch: etDiff(t, ws).Patch, CommitMsg: "m",
		ProbeFiles: map[string][]byte{"sub/fibe_probe_01_test.go": []byte("package sub\n")},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := ocGit(t, dir, "show", branch+":sub/fibe_probe_01_test.go"); got != "PACKAGE SUB" {
		t.Errorf("зонд в ветке: %q", got)
	}
}
