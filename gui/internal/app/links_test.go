package app

import "testing"

func TestExternalURL(t *testing.T) {
	for raw, ok := range map[string]bool{
		"https://go.dev/doc":           true,
		"http://example.com/a?b=c":     true,
		"mailto:dev@example.com":       true,
		"javascript:alert(1)":          false,
		"JavaScript:alert(1)":          false,
		"file:///etc/passwd":           false,
		"data:text/html,<script>":      false,
		"https://user:pw@example.com/": false,
		"https:///nohost":              false,
		"vbscript:x":                   false,
		"/relative/path":               false,
	} {
		got, err := ExternalURL(raw)
		if (err == nil) != ok {
			t.Errorf("ExternalURL(%q) = %q, %v; want ok=%v", raw, got, err, ok)
		}
	}
}
