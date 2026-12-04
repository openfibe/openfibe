// Package stand опрашивает локальный стенд (/v1/models) и определяет
// активную модель и её эмпирический лимит параллельности optimal_jobs.
package stand

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
)

// ProbeResult описывает активную модель локального стенда после опроса /v1/models.
type ProbeResult struct {
	BaseURL     string `json:"base_url"`
	ModelID     string `json:"model_id"`
	Family      string `json:"family"`
	OptimalJobs int    `json:"optimal_jobs"`
	Known       bool   `json:"known"`
	Warning     string `json:"warning,omitempty"`
}

// Client выполняет HTTP-опрос локального стенда.
type Client struct {
	httpClient *http.Client
}

// NewClient создаёт клиент опроса стенда. Если httpClient == nil, используется клиент с таймаутом 5 с.
func NewClient(httpClient *http.Client) *Client {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 5 * time.Second}
	}
	return &Client{httpClient: httpClient}
}

type modelsResponse struct {
	Data []struct {
		ID string `json:"id"`
	} `json:"data"`
}

// Probe опрашивает GET <base_url>/v1/models и подбирает параметры активной модели из профиля.
func (c *Client) Probe(ctx context.Context, profile config.Profile) (*ProbeResult, error) {
	baseURL := strings.TrimRight(profile.BaseURL, "/")
	if baseURL == "" {
		return nil, fmt.Errorf("у профиля %q не задан base_url", profile.Name)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/v1/models", nil)
	if err != nil {
		return nil, fmt.Errorf("сборка запроса к стенду: %w", err)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("стенд %s недоступен: %w", baseURL, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("стенд %s вернул HTTP %d на /v1/models", baseURL, resp.StatusCode)
	}

	var body modelsResponse
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return nil, fmt.Errorf("разбор ответа /v1/models стенда %s: %w", baseURL, err)
	}
	if len(body.Data) == 0 || strings.TrimSpace(body.Data[0].ID) == "" {
		return nil, fmt.Errorf("стенд %s вернул пустой список моделей", baseURL)
	}

	modelID := strings.TrimSpace(body.Data[0].ID)
	res := &ProbeResult{
		BaseURL:     baseURL,
		ModelID:     modelID,
		Family:      profile.Family,
		OptimalJobs: 1,
	}

	if known, ok := profile.Models[modelID]; ok {
		res.Known = true
		if known.Family != "" {
			res.Family = known.Family
		}
		if known.OptimalJobs > 0 {
			res.OptimalJobs = known.OptimalJobs
		}
		return res, nil
	}

	if res.Family == "" {
		res.Family = inferFamily(modelID)
	}
	res.Warning = fmt.Sprintf("модель %q не описана в профиле %q; используется безопасный лимит optimal_jobs=1 — запустите fibe doctor", modelID, profile.Name)
	return res, nil
}

func inferFamily(modelID string) string {
	lower := strings.ToLower(modelID)
	switch {
	case strings.Contains(lower, "qwen"):
		return "qwen"
	case strings.Contains(lower, "inkling"):
		return "inkling"
	case strings.Contains(lower, "claude"):
		return "claude"
	default:
		if idx := strings.IndexByte(lower, '/'); idx > 0 {
			return lower[:idx]
		}
		return "local"
	}
}
