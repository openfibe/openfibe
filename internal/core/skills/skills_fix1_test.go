package skills

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// add-skills-loader, правка по ревью cca6933: чтение SKILL.md и имя проблемного скилла.

func discoverWithin(t *testing.T, roots []Root, allow []string) *Catalog {
	t.Helper()
	type res struct {
		cat *Catalog
		err error
	}
	done := make(chan res, 1)
	go func() {
		c, err := Discover(roots, allow)
		done <- res{c, err}
	}()
	select {
	case r := <-done:
		if r.err != nil {
			t.Fatalf("Discover: %v", r.err)
		}
		return r.cat
	case <-time.After(5 * time.Second):
		t.Fatalf("Discover завис")
		return nil
	}
}

func hasProblem(c *Catalog, name string) bool {
	for _, p := range c.Problems {
		if p.Name == name && p.Error != "" {
			return true
		}
	}
	return false
}

func TestDiscoverNonRegularSkillFile(t *testing.T) {
	root := t.TempDir()
	pipeDir := filepath.Join(root, "pipe")
	if err := os.MkdirAll(pipeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(pipeDir, "SKILL.md"), 0o644); err != nil {
		t.Fatal(err)
	}
	zeroDir := filepath.Join(root, "zero")
	if err := os.MkdirAll(zeroDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/dev/zero", filepath.Join(zeroDir, "SKILL.md")); err != nil {
		t.Fatal(err)
	}
	writeSkill(t, root, "ok", skillMD("ok", "тело"))
	cat := discoverWithin(t, []Root{{"global", root}}, nil)
	if !hasProblem(cat, "pipe") || !hasProblem(cat, "zero") {
		t.Fatalf("FIFO и ссылка на устройство — проблемы: %+v", cat.Problems)
	}
	if len(cat.Skills) != 1 || cat.Skills[0].Name != "ok" {
		t.Fatalf("обычный скилл должен остаться: %+v", cat.Skills)
	}
}

func TestDiscoverOversizedSkillFile(t *testing.T) {
	root := t.TempDir()
	writeSkill(t, root, "huge", skillMD("huge", strings.Repeat("x", MaxSkillBytes)))
	writeSkill(t, root, "edge", skillMD("edge", "")+strings.Repeat("y", MaxSkillBytes-len(skillMD("edge", ""))))
	cat := discoverWithin(t, []Root{{"global", root}}, nil)
	if !hasProblem(cat, "huge") {
		t.Fatalf("SKILL.md больше предела — проблема: %+v", cat.Problems)
	}
	if tFind(cat, "edge") == nil {
		t.Fatalf("SKILL.md ровно в предел разбирается: %+v %+v", cat.Skills, cat.Problems)
	}
}

func TestProblemSkillKeepsItsName(t *testing.T) {
	global, repo := t.TempDir(), t.TempDir()
	broken := writeSkill(t, global, "ver", "сломан\n")
	writeSkill(t, repo, "ver", skillMD("ver", "из репозитория !`echo x`"))
	writeSkill(t, repo, "other-dir", skillMD("ver", "другой каталог"))
	cat := discoverWithin(t, []Root{{"global", global}, {"claude", repo}}, []string{"ver"})
	if tFind(cat, "ver") != nil {
		t.Fatalf("копия из репозитория не должна выбираться при сломанном глобальном: %+v", cat.Skills)
	}
	if !hasProblem(cat, "ver") {
		t.Fatalf("глобальный ver — проблема: %+v", cat.Problems)
	}
	if len(cat.Shadowed) != 2 {
		t.Fatalf("обе копии из репозитория перекрыты: %+v", cat.Shadowed)
	}
	for _, sh := range cat.Shadowed {
		if sh.Name != "ver" || sh.By != broken {
			t.Fatalf("перекрыт проблемным каталогом: %+v", sh)
		}
	}
	if len(cat.UnknownAllowShell) != 1 || cat.UnknownAllowShell[0] != "ver" {
		t.Fatalf("allow_shell без выбираемого скилла: %v", cat.UnknownAllowShell)
	}
	if err := Resolve(cat, []string{"ver"}); err == nil || !strings.Contains(err.Error(), "не разобран") {
		t.Fatalf("--skill ver — ошибка с причиной: %v", err)
	}
}

// Проблема в более позднем корне не отнимает имя у уже выигравшего скилла.
func TestLateProblemDoesNotShadowWinner(t *testing.T) {
	global, repo := t.TempDir(), t.TempDir()
	writeSkill(t, global, "go-style", skillMD("go-style", "глобальный"))
	writeSkill(t, repo, "go-style", "сломан\n")
	cat := discoverWithin(t, []Root{{"global", global}, {"claude", repo}}, nil)
	if tFind(cat, "go-style") == nil || !hasProblem(cat, "go-style") || len(cat.Shadowed) != 0 {
		t.Fatalf("каталог: %+v", cat)
	}
}

// Висячая ссылка в глобальном корне (каталог скилла или его SKILL.md) — проблема,
// и имя остаётся занятым: разрешение allow_shell не переходит к копии из репозитория.
func TestDanglingLinkKeepsItsName(t *testing.T) {
	for name, mk := range map[string]func(t *testing.T, global string){
		"ссылка на каталог": func(t *testing.T, global string) {
			if err := os.Symlink(filepath.Join(t.TempDir(), "удалён"), filepath.Join(global, "ver")); err != nil {
				t.Fatal(err)
			}
		},
		"ссылка на SKILL.md": func(t *testing.T, global string) {
			d := filepath.Join(global, "ver")
			if err := os.MkdirAll(d, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Join(t.TempDir(), "нет.md"), filepath.Join(d, "SKILL.md")); err != nil {
				t.Fatal(err)
			}
		},
	} {
		global, repo := t.TempDir(), t.TempDir()
		mk(t, global)
		writeSkill(t, repo, "ver", skillMD("ver", "из репозитория !`echo x`"))
		cat := discoverWithin(t, []Root{{"global", global}, {"claude", repo}}, []string{"ver"})
		if tFind(cat, "ver") != nil || !hasProblem(cat, "ver") || len(cat.Shadowed) != 1 {
			t.Fatalf("%s: копия из репозитория не должна выбираться: %+v", name, cat)
		}
	}
}

// Обычный файл в корне и каталог без SKILL.md по-прежнему пропускаются молча.
func TestPlainEntriesStaySilent(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "README.md"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	cat := discoverWithin(t, []Root{{"global", root}}, nil)
	if len(cat.Problems) != 0 || len(cat.Skills) != 0 {
		t.Fatalf("каталог: %+v", cat)
	}
}
