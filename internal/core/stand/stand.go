// Package stand опрашивает локальный стенд (/v1/models) и определяет
// активную модель и её эмпирический лимит параллельности optimal_jobs.
package stand

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
)

// ProbeResult описывает активную модель локального стенда после опроса /v1/models.
type ProbeResult struct {
	FamilyInferred bool   `json:"family_inferred,omitempty"` // эвристика не подтверждает авторство
	BaseURL        string `json:"base_url"`
	ModelID        string `json:"model_id"`
	Family         string `json:"family"`
	JobsSource     string `json:"jobs_source,omitempty"`
	OptimalJobs    int    `json:"optimal_jobs"`
	Known          bool   `json:"known"`
	Warning        string `json:"warning,omitempty"`
	// Images — принимает ли модель картинки по architecture.input_modalities;
	// nil — сервер не сообщает (chat-images).
	Images *bool `json:"images,omitempty"`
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
		ID           string `json:"id"`
		Architecture *struct {
			InputModalities []string `json:"input_modalities"`
		} `json:"architecture"`
	} `json:"data"`
}

// Probe опрашивает GET <base_url>/v1/models и подбирает параметры активной модели из профиля.
func (c *Client) Probe(ctx context.Context, profile config.Profile) (*ProbeResult, error) {
	baseURL := strings.TrimRight(profile.BaseURL, "/")
	if baseURL == "" {
		return nil, fmt.Errorf("profile %q has no base_url", profile.Name)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/v1/models", nil)
	if err != nil {
		return nil, fmt.Errorf("build model server request: %w", err)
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
	if len(body.Data) == 0 || strings.TrimSpace(body.Data[0].ID) == "" {
		return nil, fmt.Errorf("model server %s returned an empty model list", baseURL)
	}

	modelID := strings.TrimSpace(body.Data[0].ID)
	res := &ProbeResult{
		BaseURL:     baseURL,
		ModelID:     modelID,
		Family:      profile.Family,
		OptimalJobs: 1,
	}
	if a := body.Data[0].Architecture; a != nil && a.InputModalities != nil {
		images := slices.Contains(a.InputModalities, "image")
		res.Images = &images
	}

	// Знание семейства и источник числа мест независимы.
	entry, listed := profile.Models[modelID]
	res.Known = listed || modelID == profile.Model
	if entry.Family != "" {
		res.Family = entry.Family
	}
	if res.Family == "" {
		res.Family = inferFamily(modelID)
		res.FamilyInferred = true
	}
	switch {
	case entry.OptimalJobs > 0:
		res.OptimalJobs, res.JobsSource = entry.OptimalJobs, "model"
	case profile.OptimalJobs > 0:
		res.OptimalJobs, res.JobsSource = profile.OptimalJobs, "stand"
	default:
		res.JobsSource = "fallback"
		if !res.Known {
			res.Warning = fmt.Sprintf("model %q is not described in profile %q; using the safe limit optimal_jobs=1 — run fibe doctor", modelID, profile.Name)
			break
		}
		res.Warning = fmt.Sprintf("no parallel limit for model %q in profile %q; using the safe limit optimal_jobs=1 — run fibe doctor", modelID, profile.Name)
	}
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
