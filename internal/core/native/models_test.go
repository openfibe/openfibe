package native_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/native"
)

// opencode-go, design §6: название, семейство и окно модели из списка сервиса.
func TestListModelsDetails(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"data":[
			{"id":"deepseek/deepseek-v4","name":"DeepSeek V4","context_length":1048576},
			{"type":"model","id":"claude-haiku-5-5","display_name":"Claude Haiku 5.5","max_input_tokens":200000},
			{"id":"qwen3","max_model_len":32768},
			{"id":"served","meta":{"n_ctx":8192}},
			{"id":"glm-5","context_window":128000},
			{"id":"gpt-6","limit":{"context":1050000,"input":922000}},
			{"id":"kimi-k3","type":"embedding"},
			{"id":" "},
			{"id":"odd-1","context_length":"64k"}]}`)
	}))
	defer srv.Close()
	got, err := native.ListModels(t.Context(), nil, srv.URL, "anthropic", "")
	want := []native.ServiceModel{
		{ID: "deepseek/deepseek-v4", Name: "DeepSeek V4", Family: "deepseek", ContextWindow: 1048576},
		{ID: "claude-haiku-5-5", Name: "Claude Haiku 5.5", Family: "claude", ContextWindow: 200000},
		{ID: "qwen3", Name: "qwen3", Family: "qwen", ContextWindow: 32768},
		{ID: "served", Name: "served", Family: "served", ContextWindow: 8192},
		{ID: "glm-5", Name: "glm-5", Family: "glm", ContextWindow: 128000},
		{ID: "gpt-6", Name: "gpt-6", Family: "gpt", ContextWindow: 922000},
		// У прочих сервисов вид не проверяется.
		{ID: "kimi-k3", Name: "kimi-k3", Family: "kimi"},
		{ID: "odd-1", Name: "odd-1", Family: "odd"},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("models %+v %v", got, err)
	}
}

// «Модели без диалога»: полный список OpenCode Go вместо списка в формате Anthropic.
func TestOCGoListModels(t *testing.T) {
	tr := &ocTransport{bodies: []string{`{"data":[
		{"id":"kimi-k3","type":"chat","name":"Kimi K3","family":"kimi","limit":{"context":1048576,"output":1048576}},
		{"id":"text-embedding-3-small","type":"embedding","limit":{"context":8192}},
		{"id":"jev-1.14","type":"decision"},
		{"id":"new-1","name":"New"}]}`}}
	got, err := native.ListModels(t.Context(), ocClient(tr), ocGoBase, "anthropic", "k-1")
	want := []native.ServiceModel{
		{ID: "kimi-k3", Name: "Kimi K3", Family: "kimi", ContextWindow: 1048576},
		{ID: "new-1", Name: "New", Family: "new"},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("models %+v %v", got, err)
	}
	if u := tr.reqs[0].URL.String(); u != "https://opencode.ai/inference/go/v1/models" {
		t.Errorf("address %s", u)
	}
	// Оплата с баланса — прежний адрес списка.
	tr = &ocTransport{bodies: []string{`{"data":[{"id":"kimi-k3"}]}`}}
	if _, err := native.ListModels(t.Context(), ocClient(tr), "https://opencode.ai/inference/anthropic", "anthropic", "k-1"); err != nil {
		t.Fatal(err)
	}
	if u := tr.reqs[0].URL.String(); !strings.HasSuffix(u, "/inference/anthropic/v1/models") {
		t.Errorf("address %s", u)
	}
}
