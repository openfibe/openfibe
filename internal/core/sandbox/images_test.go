package sandbox

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/proc"
)

// Спека app-settings «Подбор песочницы»: список скачанных образов.
func TestImages(t *testing.T) {
	stub := &sbxStub{other: func(context.Context, []string) (proc.Result, error) {
		return proc.Result{Stdout: []byte("golang:1.27\nredis:<none>\n<none>:<none>\n\nnode:24\ngolang:1.27\n")}, nil
	}}
	got, err := Images(t.Context(), "podman", stub.exec)
	if err != nil || !slices.Equal(got, []string{"golang:1.27", "node:24"}) {
		t.Fatalf("образы: %v %v", got, err)
	}
	if c := stub.snapshot(); len(c) != 1 || c[0].name != "podman" || strings.Join(c[0].args, " ") != "image ls --format {{.Repository}}:{{.Tag}}" {
		t.Fatalf("вызовы: %+v", c)
	}
}

func TestImagesFailure(t *testing.T) {
	stub := &sbxStub{other: func(context.Context, []string) (proc.Result, error) {
		return proc.Result{ExitCode: 1, Stderr: []byte("Cannot connect to the Docker daemon\n")}, nil
	}}
	if _, err := Images(t.Context(), "docker", stub.exec); err == nil || !strings.Contains(err.Error(), "Cannot connect to the Docker daemon") {
		t.Fatalf("ошибка: %v", err)
	}
	stub.other = func(context.Context, []string) (proc.Result, error) { return proc.Result{}, errors.New("boom") }
	if _, err := Images(t.Context(), "docker", stub.exec); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("ошибка: %v", err)
	}
}

// Сценарии «Образ уже скачан» и «Подходящего образа нет».
func TestSuggest(t *testing.T) {
	images := []string{"my/golang-tools:1", "acme/golang:9", "postgres:16", "docker.io/library/golang:1.27", "golang:1.26", "node:24", "python:3.12", "localhost:5000/rust:1"}
	for name, want := range map[string]string{
		"go": "docker.io/library/golang:1.27", "node": "node:24", "rust": "", "python": "", "custom": "", "": "",
	} {
		if got := Suggest(name, images); got != want {
			t.Errorf("%q: образ %q, нужен %q", name, got, want)
		}
	}
}

func TestPullCommand(t *testing.T) {
	if got := PullCommand("docker", "go"); got != "docker pull golang:1" {
		t.Errorf("go: %q", got)
	}
	// В стандартном образе Python нет pytest (proposal, решение 2).
	for _, name := range []string{"python", "custom", ""} {
		if got := PullCommand("docker", name); got != "" {
			t.Errorf("%q: %q", name, got)
		}
	}
}
