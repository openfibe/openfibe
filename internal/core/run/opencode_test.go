package run

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
)

// ocDefaultTransport подменяет общий транспорт: записывает имя клиента и рвёт запрос.
type ocDefaultTransport struct{ agent string }

func (tr *ocDefaultTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	tr.agent = r.Header.Get("User-Agent")
	return nil, errors.New("no network in tests")
}

// «Выпущенная версия»: версия программы доходит до запроса ревьюера через DefaultExecutor.
func TestOCGoDefaultExecutorVersion(t *testing.T) {
	old := http.DefaultTransport
	defer func() { http.DefaultTransport = old }()
	for version, want := range map[string]string{"v0.3.0": "openfibe/0.3.0", "(devel)": "openfibe/dev", "": "openfibe/dev"} {
		tr := &ocDefaultTransport{}
		http.DefaultTransport = tr
		// Срок короче первой паузы повтора: нужен только первый запрос.
		_, _ = DefaultExecutor(nil, version).Run(context.Background(), executor.ExecRequest{
			WorkDir: t.TempDir(), Prompt: "p", Mode: executor.ModeReadOnly, Timeout: 200 * time.Millisecond,
			Profile: config.Profile{Name: "g", Kind: config.KindAPI, Lane: config.LaneFree, Model: "glm-5.3",
				Format: config.FormatAnthropic, BaseURL: "https://opencode.ai/inference/go/anthropic"},
		})
		if tr.agent != want {
			t.Errorf("version %q: User-Agent %q, want %q", version, tr.agent, want)
		}
	}
}
