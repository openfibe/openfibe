package chat

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestFollowTasks(t *testing.T) {
	root := t.TempDir()
	write := func(change, body string) {
		p := filepath.Join(root, taskFile(change))
		if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
	}
	write("empty", "## tasks")
	write("closed", "- [x] done")
	write("change", "- [X] done\n  - [~] now\n- [ ] later")
	l, err := readFollowTasks(root, "change")
	if err != nil || l.first() != "now" || l.total() != 3 || len(l.Checked) != 1 {
		t.Fatal(l, err)
	}
	write("change", "- [X] done\n  - [~] rewritten\n- [ ] later\n- [ ] extra")
	l, err = readFollowTasks(root, "change")
	if err != nil || l.first() != "rewritten" || l.total() != 4 {
		t.Fatal(l, err)
	}
	if err = os.Symlink(filepath.Join(root, "openspec/changes/change"), filepath.Join(root, "openspec/changes/link")); err != nil {
		t.Fatal(err)
	}
	write("outside", "")
	if err = os.Rename(filepath.Join(root, taskFile("outside")), filepath.Join(root, "old")); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(filepath.Join(t.TempDir(), "outside"), filepath.Join(root, taskFile("outside"))); err != nil {
		t.Fatal(err)
	}
	for _, c := range []string{"missing", "empty", "..", "../change", "outside", "link"} {
		if _, err := readFollowTasks(root, c); err == nil {
			t.Fatal(c)
		}
	}
	if names, err := followChanges(root); err != nil || !slices.Equal(names, []string{"change"}) {
		t.Fatal(names, err)
	}
}
