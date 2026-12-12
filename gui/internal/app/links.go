package app

import (
	"fmt"
	"net/url"
)

// ExternalURL проверяет адрес внешней ссылки перед открытием в браузере
// (design §10): только http, https и mailto, без учётных данных в адресе.
func ExternalURL(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("open link: %w", err)
	}
	switch u.Scheme {
	case "http", "https":
		if u.Host == "" {
			return "", fmt.Errorf("open link: no host in %q", raw)
		}
		if u.User != nil {
			return "", fmt.Errorf("open link: credentials in the address are not allowed")
		}
	case "mailto":
	default:
		return "", fmt.Errorf("open link: scheme %q is not allowed", u.Scheme)
	}
	return u.String(), nil
}
