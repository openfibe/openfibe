package files

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// outProject — папка вне репозитория git.
func outProject(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for name, text := range map[string]string{
		"main.py": "print('Needle')\n", "src/a.txt": "one\nneedle two\n", "node_modules/x/i.js": "needle\n",
		"web/.venv/p.py": "needle\n", ".fibe/runs/r.txt": "needle\n", "bin.dat": "needle\x00\n", "build/own.sh": "needle\n",
	} {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// desktop-app «Папка вне git» и «Проект без программы git»: дерево, обход и поиск
// работают одинаково с программой git и без неё.
func TestOutsideGit(t *testing.T) {
	for _, installed := range []bool{true, false} {
		t.Run(map[bool]string{true: "git", false: "no git"}[installed], func(t *testing.T) {
			dir := outProject(t)
			if !installed {
				t.Setenv("PATH", t.TempDir())
			}
			ctx := context.Background()
			names := func(ignored bool) []string {
				l, err := List(ctx, dir, "", ignored)
				if err != nil {
					t.Fatal(err)
				}
				var out []string
				for _, e := range l.Entries {
					if e.Ignored {
						out = append(out, "!"+e.Name)
					} else {
						out = append(out, e.Name)
					}
				}
				return out
			}
			if got := names(false); !slices.Equal(got, []string{".fibe", "build", "src", "web", "bin.dat", "main.py"}) {
				t.Errorf("tree = %q", got)
			}
			if got := names(true); !slices.Contains(got, "!node_modules") {
				t.Errorf("tree with ignored = %q", got)
			}
			l, err := List(ctx, dir, "node_modules/x", true)
			if err != nil || len(l.Entries) != 1 || !l.Entries[0].Ignored {
				t.Errorf("inside node_modules = %+v, %v", l, err)
			}
			all, err := Walk(ctx, dir, 100)
			if err != nil || !slices.Equal(all, []string{"bin.dat", "build/own.sh", "main.py", "src/a.txt"}) {
				t.Errorf("walk = %q, %v", all, err)
			}
			if some, err := Walk(ctx, dir, 2); err != nil || len(some) != 2 {
				t.Errorf("limited walk = %q, %v", some, err)
			}
			grep := func(q string, cs bool) string {
				m, err := Grep(ctx, dir, q, cs)
				if err != nil {
					t.Fatal(err)
				}
				var out []string
				for _, x := range m.Matches {
					out = append(out, x.Path+":"+string(rune('0'+x.Line))+":"+x.Text)
				}
				return strings.Join(out, "|")
			}
			if got := grep("needle", false); got != "build/own.sh:1:needle|main.py:1:print('Needle')|src/a.txt:2:needle two" {
				t.Errorf("grep = %q", got)
			}
			if got := grep("Needle", true); got != "main.py:1:print('Needle')" {
				t.Errorf("case sensitive grep = %q", got)
			}
		})
	}
}

// Ссылка не выводит обход и поиск из папки.
func TestWalkSkipsLinks(t *testing.T) {
	dir, out := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(out, "s.txt"), []byte("needle\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for name, to := range map[string]string{"d": out, "f": filepath.Join(out, "s.txt")} {
		if err := os.Symlink(to, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	if m, err := Grep(context.Background(), dir, "needle", true); err != nil || len(m.Matches) != 0 {
		t.Fatalf("grep = %+v, %v", m, err)
	}
}
