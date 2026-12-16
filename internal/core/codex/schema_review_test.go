package codex_test

// codex-subscription 2.2 «Замечание без строки»: у схемы ревьюера все поля
// обязательны на каждом уровне, лишние запрещены, file и line допускают null.
// Тест во внешнем пакете: review тянет stand, а stand теперь зовёт codex (5.1).

import (
	"encoding/json"
	"testing"

	"github.com/openfibe/openfibe/internal/core/codex"
	"github.com/openfibe/openfibe/internal/core/review"
)

func TestStrictSchemaReview(t *testing.T) {
	out, err := codex.StrictSchemaForTest(review.ReviewJSONSchema)
	if err != nil {
		t.Fatalf("strictSchema: %v", err)
	}
	var v map[string]any
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		t.Fatalf("result is not JSON object: %v\n%s", err, out)
	}
	if v["additionalProperties"] != false {
		t.Fatalf("top additionalProperties: %v", v["additionalProperties"])
	}
	has := func(rs []any, name string) bool {
		for _, r := range rs {
			if r == name {
				return true
			}
		}
		return false
	}
	required := func(m map[string]any) []any { rs, _ := m["required"].([]any); return rs }
	if rs := required(v); !has(rs, "verdict") || !has(rs, "summary") || !has(rs, "findings") {
		t.Fatalf("top required: %v", rs)
	}
	items := v["properties"].(map[string]any)["findings"].(map[string]any)["items"].(map[string]any)
	if items["additionalProperties"] != false {
		t.Fatalf("finding additionalProperties: %v", items["additionalProperties"])
	}
	props := items["properties"].(map[string]any)
	names := []string{}
	for name := range props {
		names = append(names, name)
	}
	rs := required(items)
	for _, name := range names {
		if !has(rs, name) {
			t.Fatalf("finding field %q not required", name)
		}
	}
	// Необязательные поля допускают null, обязательные — нет.
	allowsNull := func(prop map[string]any) bool {
		if enum, ok := prop["enum"].([]any); ok {
			for _, e := range enum {
				if e == nil {
					return true
				}
			}
			return false
		}
		typ, ok := prop["type"].(string)
		return !ok || typ == "null"
	}
	file := props["file"].(map[string]any)
	if !allowsNull(file) {
		t.Fatalf("file does not allow null: %v", file)
	}
	line := props["line"].(map[string]any)
	if !allowsNull(line) {
		t.Fatalf("line does not allow null: %v", line)
	}
	severity := props["severity"].(map[string]any)
	if allowsNull(severity) {
		t.Fatalf("required severity allows null: %v", severity)
	}
}
