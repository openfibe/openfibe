package codex_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/codex"
)

// Проверка входа (change codex-subscription, «Вход через ChatGPT» и
// «Подписка не подменяется ключом API»).

// Сценарий «Вход не выполнен» (наоборот — вход есть): код 0, «Logged in using».
func TestStatusLoggedIn(t *testing.T) {
	bin, restore := fakeLogin(t, "Logged in using ChatGPT\n", "0")
	defer restore()
	if err := codex.Status(context.Background(), bin); err != nil {
		t.Fatalf("Status: %v", err)
	}
}

// Сценарий «Вход по ключу API»: отказ с codex login, вывод codex наружу не попал.
func TestStatusAPIKey(t *testing.T) {
	const leak = "sk-proj-secret-fragment-42"
	bin, restore := fakeLogin(t, "API key configured - "+leak+"\n", "0")
	defer restore()
	err := codex.Status(context.Background(), bin)
	if err == nil {
		t.Fatal("нужен отказ при входе по ключу API")
	}
	for _, want := range []string{"codex is signed in with an API key", "codex login"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("в причине %q нет %q", err, want)
		}
	}
	if strings.Contains(err.Error(), leak) {
		t.Errorf("вывод codex попал в причину: %q", err)
	}
}

// Сценарий «Вход не выполнен»: «Not logged in», код 1 — отказ со словом codex login.
func TestStatusNotLoggedIn(t *testing.T) {
	bin, restore := fakeLogin(t, "Not logged in\n", "1")
	defer restore()
	err := codex.Status(context.Background(), bin)
	if err == nil {
		t.Fatal("нужен отказ без входа")
	}
	if !strings.Contains(err.Error(), "codex login") {
		t.Errorf("в причине %q нет codex login", err)
	}
}

// Сценарий «Состояние входа не узнать»: незнакомый ответ — отказ, вывод наружу не попал.
func TestStatusUnknown(t *testing.T) {
	bin, restore := fakeLogin(t, "some mystery output\n", "0")
	defer restore()
	err := codex.Status(context.Background(), bin)
	if err == nil {
		t.Fatal("незнакомый ответ — отказ")
	}
	if strings.Contains(err.Error(), "mystery") {
		t.Errorf("вывод codex попал в причину: %q", err)
	}
}

// Сценарий «Состояние входа не узнать»: процесс не ответил за срок — отказ.
func TestStatusTimeout(t *testing.T) {
	bin, restore := fakeLoginWith(t, map[string]string{fakeSleepEnv: "5s"})
	defer restore()
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if err := codex.Status(ctx, bin); err == nil {
		t.Fatal("молчание — отказ")
	}
}

// Сценарий «Программа не установлена»: отказа нет программы нет в PATH.
func TestStatusMissing(t *testing.T) {
	err := codex.Status(context.Background(), "no-such-codex-binary")
	if err == nil {
		t.Fatal("нужен отказ без программы")
	}
	if !strings.Contains(err.Error(), "not installed or not on PATH") {
		t.Errorf("в причине %q нет not installed or not on PATH", err)
	}
}

// Сценарий «Ключ в окружении»: процесс codex не получает OPENAI_API_KEY и CODEX_API_KEY.
func TestStatusStripsAPIKeysFromEnv(t *testing.T) {
	log := filepath.Join(t.TempDir(), "env.txt")
	bin, restore := fakeLoginWith(t, map[string]string{fakeOutEnv: "Logged in using ChatGPT\n", fakeEnvLogEnv: log})
	defer restore()
	t.Setenv("OPENAI_API_KEY", "sk-test-openai")
	t.Setenv("CODEX_API_KEY", "sk-test-codex")
	if err := codex.Status(context.Background(), bin); err != nil {
		t.Fatalf("Status: %v", err)
	}
	env, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	for _, leak := range []string{"OPENAI_API_KEY", "CODEX_API_KEY"} {
		if strings.Contains(string(env), leak) {
			t.Errorf("в окружении процесса codex осталась %s", leak)
		}
	}
}

func fakeLogin(t *testing.T, out, exit string) (string, func()) {
	t.Helper()
	return fakeLoginWith(t, map[string]string{fakeOutEnv: out, fakeExitEnv: exit})
}

// fakeLoginWith поднимает заглушку codex: путь к тестовому бинарнику и откат среды.
func fakeLoginWith(t *testing.T, extra map[string]string) (string, func()) {
	t.Helper()
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(fakeCodexEnv, "1")
	for k, v := range extra {
		t.Setenv(k, v)
	}
	return bin, func() {}
}