// Package codex — роли роя на программе codex (codex-subscription): запуск
// exec, клиент app-server, строгая схема ответа.
package codex

import (
	"encoding/json"
	"fmt"
	"sort"
)

// strictSchema — строгая копия JSON-схемы для codex exec --output-schema:
// каждый уровень объектов запрещает лишние поля и требует все, а необязательное
// поле (в том числе с enum) допускает null. Исходная схема не меняется.
func strictSchema(raw string) (string, error) {
	var v any
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		return "", fmt.Errorf("parse response schema: %w", err)
	}
	out, err := json.Marshal(strictNode(v))
	if err != nil {
		// Схема разобрана из JSON: сериализация не может упасть.
		return "", fmt.Errorf("encode strict response schema: %w", err)
	}
	return string(out), nil
}

// strictNode делает узел схемы строгим и рекурсивно обрабатывает вложенные.
func strictNode(v any) any {
	m, ok := v.(map[string]any)
	if !ok {
		return v
	}
	if props, ok := m["properties"].(map[string]any); ok {
		required := map[string]bool{}
		var keep []any
		if list, ok := m["required"].([]any); ok {
			keep = list
			for _, r := range list {
				if s, ok := r.(string); ok {
					required[s] = true
				}
			}
		}
		var missing []string
		for name, prop := range props {
			if required[name] {
				continue
			}
			allowNull(prop)
			missing = append(missing, name)
		}
		sort.Strings(missing)
		for _, name := range missing {
			keep = append(keep, name)
		}
		m["required"] = keep
		m["additionalProperties"] = false
		for _, prop := range props {
			strictNode(prop)
		}
	}
	switch items := m["items"].(type) {
	case map[string]any:
		m["items"] = strictNode(items)
	case []any:
		for i, it := range items {
			items[i] = strictNode(it)
		}
	}
	return m
}

// allowNull — необязательное поле принимает null: тип и enum дополняются.
func allowNull(v any) {
	m, ok := v.(map[string]any)
	if !ok {
		return
	}
	if enum, ok := m["enum"].([]any); ok {
		has := false
		for _, e := range enum {
			if e == nil {
				has = true
			}
		}
		if !has {
			m["enum"] = append(enum, nil)
		}
	}
	switch typ := m["type"].(type) {
	case string:
		m["type"] = []any{typ, "null"}
	case []any:
		has := false
		for _, x := range typ {
			if x == "null" {
				has = true
			}
		}
		if !has {
			m["type"] = append(typ, "null")
		}
	}
}