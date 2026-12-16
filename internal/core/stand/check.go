package stand

// Проверка профиля для экрана настроек (add-gui 5.8, спека app-settings «Модели»):
// у локального — модели сервера и активная модель, у платного — только поиск
// программы: платный вызов проверка не делает.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os/exec"
	"slices"
	"strings"

	"github.com/openfibe/openfibe/internal/core/codex"
	"github.com/openfibe/openfibe/internal/core/config"
)

// ListModels возвращает модели, которые называет GET <baseURL>/v1/models, по порядку сервера.
func (c *Client) ListModels(ctx context.Context, baseURL string) ([]string, error) {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if u, err := url.Parse(baseURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("list models: %q is not an http or https address", baseURL)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/v1/models", nil)
	if err != nil {
		return nil, fmt.Errorf("list models: %w", err)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("model server %s is unavailable: %w", baseURL, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("model server %s returned HTTP %d for /v1/models", baseURL, resp.StatusCode)
	}
	var body modelsResponse
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return nil, fmt.Errorf("parse /v1/models response of model server %s: %w", baseURL, err)
	}
	var out []string
	for _, m := range body.Data {
		if id := strings.TrimSpace(m.ID); id != "" {
			out = append(out, id)
		}
	}
	return out, nil
}

// Check — итог проверки профиля.
type Check struct {
	OK bool
	// Models — модели сервера локального профиля; Active — активная (первая).
	Models []string
	Active string
	// Paid — профиль платный: проверка не делала вызова модели.
	Paid   bool
	Detail string
}

// Check проверяет профиль без платного вызова.
func (c *Client) Check(ctx context.Context, p config.Profile) Check {
	if p.Kind == config.KindLocalStand {
		models, err := c.ListModels(ctx, p.BaseURL)
		if err != nil {
			return Check{Detail: err.Error()}
		}
		r := Check{Models: models}
		if len(models) > 0 {
			r.Active = models[0]
		}
		switch {
		case len(models) == 0:
			r.Detail = "the server names no models"
		case p.Model != "" && !slices.Contains(models, p.Model):
			r.Detail = fmt.Sprintf("the server does not offer model %s", p.Model)
		default:
			r.OK = true
			r.Detail = "the server answers; active model " + r.Active
		}
		return r
	}
	// Профиль ChatGPT: код входа через ChatGPT и вход (design §5), без обращения
	// к модели; вывод codex наружу не идёт — в нём бывает почта.
	if p.Kind == config.KindCodexSub {
		r := Check{Paid: p.Lane == config.LanePaid}
		path, err := codex.Find(p.Program)
		if err != nil {
			r.Detail = err.Error()
			return r
		}
		if err := codex.Status(ctx, p.Program); err != nil {
			r.Detail = err.Error()
			return r
		}
		r.OK = true
		r.Detail = "found " + path + "; signed in with ChatGPT; no paid call was made"
		return r
	}
	prog := p.Program
	if prog == "" {
		prog = "claude"
	}
	r := Check{Paid: p.Lane == config.LanePaid}
	path, err := exec.LookPath(prog)
	if err != nil {
		r.Detail = fmt.Sprintf("program %s is not found in PATH", prog)
		return r
	}
	r.OK = true
	r.Detail = "found " + path + "; no paid call was made, the first run will show whether the account works"
	return r
}
