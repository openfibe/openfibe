package chat_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/chat"
	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/snapshot"
)

// session-rollback «Границы меняются внутри действия»: чего не было в снимке до
// действия, то действием не создано, и откат этого не удаляет.
func TestRevertKeepsWhatWasNotCaptured(t *testing.T) {
	t.Parallel()
	big := strings.Repeat("x", snapshot.MaxNewFile+1)
	for name, c := range map[string]struct {
		repo    bool
		files   map[string]string
		nested  string
		command string
	}{
		"git init": {files: map[string]string{".env": "KEY=1", "node_modules/x/i.js": "x", "data.bin": big},
			command: "git init -q . && git add -f data.bin && printf a1 > a.go && touch new.txt"},
		"gitignore removed": {repo: true, files: map[string]string{".gitignore": "local.txt\n*.o\ndist/\n", "local.txt": "KEY=1", "obj/a.o": "x", "dist/d/x.js": "x"},
			command: "rm .gitignore && printf a1 > a.go && touch new.txt obj/new.txt"},
		"large file shrinks": {repo: true, files: map[string]string{"data.bin": big},
			command: "printf small > data.bin && printf a1 > a.go && touch new.txt"},
		"nested repository removed": {repo: true, files: map[string]string{"sub/x.go": "x"}, nested: "sub",
			command: "rm -rf sub/.git && printf a1 > a.go && touch new.txt"},
	} {
		t.Run(name, func(t *testing.T) {
			e, id := rvtEnv(t, chtCalls(chtTerminal("t1", c.command)), chtText("ok"))
			if c.repo {
				choGit(t, e.root, "init", "-q")
			}
			for p, data := range c.files {
				e.must(os.MkdirAll(filepath.Dir(filepath.Join(e.root, p)), 0o755))
				e.write(p, data)
			}
			if c.nested != "" {
				choGit(t, filepath.Join(e.root, c.nested), "init", "-q")
			}
			e.must(e.svc.SetPermissions(context.Background(), id, chat.PermAllow))
			rvtTurn(e, id, 1, "go", 0)
			if got := e.read("a.go"); got != "a1" {
				t.Fatalf("команда не прошла: %q\n%s", got, e.transcript(id))
			}
			msg := rvtUser(e, id, 0)
			pre, err := e.svc.PreviewRevert(context.Background(), id, msg)
			e.must(err)
			if _, err := e.svc.Revert(context.Background(), id, msg, history.RevertFiles, pre.Files, nil); err != nil {
				t.Fatal(err)
			}
			for p := range c.files {
				if _, err := os.Lstat(filepath.Join(e.root, p)); err != nil {
					t.Errorf("откат удалил %s", p)
				}
			}
			if got := e.read("a.go"); got != "a0" {
				t.Errorf("a.go не возвращён: %q", got)
			}
			for _, p := range []string{"new.txt", "obj/new.txt"} {
				if _, err := os.Lstat(filepath.Join(e.root, p)); err == nil {
					t.Errorf("созданный командой %s остался", p)
				}
			}
		})
	}
}

// session-rollback «Вложенный репозиторий»: правку в нём откат не вернёт, и об этом сказано.
func TestNestedRepositoryEditIsNamed(t *testing.T) {
	t.Parallel()
	e, id := rvtEnv(t, chtCalls(
		chtCall("w0", "write_file", `{"path":"a.go","content":"a1"}`),
		chtCall("w1", "write_file", `{"path":"sub/x.go","content":"new"}`),
		chtCall("w2", "write_file", `{"path":"sub/y.go","content":"new"}`)), chtText("ok"))
	e.must(os.MkdirAll(filepath.Join(e.root, "sub"), 0o755))
	e.write("sub/x.go", "old")
	choGit(t, filepath.Join(e.root, "sub"), "init", "-q")
	rvtTurn(e, id, 1, "go", 0)
	e.mu.Lock()
	defer e.mu.Unlock()
	var got []string
	for _, ev := range e.events {
		if ev.Kind == chat.EventNotice {
			got = append(got, ev.Notice)
		}
	}
	if len(got) != 2 || !strings.Contains(got[0], "sub/x.go") || !strings.Contains(got[0], "cannot be reverted") {
		t.Fatalf("предупреждения: %q", got)
	}
}

// Предупреждения нет, когда правка не удалась и когда имя записано в другом регистре.
func TestNestedRepositoryNoticeOnlyForRealEdits(t *testing.T) {
	t.Parallel()
	e, id := rvtEnv(t, chtCalls(
		chtCall("w1", "edit_file", `{"path":"sub/x.go","old_string":"нет такого","new_string":"new"}`),
		chtCall("w2", "write_file", `{"path":"readme.md","content":"new"}`)), chtText("ok"))
	e.must(os.MkdirAll(filepath.Join(e.root, "sub"), 0o755))
	e.write("sub/x.go", "old")
	e.write("Readme.md", "old")
	choGit(t, filepath.Join(e.root, "sub"), "init", "-q")
	rvtTurn(e, id, 1, "go", 0)
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, ev := range e.events {
		if ev.Kind == chat.EventNotice {
			t.Errorf("лишнее предупреждение: %q", ev.Notice)
		}
	}
}
func TestNestedWorktreeGrouped(t *testing.T) {
	t.Parallel()
	e, id := rvtEnv(t, chtCalls(
		chtCall("w0", "write_file", `{"path":"sub/z.go","content":"a1"}`),
		chtCall("w1", "write_file", `{"path":"sub/x.go","content":"new"}`),
		chtCall("w2", "write_file", `{"path":"sub/y.go","content":"new"}`)), chtText("ok"))
	e.must(os.MkdirAll(filepath.Join(e.root, "sub"), 0o755))
	e.write("sub/x.go", "old")
	dir := t.TempDir()
	choGit(t, filepath.Join(e.root, "sub"), "init", "-q", "--separate-git-dir="+filepath.Join(dir, "meta"))
	rvtTurn(e, id, 1, "go", 0)
	e.mu.Lock()
	defer e.mu.Unlock()
	var got []string
	for _, ev := range e.events {
		if ev.Kind == chat.EventNotice {
			got = append(got, ev.Notice)
		}
	}
	if len(got) != 1 || !strings.Contains(got[0], "sub is an executor") || strings.Contains(got[0], "cannot be reverted") {
		t.Fatalf("предупреждения: %q", got)
	}
}
