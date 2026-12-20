package chat_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/chat"
	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/config"
)

// Сценарии chat-sessions (chat-images): картинки в диалоге. Хелперы — с префиксом img.

// imgPNG — PNG 4×4, разный для разных n.
func imgPNG(t *testing.T, n int) []byte {
	t.Helper()
	m := image.NewRGBA(image.Rect(0, 0, 4, 4))
	m.Set(n%4, n/4%4, color.RGBA{R: uint8(n), G: uint8(n >> 8), B: 7, A: 255})
	var b bytes.Buffer
	if err := png.Encode(&b, m); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// imgSized — серый PNG заданного размера.
func imgSized(t *testing.T, w, h int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func imgJPEG(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, image.NewRGBA(image.Rect(0, 0, 4, 4)), nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// imgBlock — блок картинки запроса.
type imgBlock struct {
	Type   string `json:"type"`
	Text   string `json:"text"`
	Source *struct {
		Type      string `json:"type"`
		MediaType string `json:"media_type"`
		Data      string `json:"data"`
	} `json:"source"`
	Content json.RawMessage `json:"content"`
}

// imgBlocks — блоки сообщения запроса и блоки внутри его tool_result.
func imgBlocks(t *testing.T, content []json.RawMessage) []imgBlock {
	t.Helper()
	var out []imgBlock
	for _, raw := range content {
		var b imgBlock
		if err := json.Unmarshal(raw, &b); err != nil {
			t.Fatal(err)
		}
		out = append(out, b)
		if b.Type == "tool_result" && len(b.Content) > 0 && b.Content[0] == '[' {
			var inner []json.RawMessage
			if err := json.Unmarshal(b.Content, &inner); err != nil {
				t.Fatal(err)
			}
			out = append(out, imgBlocks(t, inner)...)
		}
	}
	return out
}

// imgCount — картинки и отметки во всём запросе.
func imgCount(t *testing.T, r chtRequest) (images []imgBlock, marks []string) {
	t.Helper()
	for _, m := range r.Messages {
		for _, b := range imgBlocks(t, m.Content) {
			switch {
			case b.Type == "image":
				images = append(images, b)
			case b.Type == "text" && strings.HasPrefix(b.Text, "[image "):
				marks = append(marks, b.Text)
			}
		}
	}
	return images, marks
}

func imgDir(t *testing.T, e *chtEnv, name string) {
	t.Helper()
	if err := os.MkdirAll(e.path(name), 0o755); err != nil {
		t.Fatal(err)
	}
}

func imgSend(e *chtEnv, id, text string, images ...chat.ImageInput) error {
	return e.svc.Send(context.Background(), id, text, images...)
}

// imgEnv — диалог с профилями local (картинки по стенду) и blind (images: false).
func imgEnv(t *testing.T, st *chtStand) *chtEnv {
	t.Helper()
	e := chtNew(t, st, nil)
	no := false
	e.load = func(string) (*config.Config, error) {
		return &config.Config{DefaultLocal: "local", Profiles: map[string]config.Profile{
			"local": {Kind: config.KindLocalStand, BaseURL: st.url, Model: "qwen-test", Lane: config.LaneFree},
			"blind": {Kind: config.KindLocalStand, BaseURL: st.url, Model: "qwen-test", Lane: config.LaneFree, Images: &no},
		}}, nil
	}
	e.restart()
	return e
}

// «Снимок экрана» и «Снимок диалога».
func TestImageMessage(t *testing.T) {
	t.Parallel()
	st := chtNewStand(t, chtOK)
	e := imgEnv(t, st)
	id := e.create()
	data := imgPNG(t, 1)
	e.must(imgSend(e, id, "what is wrong here?", chat.ImageInput{Name: "shot.png", Data: data}))
	if turn := e.ended(id, 1); turn.State != history.TurnDone {
		t.Fatalf("turn %s: %s", turn.State, turn.Reason)
	}
	r := st.all()[0]
	bs := imgBlocks(t, r.Messages[len(r.Messages)-1].Content)
	if len(bs) < 2 || bs[0].Type != "text" || bs[0].Text != "what is wrong here?" || bs[1].Type != "image" {
		t.Fatalf("blocks %+v", bs)
	}
	if src := bs[1].Source; src == nil || src.Type != "base64" || src.MediaType != "image/png" || src.Data != base64.StdEncoding.EncodeToString(data) {
		t.Fatalf("source %+v", bs[1].Source)
	}
	// Снимок несёт ссылку, а не данные; данные выдаются по ссылке.
	st0 := e.open(id)
	raw, _ := json.Marshal(st0.Messages)
	if bytes.Contains(raw, []byte(base64.StdEncoding.EncodeToString(data))) {
		t.Fatal("snapshot carries image data")
	}
	var ref struct {
		Type, Image, Name string
		MediaType         string `json:"media_type"`
	}
	var blocks []json.RawMessage
	_ = json.Unmarshal(st0.Messages[0].Content, &blocks)
	for _, b := range blocks {
		_ = json.Unmarshal(b, &ref)
		if ref.Type == "image" {
			break
		}
	}
	if ref.Type != "image" || ref.Name != "shot.png" || ref.MediaType != "image/png" || ref.Image == "" {
		t.Fatalf("history block %s", st0.Messages[0].Content)
	}
	got, err := e.svc.Image(context.Background(), id, ref.Image)
	if err != nil || got.MediaType != "image/png" || !bytes.Equal(got.Data, data) {
		t.Fatalf("image by ref: %s %v", got.MediaType, err)
	}
}

// «Только картинка».
func TestImageOnly(t *testing.T) {
	t.Parallel()
	st := chtNewStand(t, chtOK)
	e := imgEnv(t, st)
	id := e.create()
	e.must(imgSend(e, id, "", chat.ImageInput{Name: "a.png", Data: imgPNG(t, 2)}))
	e.ended(id, 1)
	if images, _ := imgCount(t, st.all()[0]); len(images) != 1 {
		t.Fatalf("images %d", len(images))
	}
}

// «Неподходящий формат», «Больше 10 картинок», «Отправка картинки».
func TestImageRefused(t *testing.T) {
	t.Parallel()
	st := chtNewStand(t, chtOK)
	st.models = `{"data":[{"id":"qwen-test","architecture":{"input_modalities":["text"]}}]}`
	e := imgEnv(t, st)
	id := e.create()
	bmp := chat.ImageInput{Name: "a.bmp", Data: append([]byte("BM"), make([]byte, 64)...)}
	many := make([]chat.ImageInput, 11)
	for i := range many {
		many[i] = chat.ImageInput{Name: fmt.Sprintf("%d.png", i), Data: imgPNG(t, i)}
	}
	cases := []struct {
		name, model string
		images      []chat.ImageInput
		want        []string
	}{
		{"bmp", "local", []chat.ImageInput{bmp}, []string{"a.bmp", "PNG, JPEG, GIF and WebP"}},
		{"много", "local", many, []string{"10"}},
		{"большая", "local", []chat.ImageInput{{Name: "big.png", Data: append(imgPNG(t, 1), make([]byte, 4<<20)...)}}, []string{"big.png", "3.75 MB"}},
		{"широкая", "local", []chat.ImageInput{{Name: "wide.png", Data: imgSized(t, 8001, 2)}}, []string{"wide.png", "8001x2", "8000"}},
		{"поле images", "blind", []chat.ImageInput{{Name: "a.png", Data: imgPNG(t, 1)}}, []string{"blind", "images"}},
	}
	for _, c := range cases {
		e.must(e.svc.SetModel(context.Background(), id, c.model))
		err := imgSend(e, id, "look", c.images...)
		if err == nil {
			t.Fatalf("%s: sent", c.name)
		}
		for _, w := range c.want {
			if !strings.Contains(err.Error(), w) {
				t.Errorf("%s: %v lacks %q", c.name, err, w)
			}
		}
	}
	// «Стенд без картинок»: признак берётся у стенда.
	e.must(e.svc.SetModel(context.Background(), id, "local"))
	if err := imgSend(e, id, "look", chat.ImageInput{Name: "a.png", Data: imgPNG(t, 1)}); err == nil || !strings.Contains(err.Error(), "local") {
		t.Errorf("stand without images: %v", err)
	}
	if n := len(st.all()); n != 0 {
		t.Errorf("requests %d", n)
	}
	if msgs := e.open(id).Messages; len(msgs) != 0 {
		t.Errorf("messages %d", len(msgs))
	}
}

// «Формат по содержимому», «Упоминание картинки», «Слишком большая картинка».
func TestImageMention(t *testing.T) {
	t.Parallel()
	st := chtNewStand(t, chtOK)
	e := imgEnv(t, st)
	imgDir(t, e, "docs")
	e.write("docs/shot.png", string(imgJPEG(t)))
	e.write("big.png", string(append(imgPNG(t, 1), make([]byte, 4<<20)...)))
	id := e.create()
	err := imgSend(e, id, "see @big.png")
	if err == nil || !strings.Contains(err.Error(), "big.png") || !strings.Contains(err.Error(), "3.75 MB") {
		t.Fatalf("big: %v", err)
	}
	e.send(id, "see @docs/shot.png")
	e.ended(id, 1)
	r := st.all()[0]
	images, _ := imgCount(t, r)
	if len(images) != 1 || images[0].Source.MediaType != "image/jpeg" {
		t.Fatalf("images %+v", images)
	}
	if body := r.last(); strings.Contains(body, `<file path=\"docs/shot.png\"`) {
		t.Errorf("image bytes as text: %.200s", body)
	}
}

// «Картинка в очереди» и «Смена модели с очередью».
func TestImageQueued(t *testing.T) {
	t.Parallel()
	hold := make(chan struct{})
	st := chtNewStand(t, func(n int, r chtRequest) chtReply {
		reply := chtText("ok")
		if n == 0 {
			reply.hold = hold
		}
		return reply
	})
	e := imgEnv(t, st)
	id := e.create()
	e.send(id, "first")
	e.wait(id, 1, "ответ идёт", func(ev chat.Event) bool { return ev.Kind == chat.EventDelta })
	e.must(imgSend(e, id, "and this", chat.ImageInput{Name: "q.png", Data: imgPNG(t, 3)}))
	e.must(imgSend(e, id, "and that", chat.ImageInput{Name: "r.png", Data: imgPNG(t, 4)}))
	q := e.open(id).Queue
	if len(q) != 2 || len(q[0].Images) != 1 || q[0].Images[0].Name != "q.png" {
		t.Fatalf("queue %+v", q)
	}
	e.must(e.svc.SetModel(context.Background(), id, "blind"))
	close(hold)
	e.ended(id, 2)
	images, marks := imgCount(t, st.all()[1])
	if len(images) != 0 || len(marks) != 2 || !strings.Contains(marks[0], "q.png") || !strings.Contains(marks[0], "does not accept images") {
		t.Fatalf("images %d marks %q", len(images), marks)
	}
}

// «Смена модели»: прежняя картинка — отметкой у модели без картинок.
func TestImageSwitchModel(t *testing.T) {
	t.Parallel()
	st := chtNewStand(t, chtOK)
	e := imgEnv(t, st)
	id := e.create()
	data := imgPNG(t, 5)
	e.must(imgSend(e, id, "look", chat.ImageInput{Name: "shot.png", Data: data}))
	e.ended(id, 1)
	e.must(e.svc.SetModel(context.Background(), id, "blind"))
	e.send(id, "next")
	e.ended(id, 2)
	r := st.all()[1]
	images, marks := imgCount(t, r)
	if len(images) != 0 || len(marks) != 1 || !strings.Contains(marks[0], "shot.png") {
		t.Fatalf("images %d marks %q", len(images), marks)
	}
	raw, _ := json.Marshal(r)
	if bytes.Contains(raw, []byte(base64.StdEncoding.EncodeToString(data))) {
		t.Fatal("image data sent to a model without images")
	}
}

// «Чтение картинки».
func TestImageReadFile(t *testing.T) {
	t.Parallel()
	st := chtNewStand(t, chtSteps(chtCalls(chtCall("c1", "read_file", `{"path":"ui/shot.png"}`)), chtText("red")))
	e := imgEnv(t, st)
	data := imgPNG(t, 6)
	imgDir(t, e, "ui")
	e.write("ui/shot.png", string(data))
	id := e.create()
	e.send(id, "what color?")
	if turn := e.ended(id, 1); turn.State != history.TurnDone {
		t.Fatalf("turn %s: %s", turn.State, turn.Reason)
	}
	r := st.all()[1]
	bs := imgBlocks(t, r.Messages[len(r.Messages)-1].Content)
	var text string
	var img *imgBlock
	for i, b := range bs {
		if b.Type == "text" {
			text += b.Text
		}
		if b.Type == "image" {
			img = &bs[i]
		}
	}
	if img == nil || img.Source.Data != base64.StdEncoding.EncodeToString(data) || !strings.Contains(text, "ui/shot.png") || !strings.Contains(text, "image/png") {
		t.Fatalf("tool result %s", r.last())
	}
}

// «Предел картинок в запросе»: 25 картинок → 20 последних и 5 отметок.
func TestImageRequestLimit(t *testing.T) {
	t.Parallel()
	st := chtNewStand(t, chtOK)
	e := imgEnv(t, st)
	id := e.create()
	n := 0
	for turn, count := range []int{10, 10, 5} {
		var ims []chat.ImageInput
		for range count {
			ims = append(ims, chat.ImageInput{Name: fmt.Sprintf("i%d.png", n), Data: imgPNG(t, n)})
			n++
		}
		e.must(imgSend(e, id, fmt.Sprintf("batch %d", turn), ims...))
		e.ended(id, turn+1)
	}
	images, marks := imgCount(t, st.all()[2])
	if len(images) != 20 || len(marks) != 5 {
		t.Fatalf("images %d marks %d", len(images), len(marks))
	}
	for i, m := range marks {
		if !strings.Contains(m, fmt.Sprintf("i%d.png", i)) || !strings.Contains(m, "last 20") {
			t.Errorf("mark %d: %q", i, m)
		}
	}
}

// «Предел объёма картинок»: в запрос идут последние картинки до 20 МБ, ранние — отметкой.
func TestImageRequestBytes(t *testing.T) {
	t.Parallel()
	st := chtNewStand(t, chtOK)
	e := imgEnv(t, st)
	id := e.create()
	// Заголовок PNG и хвост: 3,5 МБ каждая, шесть — больше 20 МБ.
	var ims []chat.ImageInput
	for i := range 6 {
		ims = append(ims, chat.ImageInput{Name: fmt.Sprintf("b%d.png", i), Data: append(imgPNG(t, i), make([]byte, 3500<<10)...)})
	}
	e.must(imgSend(e, id, "many", ims...))
	e.ended(id, 1)
	images, marks := imgCount(t, st.all()[0])
	if len(images) != 5 || len(marks) != 1 || !strings.Contains(marks[0], "b0.png") || !strings.Contains(marks[0], "20 MB") {
		t.Fatalf("images %d marks %q", len(images), marks)
	}
}

// «Сжатие с картинкой»: пересказ получает отметку без данных.
func TestImageCompaction(t *testing.T) {
	t.Parallel()
	var summary *chtRequest
	st := chtNewStand(t, func(n int, r chtRequest) chtReply {
		if chtIsSummary(r) {
			summary = &r
			return chtText("SUMMARY")
		}
		return chtText(chtLong("answer"))
	})
	e := imgEnv(t, st)
	id := e.create()
	data := imgPNG(t, 9)
	e.must(imgSend(e, id, "question 1", chat.ImageInput{Name: "shot.png", Data: data}))
	e.ended(id, 1)
	for i := 2; i <= 5; i++ {
		e.send(id, fmt.Sprintf("question %d", i))
		e.ended(id, i)
	}
	e.must(e.svc.Compact(context.Background(), id))
	if summary == nil {
		t.Fatal("no summary request")
	}
	raw, _ := json.Marshal(summary)
	if bytes.Contains(raw, []byte(base64.StdEncoding.EncodeToString(data))) || !bytes.Contains(raw, []byte("shot.png")) {
		t.Fatalf("summary request: %.400s", raw)
	}
}
