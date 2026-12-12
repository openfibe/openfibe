package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// D2 рисуется в Go: SVG без скриптов, ошибка — с причиной.
func TestRenderD2(t *testing.T) {
	ctx := context.Background()
	svg, err := RenderD2(ctx, "a -> b: hello\n", false)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(svg, "<svg") || !strings.Contains(svg, "hello") || strings.Contains(svg, "<script") {
		t.Fatalf("svg: %.300s", svg)
	}
	dark, err := RenderD2(ctx, "a -> b\n", true)
	if err != nil || dark == svg {
		t.Fatalf("тёмная тема: %v", err)
	}
	if _, err := RenderD2(ctx, "a -> \n{{{", false); err == nil || !strings.Contains(err.Error(), "render d2") {
		t.Fatalf("ошибка разбора: %v", err)
	}
}

// Импорты из файлов и картинки по адресу не читаются: рисунок ни к чему не обращается.
func TestRenderD2ReadsNothing(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }))
	defer srv.Close()
	ctx := context.Background()
	if _, err := RenderD2(ctx, "...@/etc/hosts\n", false); err == nil {
		t.Fatal("импорт из файла прочитан")
	}
	svg, err := RenderD2(ctx, "a: {icon: "+srv.URL+"/x.png}\nb: {shape: image; icon: "+srv.URL+"/y.png}\n", false)
	if err != nil {
		t.Fatal(err)
	}
	if hits.Load() != 0 {
		t.Fatalf("обращений к адресу: %d", hits.Load())
	}
	_ = svg
}

// Огромная схема не держит окно: срок отрисовки ограничен.
func TestRenderD2Deadline(t *testing.T) {
	var b strings.Builder
	for i := range 3000 {
		b.WriteString("n" + itoa(i) + " -> n" + itoa((i*7)%3000) + "\n")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := RenderD2(ctx, b.String(), false)
	if err == nil {
		t.Skip("схема успела отрисоваться за срок")
	}
	if time.Since(start) > 10*time.Second {
		t.Fatalf("отмена не сработала: %v", time.Since(start))
	}
}

func itoa(n int) string { return strconv.Itoa(n) }

// Образец SVG D2 для стенда отрисовки в браузере (scripts/check-render.mjs):
// пишется, только если задан FIBE_D2_SAMPLE.
func TestD2Sample(t *testing.T) {
	out := os.Getenv("FIBE_D2_SAMPLE")
	if out == "" {
		t.Skip("FIBE_D2_SAMPLE is not set")
	}
	svg, err := RenderD2(context.Background(), "x -> y: call\ny: {link: \"https://example.com\"}\n", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(out, []byte(svg), 0o644); err != nil {
		t.Fatal(err)
	}
}
