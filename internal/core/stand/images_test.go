package stand

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/openfibe/openfibe/internal/core/config"
)

// Сценарии stand-profiles (chat-images): признак картинок стенда.
func TestProbeImages(t *testing.T) {
	yes, no := true, false
	cases := []struct {
		name string
		body string
		want *bool
	}{
		{"сообщает картинки", `{"data":[{"id":"m","architecture":{"input_modalities":["text","image"]}}]}`, &yes},
		{"без картинок", `{"data":[{"id":"m","architecture":{"input_modalities":["text"]}}]}`, &no},
		{"не сообщает", `{"data":[{"id":"m"}]}`, nil},
		{"вторая модель не в счёт", `{"data":[{"id":"m"},{"id":"v","architecture":{"input_modalities":["image"]}}]}`, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(c.body))
			}))
			defer srv.Close()
			res, err := NewClient(nil).Probe(context.Background(), config.Profile{Name: "basalt", BaseURL: srv.URL})
			if err != nil {
				t.Fatal(err)
			}
			switch {
			case c.want == nil && res.Images != nil, c.want != nil && (res.Images == nil || *res.Images != *c.want):
				t.Fatalf("images %v, want %v", res.Images, c.want)
			}
		})
	}
}
