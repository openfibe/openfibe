package skills_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/skills"
)

func TestProbeDiscoverSymlinkFilesAndNonNil(t *testing.T) {
	root := t.TempDir()
	real := t.TempDir()
	if err := os.WriteFile(filepath.Join(real, "SKILL.md"), []byte("---\nname: linked\n---\nб\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, filepath.Join(root, "linked")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "stray.md"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	c, err := skills.Discover([]skills.Root{{Label: "claude", Dir: root}, {Label: "agents", Dir: filepath.Join(root, "нет")}}, []string{"b-missing", "a-missing", "linked"})
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Skills) != 1 || c.Skills[0].Name != "linked" || c.Skills[0].ShellAllowed {
		t.Fatalf("симлинк на каталог — скилл: %+v", c.Skills)
	}
	if len(c.Problems) != 0 || c.Problems == nil || c.Shadowed == nil || c.UnknownAllowShell == nil {
		t.Fatalf("каталог без SKILL.md молчит, срезы не nil: %+v", c)
	}
	if strings.Join(c.UnknownAllowShell, ",") != "b-missing,a-missing,linked" {
		t.Fatalf("порядок конфига: %v", c.UnknownAllowShell)
	}
	empty, err := skills.Discover(nil, nil)
	if err != nil || empty.Skills == nil || empty.Shadowed == nil || empty.Problems == nil || empty.UnknownAllowShell == nil {
		t.Fatalf("пустой поиск: %+v %v", empty, err)
	}
}

func TestProbeResolveProblemAndNilCatalog(t *testing.T) {
	root := t.TempDir()
	d := filepath.Join(root, "broken")
	if err := os.MkdirAll(d, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d, "SKILL.md"), []byte("без фронтматтера"), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := skills.Discover([]skills.Root{{Label: "agents", Dir: root}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Problems) != 1 || c.Problems[0].Name != "broken" {
		t.Fatalf("Problem: %+v", c.Problems)
	}
	err = skills.Resolve(c, []string{"broken"})
	if !errors.Is(err, skills.ErrUnknownSkill) || !strings.Contains(err.Error(), "не разобран") {
		t.Fatalf("ошибка с причиной: %v", err)
	}
	if err := skills.Resolve(nil, []string{"x"}); !errors.Is(err, skills.ErrUnknownSkill) {
		t.Fatalf("нулевой каталог: %v", err)
	}
	if err := skills.Resolve(nil, nil); err != nil {
		t.Fatalf("пустой explicit — не ошибка: %v", err)
	}
	// Корень-файл — ошибка Discover.
	f := filepath.Join(root, "file")
	if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := skills.Discover([]skills.Root{{Label: "agents", Dir: f}}, nil); err == nil {
		t.Fatalf("корень-файл должен дать ошибку")
	}
}
