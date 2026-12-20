package chat

import (
	"testing"

	"github.com/openfibe/openfibe/internal/core/native"
)

// Оценка размера запроса считает картинку, а не короткую ссылку на неё (chat-images).
func TestSizeCountsImages(t *testing.T) {
	t.Parallel()
	text := native.Message{Role: "user", Content: textContent("look")}
	img := native.Message{Role: "user", Content: mustJSON([]any{imageBlock(ImageRef{ID: "abc", Name: "a.png", MediaType: "image/png"})})}
	if size([]native.Message{img})-size([]native.Message{text}) < imageWeight-100 {
		t.Fatalf("image weighs %d, text %d", size([]native.Message{img}), size([]native.Message{text}))
	}
}
