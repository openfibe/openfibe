package stand_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"unicode"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/stand"
)

func probeNoCyr(t *testing.T, s string) {
	t.Helper()
	for _, r := range s {
		if unicode.Is(unicode.Cyrillic, r) {
			t.Errorf("Cyrillic in %q", s)
			return
		}
	}
}

// Зонд: все ветки ошибок и предупреждение опроса стенда — на английском.
func TestProbeStandMessagesEnglish(t *testing.T) {
	ctx := context.Background()
	c := stand.NewClient(nil)

	_, err := c.Probe(ctx, config.Profile{Name: "p1"})
	if err == nil || err.Error() != `profile "p1" has no base_url` {
		t.Fatalf("got %v", err)
	}

	mk := func(status int, body string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
		}))
	}

	s500 := mk(500, "")
	defer s500.Close()
	_, err = c.Probe(ctx, config.Profile{Name: "p", BaseURL: s500.URL})
	if err == nil || err.Error() != "model server "+s500.URL+" returned HTTP 500 for /v1/models" {
		t.Fatalf("got %v", err)
	}

	sBad := mk(200, "not json")
	defer sBad.Close()
	_, err = c.Probe(ctx, config.Profile{Name: "p", BaseURL: sBad.URL})
	if err == nil || !strings.HasPrefix(err.Error(), "parse /v1/models response of model server "+sBad.URL+": ") {
		t.Fatalf("got %v", err)
	}
	probeNoCyr(t, err.Error())

	sEmpty := mk(200, `{"data":[]}`)
	defer sEmpty.Close()
	_, err = c.Probe(ctx, config.Profile{Name: "p", BaseURL: sEmpty.URL})
	if err == nil || err.Error() != "model server "+sEmpty.URL+" returned an empty model list" {
		t.Fatalf("got %v", err)
	}

	_, err = c.Probe(ctx, config.Profile{Name: "p", BaseURL: "http://127.0.0.1:1"})
	if err == nil || !strings.HasPrefix(err.Error(), "model server http://127.0.0.1:1 is unavailable: ") {
		t.Fatalf("got %v", err)
	}
	probeNoCyr(t, err.Error())

	sOK := mk(200, `{"data":[{"id":"mystery-x"}]}`)
	defer sOK.Close()
	res, err := c.Probe(ctx, config.Profile{Name: "prof", BaseURL: sOK.URL})
	if err != nil {
		t.Fatal(err)
	}
	want := `model "mystery-x" is not described in profile "prof"; using the safe limit optimal_jobs=1 — run fibe doctor`
	if res.Warning != want {
		t.Fatalf("warning: got %q want %q", res.Warning, want)
	}
}
