package tools

import (
	"bytes"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/executor"
)

// Тесты chat-images: картинки в read_file.

func testPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	img.Set(1, 1, color.RGBA{R: 255, A: 255})
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestSniffImage(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	var jp, gf bytes.Buffer
	if err := jpeg.Encode(&jp, img, nil); err != nil {
		t.Fatal(err)
	}
	if err := gif.Encode(&gf, img, nil); err != nil {
		t.Fatal(err)
	}
	webp := append([]byte("RIFF\x24\x00\x00\x00WEBPVP8 "), make([]byte, 24)...)
	cases := []struct {
		data []byte
		want string
	}{
		{testPNG(t), "image/png"},
		{jp.Bytes(), "image/jpeg"},
		{gf.Bytes(), "image/gif"},
		{webp, "image/webp"},
		{append([]byte("BM"), make([]byte, 60)...), ""},
		{[]byte("package main\n"), ""},
		{nil, ""},
	}
	for i, c := range cases {
		got, ok := SniffImage(c.data)
		if got != c.want || ok != (c.want != "") {
			t.Errorf("%d: %q %v, want %q", i, got, ok, c.want)
		}
	}
}

func TestReadFileImage(t *testing.T) {
	root := t.TempDir()
	data := testPNG(t)
	put(t, root, "ui/shot.png", string(data))
	s, err := New(Options{Root: root, Mode: executor.ModeReadOnly, Images: true})
	if err != nil {
		t.Fatal(err)
	}
	res := call(t, s, "read_file", map[string]any{"path": "ui/shot.png", "offset": 2, "limit": 1})
	if res.IsError || res.Image == nil {
		t.Fatalf("result %+v", res)
	}
	if res.Image.MediaType != "image/png" || !bytes.Equal(res.Image.Data, data) {
		t.Fatalf("image %s %d bytes", res.Image.MediaType, len(res.Image.Data))
	}
	if !strings.Contains(res.Content, "ui/shot.png") || !strings.Contains(res.Content, "image/png") {
		t.Fatalf("content %q", res.Content)
	}
}

func TestReadFileImageTooLarge(t *testing.T) {
	root := t.TempDir()
	big := append(testPNG(t), make([]byte, MaxImageBytes)...)
	put(t, root, "big.png", string(big))
	s, err := New(Options{Root: root, Mode: executor.ModeReadOnly, Images: true})
	if err != nil {
		t.Fatal(err)
	}
	res := call(t, s, "read_file", map[string]any{"path": "big.png"})
	if !res.IsError || res.Image != nil || !strings.Contains(res.Content, "3.75 MB") {
		t.Fatalf("result %+v", res.Content)
	}
}

// Без режима картинок (рой, субагенты) — строка без данных картинки.
func TestReadFileImageWithoutImages(t *testing.T) {
	root := t.TempDir()
	put(t, root, "ui/shot.png", string(testPNG(t)))
	res := call(t, newSet(t, root, executor.ModeReadOnly), "read_file", map[string]any{"path": "ui/shot.png"})
	if res.IsError || res.Image != nil || !strings.Contains(res.Content, "ui/shot.png") || strings.Contains(res.Content, "\x89PNG") {
		t.Fatalf("result %+v", res)
	}
}

// Прочие бинарные файлы читаются, как раньше.
func TestReadFileOtherBinary(t *testing.T) {
	root := t.TempDir()
	put(t, root, "a.bmp", "BM\x00\x01rest")
	s, err := New(Options{Root: root, Mode: executor.ModeReadOnly, Images: true})
	if err != nil {
		t.Fatal(err)
	}
	if res := call(t, s, "read_file", map[string]any{"path": "a.bmp"}); res.IsError || res.Image != nil || res.Content != "BM\x00\x01rest" {
		t.Fatalf("result %+v", res)
	}
}
