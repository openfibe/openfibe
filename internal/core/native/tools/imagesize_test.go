package tools

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/executor"
)

// Ревью chat-images: предел стороны картинки (8000 точек у API Anthropic).

func pngSized(t *testing.T, w, h int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// webpOf собирает заголовок WebP с одним блоком.
func webpOf(chunk string, data []byte) []byte {
	b := []byte("RIFF\x00\x00\x00\x00WEBP" + chunk)
	b = binary.LittleEndian.AppendUint32(b, uint32(len(data)))
	return append(b, data...)
}

func TestImageSize(t *testing.T) {
	vp8x := make([]byte, 10)
	vp8x[4], vp8x[5], vp8x[6] = 0x3f, 0x1f, 0x00 // 8000-1 = 0x1f3f
	vp8x[7], vp8x[8], vp8x[9] = 0x09, 0x00, 0x00 // 10-1
	// VP8L: подпись 0x2f, 14 бит ширины-1 и 14 бит высоты-1.
	bits := uint32(8999) | uint32(19)<<14
	vp8l := binary.LittleEndian.AppendUint32([]byte{0x2f}, bits)
	// VP8: метка кадра, стартовый код, ширина и высота по 14 бит.
	vp8 := append([]byte{0, 0, 0, 0x9d, 0x01, 0x2a}, 0, 0, 0, 0)
	binary.LittleEndian.PutUint16(vp8[6:], 640)
	binary.LittleEndian.PutUint16(vp8[8:], 480)
	cases := []struct {
		name string
		data []byte
		w, h int
	}{
		{"png", pngSized(t, 30, 7), 30, 7},
		{"webp vp8x", webpOf("VP8X", vp8x), 8000, 10},
		{"webp vp8l", webpOf("VP8L", vp8l), 9000, 20},
		{"webp vp8", webpOf("VP8 ", vp8), 640, 480},
	}
	for _, c := range cases {
		w, h, err := ImageSize(c.data)
		if err != nil || w != c.w || h != c.h {
			t.Errorf("%s: %dx%d %v", c.name, w, h, err)
		}
	}
	if _, _, err := ImageSize(webpOf("VP8 ", []byte{1, 2})); err == nil {
		t.Error("broken webp: no error")
	}
}

func TestCheckImageSide(t *testing.T) {
	if err := CheckImageSide("wide.png", pngSized(t, 8001, 1)); err == nil || !strings.Contains(err.Error(), "8001x1") || !strings.Contains(err.Error(), "8000") {
		t.Errorf("wide: %v", err)
	}
	if err := CheckImageSide("ok.png", pngSized(t, 8000, 1)); err != nil {
		t.Errorf("8000: %v", err)
	}
}

// «Большая картинка» для read_file: сторона больше предела — ошибка инструмента.
func TestReadFileImageTooWide(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "wide.png"), pngSized(t, 1, 8100), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := New(Options{Root: root, Mode: executor.ModeReadOnly, Images: true})
	if err != nil {
		t.Fatal(err)
	}
	res := s.Exec(t.Context(), "read_file", []byte(`{"path":"wide.png"}`))
	if !res.IsError || res.Image != nil || !strings.Contains(res.Content, "8000") {
		t.Fatalf("result %+v", res)
	}
}
