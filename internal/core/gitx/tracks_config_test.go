package gitx

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Замороженные тесты change'а sandbox-repo-trust: приехал ли .fibe/profiles.yaml с кодом (design §2).

func tcGit(t *testing.T, dir, stdin string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@local", "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(stdin)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func tcRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	tcGit(t, dir, "", "init", "-q", "-b", "main")
	tcWrite(t, filepath.Join(dir, "a.txt"), "a")
	tcGit(t, dir, "", "add", "a.txt")
	tcGit(t, dir, "", "commit", "-qm", "base")
	return dir
}

func tcWrite(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// tcIndex кладёт запись прямо в индекс: так проверяются имена, которые файловая система
// без учёта регистра не дала бы создать рядом, и записи подмодулей.
func tcIndex(t *testing.T, dir, mode, path string) {
	t.Helper()
	sha := tcGit(t, dir, "", "rev-parse", "HEAD")
	if mode != "160000" {
		sha = tcGit(t, dir, "x", "hash-object", "-w", "--stdin")
	}
	tcGit(t, dir, "", "update-index", "--add", "--cacheinfo", mode+","+sha+","+path)
}

func TestTracksFibeConfig(t *testing.T) {
	for _, tc := range []struct {
		name string
		prep func(t *testing.T, dir string)
		want bool
	}{
		{"файла нет", func(*testing.T, string) {}, false},
		{"неотслеживаемый", func(t *testing.T, dir string) { tcWrite(t, filepath.Join(dir, ".fibe", "profiles.yaml"), "x") }, false},
		{"в индексе", func(t *testing.T, dir string) { tcIndex(t, dir, "100644", ".fibe/profiles.yaml") }, true},
		{"закоммичен", func(t *testing.T, dir string) {
			tcWrite(t, filepath.Join(dir, ".fibe", "profiles.yaml"), "x")
			tcGit(t, dir, "", "add", "-f", ".fibe/profiles.yaml")
			tcGit(t, dir, "", "commit", "-qm", "cfg")
		}, true},
		{"сам файл — ссылка", func(t *testing.T, dir string) { tcIndex(t, dir, "120000", ".fibe/profiles.yaml") }, true},
		{"каталог — ссылка", func(t *testing.T, dir string) { tcIndex(t, dir, "120000", ".fibe") }, true},
		{"каталог — подмодуль", func(t *testing.T, dir string) { tcIndex(t, dir, "160000", ".fibe") }, true},
		{"другой регистр каталога", func(t *testing.T, dir string) { tcIndex(t, dir, "100644", ".Fibe/profiles.yaml") }, true},
		{"другой регистр файла", func(t *testing.T, dir string) { tcIndex(t, dir, "100644", ".fibe/Profiles.YAML") }, true},
		{"ссылка в другом регистре", func(t *testing.T, dir string) { tcIndex(t, dir, "120000", ".Fibe") }, true},
		{"файл пользователя рядом с отслеживаемым", func(t *testing.T, dir string) {
			tcWrite(t, filepath.Join(dir, ".fibe", "notes.md"), "x")
			tcGit(t, dir, "", "add", "-f", ".fibe/notes.md")
			tcWrite(t, filepath.Join(dir, ".fibe", "profiles.yaml"), "x")
		}, false},
		{"неотслеживаемая ссылка на отслеживаемый каталог", func(t *testing.T, dir string) {
			tcWrite(t, filepath.Join(dir, "cfg", "profiles.yaml"), "x")
			tcGit(t, dir, "", "add", "cfg")
			if err := os.Symlink("cfg", filepath.Join(dir, ".fibe")); err != nil {
				t.Fatal(err)
			}
		}, true},
		{"другой файл каталога", func(t *testing.T, dir string) { tcIndex(t, dir, "100644", ".fibe/notes.md") }, false},
		{"такой же путь глубже", func(t *testing.T, dir string) { tcIndex(t, dir, "100644", "sub/.fibe/profiles.yaml") }, false},
		{"похожее имя", func(t *testing.T, dir string) { tcIndex(t, dir, "100644", ".fibe-old/profiles.yaml") }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := tcRepo(t)
			tc.prep(t, dir)
			got, err := NewRepo(dir).TracksFibeConfig(context.Background())
			if err != nil || got != tc.want {
				t.Fatalf("TracksFibeConfig = %v, %v; ожидали %v", got, err, tc.want)
			}
		})
	}
}

// Корень — подкаталог рабочего дерева: путь отсчитывается от него, а не от корня git.
func TestTracksFibeConfigInSubdirectory(t *testing.T) {
	dir := tcRepo(t)
	tcIndex(t, dir, "100644", "sub/.fibe/profiles.yaml")
	if err := os.MkdirAll(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got, err := NewRepo(filepath.Join(dir, "sub")).TracksFibeConfig(context.Background()); err != nil || !got {
		t.Fatalf("подкаталог: %v, %v", got, err)
	}
}

func TestTracksFibeConfigNotARepo(t *testing.T) {
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(t.TempDir()))
	_, err := NewRepo(t.TempDir()).TracksFibeConfig(context.Background())
	if err == nil || !strings.Contains(err.Error(), ".fibe/profiles.yaml is tracked") {
		t.Fatalf("вне репозитория git нужна ошибка: %v", err)
	}
}

