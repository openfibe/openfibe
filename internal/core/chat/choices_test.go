package chat_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/openfibe/openfibe/internal/core/chat"
	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/skills"
)

// Возле поля ввода — профили, годные оркестратором: локальные, Claude и по API, с пометкой платных.
func TestModelChoices(t *testing.T) {
	t.Parallel()
	st := chtNewStand(t, chtOK)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	gone := filepath.Join(t.TempDir(), "claude")
	e := chtNew(t, st, func(o *chat.Options) { o.Claude = exe })
	e.load = func(string) (*config.Config, error) {
		return &config.Config{DefaultLocal: "local", Profiles: map[string]config.Profile{
			"local":  {Kind: config.KindLocalStand, BaseURL: st.url, Model: "qwen"},
			"nourl":  {Kind: config.KindLocalStand},
			"opus":   {Kind: config.KindClaudeSub, Lane: config.LanePaid},
			"tmpl":   {Kind: config.KindCLITemplate, Program: gone, Lane: config.LanePaid},
			"codex":  {Kind: config.KindCLITemplate, Program: "codex", Lane: config.LanePaid},
			"api":    {Kind: config.KindAPI, Lane: config.LanePaid},
			"payloc": {Kind: config.KindLocalStand, BaseURL: st.url, Lane: config.LanePaid},
		}}, nil
	}
	e.restart()
	got, err := e.svc.Models(context.Background(), e.root)
	if err != nil {
		t.Fatal(err)
	}
	want := []chat.ModelChoice{
		{Name: "api", Paid: true, Unavailable: "the profile has no base_url or model"},
		{Name: "local"},
		{Name: "nourl", Unavailable: "the profile has no base_url"},
		{Name: "opus", Paid: true, Claude: true, WebSearch: true, Efforts: []string{"low", "medium", "high", "xhigh", "max"}},
		{Name: "payloc", Paid: true},
		{Name: "tmpl", Paid: true, Claude: true, WebSearch: true, Efforts: []string{"low", "medium", "high", "xhigh", "max"}, Unavailable: chat.ClaudeMissing},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("модели:\n got %+v\nwant %+v", got, want)
	}
}

func TestModelChoicesConfigError(t *testing.T) {
	t.Parallel()
	e := chtNew(t, chtNewStand(t, chtOK), nil)
	e.cfgErr = errors.New("broken yaml")
	if _, err := e.svc.Models(context.Background(), e.root); err == nil {
		t.Error("ошибка конфига не дошла")
	}
}

// Подсказка после «/» — скиллы того же каталога, что видит ход.
func TestSkillChoices(t *testing.T) {
	t.Parallel()
	e := chtNew(t, chtNewStand(t, chtOK), func(o *chat.Options) {
		o.SkillRoots = func(repo string) []skills.Root {
			return []skills.Root{{Label: "claude", Dir: filepath.Join(repo, ".claude", "skills")}}
		}
	})
	root := e.path(".claude/skills")
	chtSkill(t, root, "zeta", "", "z")
	chtSkill(t, root, "alpha", "", "a")
	got, err := e.svc.Skills(context.Background(), e.root)
	if err != nil {
		t.Fatal(err)
	}
	want := []chat.SkillChoice{{Name: "alpha", Description: "про alpha"}, {Name: "zeta", Description: "про zeta"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("скиллы: %+v", got)
	}
}

func TestSkillChoicesWithoutRoots(t *testing.T) {
	t.Parallel()
	e := chtNew(t, chtNewStand(t, chtOK), nil)
	got, err := e.svc.Skills(context.Background(), e.root)
	if err != nil || len(got) != 0 {
		t.Errorf("без корней: %v %v", got, err)
	}
}

// Подсказка после «@» — файлы рабочей копии без игнорируемых и секретных.
func TestFileChoices(t *testing.T) {
	t.Parallel()
	e := chtNew(t, chtNewStand(t, chtOK), nil)
	choGit(t, e.root, "init", "-q")
	for _, d := range []string{"pkg", "certs", "build"} {
		if err := os.Mkdir(e.path(d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	e.write(".gitignore", "build/\n")
	e.write("main.go", "package main\n")
	choGit(t, e.root, "add", ".")
	choGit(t, e.root, "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qm", "init")
	e.write("pkg/a b.go", "package pkg\n")
	e.write(".env", "TOKEN=x\n")
	e.write("certs/server.KEY", "x")
	e.write("build/out.bin", "x")
	e.write("new.txt", "untracked\n")
	got, err := e.svc.Files(context.Background(), e.root)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{".gitignore", "main.go", "new.txt", "pkg/a b.go"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("файлы: %q", got)
	}
}

// desktop-app «Папка вне git»: подсказка есть, секретов и зависимостей в ней нет.
func TestFileChoicesNotGit(t *testing.T) {
	t.Parallel()
	e := chtNew(t, chtNewStand(t, chtOK), nil)
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "node_modules"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"main.py", ".env", "node_modules/i.js"} {
		if err := os.WriteFile(filepath.Join(dir, p), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	got, err := e.svc.Files(context.Background(), dir)
	if err != nil || !reflect.DeepEqual(got, []string{"main.py"}) {
		t.Errorf("файлы: %q, %v", got, err)
	}
}

func choGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}
