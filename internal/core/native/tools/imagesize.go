package tools

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	_ "image/gif" // декодеры заголовков для image.DecodeConfig
	_ "image/jpeg"
	_ "image/png"
)

// MaxImageSide — предел стороны картинки: больше API Anthropic не принимает.
const MaxImageSide = 8000

// ImageSize — размер картинки по заголовку: PNG, JPEG и GIF — стандартной
// библиотекой, WebP — разбором блока VP8X, VP8L или VP8.
func ImageSize(data []byte) (width, height int, err error) {
	if bytes.HasPrefix(data, []byte("RIFF")) && len(data) >= 12 && string(data[8:12]) == "WEBP" {
		return webpSize(data)
	}
	c, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return 0, 0, err
	}
	return c.Width, c.Height, nil
}

var errWebP = errors.New("broken WebP header")

func webpSize(data []byte) (int, int, error) {
	if len(data) < 20 {
		return 0, 0, errWebP
	}
	b := data[20:]
	u24 := func(p []byte) int { return int(p[0]) | int(p[1])<<8 | int(p[2])<<16 }
	switch string(data[12:16]) {
	case "VP8X":
		if len(b) < 10 {
			return 0, 0, errWebP
		}
		return u24(b[4:]) + 1, u24(b[7:]) + 1, nil
	case "VP8L":
		if len(b) < 5 || b[0] != 0x2f {
			return 0, 0, errWebP
		}
		v := binary.LittleEndian.Uint32(b[1:])
		return int(v&0x3fff) + 1, int(v>>14&0x3fff) + 1, nil
	case "VP8 ":
		if len(b) < 10 || b[3] != 0x9d || b[4] != 0x01 || b[5] != 0x2a {
			return 0, 0, errWebP
		}
		return int(binary.LittleEndian.Uint16(b[6:]) & 0x3fff), int(binary.LittleEndian.Uint16(b[8:]) & 0x3fff), nil
	}
	return 0, 0, errWebP
}

// CheckImageSide отказывает картинке, у которой сторона больше MaxImageSide.
func CheckImageSide(name string, data []byte) error {
	w, h, err := ImageSize(data)
	if err != nil {
		return fmt.Errorf("read the size of image %q: %w", name, err)
	}
	if w > MaxImageSide || h > MaxImageSide {
		return fmt.Errorf("image %q is %dx%d px; at most %d px per side", name, w, h, MaxImageSide)
	}
	return nil
}
