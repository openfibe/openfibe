package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/config"
)

// swarm-any-language 5.2: набор проекта на экране настроек и его запись в
// .fibe/profiles.yaml проекта.
func TestSettingsToolchain(t *testing.T) {
	api, _, repo := setEnv(t)
	for _, args := range [][]string{{"init", "-q"}, {"config", "user.name", "t"}, {"config", "user.email", "t@t"}} {
		if out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git: %v %s", err, out)
		}
	}
	if err := os.WriteFile(filepath.Join(repo, "package.json"), []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", "package.json"}, {"commit", "-qm", "i"}} {
		if out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git: %v %s", err, out)
		}
	}
	s := api.Load(repo)
	if s.Toolchain != "node (manifest package.json)" || s.ToolchainError != "" {
		t.Fatalf("toolchain %q, error %q", s.Toolchain, s.ToolchainError)
	}
	err := api.Save(repo, true, s.Config.Repo.File.Version, edits(t,
		`[{"Key":["toolchain"],"Value":{"name":"custom","check":"make test","tests":["t/**"]},"Delete":false}]`))
	if err != nil {
		t.Fatal(err)
	}
	s = api.Load(repo)
	if s.Toolchain != "custom (config)" {
		t.Fatalf("toolchain %q, error %q", s.Toolchain, s.ToolchainError)
	}
	data, _ := os.ReadFile(config.RepoPath(repo))
	if !strings.Contains(string(data), "make test") || !strings.Contains(string(data), "default_local: gemma") {
		t.Fatalf("repo file:\n%s", data)
	}
	// Без проекта поля пусты; проект без git — причина.
	if s := api.Load(""); s.Toolchain != "" || s.ToolchainError != "" {
		t.Fatalf("no project: %+v", s.Toolchain)
	}
	if s := api.Load(t.TempDir()); s.ToolchainError == "" {
		t.Fatal("no reason for a directory without git")
	}
}

// swarm-subprojects: несколько подпроектов — список вместо причины.
func TestSettingsToolchainSubprojects(t *testing.T) {
	api, _, repo := setEnv(t)
	for _, args := range [][]string{{"init", "-q"}, {"config", "user.name", "t"}, {"config", "user.email", "t@t"}} {
		if out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git: %v %s", err, out)
		}
	}
	for _, f := range []string{"frontend/package.json", "services/api/go.mod"} {
		p := filepath.Join(repo, f)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("{}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"add", "-A"}, {"commit", "-qm", "i"}} {
		if out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git: %v %s", err, out)
		}
	}
	s := api.Load(repo)
	if !strings.Contains(s.Toolchain, "frontend (node)") || !strings.Contains(s.Toolchain, "services/api (go)") || s.ToolchainError != "" {
		t.Fatalf("toolchain %q, error %q", s.Toolchain, s.ToolchainError)
	}
}
