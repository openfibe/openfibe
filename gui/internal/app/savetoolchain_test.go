package app

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
)

const toolchainRepoFile = "# конфиг команды\ndefault_local: stand   # свой профиль\njournal_min_n: 3\n"

// swarm-unknown-toolchain 4.1, спека chat-swarm «Сохранение набора»: набор пишется
// ключом toolchain целиком, срок — ключом gate_timeout_min, чужие ключи и комментарии сохраняются.
func TestSaveToolchainKeepsOtherKeys(t *testing.T) {
	_, core, repo := toolchainCore(t, toolchainRepoFile)
	tc := config.ToolchainConfig{Name: config.ToolchainCustom, Check: "make check", Tests: []string{"src/test/**", "e2e/**"},
		Setup: "mvn -q dependency:resolve", Deps: []string{".m2"}, Commands: []string{"make check"}, Env: []string{"MVN_OPTS=-o"}, Serial: true}
	if err := core.SaveToolchain(repo, tc, 45); err != nil {
		t.Fatal(err)
	}
	got := read(t, config.RepoPath(repo))
	for _, want := range []string{"# конфиг команды", "default_local: stand   # свой профиль", "journal_min_n: 3", "gate_timeout_min: 45"} {
		if !strings.Contains(got, want) {
			t.Fatalf("no %q in:\n%s", want, got)
		}
	}
	cfg, err := config.Load(core.Paths.GlobalDir, repo)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Toolchain == nil || cfg.Toolchain.Check != "make check" || strings.Join(cfg.Toolchain.Tests, "|") != "src/test/**|e2e/**" ||
		cfg.Toolchain.Setup != "mvn -q dependency:resolve" || !cfg.Toolchain.Serial || strings.Join(cfg.Toolchain.Env, "|") != "MVN_OPTS=-o" || cfg.GateTimeoutMin != 45 {
		t.Fatalf("toolchain %+v, gate timeout %d", cfg.Toolchain, cfg.GateTimeoutMin)
	}
}

// Срок не из предложения не пишется; прежнее значение остаётся.
func TestSaveToolchainWithoutTimeout(t *testing.T) {
	_, core, repo := toolchainCore(t, "gate_timeout_min: 7\n")
	tc := config.ToolchainConfig{Name: config.ToolchainCustom, Check: "make check", Tests: []string{"t/**"}}
	if err := core.SaveToolchain(repo, tc, 0); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(core.Paths.GlobalDir, repo)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.GateTimeoutMin != 7 || cfg.Toolchain == nil || cfg.Toolchain.Check != "make check" {
		t.Fatalf("toolchain %+v, gate timeout %d", cfg.Toolchain, cfg.GateTimeoutMin)
	}
}

// Файла проекта ещё нет: он создаётся.
func TestSaveToolchainCreatesFile(t *testing.T) {
	_, core, repo := toolchainCore(t, "")
	if err := os.Remove(config.RepoPath(repo)); err != nil {
		t.Fatal(err)
	}
	tc := config.ToolchainConfig{Name: config.ToolchainCustom, Check: "make check", Tests: []string{"t/**"}}
	if err := core.SaveToolchain(repo, tc, 0); err != nil {
		t.Fatal(err)
	}
	if got := read(t, config.RepoPath(repo)); !strings.Contains(got, "make check") {
		t.Fatalf("file:\n%s", got)
	}
}

// Файл изменили между чтением версии и записью: отказ, файл прежний.
func TestSaveToolchainRefusesStaleVersion(t *testing.T) {
	_, core, repo := toolchainCore(t, toolchainRepoFile)
	tc := config.ToolchainConfig{Name: config.ToolchainCustom, Check: "make check", Tests: []string{"t/**"}}
	err := core.saveToolchainAt(repo, "0000", tc, 30)
	if !errors.Is(err, config.ErrChanged) {
		t.Fatalf("error %v, want ErrChanged", err)
	}
	if got := read(t, config.RepoPath(repo)); got != toolchainRepoFile {
		t.Fatalf("file changed:\n%s", got)
	}
}

// Файл под ссылкой не пишется: набор остаётся не сохранённым.
func TestSaveToolchainRefusesLink(t *testing.T) {
	_, core, repo := toolchainCore(t, "")
	elsewhere := filepath.Join(t.TempDir(), "other.yaml")
	if err := os.WriteFile(elsewhere, []byte("default_local: x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(config.RepoPath(repo)); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, config.RepoPath(repo)); err != nil {
		t.Skip("symlinks are not available")
	}
	tc := config.ToolchainConfig{Name: config.ToolchainCustom, Check: "make check", Tests: []string{"t/**"}}
	if err := core.SaveToolchain(repo, tc, 0); err == nil {
		t.Fatal("the toolchain was written through a link")
	}
	if got := read(t, elsewhere); got != "default_local: x\n" {
		t.Fatalf("the target changed:\n%s", got)
	}
}

// Запись набора идёт под замком экрана настроек: пока он занят, запись ждёт.
func TestSaveToolchainSharesLockWithSettings(t *testing.T) {
	api, core, repo := toolchainCore(t, toolchainRepoFile)
	mu := api.writeMu()
	mu.Lock()
	done := make(chan error, 1)
	go func() {
		done <- core.SaveToolchain(repo, config.ToolchainConfig{Name: config.ToolchainCustom, Check: "c", Tests: []string{"t/**"}}, 0)
	}()
	select {
	case err := <-done:
		t.Fatalf("saved while the settings lock was held: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	mu.Unlock()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the save did not finish")
	}
}

// toolchainCore — ядро с экраном настроек и каталог проекта с файлом .fibe/profiles.yaml.
func toolchainCore(t *testing.T, repoFile string) (*SettingsAPI, *Core, string) {
	t.Helper()
	api, core, _ := keysCore(t, "http://127.0.0.1:1")
	repo := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(filepath.Join(repo, ".fibe"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config.RepoPath(repo), []byte(repoFile), 0o600); err != nil {
		t.Fatal(err)
	}
	return api, core, repo
}

func TestSaveToolchainDoesNotReplaceConcurrentChoice(t *testing.T) {
	_, core, repo := toolchainCore(t, toolchainRepoFile)
	tc := config.ToolchainConfig{Name: config.ToolchainCustom, Check: "first", Tests: []string{"t/**"}}
	if err := core.SaveToolchain(repo, tc, 0); err != nil {
		t.Fatal(err)
	}
	tc.Check = "second"
	if err := core.SaveToolchain(repo, tc, 0); err == nil {
		t.Fatal("overwrote another selection")
	}
	if !strings.Contains(read(t, config.RepoPath(repo)), "first") {
		t.Fatal("lost initial selection")
	}
}
