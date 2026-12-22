package native

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestEffortBody(t *testing.T) {
	for _, format := range []string{"openai", "anthropic"} {
		for _, level := range []string{"", "high"} {
			got := make(chan map[string]any, 1)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
				}
				got <- body
				w.WriteHeader(400)
			}))
			_, err := NewStreamClient(StreamOptions{}).Send(t.Context(), StreamRequest{BaseURL: srv.URL, Model: "m", Format: format, Effort: level}, nil)
			srv.Close()
			if err == nil || len(got) != 1 {
				t.Fatalf("%v", err)
			}
			body := <-got
			if level == "" {
				if body["reasoning_effort"] != nil || body["output_config"] != nil {
					t.Fatal(body)
				}
			} else if format == "openai" {
				if body["reasoning_effort"] != level || body["output_config"] != nil {
					t.Fatal(body)
				}
			} else if output, _ := body["output_config"].(map[string]any); output["effort"] != level || body["reasoning_effort"] != nil {
				t.Fatal(body)
			}
		}
	}
}
