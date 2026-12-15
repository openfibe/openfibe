package app

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/config"
)

// onlyPrograms оставляет в PATH только git и программы scripts (имя → тело sh).
func onlyPrograms(t *testing.T, scripts map[string]string) {
	t.Helper()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	scripts["git"] = "exec '" + git + "' \"$@\""
	for name, body := range scripts {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
}

// commitFile делает каталог репозиторием с одним закоммиченным файлом.
func commitFile(t *testing.T, repo, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(repo, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "-q"}, {"config", "user.name", "t"}, {"config", "user.email", "t@t"}, {"add", name}, {"commit", "-qm", "i"}} {
		if out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git: %v %s", err, out)
		}
	}
}

// Спека app-settings «Шаги форм локальной модели и Claude»: семейство и окно с сервера.
func TestServerModelsDescribeThemselves(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" || r.Header.Get("Authorization") != "" || r.Header.Get("X-Api-Key") != "local" {
			t.Errorf("запрос %s %v", r.URL.Path, r.Header)
		}
		_, _ = w.Write([]byte(`{"data":[{"id":"qwen/qwen4-35b-a3b","meta":{"n_ctx":1048576}},{"id":"zai/glm-5","max_model_len":131072}]}`))
	}))
	t.Cleanup(srv.Close)
	api, _, _ := setEnv(t)
	got, err := api.ServerModels(t.Context(), srv.URL)
	if err != nil || len(got) != 2 {
		t.Fatalf("модели: %+v %v", got, err)
	}
	if got[0].Family != "qwen" || got[0].ContextWindow != 1048576 || got[1].Family != "glm" || got[1].ContextWindow != 131072 {
		t.Fatalf("модели: %+v", got)
	}
}

// Сценарии «Образ уже скачан», «Установлен только Podman».
func TestSandboxOptions(t *testing.T) {
	api, _, repo := setEnv(t)
	onlyPrograms(t, map[string]string{"podman": "echo docker.io/library/postgres:16; echo docker.io/library/golang:1.27"})
	commitFile(t, repo, "go.mod", "module x\n")
	o := api.SandboxOptions(t.Context(), repo)
	if !slices.Equal(o.Runtimes, []string{"podman"}) || o.Runtime != "podman" || len(o.Images) != 2 || o.Image != "docker.io/library/golang:1.27" || o.Problem != "" {
		t.Fatalf("песочница: %+v", o)
	}
	if o := api.SandboxOptions(t.Context(), ""); o.Image != "" || len(o.Images) != 2 {
		t.Fatalf("без проекта: %+v", o)
	}
}

// Сценарий «Подходящего образа нет»; обе программы — Docker.
func TestSandboxOptionsNoImage(t *testing.T) {
	api, _, repo := setEnv(t)
	onlyPrograms(t, map[string]string{"docker": "echo postgres:16", "podman": "echo golang:1.27"})
	commitFile(t, repo, "go.mod", "module x\n")
	o := api.SandboxOptions(t.Context(), repo)
	if len(o.Runtimes) != 2 || o.Runtime != "docker" || o.Image != "" || o.Pull != "docker pull golang:1" {
		t.Fatalf("песочница: %+v", o)
	}
}

// Программа из конфига важнее первой найденной.
func TestSandboxOptionsConfiguredRuntime(t *testing.T) {
	api, global, repo := setEnv(t)
	cfg := read(t, config.GlobalPath(global)) + "\nsandbox:\n  runtime: podman\n"
	if err := os.WriteFile(config.GlobalPath(global), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	onlyPrograms(t, map[string]string{"docker": "echo node:24", "podman": "echo golang:1.27"})
	commitFile(t, repo, "go.mod", "module x\n")
	if o := api.SandboxOptions(t.Context(), repo); o.Runtime != "podman" || o.Image != "golang:1.27" {
		t.Fatalf("песочница: %+v", o)
	}
}

// Сценарий «Нет программы контейнеров» и незапущенный Docker.
func TestSandboxOptionsProblem(t *testing.T) {
	api, _, _ := setEnv(t)
	onlyPrograms(t, map[string]string{})
	if o := api.SandboxOptions(t.Context(), ""); o.Runtime != "" || o.Image != "" || o.Problem != "Docker or Podman is not installed." {
		t.Fatalf("без программ: %+v", o)
	}
	onlyPrograms(t, map[string]string{"docker": "echo 'Cannot connect to the Docker daemon' >&2; exit 1"})
	if o := api.SandboxOptions(t.Context(), ""); o.Runtime != "docker" || !strings.Contains(o.Problem, "Cannot connect to the Docker daemon") {
		t.Fatalf("Docker не запущен: %+v", o)
	}
}

// Сценарий «Гейт не задан»: действующие команда и срок.
func TestSettingsGateDefaults(t *testing.T) {
	api, _, repo := setEnv(t)
	commitFile(t, repo, "package.json", "{}\n")
	if s := api.Load(repo); s.GateCheck != "npm test" || s.GateTimeoutMin != 5 {
		t.Fatalf("гейт: %q %d", s.GateCheck, s.GateTimeoutMin)
	}
	if s := api.Load(""); s.GateCheck != "" {
		t.Fatalf("без проекта: %q", s.GateCheck)
	}
}
