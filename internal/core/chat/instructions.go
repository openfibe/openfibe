package chat

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"slices"
	"strings"

	"github.com/openfibe/openfibe/internal/core/chat/history"
)

// InstructionSource — один источник инструкций в системном промпте; только метаданные, текста нет.
type InstructionSource struct {
	Kind     string // "base", "mode", "web", "paid", "user", "catalog", "repo_rules", "adapter"
	Name     string // "AGENTS.md" для repo_rules, "plan" для mode, иначе ""
	State    string // "ok", "missing", "unreadable", "truncated"
	Bytes    int    // байты источника, попавшие в промпт (заголовок раздела не считается)
	FullSize int64  // размер оригинала; для не-файлов равен Bytes
	Hash     string // SHA-256 (hex) ровно тех байт, что в промпте; "" при Bytes == 0
	Error    string // текст ошибки для unreadable
}

// SkillUse — скилл хода: объявлен в каталоге и/или его тело уже доставлено в диалог.
type SkillUse struct {
	Name     string
	Declared bool
	Loaded   bool
}

// InstructionSnapshot — снимок источников инструкций, которые уходят модели каждый ход.
type InstructionSnapshot struct {
	Sources    []InstructionSource // в порядке промпта
	Skills     []SkillUse          // по имени
	Incomplete bool                // AGENTS.md не прочитан или обрезан
	Warnings   []string
	// Fingerprint — отпечаток (fingerprint) полного промпта, собранного вместе со снимком.
	Fingerprint string
}

// newSource строит источник по тексту, ушедшему в промпт.
func newSource(kind, name, state, text string, full int64, errText string) InstructionSource {
	src := InstructionSource{Kind: kind, Name: name, State: state, Bytes: len(text), FullSize: full, Error: errText}
	if kind != "repo_rules" {
		src.FullSize = int64(len(text))
	}
	if text != "" {
		sum := sha256.Sum256([]byte(text))
		src.Hash = hex.EncodeToString(sum[:])
	}
	return src
}

// Instructions возвращает снимок, который получит следующий ход диалога id.
func (s *Service) Instructions(ctx context.Context, id string) (InstructionSnapshot, error) {
	m, err := s.model(ctx, id)
	if err != nil {
		return InstructionSnapshot{}, err
	}
	msgs, err := s.opts.Store.Messages(ctx, id)
	if err != nil {
		return InstructionSnapshot{}, err
	}
	loaded := loadedSkills(live(msgs))
	snap := m.snapshot
	snap.Sources = slices.Clone(snap.Sources)
	snap.Warnings = slices.Clone(snap.Warnings)
	use := map[string]*SkillUse{}
	for _, ref := range m.skills {
		use[ref.Name] = &SkillUse{Name: ref.Name, Declared: true}
	}
	for name := range loaded {
		if use[name] == nil {
			use[name] = &SkillUse{Name: name}
		}
		use[name].Loaded = true
	}
	snap.Skills = nil
	for _, u := range use {
		snap.Skills = append(snap.Skills, *u)
	}
	slices.SortFunc(snap.Skills, func(a, b SkillUse) int { return strings.Compare(a.Name, b.Name) })
	return snap, nil
}

// loadedSkills учитывает только метаданные ядра и успешные вызовы скилла.
func loadedSkills(msgs []history.Message) map[string]bool {
	out := map[string]bool{}
	calls := map[string]string{} // id вызова invoke_skill → имя скилла
	var turn int
	for _, m := range msgs {
		if turn != m.Turn {
			clear(calls)
			turn = m.Turn
		}
		for _, sk := range m.Injected {
			out[sk.Name] = true
		}
		raw, err := blocksOf(m.Content)
		if err != nil {
			continue
		}
		for _, b := range raw {
			var x struct {
				Type      string          `json:"type"`
				ID        string          `json:"id"`
				Name      string          `json:"name"`
				Input     json.RawMessage `json:"input"`
				ToolUseID string          `json:"tool_use_id"`
				IsError   bool            `json:"is_error"`
			}
			if json.Unmarshal(b, &x) != nil {
				continue
			}
			switch x.Type {
			case "tool_use":
				delete(calls, x.ID)
				if x.ID == "" || m.Role != "assistant" {
					continue
				}
				// Имя может нести приставку MCP: берём последний сегмент.
				if !isInvokeSkill(x.Name) {
					continue
				}
				var in struct {
					Name string `json:"name"`
				}
				if json.Unmarshal(x.Input, &in) == nil && in.Name != "" {
					calls[x.ID] = in.Name
				}
			case "tool_result":
				if name, ok := calls[x.ToolUseID]; ok && !x.IsError {
					out[name] = true
				}
				delete(calls, x.ToolUseID)
			}
		}
	}
	return out
}

// isInvokeSkill — это вызов invoke_skill, в том числе с приставкой MCP (mcp__fibe__invoke_skill).
func isInvokeSkill(name string) bool {
	last := name[strings.LastIndexAny(name, "/:")+1:]
	return last == "invoke_skill" || strings.HasSuffix(last, "__invoke_skill")
}
