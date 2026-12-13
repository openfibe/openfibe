package chat

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/native"
)

// Модель по API (chat-any-model, design §4).

// apiKey — ключ профиля kind api из хранилища; второй результат — почему профиль
// не ведёт диалог. Бесплатному профилю (свой сервер) ключ не обязателен.
func (s *Service) apiKey(ctx context.Context, p config.Profile) (string, string) {
	if strings.TrimSpace(p.BaseURL) == "" || strings.TrimSpace(p.Model) == "" {
		return "", "the profile has no base_url or model"
	}
	origin, err := config.Origin(p.BaseURL)
	if err != nil {
		return "", "the profile base_url: " + err.Error()
	}
	if s.opts.Keys != nil {
		key, ok, err := s.opts.Keys.Get(ctx, origin)
		if err != nil {
			return "", err.Error()
		}
		if ok {
			return key, ""
		}
	}
	if p.Lane == config.LanePaid {
		return "", fmt.Sprintf("no API key is saved for %s; add it in Settings → Models", origin)
	}
	return "", ""
}

// stream дополняет запрос адресом, моделью, форматом и ключом профиля.
func (m turnModel) stream(req native.StreamRequest) native.StreamRequest {
	req.BaseURL, req.Model = m.profile.BaseURL, m.profile.Model
	if m.profile.Kind == config.KindAPI {
		req.Format, req.APIKey = m.profile.FormatOf(), m.key
		if req.Format == config.FormatAnthropic {
			req.Messages = dropOpenAIThinking(req.Messages)
		}
	}
	return req
}

// dropOpenAIThinking убирает рассуждения, собранные из формата openai (блок thinking
// с полем format): у них нет подписи, и API Anthropic такой блок отвергает. Рассуждения
// сервисов с API Anthropic без подписи (стенд) остаются (design §4).
func dropOpenAIThinking(msgs []native.Message) []native.Message {
	out := make([]native.Message, 0, len(msgs))
	for _, m := range msgs {
		var blocks []map[string]json.RawMessage
		if json.Unmarshal(m.Content, &blocks) != nil {
			out = append(out, m)
			continue
		}
		kept := blocks[:0]
		dropped := false
		for _, b := range blocks {
			var kind, format string
			_ = json.Unmarshal(b["type"], &kind)
			_ = json.Unmarshal(b["format"], &format)
			if kind == "thinking" && format == config.FormatOpenAI {
				dropped = true
				continue
			}
			kept = append(kept, b)
		}
		if !dropped {
			out = append(out, m)
			continue
		}
		if len(kept) == 0 {
			continue
		}
		raw, err := json.Marshal(kept)
		if err != nil {
			out = append(out, m)
			continue
		}
		out = append(out, native.Message{Role: m.Role, Content: raw})
	}
	return out
}