// Другое имя того же файла: APFS отождествляет лигатуру «ﬁ» (U+FB01) и «fi», а git и
// strings.EqualFold — нет. Там, где файловая система различает имена, проверять нечего.
func TestTracksFibeConfigSameFileOtherName(t *testing.T) {
	for _, tc := range []struct {
		name, tracked string
		link          bool
	}{
		{"каталог", ".\uFB01be/profiles.yaml", false},
		{"файл", ".fibe/pro\uFB01les.yaml", false},
		{"ссылка", ".\uFB01be", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := tcRepo(t)
			if tc.link {
				tcWrite(t, filepath.Join(dir, "cfg", "profiles.yaml"), "x")
				if err := os.Symlink("cfg", filepath.Join(dir, tc.tracked)); err != nil {
					t.Fatal(err)
				}
			} else {
				tcWrite(t, filepath.Join(dir, tc.tracked), "x")
			}
			tcGit(t, dir, "", "add", "-f", tc.tracked)
			if _, err := os.Stat(filepath.Join(dir, ".fibe", "profiles.yaml")); err != nil {
				t.Skip("файловая система различает эти имена")
			}
			if got, err := NewRepo(dir).TracksFibeConfig(context.Background()); err != nil || !got {
				t.Fatalf("TracksFibeConfig = %v, %v; ожидали true", got, err)
			}
		})
	}
}

// Не удалось посмотреть на сам конфиг — ошибка, а не «не отслеживается».
func TestTracksFibeConfigStatError(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root читает любой каталог")
	}
	dir := tcRepo(t)
	tcWrite(t, filepath.Join(dir, ".fibe", "profiles.yaml"), "x")
	if err := os.Chmod(filepath.Join(dir, ".fibe"), 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(filepath.Join(dir, ".fibe"), 0o755) })
	if _, err := NewRepo(dir).TracksFibeConfig(context.Background()); err == nil || !strings.Contains(err.Error(), ".fibe/profiles.yaml is tracked") {
		t.Fatalf("нужна ошибка: %v", err)
	}
}

// Каталог запуска записан в git и в другом виде: сверяется весь индекс, а не его часть
// под текущим каталогом.
func TestTracksFibeConfigSubdirectoryOtherName(t *testing.T) {
	for _, tc := range []struct{ name, dir, tracked string }{
		{"регистр", "Sub", "sub"},
		{"лигатура", "config", "con\uFB01g"},
		{"два уровня", "Sub/Deep", "sub/deep"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := tcRepo(t)
			tcWrite(t, filepath.Join(dir, filepath.FromSlash(tc.dir), "x"), "x")
			tcGit(t, dir, "", "add", tc.dir)
			tcIndex(t, dir, "100644", tc.tracked+"/.fibe/profiles.yaml")
			root := filepath.Join(dir, filepath.FromSlash(tc.dir))
			tcWrite(t, filepath.Join(root, ".fibe", "profiles.yaml"), "x")
			if !strings.EqualFold(tc.dir, tc.tracked) {
				if _, err := os.Stat(filepath.Join(dir, tc.tracked)); err != nil {
					t.Skip("файловая система различает эти имена")
				}
			}
			if got, err := NewRepo(root).TracksFibeConfig(context.Background()); err != nil || !got {
				t.Fatalf("TracksFibeConfig = %v, %v; ожидали true", got, err)
			}
		})
	}
}

// Чужой отслеживаемый конфиг — не конфиг каталога запуска.
func TestTracksFibeConfigSubdirectoryOwnFile(t *testing.T) {
	dir := tcRepo(t)
	for _, p := range []string{".fibe/profiles.yaml", "other/.fibe/profiles.yaml", "sub/deep/.fibe/profiles.yaml", "sub/x"} {
		tcWrite(t, filepath.Join(dir, filepath.FromSlash(p)), "x")
		tcGit(t, dir, "", "add", "-f", p)
	}
	tcWrite(t, filepath.Join(dir, "sub", ".fibe", "profiles.yaml"), "x")
	if got, err := NewRepo(filepath.Join(dir, "sub")).TracksFibeConfig(context.Background()); err != nil || got {
		t.Fatalf("TracksFibeConfig = %v, %v; ожидали false", got, err)
	}
	if got, err := NewRepo(dir).TracksFibeConfig(context.Background()); err != nil || !got {
		t.Fatalf("корень: TracksFibeConfig = %v, %v; ожидали true", got, err)
	}
}
