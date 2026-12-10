package gitx_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/gitx"
)

// Зонд: отслеживаемый файл под .gitignore не уходит в патч удалённым,
// когда индекс кандидата испорчен и пересобирается.
func TestProbeRestoredIndexKeepsTrackedIgnored(t *testing.T) {
	for kind, isolated := range dfKinds {
		t.Run(kind, func(t *testing.T) {
			repo, root := xfRepo(t)
			wbWrite(t, filepath.Join(root, ".gitignore"), "*.log\n")
			wbWrite(t, filepath.Join(root, "keep.log"), "лог\n")
			xfGit(t, root, "add", ".gitignore")
			xfGit(t, root, "add", "-f", "keep.log")
			xfGit(t, root, "commit", "-qm", "ignored tracked")
			ws, err := repo.CreateWorkspace(context.Background(), gitx.WorkspaceOptions{
				TaskID: "p21", Name: "c1", BaseCommit: "HEAD", IsolatedSnapshot: isolated,
			})
			if err != nil {
				t.Fatal(err)
			}
			wbWrite(t, filepath.Join(ws.Path, "a.txt"), "a\nправка кандидата\n")
			dfBreak()["мусор в index"](t, dfGitDir(t, ws))
			d, err := ws.Diff(context.Background())
			if err != nil {
				t.Fatalf("Diff: %v", err)
			}
			if strings.Contains(d.Patch, "keep.log") {
				t.Fatalf("файл под .gitignore попал в патч:\n%s", d.Patch)
			}
			if _, err := os.Stat(filepath.Join(ws.Path, "keep.log")); err != nil {
				t.Fatal(err)
			}
		})
	}
}
