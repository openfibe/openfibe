package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/secrets"
)

// chat-any-model, спека app-settings «Модели» и «Ключи API».

// keysCore — ядро с ключами в файле и профилем gpt сервиса srv.
func keysCore(t *testing.T, srv string) (*SettingsAPI, *Core, secrets.File) {
	t.Helper()
	dir := t.TempDir()
	keys := secrets.File{Path: filepath.Join(dir, "keys.yaml")}
	p := Paths{Sessions: filepath.Join(dir, "sessions.db"), Journal: filepath.Join(dir, "journal.db"),
		GlobalDir: filepath.Join(dir, "global"), Home: filepath.Join(dir, "home"), Snapshots: filepath.Join(dir, "snapshots"), Keys: keys}
	if err := os.MkdirAll(p.GlobalDir, 0o700); err != nil {
		t.Fatal(err)
	}
	cfg := "default_local: stand\nprofiles:\n  stand:\n    kind: local_stand\n    family: qwen\n    lane: free\n    base_url: http://127.0.0.1:1\n    model: m\n" +
		"  gpt:\n    kind: api\n    format: openai\n    family: gpt\n    base_url: " + srv + "/v1\n    model: gpt-test\n"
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
	return api, core, keys
}

func TestSettingsAPIKeys(t *testing.T) {
	var auth []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = append(auth, r.URL.Path+" "+r.Header.Get("Authorization"))
		_, _ = w.Write([]byte(`{"data":[{"id":"gpt-test"},{"id":"gpt-other"}]}`))
	}))
	defer srv.Close()
	api, core, keys := keysCore(t, srv.URL)
	ctx := context.Background()
	base := srv.URL + "/v1"

	if has, err := api.HasAPIKey(base); err != nil || has {
		t.Fatalf("before: %v %v", has, err)
	}
	// Проверка без ключа к сервису не обращается.
	c, err := api.Check(ctx, "", "gpt")
	if err != nil || c.OK || !strings.Contains(c.Detail, "no API key") || len(auth) != 0 {
		t.Fatalf("check without key: %+v %v %v", c, err, auth)
	}
	if err := api.SetAPIKey(base, "sk-settings-1"); err != nil {
		t.Fatal(err)
	}
	origin, _ := config.Origin(base)
	if key, ok, _ := keys.Get(ctx, origin); !ok || key != "sk-settings-1" {
		t.Fatalf("stored %q %v", key, ok)
	}
	if has, err := api.HasAPIKey(base); err != nil || !has {
		t.Fatalf("after: %v %v", has, err)
	}
	models, err := api.ServiceModels(ctx, base, "openai")
	if err != nil || len(models) != 2 || models[0].ID != "gpt-test" || models[0].Family != "gpt" || models[1].ID != "gpt-other" {
		t.Fatalf("models %v %v", models, err)
	}
	c, err = api.Check(ctx, "", "gpt")
	if err != nil || !c.OK || !c.Paid || !strings.Contains(c.Detail, "gpt-test") {
		t.Fatalf("check: %+v %v", c, err)
	}
	if want := []string{"/v1/models Bearer sk-settings-1", "/v1/models Bearer sk-settings-1"}; !reflect.DeepEqual(auth, want) {
		t.Errorf("requests %q", auth)
	}
	// Ключ ни в конфиге, ни в описании экрана.
	if data, _ := os.ReadFile(config.GlobalPath(api.globalDir)); strings.Contains(string(data), "sk-settings-1") {
		t.Error("key in profiles.yaml")
	}
	// Удаление ключа: профиль недоступен в списке моделей диалога.
	if err := api.DeleteAPIKey(base); err != nil {
		t.Fatal(err)
	}
	if has, _ := api.HasAPIKey(base); has {
		t.Error("key left")
	}
	list, err := core.Chat.Models(ctx, relGitRepo(t))
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range list {
		if m.Name == "gpt" && !strings.Contains(m.Unavailable, "no API key") {
			t.Errorf("gpt after delete: %+v", m)
		}
	}
	if err := api.SetAPIKey(base, "bad key"); err == nil {
		t.Error("bad key accepted")
	}
}

func TestSettingsAPIServices(t *testing.T) {
	api, _ := NewSettingsAPI()
	if got := api.APIServices(); !reflect.DeepEqual(got, config.APIServices()) {
		t.Errorf("services %v", got)
	}
}

// Хранилище по умолчанию: связка ключей на macOS, файл 0600 в каталоге конфига — на прочих.
func TestDefaultKeyStore(t *testing.T) {
	s := DefaultKeys(runtime.GOOS, "/cfg")
	switch runtime.GOOS {
	case "darwin":
		if k, ok := s.(secrets.Keychain); !ok || k.Program != "/usr/bin/security" {
			t.Errorf("store %#v", s)
		}
	default:
		if f, ok := s.(secrets.File); !ok || f.Path != filepath.Join("/cfg", "api-keys.yaml") {
			t.Errorf("store %#v", s)
		}
	}
	if f, ok := DefaultKeys("linux", "/cfg").(secrets.File); !ok || f.Path != filepath.Join("/cfg", "api-keys.yaml") {
		t.Errorf("linux store")
	}
}
