package native_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/native"
)

// skProbeServer отвечает по очереди готовыми телами и запоминает запросы.
func skProbeServer(t *testing.T, replies ...string) (*httptest.Server, func() []map[string]any) {
	t.Helper()
	var mu sync.Mutex
	var reqs []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		mu.Lock()
		i := len(reqs)
		reqs = append(reqs, m)
		mu.Unlock()
		if i >= len(replies) {
			i = len(replies) - 1
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, replies[i])
	}))
	t.Cleanup(srv.Close)
	return srv, func() []map[string]any {
		mu.Lock()
		defer mu.Unlock()
		return append([]map[string]any(nil), reqs...)
	}
}

func skProbeMsg(stop string, blocks ...string) string {
	return fmt.Sprintf(`{"id":"m","type":"message","role":"assistant","model":"m","content":[%s],"stop_reason":%q,"usage":{"input_tokens":1,"output_tokens":1}}`,
		strings.Join(blocks, ","), stop)
}

func skProbeUse(id, input string) string {
	return fmt.Sprintf(`{"type":"tool_use","id":%q,"name":"invoke_skill","input":%s}`, id, input)
}

func skProbeText(s string) string { return fmt.Sprintf(`{"type":"text","text":%q}`, s) }

func skProbeLastResults(t *testing.T, req map[string]any) []map[string]any {
	t.Helper()
	msgs := req["messages"].([]any)
	last := msgs[len(msgs)-1].(map[string]any)
	var out []map[string]any
	for _, p := range last["content"].([]any) {
		out = append(out, p.(map[string]any))
	}
	return out
}

func skProbeText2(tr map[string]any) string {
	b, _ := json.Marshal(tr["content"])
	var s string
	if json.Unmarshal(b, &s) == nil {
		return s
	}
	return string(b)
}

func skProbeRun(t *testing.T, srv *httptest.Server, skills []executor.SkillRef, sys string) executor.ExecResult {
	t.Helper()
	ex := native.New(native.Options{RetryDelays: []time.Duration{time.Millisecond}})
	req := probeReq(t, srv)
	req.Skills = skills
	req.SystemAppend = sys
	res, err := ex.Run(t.Context(), req)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	return res
}

// Зонд: раздел «Скиллы» — формат строк, пустое описание, замена переводов строк,
// порядок относительно SystemAppend, invoke_skill последним в списке инструментов.
func TestProbeSkillCatalogFormat(t *testing.T) {
	srv, reqs := skProbeServer(t, skProbeMsg("end_turn", skProbeText("ок")))
	skProbeRun(t, srv, []executor.SkillRef{
		{Name: "a", Description: "строка1\nстрока2", Body: "x"},
		{Name: "b", Body: "y"},
	}, "APPEND-MARK")
	r := reqs()
	if len(r) != 1 {
		t.Fatalf("запросов %d", len(r))
	}
	sys, _ := r[0]["system"].(string)
	head := "\n\n## Скиллы\nСкиллы проекта — инструкции для типовых задач. Если задача подходит под скилл, загрузи его вызовом invoke_skill."
	if !strings.Contains(sys, head+"\n- a: строка1 строка2\n- b") {
		t.Fatalf("неверный раздел:\n%q", sys)
	}
	if strings.Contains(sys, "- b:") {
		t.Fatalf("при пустом описании не должно быть двоеточия:\n%q", sys)
	}
	if strings.Index(sys, "## Скиллы") > strings.Index(sys, "APPEND-MARK") {
		t.Fatalf("раздел должен идти до SystemAppend:\n%q", sys)
	}
	tools, _ := r[0]["tools"].([]any)
	if len(tools) == 0 {
		t.Fatal("нет инструментов")
	}
	last := tools[len(tools)-1].(map[string]any)
	if last["name"] != "invoke_skill" {
		t.Fatalf("последний инструмент %v", last["name"])
	}
	schema, _ := json.Marshal(last["input_schema"])
	if string(schema) != `{"properties":{"name":{"description":"имя скилла","type":"string"}},"required":["name"],"type":"object"}` {
		t.Fatalf("схема: %s", schema)
	}
}

// Зонд: ошибки invoke_skill и учёт SkillsInvoked (порядок, без дублей, без неудачных).
func TestProbeInvokeSkillErrorsAndInvoked(t *testing.T) {
	srv, reqs := skProbeServer(t,
		skProbeMsg("tool_use",
			skProbeUse("t1", `{"name":"zzz"}`),
			skProbeUse("t2", `{"name":"b"}`),
			skProbeUse("t3", `{"name":"a"}`),
			skProbeUse("t4", `{"name":"b"}`),
			skProbeUse("t5", `[1,2]`),
			skProbeUse("t6", `{"name":""}`),
		),
		skProbeMsg("end_turn", skProbeText("ок")),
	)
	res := skProbeRun(t, srv, []executor.SkillRef{
		{Name: "a", Body: "тело-a"},
		{Name: "b", Body: ""},
	}, "")
	r := reqs()
	if len(r) != 2 {
		t.Fatalf("запросов %d", len(r))
	}
	trs := skProbeLastResults(t, r[1])
	if len(trs) != 6 {
		t.Fatalf("результатов %d", len(trs))
	}
	if trs[0]["is_error"] != true || !strings.Contains(skProbeText2(trs[0]), "неизвестный скилл zzz; доступны: a, b") {
		t.Fatalf("t1: %v", trs[0])
	}
	if e, _ := trs[1]["is_error"].(bool); e {
		t.Fatalf("пустое тело — не ошибка: %v", trs[1])
	}
	if e, _ := trs[2]["is_error"].(bool); e || skProbeText2(trs[2]) != "тело-a" {
		t.Fatalf("t3: %v", trs[2])
	}
	if trs[4]["is_error"] != true || !strings.Contains(skProbeText2(trs[4]), "некорректный вход invoke_skill") {
		t.Fatalf("t5: %v", trs[4])
	}
	if trs[5]["is_error"] != true {
		t.Fatalf("пустое имя не в каталоге — ошибка: %v", trs[5])
	}
	if got := strings.Join(res.SkillsInvoked, ","); got != "b,a" {
		t.Fatalf("SkillsInvoked = %q, ожидалось b,a", got)
	}
}
