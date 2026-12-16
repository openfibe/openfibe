package codex_test

// Поддельный codex (change codex-subscription): тестовый бинарник запускает сам
// себя с FIBE_FAKE_CODEX=1. Печатает заданный текст в stderr и выходит с заданным
// кодом — как настоящий `codex login status`.

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

const (
	fakeCodexEnv  = "FIBE_FAKE_CODEX"
	fakeOutEnv    = "FIBE_FAKE_CODEX_OUT"
	fakeExitEnv   = "FIBE_FAKE_CODEX_EXIT"
	fakeSleepEnv  = "FIBE_FAKE_CODEX_SLEEP"
	fakeEnvLogEnv = "FIBE_FAKE_CODEX_ENVLOG"
)

func TestMain(m *testing.M) {
	if os.Getenv(fakeCodexEnv) != "" {
		os.Exit(fakeCodex())
	}
	os.Exit(m.Run())
}

func fakeCodex() int {
	if d := os.Getenv(fakeSleepEnv); d != "" {
		if dur, err := time.ParseDuration(d); err == nil {
			time.Sleep(dur)
		}
	}
	if path := os.Getenv(fakeEnvLogEnv); path != "" {
		_ = os.WriteFile(path, []byte(strings.Join(os.Environ(), "\n")+"\n"), 0o600)
	}
	if out := os.Getenv(fakeOutEnv); out != "" {
		fmt.Fprint(os.Stderr, out)
	}
	if code := os.Getenv(fakeExitEnv); code != "" {
		if n, err := strconv.Atoi(code); err == nil {
			os.Exit(n)
		}
	}
	os.Exit(0)
	return 0
}
