package native

import (
	"context"
	"errors"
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

// openCodeGoURL — корень адресов подписки Go.
const openCodeGoURL = "https://" + openCodeHost + "/inference/go/"

// usageURL — запрос расхода подписки: не тратит её и показывает неверный ключ.
const usageURL = openCodeGoURL + "v1/usage"

// isOpenCodeGo — адрес подписки Go, а не оплаты с баланса.
func isOpenCodeGo(baseURL string) bool {
	u, err := url.Parse(baseURL)
	return err == nil && isOpenCode(baseURL) && strings.HasPrefix(u.Path, "/inference/go/")
}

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

// UserAgent — имя клиента openfibe/<версия> без ведущей v. Пустая строка,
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
func CheckKey(ctx context.Context, client *http.Client, baseURL, key, version string) (err error) {
	defer func() { err = hideKey(err, key) }()
	if key == "" || !isOpenCodeGo(baseURL) {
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
	req.Header.Set("User-Agent", UserAgent(version))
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
		return statusError(resp.StatusCode, data, key)
	default:
		return fmt.Errorf("the service https://%s is unavailable: %w", openCodeHost, statusError(resp.StatusCode, data, key))
	}
}

// redactKey вырезает ключ из текста: сервис может повторить его в теле отказа.
func redactKey(s, key string) string {
	if key != "" {
		return strings.ReplaceAll(s, key, "[redacted]")
	}
	return s
}

// keylessError — ошибка с вырезанным ключом; причина остаётся доступной errors.Is и errors.As.
type keylessError struct {
	cause error
	text  string
}

func (e *keylessError) Error() string { return e.text }
func (e *keylessError) Unwrap() error { return e.cause }

// hideKey убирает ключ из ошибки запроса: сервис может повторить его в тексте
// отказа, в событии потока или в адресе перенаправления.
func hideKey(err error, key string) error {
	if err == nil || key == "" {
		return err
	}
	// Отказ модели читают и по полям.
	var m *ModelError
	if errors.As(err, &m) {
		m.Type, m.Message = redactKey(m.Type, key), redactKey(m.Message, key)
	}
	if text := err.Error(); strings.Contains(text, key) {
		return &keylessError{cause: err, text: redactKey(text, key)}
	}
	return err
}
