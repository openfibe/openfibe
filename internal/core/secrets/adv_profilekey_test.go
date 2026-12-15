package secrets_test

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/secrets"
)

// TestDefaultStore: Default выбирает хранилище системы — файл api-keys.yaml на linux,
// связку на darwin; файл работает через t.TempDir().
func TestDefaultStore(t *testing.T) {
	dir := t.TempDir()
	f, ok := secrets.Default("linux", dir).(secrets.File)
	if !ok || f.Path != filepath.Join(dir, "api-keys.yaml") {
		t.Fatalf("linux: ожидался File с путём %s, получен %#v", filepath.Join(dir, "api-keys.yaml"), f)
	}
	ctx := context.Background()
	if err := f.Set(ctx, "https://api.z.ai", "sk-default-1"); err != nil {
		t.Fatal(err)
	}
	key, ok, err := f.Get(ctx, "https://api.z.ai")
	if err != nil || !ok || key != "sk-default-1" {
		t.Fatalf("Get: key %q ok %v err %v", key, ok, err)
	}
	if _, ok := secrets.Default("darwin", dir).(secrets.Keychain); !ok {
		t.Fatal("darwin: ожидался Keychain")
	}
}

// advErrKeys — стаб хранилища, отвечающий ошибкой.
type advErrKeys struct{}

func (advErrKeys) Get(context.Context, string) (string, bool, error) {
	return "", false, errors.New("read API keys: boom")
}

// TestProfileKeyReasons: правило «платный без ключа — причина, бесплатный — без ключа»
// с прежними текстами причин; nil-хранилище допустимо.
func TestProfileKeyReasons(t *testing.T) {
	const origin = "https://api.z.ai"
	paid := config.Profile{Name: "glm", Kind: config.KindAPI, BaseURL: origin, Model: "m", Lane: config.LanePaid}
	free := paid
	free.Lane = config.LaneFree

	dir := t.TempDir()
	f := secrets.File{Path: filepath.Join(dir, "keys.yaml")}

	key, reason := secrets.ProfileKey(t.Context(), f, paid)
	if key != "" || !strings.Contains(reason, origin) || !strings.Contains(reason, "no API key is saved for") {
		t.Fatalf("платный без ключа: key %q reason %q", key, reason)
	}
	key, reason = secrets.ProfileKey(t.Context(), f, free)
	if key != "" || reason != "" {
		t.Fatalf("бесплатный без ключа: key %q reason %q", key, reason)
	}
	if err := f.Set(t.Context(), origin, "sk-adv-1"); err != nil {
		t.Fatal(err)
	}
	key, reason = secrets.ProfileKey(t.Context(), f, paid)
	if key != "sk-adv-1" || reason != "" {
		t.Fatalf("с ключом: key %q reason %q", key, reason)
	}
	key, reason = secrets.ProfileKey(t.Context(), advErrKeys{}, paid)
	if key != "" || reason != "read API keys: boom" {
		t.Fatalf("ошибка хранилища: key %q reason %q", key, reason)
	}
	key, reason = secrets.ProfileKey(t.Context(), nil, paid)
	if key != "" || !strings.Contains(reason, origin) {
		t.Fatalf("nil-хранилище, платный: key %q reason %q", key, reason)
	}
	key, reason = secrets.ProfileKey(t.Context(), nil, free)
	if key != "" || reason != "" {
		t.Fatalf("nil-хранилище, бесплатный: key %q reason %q", key, reason)
	}
	key, reason = secrets.ProfileKey(t.Context(), f, config.Profile{Kind: config.KindAPI, Lane: config.LanePaid})
	if key != "" || reason != "the profile has no base_url or model" {
		t.Fatalf("пустые base_url/model: key %q reason %q", key, reason)
	}
	key, reason = secrets.ProfileKey(t.Context(), f, config.Profile{Kind: config.KindAPI, BaseURL: "::bad::", Model: "m"})
	if key != "" || !strings.HasPrefix(reason, "the profile base_url: ") {
		t.Fatalf("плохой адрес: key %q reason %q", key, reason)
	}
}
