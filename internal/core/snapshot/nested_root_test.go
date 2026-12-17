package snapshot

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNestedRoot(t *testing.T) {
	r := Repo{project: t.TempDir()}
	if err := os.MkdirAll(filepath.Join(r.project, "sub", ".git"), 0755); err != nil {
		t.Fatal(err)
	}
	if root, w := r.NestedRoot("sub/f"); root != "sub" || w {
		t.Fatal(root, w)
	}

	if err := os.Mkdir(filepath.Join(r.project, "sub", "wt"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(r.project, "sub", "wt", ".git"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if root, w := r.NestedRoot("sub/wt/f"); root != "sub/wt" || !w {
		t.Fatal(root, w)
	}
}
