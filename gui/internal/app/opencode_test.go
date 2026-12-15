package app

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/secrets"
)

// opencode-go: проверка ключа в настройках и версия приложения в запросах.

const ocBase = "https://opencode.ai/inference/go/anthropic"

// ocNet отвечает за opencode.ai: код и тело запроса расхода, список моделей.
type ocNet struct {
	mu     sync.Mutex
	status int
	body   string
	seen   []string // метод и путь
	agents []string
}

func (n *ocNet) RoundTrip(r *http.Request) (*http.Response, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.seen = append(n.seen, r.Method+" "+r.URL.Path)
	n.agents = append(n.agents, r.Header.Get("User-Agent"))
	code, body := http.StatusOK, `{"data":[{"id":"glm-5.3"},{"id":"kimi-k3"}]}`
	switch {
	case strings.HasSuffix(r.URL.Path, "/usage"):
		code, body = n.status, n.body
	case r.Method == http.MethodPost:
		code, body = http.StatusBadRequest, `{"error":{"message":"stop"}}`
	}
	return &http.Response{StatusCode: code, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
}

func (n *ocNet) take() []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	out := n.seen
	n.seen = nil
	return out
}

// ocSettings — настройки с профилями OpenCode Go и ключом sk-oc.
func ocSettings(t *testing.T, n *ocNet) (*SettingsAPI, *Core) {
	t.Helper()
	dir := t.TempDir()
	p := Paths{Sessions: filepath.Join(dir, "sessions.db"), Journal: filepath.Join(dir, "journal.db"),
		GlobalDir: filepath.Join(dir, "global"), Home: filepath.Join(dir, "home"), Snapshots: filepath.Join(dir, "snapshots"),
		Keys: secrets.File{Path: filepath.Join(dir, "keys.yaml")}, Version: "v0.3.0"}
	if err := os.MkdirAll(p.GlobalDir, 0o700); err != nil {
		t.Fatal(err)
	}
	prof := func(name, base, model string) string {
		return "  " + name + ":\n    kind: api\n    family: glm\n    base_url: " + base + "\n    model: " + model + "\n"
	}
	cfg := "default_local: stand\nprofiles:\n  stand:\n    kind: local_stand\n    family: qwen\n    lane: free\n    base_url: http://127.0.0.1:1\n    model: m\n" +
		prof("go", ocBase, "glm-5.3") + prof("gone", ocBase, "glm-1") + prof("balance", "https://opencode.ai/inference/anthropic", "glm-5.3")
	if err := os.WriteFile(config.GlobalPath(p.GlobalDir), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	core, err := Open(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = core.Close() })
	api, attach := NewSettingsAPI()
	attach(p.GlobalDir, core)
	api.httpClient = &http.Client{Transport: n}
	if err := api.SetAPIKey(ocBase, "sk-oc"); err != nil {
		t.Fatal(err)
	}
	return api, core
}

func TestOCGoSettingsKeyCheck(t *testing.T) {
	const usage, models = "GET /inference/go/v1/usage", "GET /inference/go/anthropic/v1/models"
	ctx := context.Background()
	for _, tc := range []struct {
		name, profile, body, want string
		status                    int
		ok                        bool
		seen                      []string
	}{
		{"неверный ключ", "go", `{"error":{"message":"bad sk-oc"}}`, "rejected the API key", 401, false, []string{usage}},
		{"нет подписки", "go", `{"error":{"message":"OpenCode Go subscription required for sk-oc"}}`, "subscription required", 403, false, []string{usage}},
		{"сервис недоступен", "go", `{}`, "unavailable", 500, false, []string{usage}},
		{"рабочий ключ", "go", `{}`, "offers model glm-5.3", 200, true, []string{usage, models}},
		{"модели нет в списке", "gone", `{}`, "does not offer model glm-1", 200, false, []string{usage, models}},
		{"оплата с баланса", "balance", `{}`, "offers model glm-5.3", 401, true, []string{"GET /inference/anthropic/v1/models"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n := &ocNet{status: tc.status, body: tc.body}
			api, _ := ocSettings(t, n)
			c, err := api.Check(ctx, "", tc.profile)
			if err != nil || c.OK != tc.ok || !strings.Contains(c.Detail, tc.want) || strings.Contains(c.Detail, "sk-oc") {
				t.Fatalf("check %+v %v", c, err)
			}
			if got := n.take(); !reflect.DeepEqual(got, tc.seen) {
				t.Errorf("requests %q, want %q", got, tc.seen)
			}
			if tc.profile != "go" {
				return
			}
			// «Ask the service» отвечает так же.
			list, err := api.ServiceModels(ctx, ocBase, config.FormatAnthropic)
			if (err == nil) != tc.ok || (tc.ok && len(list) != 2) {
				t.Fatalf("ask %v %v", list, err)
			}
			if err != nil && (!strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "sk-oc")) {
				t.Errorf("ask error %v", err)
			}
			if n.agents[0] != "openfibe/0.3.0" {
				t.Errorf("User-Agent %q", n.agents[0])
			}
		})
	}
}

// Без ключа «Ask the service» показывает открытый список.
func TestOCGoSettingsAskWithoutKey(t *testing.T) {
	n := &ocNet{status: 401}
	api, _ := ocSettings(t, n)
	if err := api.DeleteAPIKey(ocBase); err != nil {
		t.Fatal(err)
	}
	list, err := api.ServiceModels(context.Background(), ocBase, config.FormatAnthropic)
	if err != nil || len(list) != 2 {
		t.Fatalf("ask %v %v", list, err)
	}
	if got := n.take(); len(got) != 1 || strings.HasSuffix(got[0], "/usage") {
		t.Errorf("requests %q", got)
	}
}

// Версия приложения доходит до запроса диалога.
func TestOCGoChatVersion(t *testing.T) {
	n := &ocNet{status: 200}
	old := http.DefaultTransport
	http.DefaultTransport = n
	t.Cleanup(func() { http.DefaultTransport = old })
	_, core := ocSettings(t, n)
	ctx := context.Background()
	x, err := core.Chat.Create(ctx, relGitRepo(t))
	if err != nil {
		t.Fatal(err)
	}
	if err := core.Chat.SetModel(ctx, x.ID, "go"); err != nil {
		t.Fatal(err)
	}
	if err := core.Chat.Send(ctx, x.ID, "hi"); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		n.mu.Lock()
		for i, s := range n.seen {
			if strings.HasPrefix(s, "POST ") {
				agent := n.agents[i]
				n.mu.Unlock()
				if agent != "openfibe/0.3.0" {
					t.Fatalf("User-Agent %q", agent)
				}
				return
			}
		}
		n.mu.Unlock()
	}
	t.Fatal("no request to the model")
}

// Версия приложения доходит до запроса ревьюера в рое.
func TestOCGoSwarmVersion(t *testing.T) {
	n := &ocNet{}
	old := http.DefaultTransport
	http.DefaultTransport = n
	t.Cleanup(func() { http.DefaultTransport = old })
	_, core := ocSettings(t, n)
	_, _ = swarmExecutor(core.Paths).Run(context.Background(), executor.ExecRequest{
		WorkDir: t.TempDir(), Prompt: "p", Mode: executor.ModeReadOnly, Timeout: 5 * time.Second,
		Profile: config.Profile{Name: "go", Kind: config.KindAPI, Lane: config.LanePaid, Model: "glm-5.3",
			Format: config.FormatAnthropic, BaseURL: ocBase},
	})
	if len(n.agents) != 1 || n.agents[0] != "openfibe/0.3.0" {
		t.Fatalf("User-Agent %q", n.agents)
	}
}
