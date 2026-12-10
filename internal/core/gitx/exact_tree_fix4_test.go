package gitx

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Замороженные тесты change'а exact-candidate-tree, круг fix4 (ревью 85cbeae).

// Сценарий «Правка файла под фильтром, запуск из подкаталога»: пути правил
// считаются от корня репозитория, а не от каталога запуска.
func TestSnapshotRefusesFilteredFileFromSubdir(t *testing.T) {
	for name, files := range map[string]map[string]string{
		"правило с чертой":         {".gitattributes": "secretdir/** filter=up\n"},
		"правило от корня":         {".gitattributes": "/secretdir/** filter=up\n"},
		"вложенный .gitattributes": {"secretdir/.gitattributes": "* filter=up\n"},
		"правило с именем":         {".gitattributes": "*.key filter=up\n"},
	} {
		t.Run(name, func(t *testing.T) {
			ocUserConfig(t, ehUser)
			files["cmd/x.go"] = "package x\n"
			dir := ocRepo(t, files)
			ocGit(t, dir, "config", "filter.up.clean", "tr a-z A-Z")
			_, ws := etWorkspace(t, filepath.Join(dir, "cmd"), "ei", true, "HEAD")
			ocWrite(t, filepath.Join(ws.Path, "secretdir", "n.key"), "secret\n", 0o644)
			diff, err := ws.Diff(context.Background())
			if !errors.Is(err, ErrDiffFailed) || !strings.Contains(err.Error(), "secretdir/n.key") {
				t.Fatalf("ожидали отказ с именем файла, получили %v, патч:\n%s", err, diff.Patch)
			}
		})
	}
}

// Запуск по относительному пути из подкаталога: правка вне фильтра проходит,
// а правило подкаталога запуска к чужому файлу не прикладывается.
func TestSnapshotFilterFromSubdirKeepsOtherFiles(t *testing.T) {
	ocUserConfig(t, ehUser)
	dir := ocRepo(t, map[string]string{".gitattributes": "cmd/secretdir/** filter=up\n", "cmd/x.go": "package x\n"})
	ocGit(t, dir, "config", "filter.up.clean", "tr a-z A-Z")
	t.Chdir(filepath.Join(dir, "cmd"))
	_, ws := etWorkspace(t, ".", "ei", true, "HEAD")
	ocWrite(t, filepath.Join(ws.Path, "secretdir", "n.key"), "open\n", 0o644)
	if diff := etDiff(t, ws); !strings.Contains(diff.Patch, "+open") {
		t.Errorf("патч:\n%s", diff.Patch)
	}
}

// Имя фильтра с точкой и заглавной буквой находится в настройках как есть.
func TestSnapshotRefusesDottedFilterName(t *testing.T) {
	ocUserConfig(t, ehUser)
	dir := ocRepo(t, map[string]string{".gitattributes": "*.dat filter=My.up\n", "x.go": "package x\n"})
	ocGit(t, dir, "config", "filter.My.up.clean", "cat")
	_, ws := etWorkspace(t, dir, "ei", true, "HEAD")
	ocWrite(t, filepath.Join(ws.Path, "n.dat"), "two\n", 0o644)
	if diff, err := ws.Diff(context.Background()); !errors.Is(err, ErrDiffFailed) || !strings.Contains(err.Error(), `"My.up"`) {
		t.Errorf("ожидали отказ с именем фильтра, получили %v, патч:\n%s", err, diff.Patch)
	}
}

// Список фильтров читается одним вызовом git на весь дифф: у платного
// кандидата на дифф 30 секунд, и вызовы на каждый файл его съедали.
func TestSnapshotFilterConfigReadOnce(t *testing.T) {
	ocUserConfig(t, ehUser+"[filter \"other\"]\n\tclean = cat\n")
	dir := ocRepo(t, map[string]string{".gitattributes": "*.dat filter=none\n", "x.go": "package x\n"})
	_, ws := etWorkspace(t, dir, "ei", true, "HEAD")
	for _, name := range []string{"1", "2", "3", "4", "5", "6", "7", "8"} {
		ocWrite(t, filepath.Join(ws.Path, name+".dat"), "two\n", 0o644)
	}
	trace := filepath.Join(t.TempDir(), "trace")
	t.Setenv("GIT_TRACE", trace)
	etDiff(t, ws)
	out, err := os.ReadFile(trace)
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(out), "filter"); n == 0 || n > 4 {
		t.Errorf("вызовов git с filter: %d\n%s", n, out)
	}
}
