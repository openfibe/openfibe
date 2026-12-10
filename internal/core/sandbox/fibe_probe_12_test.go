package sandbox_test

import (
	"testing"

	"github.com/openfibe/openfibe/internal/core/sandbox"
)

// Зонд: GitGuardEnv дописывает safe.bareRepository=explicit после уже заданных
// пользователем GIT_CONFIG_*; неверный счётчик считается нулём.
func TestProbeGitGuardEnvCount(t *testing.T) {
	cases := []struct {
		count string
		n     string
		total string
	}{
		{"", "0", "1"},
		{"abc", "0", "1"},
		{"-3", "0", "1"},
		{"0", "0", "1"},
		{"2", "2", "3"},
		{"10", "10", "11"},
	}
	for _, c := range cases {
		t.Run("count="+c.count, func(t *testing.T) {
			t.Setenv("GIT_CONFIG_COUNT", c.count)
			got := map[string]string{}
			list := sandbox.GitGuardEnv()
			for _, kv := range list {
				for i := 0; i < len(kv); i++ {
					if kv[i] == '=' {
						got[kv[:i]] = kv[i+1:]
						break
					}
				}
			}
			if len(list) != 3 || len(got) != 3 {
				t.Fatalf("ожидалось 3 переменные, получено %v", list)
			}
			if got["GIT_CONFIG_COUNT"] != c.total {
				t.Errorf("GIT_CONFIG_COUNT = %q, ожидалось %q", got["GIT_CONFIG_COUNT"], c.total)
			}
			if got["GIT_CONFIG_KEY_"+c.n] != "safe.bareRepository" {
				t.Errorf("GIT_CONFIG_KEY_%s = %q", c.n, got["GIT_CONFIG_KEY_"+c.n])
			}
			if got["GIT_CONFIG_VALUE_"+c.n] != "explicit" {
				t.Errorf("GIT_CONFIG_VALUE_%s = %q", c.n, got["GIT_CONFIG_VALUE_"+c.n])
			}
		})
	}
}
