package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/run"
	"github.com/openfibe/openfibe/internal/core/skills"
)

// add-skills-loader: fibe skills, строки сводки, флаг --skill (design §4).

func scHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	return home
}

func scWrite(t *testing.T, dir, content string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func scRun(args ...string) (int, string, string) {
	var out, errb bytes.Buffer
	code := cmdSkills(args, &out, &errb)
	return code, out.String(), errb.String()
}

func TestCmdSkillsJSONEmpty(t *testing.T) {
	scHome(t)
	code, out, stderr := scRun("--repo", t.TempDir(), "--json")
	if code != 0 {
		t.Fatalf("код %d: %s", code, stderr)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatalf("вывод не JSON-объект: %v\n%s", err, out)
	}
	for _, k := range []string{"skills", "shadowed", "problems", "unknown_allow_shell"} {
		if strings.TrimSpace(string(m[k])) != "[]" {
			t.Fatalf("%s должен быть [], получили %s", k, m[k])
		}
	}
}

func TestCmdSkillsTextListing(t *testing.T) {
	home := scHome(t)
	repo := t.TempDir()
	scWrite(t, filepath.Join(home, ".claude", "skills", "go-style"), "---\nname: go-style\ndescription: стиль\ntriggers: [golang]\npaths: [\"**/*.go\"]\n---\nТело !`date`\n")
	scWrite(t, filepath.Join(repo, ".claude", "skills", "go-style"), "---\nname: go-style\n---\nкопия\n")
	scWrite(t, filepath.Join(repo, ".agents", "skills", "bad"), "без фронтматтера\n")
	if err := os.MkdirAll(filepath.Join(home, ".config", "fibe"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".config", "fibe", "profiles.yaml"), []byte("skills:\n  allow_shell: [ghost]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, stderr := scRun("--repo", repo)
	if code != 0 {
		t.Fatalf("проблема разбора не меняет код: %d %s", code, stderr)
	}
	for _, want := range []string{"go-style", "global", "golang", "**/*.go", "заглушка (1)", "Перекрыты:", "Проблемы:", "bad", "allow_shell без скилла", "ghost"} {
		if !strings.Contains(out, want) {
			t.Fatalf("вывод должен содержать %q:\n%s", want, out)
		}
	}
	code, out, _ = scRun("--repo", repo, "--json")
	var cat skills.Catalog
	if err := json.Unmarshal([]byte(out), &cat); err != nil || code != 0 {
		t.Fatalf("--json: %v %d", err, code)
	}
	if len(cat.Skills) != 1 || cat.Skills[0].Root != "global" || len(cat.Shadowed) != 1 || len(cat.Problems) != 1 || len(cat.UnknownAllowShell) != 1 {
		t.Fatalf("каталог: %+v", cat)
	}
}

func TestCmdSkillsEmptyText(t *testing.T) {
	scHome(t)
	code, out, _ := scRun("--repo", t.TempDir())
	if code != 0 || !strings.Contains(out, "Скиллы не найдены") {
		t.Fatalf("пустой список: %d\n%s", code, out)
	}
}

func TestCmdSkillsErrors(t *testing.T) {
	scHome(t)
	repo := t.TempDir()
	if code, _, _ := scRun("--repo", repo, "--no-such-flag"); code != 2 {
		t.Fatalf("неизвестный флаг — код 2, получили %d", code)
	}
	if err := os.MkdirAll(filepath.Join(repo, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".claude", "skills"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, _, stderr := scRun("--repo", repo); code != 1 || !strings.Contains(stderr, "fibe skills") {
		t.Fatalf("корень-файл — код 1, получили %d: %s", code, stderr)
	}
	repo2 := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo2, ".fibe"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo2, ".fibe", "profiles.yaml"), []byte("skills:\n  allow_shell: [x]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, stderr := scRun("--repo", repo2); code != 1 || !strings.Contains(stderr, "allow_shell") {
		t.Fatalf("allow_shell в конфиге репозитория — код 1, получили %d: %s", code, stderr)
	}
}

func TestSkillNotes(t *testing.T) {
	if notes := skillNotes(&run.RunReport{}); len(notes) != 0 {
		t.Fatalf("без скиллов строк нет: %v", notes)
	}
	notes := strings.Join(skillNotes(&run.RunReport{
		Skills:        []skills.Applied{{Name: "go-style", Reason: "explicit"}, {Name: "sql-style", Reason: "trigger:SQL"}},
		SkillWarnings: []string{"скилл net: 1 shell-вставок заменено заглушкой"},
	}), "\n")
	for _, want := range []string{"Скиллы:", "go-style", "explicit", "sql-style", "trigger:SQL", "Предупреждение скилла", "скилл net"} {
		if !strings.Contains(notes, want) {
			t.Fatalf("строки сводки должны содержать %q:\n%s", want, notes)
		}
	}
}

func TestUsageListsSkills(t *testing.T) {
	_, stderr := captureStderr(t, func() int { printUsage(); return 0 })
	if !strings.Contains(stderr, "fibe skills") {
		t.Fatalf("справка должна называть fibe skills:\n%s", stderr)
	}
}

func TestCmdRunUnknownSkill(t *testing.T) {
	scHome(t)
	jcSetJournal(t)
	repo := t.TempDir()
	code, stderr := captureStderr(t, func() int {
		return cmdRun([]string{"--repo", repo, "--prompt", "починить", "--skill", "nope"})
	})
	if code != 1 || !strings.Contains(stderr, "nope") {
		t.Fatalf("неизвестный скилл — код 1 с именем, получили %d: %s", code, stderr)
	}
	if _, err := os.Stat(filepath.Join(repo, ".fibe", "runs")); err == nil {
		t.Fatalf("прогон не должен начинаться")
	}
}

func TestCmdDoUnknownSkill(t *testing.T) {
	scHome(t)
	jcSetJournal(t)
	repo := t.TempDir()
	code, _, stderr := pcRun(t, pcDo, "--repo", repo, "--skill", "nope", "починить")
	if code != 1 || !strings.Contains(stderr, "nope") {
		t.Fatalf("fibe do с неизвестным скиллом — код 1 с именем, получили %d: %s", code, stderr)
	}
	if _, err := os.Stat(filepath.Join(repo, ".fibe")); err == nil {
		t.Fatalf("ни план, ни прогон не должны начинаться")
	}
}
