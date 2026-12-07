package skills_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/skills"
)

func probeCatalog(t *testing.T, allow []string, files map[string]string) *skills.Catalog {
	t.Helper()
	root := t.TempDir()
	for name, content := range files {
		d := filepath.Join(root, name)
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "SKILL.md"), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	c, err := skills.Discover([]skills.Root{{Label: "agents", Dir: root}}, allow)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestProbePrepareDedupeOrderCaseInsensitive(t *testing.T) {
	c := probeCatalog(t, nil, map[string]string{
		"zeta":  "---\ntriggers: [\"ZZ\"]\n---\nZ\n",
		"alpha": "---\ntriggers: [\"nomatch\", \"Deploy\", \"app\"]\n---\nA\n",
		"mid":   "---\n---\nM\n",
	})
	res, err := skills.Prepare(context.Background(), skills.Request{
		Catalog: c, Explicit: []string{"mid", "zeta", "mid"}, Task: "please DEPLOY the app", RepoRoot: t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, a := range res.Applied {
		got = append(got, a.Name+"="+a.Reason)
	}
	want := "mid=explicit,zeta=explicit,alpha=trigger:Deploy"
	if strings.Join(got, ",") != want {
		t.Fatalf("порядок/причины: %v, ждали %s", got, want)
	}
	if strings.Count(res.Block, "<skill ") != 3 {
		t.Fatalf("повторы не дублируются: %q", res.Block)
	}
}

func TestProbePrepareLimitExcludesHeader(t *testing.T) {
	// Один элемент ровно в MaxInjectBytes должен поместиться: заголовок блока в лимит не входит.
	dir := t.TempDir()
	overhead := len("<skill name=\"big\" dir=\"" + filepath.Join(dir, "big") + "\">\n" + "\n</skill>\n")
	_ = overhead
	c := probeCatalog(t, nil, map[string]string{"big": "---\n---\nx\n"})
	d := c.Skills[0].Dir
	bodyLen := skills.MaxInjectBytes - len("<skill name=\"big\" dir=\""+d+"\">\n"+"\n</skill>\n")
	c.Skills[0].Body = strings.Repeat("y", bodyLen)
	res, err := skills.Prepare(context.Background(), skills.Request{Catalog: c, Explicit: []string{"big"}, RepoRoot: dir})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Applied) != 1 || res.Applied[0].Bytes != skills.MaxInjectBytes {
		t.Fatalf("ровно в лимит должен помещаться: %+v warn=%v", res.Applied, res.Warnings)
	}
	c.Skills[0].Body += "y"
	res, err = skills.Prepare(context.Background(), skills.Request{Catalog: c, Explicit: []string{"big"}, RepoRoot: dir})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Applied) != 0 || res.Block != "" || len(res.Warnings) != 1 ||
		!strings.Contains(res.Warnings[0], "пропущен") || !strings.Contains(res.Warnings[0], "32768") {
		t.Fatalf("на байт больше — пропуск с предупреждением: %+v %v", res.Applied, res.Warnings)
	}
}
