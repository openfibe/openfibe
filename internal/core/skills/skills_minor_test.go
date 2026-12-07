package skills

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fix-skills-minor: BOM, вставки в блоках кода, глобальный скилл-ссылка в allow_shell.

func TestParseSkipsBOM(t *testing.T) {
	s, err := Parse("dir", []byte("\xef\xbb\xbf---\nname: bom\n---\nтело\n"))
	if err != nil {
		t.Fatalf("BOM перед фронтматтером не должен ломать разбор: %v", err)
	}
	if s.Name != "bom" || strings.TrimSpace(s.Body) != "тело" {
		t.Fatalf("разбор: %+v", s)
	}
	root := t.TempDir()
	writeSkill(t, root, "bom", "\xef\xbb\xbf"+skillMD("bom", "тело"))
	cat, err := Discover([]Root{{GlobalRoot, root}}, nil)
	if err != nil {
		t.Fatalf("Discover: %v", err)
	}
	if len(cat.Problems) != 0 || tFind(cat, "bom") == nil {
		t.Fatalf("скилл с BOM не должен попадать в проблемы: %+v", cat)
	}
}

const fencedBody = "до !`echo out`\n```sh\n!`echo in1`\n```\n  ~~~\n!`echo in2`\n  ~~~\nпосле\n"

func TestShellInsideFencesStaysText(t *testing.T) {
	cat := catalogOf(t, nil, map[string]string{"doc": skillMD("doc", fencedBody)})
	s := tFind(cat, "doc")
	if s == nil || s.ShellCmds != 1 {
		t.Fatalf("вставки в блоках кода не считаются: %+v", s)
	}
	called := false
	res, err := Prepare(context.Background(), Request{
		Catalog: cat, Explicit: []string{"doc"}, Task: "t", RepoRoot: t.TempDir(),
		Shell: func(context.Context, string, string) (string, error) { called = true; return "", nil },
	})
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	if called {
		t.Fatalf("без allow_shell ничего не исполняется")
	}
	for _, want := range []string{"до " + ShellStub, "!`echo in1`", "!`echo in2`"} {
		if !strings.Contains(res.Block, want) {
			t.Fatalf("блок должен содержать %q:\n%s", want, res.Block)
		}
	}
	if res.Applied[0].ShellStubbed != 1 {
		t.Fatalf("заглушкой заменена только вставка вне блока: %+v", res.Applied[0])
	}
}

func TestShellInsideFencesNotExecutedWhenAllowed(t *testing.T) {
	cat := catalogOf(t, []string{"doc"}, map[string]string{"doc": skillMD("doc", fencedBody)})
	var cmds []string
	res, err := Prepare(context.Background(), Request{
		Catalog: cat, Explicit: []string{"doc"}, Task: "t", RepoRoot: t.TempDir(),
		Shell: func(_ context.Context, _, cmd string) (string, error) { cmds = append(cmds, cmd); return "OUT", nil },
	})
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	if strings.Join(cmds, "|") != "echo out" {
		t.Fatalf("исполняется только вставка вне блока: %v", cmds)
	}
	if !strings.Contains(res.Block, "до OUT") || !strings.Contains(res.Block, "!`echo in1`") {
		t.Fatalf("подстановка: %s", res.Block)
	}
}

func TestGlobalSymlinkedSkillGetsShell(t *testing.T) {
	global := t.TempDir()
	real := writeSkill(t, t.TempDir(), "ver", skillMD("ver", "!`echo 42`"))
	if err := os.Symlink(real, filepath.Join(global, "ver")); err != nil {
		t.Fatal(err)
	}
	cat, err := Discover([]Root{{GlobalRoot, global}, {"agents", t.TempDir()}}, []string{"ver"})
	if err != nil {
		t.Fatalf("Discover: %v", err)
	}
	s := tFind(cat, "ver")
	if s == nil || s.Root != GlobalRoot || !s.ShellAllowed {
		t.Fatalf("глобальный скилл-ссылка из allow_shell должен получить shell: %+v", s)
	}
	if len(cat.UnknownAllowShell) != 0 {
		t.Fatalf("unknown_allow_shell: %v", cat.UnknownAllowShell)
	}
}

func TestFenceClosedOnlyBySameKind(t *testing.T) {
	body := "```md\n~~~\n!`echo a`\n~~~\n```\n!`echo b`\n"
	cat := catalogOf(t, nil, map[string]string{"mix": skillMD("mix", body)})
	if s := tFind(cat, "mix"); s == nil || s.ShellCmds != 1 {
		t.Fatalf("~~~ внутри ```-блока не закрывает его: %+v", s)
	}
}

func TestUnclosedFenceRunsToEnd(t *testing.T) {
	body := "!`echo a`\n```\n!`echo b`\n"
	cat := catalogOf(t, nil, map[string]string{"open": skillMD("open", body)})
	if s := tFind(cat, "open"); s == nil || s.ShellCmds != 1 {
		t.Fatalf("незакрытый блок тянется до конца тела: %+v", s)
	}
}
