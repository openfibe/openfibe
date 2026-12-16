package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Change swarm-unknown-toolchain 1.1: поле toolchain.serial (спека
// project-toolchain «Кандидаты по одному»).

func TestToolchainSerialReadFromRepoLayer(t *testing.T) {
	repo := t.TempDir()
	rexWrite(t, filepath.Join(repo, ".fibe", "profiles.yaml"),
		"toolchain: {name: custom, check: make check, tests: [\"src/test/**\"], serial: true}\n")
	cfg, err := Load("", repo)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Toolchain == nil || !cfg.Toolchain.Serial {
		t.Fatalf("toolchain = %+v, want serial", cfg.Toolchain)
	}
}

func TestToolchainSerialWriteToRepoLayer(t *testing.T) {
	repo := t.TempDir()
	rexWrite(t, filepath.Join(repo, ".fibe", "profiles.yaml"),
		"# набор проекта\ntoolchain:\n  name: go\n")
	cur, err := ReadFile(RepoPath(repo))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Save("", repo, true, cur.Version, []Edit{{Key: []string{"toolchain", "serial"}, Value: true}}); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load("", repo)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Toolchain == nil || cfg.Toolchain.Name != "go" || !cfg.Toolchain.Serial {
		t.Fatalf("toolchain = %+v, want go with serial", cfg.Toolchain)
	}
}

func TestToolchainSerialDefaultsToOff(t *testing.T) {
	repo := t.TempDir()
	rexWrite(t, filepath.Join(repo, ".fibe", "profiles.yaml"), "toolchain: {name: node}\n")
	cfg, err := Load("", repo)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Toolchain.Serial {
		t.Fatal("serial must be off unless set")
	}
}

func TestToolchainValidateExported(t *testing.T) {
	ok := ToolchainConfig{Name: ToolchainCustom, Check: "make check", Tests: []string{"src/test/**"}}
	if err := ok.Validate(); err != nil {
		t.Fatalf("valid custom toolchain: %v", err)
	}
	bad := ToolchainConfig{Name: ToolchainCustom, Check: "make check"}
	if err := bad.Validate(); err == nil {
		t.Fatal("custom without tests must be rejected")
	}
}

// Change swarm-unknown-toolchain 1.4: примеры ключа toolchain из раздела «Toolchains»
// справочника docs/reference.md загружаются загрузчиком конфига; среди них есть пример с serial.
func TestReadmeToolchainExamplesLoad(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "docs", "reference.md"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	start := strings.Index(text, "\n### Toolchains\n")
	if start < 0 {
		t.Fatal("docs/reference.md has no Toolchains section")
	}
	section := text[start+1:]
	if end := strings.Index(section[len("### Toolchains\n"):], "\n#"); end >= 0 {
		section = section[:len("### Toolchains\n")+end]
	}
	var blocks []string
	for rest := section; ; {
		i := strings.Index(rest, "```yaml\n")
		if i < 0 {
			break
		}
		rest = rest[i+len("```yaml\n"):]
		j := strings.Index(rest, "```")
		if j < 0 {
			t.Fatal("unclosed yaml block")
		}
		if strings.HasPrefix(rest, "toolchain:") {
			blocks = append(blocks, rest[:j])
		}
		rest = rest[j+3:]
	}
	if len(blocks) == 0 {
		t.Fatal("no toolchain example in docs/reference.md")
	}
	serial := false
	for _, b := range blocks {
		repo := t.TempDir()
		rexWrite(t, RepoPath(repo), b)
		cfg, err := Load("", repo)
		if err != nil {
			t.Fatalf("reference example does not load: %v\n%s", err, b)
		}
		serial = serial || cfg.Toolchain.Serial
	}
	if !serial {
		t.Fatal("docs/reference.md has no toolchain example with serial: true")
	}
}
