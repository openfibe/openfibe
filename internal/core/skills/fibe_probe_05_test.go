package skills_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/skills"
)

// Зонд: вставки вне блоков исполняются, внутри — текст; таб перед ограждением; BOM.
func TestProbePrepareFencedAndTabIndent(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "p")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := "!`one` и !`two`\n\t```go\n!`in`\n\t```\n!`three`\nхвост !`four`"
	md := "\xef\xbb\xbf---\nname: p\ndescription: d\n---\n" + body
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(md), 0o644); err != nil {
		t.Fatal(err)
	}
	cat, err := skills.Discover([]skills.Root{{Label: "global", Dir: root}}, []string{"p"})
	if err != nil {
		t.Fatal(err)
	}
	var cmds []string
	res, err := skills.Prepare(context.Background(), skills.Request{
		Catalog: cat, Explicit: []string{"p"}, Task: "t", RepoRoot: t.TempDir(),
		Shell: func(_ context.Context, _, cmd string) (string, error) { cmds = append(cmds, cmd); return "R", nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(cmds, "|"); got != "one|two|three|four" {
		t.Fatalf("исполнены: %q", got)
	}
	if !strings.Contains(res.Block, "!`in`") || strings.Contains(res.Block, "!`three`") {
		t.Fatalf("блок: %s", res.Block)
	}
}
