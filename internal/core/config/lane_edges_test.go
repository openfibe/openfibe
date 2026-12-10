package config

import (
	"strings"
	"testing"
)

// Замороженные тесты change'а local-lane-edges (design §1).

func TestClaudeProgramIsPaid(t *testing.T) {
	for _, program := range []string{"claude", "/usr/local/bin/claude", "Claude", "./claude"} {
		_, err := loadGlobal(t, "profiles:\n  own:\n    kind: cli_template\n    program: "+program+"\n    lane: free\n")
		if err == nil || !strings.Contains(err.Error(), "profile own") || !strings.Contains(err.Error(), "lane must be paid") {
			t.Errorf("%s: ожидалась ошибка полосы, получено %v", program, err)
		}
		cfg, err := loadGlobal(t, "profiles:\n  own:\n    kind: cli_template\n    program: "+program+"\n")
		if err != nil || cfg.Profiles["own"].Lane != LanePaid {
			t.Errorf("%s без lane: %v, ожидали paid", program, err)
		}
	}
	// Другая программа, в том числе с похожим именем, остаётся на совести пользователя.
	for _, program := range []string{"/opt/agent", "claude-wrapper", "/opt/claude/run"} {
		cfg, err := loadGlobal(t, "profiles:\n  own:\n    kind: cli_template\n    program: "+program+"\n    lane: free\n")
		if err != nil || cfg.Profiles["own"].Lane != LaneFree {
			t.Errorf("%s: %v, ожидали free", program, err)
		}
	}
	// Стенд со своим claude работает через --bare и остаётся бесплатным.
	if _, err := loadGlobal(t, "profiles:\n  basalt:\n    kind: local_stand\n    program: /opt/claude\n    lane: free\n"); err != nil {
		t.Errorf("local_stand с program: %v", err)
	}
}

func TestBaseURLWithoutCredentials(t *testing.T) {
	for _, tc := range []struct{ url, secret string }{
		{"http://user:s3cret@stand:8004", "s3cret"},
		{"http://tok3n@stand:8004", "tok3n"},
		{"https://:s3cret@stand", "s3cret"},
		{"user:s3cret@stand:8004", "s3cret"},
		{"http://user:s3cret%zz@stand", "s3cret"},
		{"stand-s3cret:8004", "s3cret"},
		{"http:///s3cret", "s3cret"},
		{"ftp://stand-s3cret/", "s3cret"},
		{"  ", "\"  \""},
	} {
		for _, rest := range []string{"    kind: local_stand\n", "    kind: local_stand\n    executor: native\n", "    kind: claude_sub\n"} {
			_, err := loadGlobal(t, "profiles:\n  basalt:\n"+rest+"    base_url: \""+tc.url+"\"\n")
			if err == nil || !strings.Contains(err.Error(), "profile basalt") || !strings.Contains(err.Error(), "base_url") {
				t.Errorf("%s: ожидалась ошибка с именем профиля и base_url, получено %v", tc.url, err)
				continue
			}
			if strings.Contains(err.Error(), tc.secret) || strings.Contains(err.Error(), "stand") {
				t.Errorf("в сообщении адрес или его часть: %v", err)
			}
		}
	}
	for _, url := range []string{"http://127.0.0.1:8004/", "https://stand.example/api@v1", "http://[::1]:8004", ""} {
		cfg, err := loadGlobal(t, "profiles:\n  basalt:\n    kind: local_stand\n    base_url: \""+url+"\"\n")
		if err != nil || cfg.Profiles["basalt"].BaseURL != url {
			t.Errorf("%q: %v, адрес должен остаться прежним", url, err)
		}
	}
}
