package stand

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/codex/codextest"
	"github.com/openfibe/openfibe/internal/core/config"
)

// add-gui 5.8, спека app-settings «Модели»: модели с сервера и проверка профиля.

func ckServer(t *testing.T, body string, status int) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestListModels(t *testing.T) {
	url := ckServer(t, `{"data":[{"id":"qwen/a"},{"id":" "},{"id":"inkling/b"}]}`, 200)
	got, err := NewClient(nil).ListModels(context.Background(), url+"/")
	if err != nil || !slices.Equal(got, []string{"qwen/a", "inkling/b"}) {
		t.Fatalf("модели: %v %v", got, err)
	}
	if _, err := NewClient(nil).ListModels(context.Background(), ckServer(t, "", 500)); err == nil || !strings.Contains(err.Error(), "HTTP 500") {
		t.Errorf("HTTP 500: %v", err)
	}
	if _, err := NewClient(nil).ListModels(context.Background(), "http://127.0.0.1:1"); err == nil {
		t.Error("недоступный сервер")
	}
	if _, err := NewClient(nil).ListModels(context.Background(), "ftp://x"); err == nil || !strings.Contains(err.Error(), "not an http or https address") {
		t.Error("адрес не http")
	}
}

// Сценарий «Модели с сервера»: проверка предлагает модели сервера и показывает итог.
func TestCheckLocalProfile(t *testing.T) {
	url := ckServer(t, `{"data":[{"id":"qwen/a"},{"id":"qwen/b"}]}`, 200)
	c := NewClient(nil)
	r := c.Check(context.Background(), config.Profile{Name: "s", Kind: config.KindLocalStand, BaseURL: url, Model: "qwen/b"})
	if !r.OK || !slices.Equal(r.Models, []string{"qwen/a", "qwen/b"}) || r.Active != "qwen/a" || r.Paid {
		t.Errorf("годный: %+v", r)
	}
	r = c.Check(context.Background(), config.Profile{Name: "s", Kind: config.KindLocalStand, BaseURL: url, Model: "qwen/z"})
	if r.OK || !strings.Contains(r.Detail, "qwen/z") || len(r.Models) != 2 {
		t.Errorf("модели нет на сервере: %+v", r)
	}
	r = c.Check(context.Background(), config.Profile{Name: "s", Kind: config.KindLocalStand, BaseURL: ckServer(t, `{"data":[]}`, 200)})
	if r.OK || r.Detail != "the server names no models" {
		t.Errorf("сервер без моделей: %+v", r)
	}
	r = c.Check(context.Background(), config.Profile{Name: "s", Kind: config.KindLocalStand, BaseURL: "http://127.0.0.1:1"})
	if r.OK || r.Detail == "" {
		t.Errorf("сервер недоступен: %+v", r)
	}
}

// Сценарий «Готовый профиль» (change codex-subscription, «Проверка профиля ChatGPT»):
// проверка сообщает, что программа найдена и вход выполнен, без платного вызова;
// почта и токены в ответе не показываются.
func TestCheckCodexProfile(t *testing.T) {
	bin := codextest.Install(t, codextest.Script{})
	r := NewClient(nil).Check(context.Background(), config.Profile{Name: "gpt", Kind: config.KindCodexSub, Lane: config.LanePaid, Program: bin, Model: "gpt-6"})
	if !r.OK || !r.Paid || !strings.Contains(r.Detail, bin) || !strings.Contains(r.Detail, "no paid call") || strings.Contains(r.Detail, "someone@example.com") {
		t.Errorf("годный: %+v", r)
	}
	if _, called := codextest.Exec(t); called {
		t.Error("проверка запустила codex exec")
	}
	// Сценарий «Вход не выполнен»: причина называет команду входа, вызова нет.
	bin = codextest.Install(t, codextest.Script{Login: "Not logged in\n"})
	r = NewClient(nil).Check(context.Background(), config.Profile{Name: "gpt", Kind: config.KindCodexSub, Lane: config.LanePaid, Program: bin})
	if r.OK || !strings.Contains(r.Detail, "codex login") {
		t.Errorf("без входа: %+v", r)
	}
	// Сценарий «Программа не установлена»: заданная программа не найдена.
	r = NewClient(nil).Check(context.Background(), config.Profile{Name: "gpt", Kind: config.KindCodexSub, Lane: config.LanePaid, Program: filepath.Join(t.TempDir(), "no-codex")})
	if r.OK || !strings.Contains(r.Detail, "not installed or not on PATH") {
		t.Errorf("нет программы: %+v", r)
	}
}

// Сценарий «Проверка платного профиля»: без платного вызова — только поиск программы.
func TestCheckPaidProfile(t *testing.T) {
	dir := t.TempDir()
	prog := filepath.Join(dir, "claude")
	// Программа, вызов которой видно: проверка не должна её запускать.
	if err := os.WriteFile(prog, []byte("#!/bin/sh\ntouch "+filepath.Join(dir, "called")+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	r := NewClient(nil).Check(context.Background(), config.Profile{Name: "c", Kind: config.KindClaudeSub, Lane: config.LanePaid, Model: "opus"})
	if !r.OK || !r.Paid || !strings.Contains(r.Detail, prog) || !strings.Contains(r.Detail, "no paid call") {
		t.Errorf("claude: %+v", r)
	}
	if _, err := os.Stat(filepath.Join(dir, "called")); err == nil {
		t.Error("проверка запустила платную программу")
	}
	r = NewClient(nil).Check(context.Background(), config.Profile{Name: "t", Kind: config.KindCLITemplate, Lane: config.LanePaid, Program: "nope-prog"})
	if r.OK || !strings.Contains(r.Detail, "nope-prog") {
		t.Errorf("нет программы: %+v", r)
	}
}
