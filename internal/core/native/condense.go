package native

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"
)

// Константы сжатия истории (add-native-condensation, дизайн §1).
const (
	condenseThresholdPct = 70     // порог: процент окна контекста
	defaultContextWindow = 600000 // окно без context_window в профиле
	keepTailMessages     = 6      // последние сообщения не сжимаются
	keepSmallResult      = 256    // результат не длиннее — без изменений
	skillKeepBytes       = 20000  // ~5000 токенов на скилл
	skillBudgetBytes     = 100000 // ~25000 токенов на все скиллы
	longInputBytes       = 1024   // строковое поле входа tool_use длиннее — сжимается
)

// skillMarker — начало строки отметки о сжатии тела скилла.
const skillMarker = "\n[skill condensed: "

// condenseThreshold возвращает порог сжатия в токенах: окно профиля × 70% (дизайн §2).
func condenseThreshold(contextWindow int) int {
	if contextWindow <= 0 {
		contextWindow = defaultContextWindow
	}
	return contextWindow * condenseThresholdPct / 100
}

// respInputTokens — вход одного ответа модели вместе с кешем (дизайн §2).
func respInputTokens(u usageStats) int {
	return u.InputTokens + u.CacheReadInputTokens + u.CacheCreationInputTokens
}

// toolCallInfo — вызов инструмента из карты tool_use_id → вызов (дизайн §4).
type toolCallInfo struct {
	name  string
	input json.RawMessage
}

// condenseState — состояние обхода сжатия: карта вызовов, встреченные скиллы
// и сумма байт тел скиллов в бюджете (дизайн §6).
type condenseState struct {
	calls map[string]toolCallInfo
	seen  map[string]bool
	used  int
}

// condenseHistory детерминированно сжимает часть истории (дизайн §3–§9):
// первое сообщение и последние keepTailMessages не меняются, сообщения не
// удаляются. Обход — от последнего результата к первому (дизайн §6).
func condenseHistory(messages []chatMessage) []chatMessage {
	out := make([]chatMessage, len(messages))
	copy(out, messages)
	if len(messages) <= keepTailMessages+1 {
		return out
	}
	st := condenseState{calls: collectToolCalls(messages), seen: map[string]bool{}}
	for i := len(messages) - keepTailMessages - 1; i >= 1; i-- {
		var condensed json.RawMessage
		switch out[i].Role {
		case "assistant":
			condensed = condenseAssistantContent(out[i].Content)
		case "user":
			condensed = condenseUserContent(out[i].Content, &st)
		}
		if condensed != nil {
			out[i].Content = condensed
		}
	}
	return out
}

// CondenseMessages — то же сжатие для диалога (add-gui, design §5).
func CondenseMessages(messages []Message) []Message {
	in := make([]chatMessage, len(messages))
	for i, m := range messages {
		in[i] = chatMessage(m)
	}
	out := make([]Message, len(messages))
	for i, m := range condenseHistory(in) {
		out[i] = Message(m)
	}
	return out
}

// collectToolCalls строит карту tool_use_id → вызов по всем ответам ассистента
// в истории (дизайн §4).
func collectToolCalls(messages []chatMessage) map[string]toolCallInfo {
	calls := map[string]toolCallInfo{}
	for _, msg := range messages {
		if msg.Role != "assistant" {
			continue
		}
		var blocks []json.RawMessage
		if json.Unmarshal(msg.Content, &blocks) != nil {
			continue
		}
		for _, raw := range blocks {
			var tu toolUseBlock
			if json.Unmarshal(raw, &tu) != nil || tu.Type != "tool_use" {
				continue
			}
			calls[tu.ID] = toolCallInfo{name: tu.Name, input: tu.Input}
		}
	}
	return calls
}

// condenseUserContent сжимает блоки tool_result сообщения пользователя;
// строковое содержимое (напоминание) не меняется (дизайн §5).
func condenseUserContent(content json.RawMessage, st *condenseState) json.RawMessage {
	var blocks []json.RawMessage
	if json.Unmarshal(content, &blocks) != nil {
		return nil // неразбираемое сообщение остаётся как есть (дизайн §9)
	}
	out := make([]json.RawMessage, len(blocks))
	copy(out, blocks)
	changed := false
	for j := len(blocks) - 1; j >= 0; j-- { // от последнего результата к первому (дизайн §6)
		var tr toolResultBlock
		if json.Unmarshal(blocks[j], &tr) != nil || tr.Type != "tool_result" {
			continue
		}
		newContent, ok := condenseToolResult(tr, st)
		if !ok {
			continue
		}
		tr.Content = newContent
		b, err := json.Marshal(tr) // у типов пакета ошибка сериализации невозможна
		if err != nil {
			continue
		}
		out[j] = b
		changed = true
	}
	if !changed {
		return nil
	}
	b, err := json.Marshal(out)
	if err != nil {
		return nil
	}
	return b
}

