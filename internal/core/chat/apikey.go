package chat

import (
	"context"
	"encoding/json"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/native"
	"github.com/openfibe/openfibe/internal/core/secrets"
)

// Модель по API (chat-any-model, design §4).

// apiKey — ключ профиля kind api из хранилища; второй результат — почему профиль
// не ведёт диалог. Правило «платный без ключа — причина, бесплатный — без ключа»
// живёт в secrets.ProfileKey (advisory-reviewers §4), им пользуются и нативный исполнитель.
func (s *Service) apiKey(ctx context.Context, p config.Profile) (string, string) {
	return secrets.ProfileKey(ctx, s.opts.Keys, p)
}

// stream дополняет запрос адресом, моделью, форматом и ключом профиля.
func (m turnModel) stream(req native.StreamRequest) native.StreamRequest {
	req.BaseURL, req.Model, req.Session = m.profile.BaseURL, m.profile.Model, m.session
	if m.profile.Kind == config.KindAPI {
		req.Effort = m.profile.Effort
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
