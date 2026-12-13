package app

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/chat"
)

// chat-images: привязки окна передают картинки ядру и отдают их по ссылке.
func TestChatAPIImages(t *testing.T) {
	ctx := context.Background()
	core := relOpen(t, "http://127.0.0.1:1")
	api := &ChatAPI{svc: core.Chat}
	if l := api.ImageLimits(); l.MaxCount != 10 || l.MaxSide != 1568 || len(l.Types) != 4 || l.MaxBytes <= 0 {
		t.Fatalf("limits %+v", l)
	}
	x, err := api.Create(ctx, relGitRepo(t))
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	// Окно присылает данные строкой base64: так Wails кодирует []byte.
	var in []chat.ImageInput
	raw := `[{"Name":"shot.png","Data":"` + base64.StdEncoding.EncodeToString(b.Bytes()) + `"}]`
	if err := json.Unmarshal([]byte(raw), &in); err != nil {
		t.Fatal(err)
	}
	if err := api.Send(ctx, x.ID, "look", in); err != nil {
		t.Fatal(err)
	}
	var ref string
	deadline := time.Now().Add(10 * time.Second)
	for ref == "" && time.Now().Before(deadline) {
		st, err := api.Open(ctx, x.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range st.Messages {
			var blocks []struct{ Type, Image string }
			_ = json.Unmarshal(m.Content, &blocks)
			for _, bl := range blocks {
				if bl.Type == "image" {
					ref = bl.Image
				}
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	got, err := api.Image(ctx, x.ID, ref)
	if err != nil || got.MediaType != "image/png" || !bytes.Equal(got.Data, b.Bytes()) {
		t.Fatalf("image %q: %s %v", ref, got.MediaType, err)
	}
}