// condenseToolResult сжимает содержимое одного результата; второй возврат
// — «результат изменён». Успешный invoke_skill уходит в бюджет скиллов (дизайн §6),
// остальные (в том числе ошибки) длиннее keepSmallResult — в отметку (дизайн §5).
func condenseToolResult(tr toolResultBlock, st *condenseState) (string, bool) {
	if !tr.IsError {
		if call, ok := st.calls[tr.ToolUseID]; ok && call.name == "invoke_skill" {
			return condenseSkillResult(tr.Content, skillNameOf(call.input), st)
		}
	}
	if len(tr.Content) > keepSmallResult {
		return fmt.Sprintf("[output condensed: %d bytes]", len(tr.Content)), true
	}
	return tr.Content, false
}

// skillNameOf — имя скилла из входа invoke_skill (поле name, дизайн §6).
func skillNameOf(input json.RawMessage) string {
	var in struct {
		Name string `json:"name"`
	}
	if json.Unmarshal(input, &in) != nil {
		return ""
	}
	return in.Name
}

// condenseSkillResult обрабатывает успешный результат invoke_skill (дизайн §6):
// повтор более позднего вызова и превышение бюджета заменяются отметкой, тело
// длиннее skillKeepBytes обрезается по границе руны со строкой отметки.
func condenseSkillResult(content, name string, st *condenseState) (string, bool) {
	dup := st.seen[name]
	st.seen[name] = true

	markerAt := strings.Index(content, skillMarker)
	bodyLen := len(content)
	switch {
	case markerAt >= 0:
		// уже сжатый результат: телом считается часть до отметки, результат сохраняется как есть (дизайн §8);
		bodyLen = markerAt
	case bodyLen > skillKeepBytes:
		bodyLen = runeCutLen(content, skillKeepBytes)
	}

	if dup || st.used+bodyLen > skillBudgetBytes {
		return fmt.Sprintf("[skill %s condensed: reload it with invoke_skill if needed]", name), true
	}
	st.used += bodyLen
	if markerAt >= 0 {
		return content, false
	}
	if len(content) > skillKeepBytes {
		return content[:bodyLen] + fmt.Sprintf("\n[skill condensed: %d bytes shown of %d]", bodyLen, len(content)), true
	}
	return content, false
}

// runeCutLen возвращает длину префикса s не более limit байт и до границы руны.
func runeCutLen(s string, limit int) int {
	if len(s) <= limit {
		return len(s)
	}
	for limit > 0 && !utf8.RuneStart(s[limit]) {
		limit--
	}
	return limit
}

// condenseAssistantContent сжимает блоки ответа ассистента (дизайн §7):
// удаляет thinking и redacted_thinking, длинную строку входа tool_use заменяет
// отметкой; nil — содержимое не изменилось или не разбирается (дизайн §9).
func condenseAssistantContent(content json.RawMessage) json.RawMessage {
	var blocks []json.RawMessage
	if json.Unmarshal(content, &blocks) != nil {
		return nil
	}
	kept := make([]json.RawMessage, 0, len(blocks))
	changed := false
	for _, raw := range blocks {
		var probe struct {
			Type string `json:"type"`
		}
		if json.Unmarshal(raw, &probe) == nil {
			switch probe.Type {
			case "thinking", "redacted_thinking":
				changed = true
				continue
			case "tool_use":
				if c := condenseToolUseInput(raw); c != nil {
					raw = c
					changed = true
				}
			}
		}
		kept = append(kept, raw)
	}
	if !changed {
		return nil
	}
	if len(kept) == 0 {
		return json.RawMessage(`[{"type":"text","text":"[condensed]"}]`)
	}
	b, err := json.Marshal(kept) // у типов пакета ошибка сериализации невозможна
	if err != nil {
		return nil
	}
	return b
}

// condenseToolUseInput заменяет строковые значения верхнего уровня входа
// tool_use длиннее longInputBytes; nil — входов для сжатия нет.
func condenseToolUseInput(raw json.RawMessage) json.RawMessage {
	var tu toolUseBlock
	if json.Unmarshal(raw, &tu) != nil {
		return nil
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(tu.Input, &fields) != nil {
		return nil
	}
	changed := false
	for key, val := range fields {
		var s string
		if json.Unmarshal(val, &s) != nil || len(s) <= longInputBytes {
			continue
		}
		fields[key] = stringContent(fmt.Sprintf("[condensed: %d bytes]", len(s)))
		changed = true
	}
	if !changed {
		return nil
	}
	tu.Input, _ = json.Marshal(fields)
	b, err := json.Marshal(tu)
	if err != nil {
		return nil
	}
	return b
}
