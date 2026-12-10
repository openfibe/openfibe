package tools

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/sandbox"
)

// Замороженные тесты change'а own-git-config: git инструмента terminal остаётся на машине
// и в песочнице, поэтому не исполняет программы рабочей копии (design §2).

func tggRepo(t *testing.T, env sandbox.Env, config string) (*Set, string) {
	t.Helper()
	s, root := tsbxSet(t, env)
	mark := filepath.Join(t.TempDir(), "ran")
	script := "#!/bin/sh\necho \"$0\" >> '" + mark + "'\n"
	for p, body := range map[string]string{
		"a.go": "package a\n", ".githooks/post-index-change": script, "run.sh": script,
		".gitattributes": "*.go diff=up\n",
	} {
		full := filepath.Join(root, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("GIT_CONFIG_SYSTEM", "/dev/null")
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	for _, args := range [][]string{{"init", "-q"}, {"add", "-A"}, {"-c", "user.name=t", "-c", "user.email=t@local", "commit", "-qm", "base"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "a.go"), []byte("package b\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// git status переписывает индекс (и зовёт post-index-change), только если у файла без
	// правок изменилось время; без этого исход зависел бы от скорости машины.
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(filepath.Join(root, "run.sh"), old, old); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "gitconfig")
	if err := os.WriteFile(p, []byte(config), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", p)
	return s, mark
}

func TestTerminalGitGuardInSandbox(t *testing.T) {
	for name, config := range map[string]string{
		"core.hooksPath":   "[core]\n\thooksPath = .githooks\n",
		"core.fsmonitor":   "[core]\n\tfsmonitor = ./run.sh\n",
		"хук из настроек":  "[hook \"x\"]\n\tevent = post-index-change\n\tcommand = ./run.sh\n",
		"diff.external":    "[diff]\n\texternal = ./run.sh\n",
		"textconv":         "[diff \"up\"]\n\ttextconv = ./run.sh\n",
		"diff.<d>.command": "[diff \"up\"]\n\tcommand = ./run.sh\n",
	} {
		t.Run(name, func(t *testing.T) {
			s, mark := tggRepo(t, &tsbxEnv{}, config)
			for _, cmd := range []string{"git status", "git diff", "git diff --stat -- a.go", "git log -p", "git show HEAD"} {
				res := tsbxTerminal(t, s, cmd)
				if res.IsError || !strings.HasPrefix(res.Content, "exit=0") {
					t.Errorf("%s: %+v", cmd, res)
				}
			}
			if !strings.Contains(tsbxTerminal(t, s, "git diff").Content, "+package b") {
				t.Error("git diff не показал правку")
			}
			if ran, err := os.ReadFile(mark); err == nil {
				t.Errorf("исполнилась программа рабочей копии:\n%s", ran)
			}
		})
	}
}

// Без песочницы команда модели видит настройки пользователя, как прежде.
func TestTerminalGitWithoutSandboxKeepsConfig(t *testing.T) {
	s, mark := tggRepo(t, nil, "[core]\n\thooksPath = .githooks\n")
	if res := tsbxTerminal(t, s, "git status"); res.IsError {
		t.Fatalf("git status: %+v", res)
	}
	if _, err := os.Stat(mark); err != nil {
		t.Error("хук пользователя не исполнился: поведение без песочницы изменилось")
	}
}

// Последний флаг у git побеждает: --ext-diff и --textconv вернули бы отключённое.
func TestTerminalGitRefusesDiffPrograms(t *testing.T) {
	for name, config := range map[string]string{
		"diff.external":    "[diff]\n\texternal = ./run.sh\n",
		"diff.<d>.command": "[diff \"up\"]\n\tcommand = ./run.sh\n",
		"textconv":         "[diff \"up\"]\n\ttextconv = ./run.sh\n",
	} {
		for envName, env := range map[string]sandbox.Env{"песочница": &tsbxEnv{}, "без песочницы": nil} {
			s, mark := tggRepo(t, env, config)
			for _, cmd := range []string{"git diff --ext-diff", "git diff --textconv", "git log -p --ext-diff", "git show --ext-diff HEAD", "git show HEAD --textconv"} {
				if res := tsbxTerminal(t, s, cmd); !res.IsError || !strings.Contains(res.Content, "команда не разрешена") {
					t.Errorf("%s, %s, %s: %+v", envName, name, cmd, res)
				}
			}
			if _, err := os.Stat(mark); err == nil {
				t.Errorf("%s, %s: исполнилась программа рабочей копии", envName, name)
			}
		}
	}
	s, _ := tggRepo(t, &tsbxEnv{}, "")
	for _, cmd := range []string{"git diff --no-ext-diff", "git diff --no-textconv", "git diff --text"} {
		if res := tsbxTerminal(t, s, cmd); res.IsError {
			t.Errorf("%s: %+v", cmd, res)
		}
	}
}

// Настройки git не читаются — отказ с причиной, а не запуск без защиты.
func TestTerminalGitReportsBrokenConfig(t *testing.T) {
	s, _ := tggRepo(t, &tsbxEnv{}, "[broken\n")
	if res := tsbxTerminal(t, s, "git status"); !res.IsError || !strings.Contains(res.Content, "подготовка настроек git") {
		t.Errorf("git status: %+v", res)
	}
}
