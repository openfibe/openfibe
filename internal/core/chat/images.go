package chat

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/native"
	"github.com/openfibe/openfibe/internal/core/native/tools"
	"github.com/openfibe/openfibe/internal/core/run"
	"github.com/openfibe/openfibe/internal/core/stand"
)

// Картинки диалога (chat-images). История хранит ссылку на картинку, данные — в
// таблице images; в запрос данные попадают только в withImages.

const (
	maxMessageImages = 10   // картинок в одном сообщении
	maxImageSide     = 1568 // сторона, до которой окно уменьшает картинку
	maxRequestImages = 20   // картинок данными в одном запросе
	// maxRequestImageBytes — байт картинок в одном запросе: в base64 это ≈27 МБ,
	// ниже предела запроса API Anthropic (32 МБ) с запасом на текст.
	maxRequestImageBytes = 20 << 20
	// imageWeight — сколько байт истории считается за картинку при оценке размера
	// запроса: ≈1600 токенов картинки в 1568 точек при 4 байтах на токен.
	imageWeight = 6400
)

// ImageInput — картинка, приложенная к сообщению.
type ImageInput struct {
	Name string
	Data []byte
}

// ImageRef — ссылка на сохранённую картинку диалога.
type ImageRef struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	MediaType string `json:"media_type"`
}

// ImageData — картинка по ссылке.
type ImageData struct {
	MediaType string
	Data      []byte
}

// ImageLimits — пределы картинок ядра: окно своих чисел не держит.
type ImageLimits struct {
	MaxBytes int
	MaxSide  int
	MaxCount int
	Types    []string
}

// Limits — пределы картинок сообщения.
func Limits() ImageLimits {
	return ImageLimits{MaxBytes: tools.MaxImageBytes, MaxSide: maxImageSide, MaxCount: maxMessageImages,
		Types: []string{"image/png", "image/jpeg", "image/gif", "image/webp"}}
}

// imageRefBlock — блок картинки в истории.
type imageRefBlock struct {
	Type      string `json:"type"`
	Image     string `json:"image"`
	MediaType string `json:"media_type"`
	Name      string `json:"name"`
}

func imageBlock(ref ImageRef) json.RawMessage {
	return mustJSON(imageRefBlock{Type: "image", Image: ref.ID, MediaType: ref.MediaType, Name: ref.Name})
}

// checkImage проверяет картинку и возвращает её тип по содержимому.
func checkImage(name string, data []byte) (string, error) {
	mt, ok := tools.SniffImage(data)
	if !ok {
		return "", fmt.Errorf("image %q: only PNG, JPEG, GIF and WebP images are supported", name)
	}
	if len(data) > tools.MaxImageBytes {
		return "", fmt.Errorf("image %q is larger than 3.75 MB (%d bytes)", name, len(data))
	}
	if err := tools.CheckImageSide(name, data); err != nil {
		return "", err
	}
	return mt, nil
}

// Image — картинка диалога по ссылке из истории.
func (s *Service) Image(ctx context.Context, id, image string) (ImageData, error) {
	mt, data, err := s.opts.Store.Image(ctx, id, image)
	if err != nil {
		return ImageData{}, err
	}
	return ImageData{MediaType: mt, Data: data}, nil
}

// acceptsImages — принимает ли модель профиля картинки (stand-profiles «Поле
// профиля images»). Стенд, который не ответил, считается принимающим: о его
// недоступности скажет сам ход.
func (s *Service) acceptsImages(ctx context.Context, p config.Profile) bool {
	if p.Images != nil {
		return *p.Images
	}
	if p.Kind != config.KindLocalStand {
		return true
	}
	res, err := stand.NewClient(nil).Probe(ctx, p)
	if err != nil || res.Images == nil {
		return true
	}
	return *res.Images
}

// checkModelImages отказывает, если модель диалога картинок не принимает.
func (s *Service) checkModelImages(ctx context.Context, x history.Session) error {
	cfg, err := s.opts.Config(x.Repo)
	if err != nil {
		return err
	}
	// Признак картинок спрашивается у стенда — адрес из чужого конфига не годится.
	if err := run.CheckRepoTrust(ctx, cfg); err != nil {
		return err
	}
	p, ok := cfg.Profiles[x.Model]
	if !ok {
		return nil // ход сам скажет, что профиля нет
	}
	if !s.acceptsImages(ctx, p) {
		return fmt.Errorf("model %s does not accept images; choose another model or remove the images", x.Model)
	}
	return nil
}

// imagesShown — видит ли модель хода картинки; узнаётся один раз за ход.
// sync.Once: независимые чтения могут спросить одновременно.
func (r *turnRun) imagesShown() bool {
	r.imagesOnce.Do(func() { r.imagesOK = r.s.acceptsImages(r.ctx, r.model.profile) })
	return r.imagesOK
}

