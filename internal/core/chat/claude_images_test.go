package chat_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/chat"
	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/config"
)

// Сценарии chat-images для Claude: «Картинка для Claude», «Пересказ для новой
// сессии Claude», «Картинка у Claude».

func clImageInput(t *testing.T, stdin string) (texts []string, images []imgBlock) {
	t.Helper()
	var line struct {
		Type    string `json:"type"`
		Message struct {
			Role    string            `json:"role"`
			Content []json.RawMessage `json:"content"`
		} `json:"message"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(stdin)), &line); err != nil || line.Type != "user" || line.Message.Role != "user" {
		t.Fatalf("stdin is not a stream-json user message: %v\n%.300s", err, stdin)
	}
	for _, b := range imgBlocks(t, line.Message.Content) {
		switch b.Type {
		case "text":
			texts = append(texts, b.Text)
		case "image":
			images = append(images, b)
		}
	}
	return texts, images
}

func TestClaudeImageInput(t *testing.T) {
	t.Parallel()
	c := clNew(t, fakeScript{Runs: [][]fakeStep{{{Text: "red"}}, {{Text: "ok"}}}}, nil)
	data := imgPNG(t, 1)
	c.must(imgSend(c.chtEnv, c.id, "what color?", chat.ImageInput{Name: "shot.png", Data: data}))
	if turn := c.ended(c.id, 1); turn.State != history.TurnDone {
		t.Fatalf("turn %s: %s", turn.State, turn.Reason)
	}
	run := c.runs()[0]
	if i := slices.Index(run.Args, "--input-format"); i < 0 || run.Args[i+1] != "stream-json" {
		t.Fatalf("args %q", run.Args)
	}
	texts, images := clImageInput(t, run.Stdin)
	if len(images) != 1 || images[0].Source.Data != base64.StdEncoding.EncodeToString(data) || !strings.Contains(strings.Join(texts, " "), "what color?") {
		t.Fatalf("texts %q images %d", texts, len(images))
	}
	// Без картинок ввод прежний: текст, без --input-format.
	c.send(c.id, "thanks")
	c.ended(c.id, 2)
	run = c.runs()[1]
	if slices.Contains(run.Args, "--input-format") || !strings.Contains(run.Stdin, "thanks") {
		t.Fatalf("plain run: %q %q", run.Args, run.Stdin)
	}
}

// Картинка в продолженной сессии Claude уходит вводом stream-json с --resume.
func TestClaudeImageResumed(t *testing.T) {
	t.Parallel()
	c := clNew(t, fakeScript{Runs: [][]fakeStep{{{Text: "hi"}}, {{Text: "red"}}}}, nil)
	c.send(c.id, "hello")
	c.ended(c.id, 1)
	data := imgPNG(t, 4)
	c.must(imgSend(c.chtEnv, c.id, "and this?", chat.ImageInput{Name: "shot.png", Data: data}))
	if turn := c.ended(c.id, 2); turn.State != history.TurnDone {
		t.Fatalf("turn %s: %s", turn.State, turn.Reason)
	}
	run := c.runs()[1]
	if _, ok := argOf(run.Args, "--resume"); !ok {
		t.Fatalf("not resumed: %q", run.Args)
	}
	texts, images := clImageInput(t, run.Stdin)
	if len(images) != 1 || images[0].Source.Data != base64.StdEncoding.EncodeToString(data) || strings.Join(texts, " ") != "and this?" {
		t.Fatalf("texts %q images %d", texts, len(images))
	}
}

func TestClaudeImageRetold(t *testing.T) {
	t.Parallel()
	c := clNew(t, fakeScript{Runs: [][]fakeStep{{{Text: "ok"}}}}, nil)
	ctx := context.Background()
	data := imgPNG(t, 2)
	c.must(c.svc.SetModel(ctx, c.id, "local"))
	c.must(imgSend(c.chtEnv, c.id, "look", chat.ImageInput{Name: "shot.png", Data: data}))
	c.ended(c.id, 1)
	c.must(c.svc.SetModel(ctx, c.id, "opus"))
	c.send(c.id, "and now?")
	if turn := c.ended(c.id, 2); turn.State != history.TurnDone {
		t.Fatalf("turn %s: %s", turn.State, turn.Reason)
	}
	run := c.runs()[0]
	if !strings.Contains(run.Stdin, "[image shot.png]") || strings.Contains(run.Stdin, base64.StdEncoding.EncodeToString(data)) {
		t.Fatalf("retelling: %.500s", run.Stdin)
	}
}

func TestClaudeImageReadFile(t *testing.T) {
	t.Parallel()
	read := fakeCall{ID: "toolu_1", Name: "read_file", Input: json.RawMessage(`{"path":"shot.png"}`)}
	read2 := read
	read2.ID = "toolu_2"
	c := clNew(t, fakeScript{Runs: [][]fakeStep{{{Calls: []fakeCall{read}}, {Text: "red"}}, {{Calls: []fakeCall{read2}}, {Text: "?"}}}}, nil)
	data := imgPNG(t, 3)
	c.write("shot.png", string(data))
	c.send(c.id, "what color?")
	if turn := c.ended(c.id, 1); turn.State != history.TurnDone {
		t.Fatalf("turn %s: %s", turn.State, turn.Reason)
	}
	res, ok := c.result("toolu_1")
	if !ok || !strings.Contains(res.Result, "[image image/png "+base64.StdEncoding.EncodeToString(data)+"]") || !strings.Contains(res.Result, "shot.png") {
		t.Fatalf("result %+v", res)
	}
	// В историю результат пишется ссылкой, без данных.
	var stored bool
	for _, m := range c.open(c.id).Messages {
		if strings.Contains(string(m.Content), `"tool_use_id":"toolu_1"`) {
			stored = strings.Contains(string(m.Content), `"type":"image"`) && strings.Contains(string(m.Content), `"name":"shot.png"`) &&
				!strings.Contains(string(m.Content), base64.StdEncoding.EncodeToString(data))
		}
	}
	if !stored {
		t.Fatalf("tool result is not stored as a reference: %+v", c.open(c.id).Messages)
	}
	// Модель Claude без картинок получает текст без данных.
	no := false
	c.load = func(string) (*config.Config, error) {
		return &config.Config{Profiles: map[string]config.Profile{
			"opus": {Kind: config.KindClaudeSub, Model: "opus", Lane: config.LanePaid, Images: &no}}}, nil
	}
	c.restart()
	c.send(c.id, "again")
	if turn := c.ended(c.id, 2); turn.State != history.TurnDone {
		t.Fatalf("turn 2 %s: %s", turn.State, turn.Reason)
	}
	second, _ := c.result("toolu_2")
	if strings.Contains(second.Result, "[image ") || !strings.Contains(second.Result, "does not accept images") {
		t.Fatalf("result without images: %+v", second)
	}
}
