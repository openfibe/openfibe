package gitx_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/gitx"
)

func pcGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// Зонд: CommitFiles кладёт файлы по списку буквально — и под .gitignore,
// и с именами, похожими на шаблон; лишних файлов в коммите нет.
func TestProbeCommitFilesLiteralNamesUnderGitignore(t *testing.T) {
	dir := t.TempDir()
	pcGit(t, dir, "init", "-q", "-b", "main")
	for p, b := range map[string]string{".gitignore": "*.txt\n*_test.go\n", "x.go": "package x\n"} {
		if err := os.WriteFile(filepath.Join(dir, p), []byte(b), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	pcGit(t, dir, "add", "-f", ".")
	pcGit(t, dir, "commit", "-qm", "base")
	head := pcGit(t, dir, "rev-parse", "HEAD")
	// неотслеживаемый файл в корне пользователя не должен попасть никуда
	if err := os.WriteFile(filepath.Join(dir, "other_test.go"), []byte("package x\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	repo := gitx.NewRepo(dir)
	files := map[string][]byte{":x.txt": []byte("a\n"), "[a].txt": []byte("b\n"), "sub/y_test.go": []byte("package x\n")}
	sha, _, err := repo.CommitFiles(context.Background(), gitx.CommitFilesOptions{TaskID: "t", Name: "cf", Parent: head, Files: files, Message: "m"})
	if err != nil {
		t.Fatal(err)
	}
	out := exec.Command("git", "ls-tree", "-r", "--name-only", "-z", sha)
	out.Dir = dir
	raw, err := out.Output()
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Split(strings.TrimRight(string(raw), "\x00"), "\x00")
	have := map[string]bool{}
	for _, g := range got {
		have[g] = true
	}
	for p := range files {
		if !have[p] {
			t.Errorf("в коммите нет %q (есть %q)", p, got)
		}
	}
	if len(got) != len(files)+2 { // .gitignore и x.go базы
		t.Errorf("лишние файлы в коммите: %q", got)
	}
}