// withImages подставляет данные картинок в запрос: последние maxRequestImages —
// блоками base64, остальные и все у модели без картинок — текстовыми отметками.
func (r *turnRun) withImages(msgs []native.Message) ([]native.Message, error) {
	if !slices.ContainsFunc(msgs, func(m native.Message) bool { return bytes.Contains(m.Content, []byte(`"image"`)) }) {
		return msgs, nil
	}
	x := imageExpander{ctx: context.Background(), store: r.s.opts.Store, session: r.d.id, show: r.imagesShown(), left: maxRequestImages, bytes: maxRequestImageBytes}
	out := slices.Clone(msgs)
	for i := len(out) - 1; i >= 0; i-- {
		if !bytes.Contains(out[i].Content, []byte(`"image"`)) {
			continue
		}
		c, err := x.blocks(out[i].Content)
		if err != nil {
			return nil, err
		}
		out[i].Content = c
	}
	return out, nil
}

// imageExpander заменяет ссылки на картинки, идя от конца запроса.
type imageExpander struct {
	ctx     context.Context
	store   *history.Store
	session string
	show    bool
	left    int // сколько ещё картинок войдёт
	bytes   int // сколько ещё байт картинок войдёт
}

// blocks заменяет ссылки в массиве блоков, включая содержимое tool_result.
func (x *imageExpander) blocks(content json.RawMessage) (json.RawMessage, error) {
	raw, err := blocksOf(content)
	if err != nil {
		return nil, err
	}
	for j := len(raw) - 1; j >= 0; j-- {
		var b struct {
			Type    string          `json:"type"`
			Content json.RawMessage `json:"content"`
		}
		if json.Unmarshal(raw[j], &b) != nil {
			continue
		}
		switch b.Type {
		case "image":
			if raw[j], err = x.one(raw[j]); err != nil {
				return nil, err
			}
		case "tool_result":
			if len(b.Content) == 0 || b.Content[0] != '[' || !bytes.Contains(b.Content, []byte(`"image"`)) {
				continue
			}
			inner, err := x.blocks(b.Content)
			if err != nil {
				return nil, err
			}
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(raw[j], &fields); err != nil {
				return nil, fmt.Errorf("read tool result: %w", err)
			}
			fields["content"] = inner
			raw[j] = mustJSON(fields)
		}
	}
	return mustJSON(raw), nil
}

// one — блок картинки данными или отметкой.
func (x *imageExpander) one(b json.RawMessage) (json.RawMessage, error) {
	var ref imageRefBlock
	if json.Unmarshal(b, &ref) != nil || ref.Image == "" {
		return b, nil // не ссылка истории: блок уже с данными
	}
	mark := func(why string) json.RawMessage {
		return mustJSON(map[string]string{"type": "text", "text": fmt.Sprintf("[image %s: not shown — %s]", ref.Name, why)})
	}
	switch {
	case !x.show:
		return mark("the model does not accept images"), nil
	case x.left == 0:
		return mark(fmt.Sprintf("only the last %d images are sent", maxRequestImages)), nil
	}
	mt, data, err := x.store.Image(x.ctx, x.session, ref.Image)
	if errors.Is(err, history.ErrNotFound) {
		return mark("the image is no longer stored"), nil
	}
	if err != nil {
		return nil, err
	}
	if len(data) > x.bytes {
		x.bytes = 0 // более ранние картинки тоже не войдут
		return mark(fmt.Sprintf("only the last %d MB of images are sent", maxRequestImageBytes>>20)), nil
	}
	x.left--
	x.bytes -= len(data)
	return mustJSON(map[string]any{"type": "image", "source": map[string]string{
		"type": "base64", "media_type": mt, "data": base64.StdEncoding.EncodeToString(data)}}), nil
}

// imageMark — картинка истории в пересказе.
func imageMark(b json.RawMessage) string {
	var ref imageRefBlock
	_ = json.Unmarshal(b, &ref)
	return fmt.Sprintf("[image %s]", ref.Name)
}

// imageRefs — блоки-ссылки на картинки в сообщении человека.
func imageRefs(content json.RawMessage) []json.RawMessage {
	raw, _ := blocksOf(content)
	var out []json.RawMessage
	for _, b := range raw {
		var x struct{ Type, Image string }
		if json.Unmarshal(b, &x) == nil && x.Type == "image" && x.Image != "" {
			out = append(out, b)
		}
	}
	return out
}

// claudeInput — ввод claude: без картинок — текст prompt, с картинками —
// одно сообщение stream-json с текстом и картинками (chat-images).
func (r *turnRun) claudeInput(prompt string, images []json.RawMessage) (stdin []byte, stream bool, err error) {
	if len(images) == 0 {
		return []byte(prompt), false, nil
	}
	var blocks []json.RawMessage
	if strings.TrimSpace(prompt) != "" {
		blocks = append(blocks, textContentBlock(prompt))
	}
	msgs, err := r.withImages([]native.Message{{Role: "user", Content: mustJSON(append(blocks, images...))}})
	if err != nil {
		return nil, false, err
	}
	line := mustJSON(map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": msgs[0].Content}})
	return append(line, '\n'), true, nil
}
