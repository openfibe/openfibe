package main

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
)

// ocAgent подменяет общий транспорт: записывает имя клиента и рвёт запрос.
type ocAgent struct{ agent string }

func (tr *ocAgent) RoundTrip(r *http.Request) (*http.Response, error) {
	tr.agent = r.Header.Get("User-Agent")
	return nil, errors.New("no network in tests")
}

// «Выпущенная версия»: исполнитель команд fibe называет сервису версию программы.
func TestOCGoSwarmExecutorVersion(t *testing.T) {
	tr, old := &ocAgent{}, http.DefaultTransport
	http.DefaultTransport = tr
	defer func() { http.DefaultTransport = old }()
	_, _ = swarmExecutor(nil, "v0.3.0").Run(context.Background(), executor.ExecRequest{
		WorkDir: t.TempDir(), Prompt: "p", Mode: executor.ModeReadOnly, Timeout: 200 * time.Millisecond,
		Profile: config.Profile{Name: "g", Kind: config.KindAPI, Lane: config.LaneFree, Model: "glm-5.3",
			Format: config.FormatAnthropic, BaseURL: "https://opencode.ai/inference/go/anthropic"},
	})
	if tr.agent != "openfibe/0.3.0" {
		t.Fatalf("User-Agent %q", tr.agent)
	}
}
