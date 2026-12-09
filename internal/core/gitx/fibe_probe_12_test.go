package gitx_test

import (
	"context"
	"strings"
	"testing"
	"unicode"

	"github.com/openfibe/openfibe/internal/core/gitx"
)

// Зонд: ошибки валидации CommitFiles/CreateWorkspace/TaskSnapshot — английские и без кириллицы.
func TestProbeGitxValidationEnglish(t *testing.T) {
	ctx := context.Background()
	r := gitx.NewRepo(t.TempDir())

	check := func(name string, err error, want string) {
		t.Helper()
		if err == nil {
			t.Fatalf("%s: expected error", name)
		}
		if !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %q not in %q", name, want, err.Error())
		}
		for _, c := range err.Error() {
			if unicode.Is(unicode.Cyrillic, c) {
				t.Errorf("%s: Cyrillic in %q", name, err.Error())
				break
			}
		}
	}

	_, _, err := r.CommitFiles(ctx, gitx.CommitFilesOptions{})
	check("commit ids", err, "TaskID and Name are required to commit files")

	_, _, err = r.CommitFiles(ctx, gitx.CommitFilesOptions{TaskID: "t", Name: "n"})
	check("commit empty", err, "no files to commit")

	_, _, err = r.CommitFiles(ctx, gitx.CommitFilesOptions{TaskID: "t", Name: "n", Files: map[string][]byte{"../x": []byte("a")}})
	check("commit path", err, `invalid file path "../x": must be relative and inside the root`)

	_, err = r.CreateWorkspace(ctx, gitx.WorkspaceOptions{})
	check("workspace", err, "TaskID and Name are required to create a working copy")

	_, err = r.TaskSnapshot(ctx, "", "HEAD", "", nil)
	check("snapshot empty dir", err, "snapshot directory is not set")

	_, err = r.TaskSnapshot(ctx, t.TempDir(), "HEAD", "HEAD", []string{"/abs"})
	check("overlay abs", err, `invalid overlay path "/abs": must be relative`)

	_, err = r.TaskSnapshot(ctx, t.TempDir(), "HEAD", "HEAD", []string{"../up"})
	check("overlay escape", err, `invalid overlay path "../up": must not leave the root`)

	_, _, err = r.CreateResultBranch(ctx, gitx.ResultBranchOptions{})
	check("result branch", err, "TaskID is required to create the result branch")
}
