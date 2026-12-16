package codex

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/openfibe/openfibe/internal/core/planner"
	"github.com/openfibe/openfibe/internal/core/review"
	"github.com/openfibe/openfibe/internal/core/selector"
)

// strict разбирает результат strictSchema.
func strict(t *testing.T, raw string) map[string]any {
	t.Helper()
	out, err := strictSchema(raw)
	if err != nil {
		t.Fatalf("strictSchema: %v", err)
	}
	var v map[string]any
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		t.Fatalf("result is not JSON object: %v\n%s", err, out)
	}
	return v
}

// object — узел-объект по пути properties…
func object(t *testing.T, v map[string]any, path ...string) map[string]any {
	t.Helper()
	for _, k := range path {
		next, ok := v[k].(map[string]any)
		if !ok {
			t.Fatalf("path %v: %q is not an object: %v", path, k, v[k])
		}
		v = next
	}
	return v
}

func requiredSet(t *testing.T, v map[string]any) map[string]bool {
	t.Helper()
	set := map[string]bool{}
	raw, ok := v["required"].([]any)
	if !ok {
		t.Fatalf("required missing: %v", v["required"])
	}
	for _, r := range raw {
		s, _ := r.(string)
		set[s] = true
	}
	return set
}

func propNames(t *testing.T, v map[string]any) []string {
	t.Helper()
	names := []string{}
	for k := range object(t, v, "properties") {
		names = append(names, k)
	}
	return names
}

// allowsNull — тип допускает null и enum не запрещает его.
func allowsNull(t *testing.T, prop map[string]any) bool {
	t.Helper()
	if enum, ok := prop["enum"].([]any); ok {
		found := false
		for _, e := range enum {
			if e == nil {
				found = true
			}
		}
		if !found {
			return false
		}
	}
	switch typ := prop["type"].(type) {
	case nil:
		return true // тип не задан — null проходит
	case string:
		return typ == "null"
	case []any:
		for _, x := range typ {
			if x == "null" {
				return true
			}
		}
		return false
	}
	return false
}

// codex-subscription 2.2 «Схема планировщика»: все поля плана обязательны,
// остальные запрещены. Схема планировщика уже строгая — копия равна ей.
func TestStrictSchemaPlannerUnchanged(t *testing.T) {
	out, err := strictSchema(planner.JSONSchema)
	if err != nil {
		t.Fatal(err)
	}
	var a, b any
	_ = json.Unmarshal([]byte(planner.JSONSchema), &a)
	_ = json.Unmarshal([]byte(out), &b)
	if !reflect.DeepEqual(a, b) {
		t.Fatalf("planner schema changed:\n%s\n%s", planner.JSONSchema, out)
	}
}

// codex-subscription 2.2 «Замечание без строки»: у схемы ревьюера все поля
// обязательны на каждом уровне, лишние запрещены, file и line допускают null.
func TestStrictSchemaReview(t *testing.T) {
	v := strict(t, review.ReviewJSONSchema)
	if v["additionalProperties"] != false {
		t.Fatalf("top additionalProperties: %v", v["additionalProperties"])
	}
	if rs := requiredSet(t, v); !rs["verdict"] || !rs["summary"] || !rs["findings"] {
		t.Fatalf("top required: %v", rs)
	}
	items := object(t, v, "properties", "findings", "items")
	if items["additionalProperties"] != false {
		t.Fatalf("finding additionalProperties: %v", items["additionalProperties"])
	}
	rs := requiredSet(t, items)
	for _, name := range propNames(t, items) {
		if !rs[name] {
			t.Fatalf("finding field %q not required", name)
		}
	}
	file := object(t, items, "properties", "file")
	if !allowsNull(t, file) {
		t.Fatalf("file does not allow null: %v", file)
	}
	line := object(t, items, "properties", "line")
	if !allowsNull(t, line) {
		t.Fatalf("line does not allow null: %v", line)
	}
	// Обязательные поля null не получают.
	severity := object(t, items, "properties", "severity")
	if allowsNull(t, severity) {
		t.Fatalf("required severity allows null: %v", severity)
	}
}

// Судья: вложенные объекты кандидатов строгие, поля уже обязательны.
func TestStrictSchemaJudge(t *testing.T) {
	v := strict(t, selector.JudgeJSONSchema)
	if v["additionalProperties"] != false {
		t.Fatalf("top additionalProperties: %v", v["additionalProperties"])
	}
	rs := requiredSet(t, v)
	for _, name := range propNames(t, v) {
		if !rs[name] {
			t.Fatalf("field %q not required", name)
		}
	}
	cand := object(t, v, "properties", "candidates", "items")
	if cand["additionalProperties"] != false {
		t.Fatalf("candidate additionalProperties: %v", cand["additionalProperties"])
	}
	rs = requiredSet(t, cand)
	for _, name := range propNames(t, cand) {
		if !rs[name] {
			t.Fatalf("candidate field %q not required", name)
		}
	}
}

// Необязательное поле с enum допускает null и в enum, и в типе.
func TestStrictSchemaOptionalEnumAllowsNull(t *testing.T) {
	v := strict(t, `{"type":"object","properties":{"a":{"type":"string","enum":["x","y"]},"b":{"type":"integer"},"c":{"type":"string","enum":["x","y"]}},"required":["a"]}`)
	a := object(t, v, "properties", "a")
	if allowsNull(t, a) {
		t.Fatalf("required field a allows null: %v", a)
	}
	b := object(t, v, "properties", "b")
	if !allowsNull(t, b) {
		t.Fatalf("optional b does not allow null: %v", b)
	}
	if c := object(t, v, "properties", "c"); !allowsNull(t, c) {
		t.Fatalf("optional enum c does not allow null: %v", c)
	}
}

// Незнакомый ввод — ошибка, а не тихая копия.
func TestStrictSchemaBadInput(t *testing.T) {
	if _, err := strictSchema("not json"); err == nil {
		t.Fatal("expected an error on broken schema")
	}
}
