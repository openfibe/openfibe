package native

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// Поддержка подписки OpenCode Go (opencode-go, design §1–3, §5): заголовки,
// имя клиента и бесплатная проверка ключа запросом расхода.

// openCodeHost — хост сервиса OpenCode Go.
const openCodeHost = "opencode.ai"

// usageURL — запрос расхода подписки: не тратит её и показывает неверный ключ.
const usageURL = "https://" + openCodeHost + "/inference/go/v1/usage"

// isOpenCode — адрес сервиса OpenCode Go: схема https, хост ровно opencode.ai
// без учёта регистра, порт пустой или 443. Сравнение целиком:
// opencode.ai.example.com и api.opencode.ai не подходят.
func isOpenCode(baseURL string) bool {
	u, err := url.Parse(baseURL)
	if err != nil || u.Scheme != "https" {
		return false
	}
	if !strings.EqualFold(u.Hostname(), openCodeHost) {
		return false
	}
	return u.Port() == "" || u.Port() == "443"
}

// UserAgent — имя клиента openfibe/<версия> с ведущей v, снятой. Пустая строка,
// (devel) и знаки, недопустимые в User-Agent, дают openfibe/dev.
func UserAgent(version string) string {
	v := strings.TrimPrefix(strings.TrimSpace(version), "v")
	if v == "" || v == "(devel)" || !userAgentToken(v) {
		return "openfibe/dev"
	}
	return "openfibe/" + v
}

// userAgentToken — строка из символов токена RFC 7230 (печатный ASCII).
func userAgentToken(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z', '0' <= c && c <= '9':
		case strings.IndexByte("!#$%&'*+-.^_`|~", c) >= 0:
		default:
			return false
		}
	}
	return true
}

// CheckKey проверяет ключ профиля на адресе OpenCode Go бесплатным запросом
// расхода подписки (design §5): 200 — ключ принят, тело не разбирается; 401 —
// ключ отвергнут; 403 — текст сервиса; прочее и сбой сети — недоступность.
// Путь адреса не /inference/go/ или ключ пуст — nil без запроса. Ключ не входит
// в текст ошибки никогда, в том числе если сервис повторил его в теле.
func CheckKey(ctx context.Context, client *http.Client, baseURL, key, userAgent string) error {
	if key == "" || !isOpenCode(baseURL) {
		return nil
	}
	u, err := url.Parse(baseURL)
	if err != nil || !strings.HasPrefix(u.Path, "/inference/go/") {
		return nil
	}
	if client == nil {
		client = http.DefaultClient
	}
	// Номер сессии не нужен: это не разговор, сервис его здесь не требует.
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, usageURL, nil)
	if err != nil {
		return fmt.Errorf("check the API key: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+key)
	if userAgent != "" {
		req.Header.Set("User-Agent", userAgent)
	}
	resp, err := keyedClient(client, key).Do(req)
	if err != nil {
		return fmt.Errorf("the service https://%s is unavailable: %w", openCodeHost, err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	switch resp.StatusCode {
	case http.StatusOK:
		return nil
	case http.StatusUnauthorized:
		return fmt.Errorf("the service https://%s rejected the API key", openCodeHost)
	case http.StatusForbidden:
		m := statusError(resp.StatusCode, data)
		m.Message = redactKey(m.Message, key)
		return m
	default:
		e := statusError(resp.StatusCode, data)
		e.Message = redactKey(e.Message, key)
		return fmt.Errorf("the service https://%s is unavailable: %w", openCodeHost, e)
	}
}

// redactKey вырезает ключ из текста: сервис может повторить его в теле отказа.
func redactKey(s, key string) string {
	if key != "" {
		return strings.ReplaceAll(s, key, "[redacted]")
	}
	return s
}