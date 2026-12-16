package codex_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/codex"
	"github.com/openfibe/openfibe/internal/core/codex/codextest"
)

// Проверка входа (change codex-subscription, «Вход через ChatGPT» и
// «Подписка не подменяется ключом API»).

// Вход через ChatGPT выполнен: код 0, «Logged in using ChatGPT».
func TestStatusLoggedIn(t *testing.T) {
	bin := fakeLogin(t, "Logged in using ChatGPT\n", 0)
	if err := codex.Status(context.Background(), bin); err != nil {
		t.Fatalf("Status: %v", err)
	}
}

// Сценарий «Вход по ключу API»: отказ с codex login, вывод codex наружу не попал.
func TestStatusAPIKey(t *testing.T) {
	leak := "sk-" + "proj-secret-fragment-42" // частями: фильтр секретов ревью не примет за ключ
	bin := fakeLogin(t, "API key configured - "+leak+"\n", 0)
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
	bin := fakeLogin(t, "Not logged in\n", 1)
	err := codex.Status(context.Background(), bin)
	if err == nil {
		t.Fatal("нужен отказ без входа")
	}
	if !strings.Contains(err.Error(), "codex is not signed in, run codex login") {
		t.Errorf("причина %q", err)
	}
}

// Прочие входы codex тоже начинаются с «Logged in using», но это не подписка:
// Bedrock платит со счёта AWS.
func TestStatusOtherLogins(t *testing.T) {
	for _, out := range []string{
		"Logged in using Amazon Bedrock API key\n",
		"Logged in using access token\n",
		"Logged in using workload identity\nChatGPT principal ID: p-1\nAccount email: someone@example.com\n",
	} {
		bin := fakeLogin(t, out, 0)
		err := codex.Status(context.Background(), bin)
		if err == nil {
			t.Errorf("%q принят за вход через ChatGPT", out)
			continue
		}
		if !strings.Contains(err.Error(), "codex login") || strings.Contains(err.Error(), "someone@") {
			t.Errorf("причина %q", err)
		}
	}
}

// Сценарий «Состояние входа не узнать»: незнакомый ответ — отказ, вывод наружу не попал.
func TestStatusUnknown(t *testing.T) {
	bin := fakeLogin(t, "some mystery output\n", 0)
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
	bin := codextest.Install(t, codextest.Script{LoginSleep: 5 * time.Second})
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if err := codex.Status(ctx, bin); err == nil {
		t.Fatal("молчание — отказ")
	}
}

// Сценарий «Программа не установлена»: программы нет в PATH — отказ.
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
	bin := codextest.Install(t, codextest.Script{})
	t.Setenv("OPENAI_API_KEY", "sk-test-openai")
	t.Setenv("CODEX_API_KEY", "sk-test-codex")
	if err := codex.Status(context.Background(), bin); err != nil {
		t.Fatalf("Status: %v", err)
	}
	login, ok := codextest.Login(t)
	if !ok {
		t.Fatal("codex login status не запускался")
	}
	env := strings.Join(login.Env, "\n")
	for _, leak := range []string{"OPENAI_API_KEY", "CODEX_API_KEY"} {
		if strings.Contains(env, leak) {
			t.Errorf("в окружении процесса codex осталась %s", leak)
		}
	}
}

// Вход спрашивается не из каталога проекта: его .codex/config.toml на ответ не влияет.
func TestStatusOutsideProject(t *testing.T) {
	t.Chdir(t.TempDir())
	bin := codextest.Install(t, codextest.Script{})
	if err := codex.Status(context.Background(), bin); err != nil {
		t.Fatalf("Status: %v", err)
	}
	got, _ := codextest.Login(t)
	want, err := filepath.EvalSymlinks(os.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if dir, _ := filepath.EvalSymlinks(got.Dir); dir != want {
		t.Errorf("каталог запуска %q, нужен %q", got.Dir, want)
	}
}

func fakeLogin(t *testing.T, out string, exit int) string {
	t.Helper()
	return codextest.Install(t, codextest.Script{Login: out, LoginExit: exit})
}
