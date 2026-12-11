package native

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/executor"
)

// add-native-condensation: сжатие истории агентного цикла.

const condThinking = `{"type":"thinking","thinking":"думаю","signature":""}`

// condUsage — usage ответа с заданным входом.
func condUsage(in int) string {
	b, _ := json.Marshal(map[string]int{"input_tokens": in, "output_tokens": 1})
	return string(b)
}

// condReadSmall — ход с чтением короткого файла small.txt.
func condReadSmall(id, usage string) fakeReply {
	return fakeOK(fakeMessage("tool_use", usage, fakeToolUse(id, "read_file", `{"path":"small.txt"}`)))
}

// condRun готовит WorkDir с big.txt (5000 байт) и small.txt и запускает цикл.
func condRun(t *testing.T, skills []executor.SkillRef, replies ...fakeReply) (*fakeModel, executor.ExecResult) {
	t.Helper()
	f, srv := newFakeModel(t, replies...)
	req := testRequest(t, srv)
	req.Profile.ContextWindow = 1000
	req.Skills = skills
	if err := os.WriteFile(filepath.Join(req.WorkDir, "big.txt"), []byte(strings.Repeat("x", 5000)), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(req.WorkDir, "small.txt"), []byte("s"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := testExecutor().Run(context.Background(), req)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	return f, res
}

// condBlocks — блоки сообщения i запроса r.
func condBlocks(t *testing.T, f *fakeModel, r, i int) []map[string]any {
	t.Helper()
	msgs := reqMessages(t, f.req(r))
	if i >= len(msgs) {
		t.Fatalf("запрос %d: сообщений %d, нужно %d", r, len(msgs), i+1)
	}
	content, ok := msgs[i].(map[string]any)["content"].([]any)
	if !ok {
		t.Fatalf("запрос %d, сообщение %d: content не массив", r, i)
	}
	out := make([]map[string]any, 0, len(content))
	for _, c := range content {
		out = append(out, c.(map[string]any))
	}
	return out
}

// condResult — текст tool_result j сообщения i запроса r.
func condResult(t *testing.T, f *fakeModel, r, i, j int) string {
	t.Helper()
	b := condBlocks(t, f, r, i)
	if j >= len(b) {
		t.Fatalf("запрос %d, сообщение %d: блоков %d", r, i, len(b))
	}
	s, ok := b[j]["content"].(string)
	if !ok {
		t.Fatalf("content результата не строка: %v", b[j]["content"])
	}
	return s
}

func condSameMsg(t *testing.T, f *fakeModel, ra, ia, rb, ib int) bool {
	t.Helper()
	return sameJSON(t, reqMessages(t, f.req(ra))[ia], reqMessages(t, f.req(rb))[ib])
}

func condCount(t *testing.T, res executor.ExecResult) float64 {
	t.Helper()
	var tr map[string]any
	if err := json.Unmarshal(res.RawOutput, &tr); err != nil {
		t.Fatalf("транскрипт: %v", err)
	}
	n, ok := tr["condensations"].(float64)
	if !ok {
		t.Fatalf("нет condensations в транскрипте: %v", tr["condensations"])
	}
	return n
}

func TestCondenseAboveThreshold(t *testing.T) {
	f, res := condRun(t, nil,
		fakeOK(fakeMessage("tool_use", "", fakeToolUse("t1", "read_file", `{"path":"big.txt"}`))),
		condReadSmall("t2", ""),
		condReadSmall("t3", ""),
		condReadSmall("t4", condUsage(701)),
		fakeOK(fakeMessage("end_turn", "", fakeText("ок"))),
	)
	if f.count() != 5 {
		t.Fatalf("запросов %d", f.count())
	}
	if !strings.Contains(condResult(t, f, 3, 2, 0), strings.Repeat("x", 5000)) {
		t.Fatal("до порога вывод должен быть целым")
	}
	if got := condResult(t, f, 4, 2, 0); !strings.HasPrefix(got, "[output condensed: ") {
		t.Fatalf("вывод не сжат: %.80q", got)
	}
	if !condSameMsg(t, f, 4, 0, 3, 0) {
		t.Fatal("первое сообщение изменилось")
	}
	for i := 3; i <= 6; i++ {
		if !condSameMsg(t, f, 4, i, 3, i) {
			t.Fatalf("сообщение %d из последних 6 изменилось", i)
		}
	}
	var useID any
	for _, b := range condBlocks(t, f, 4, 1) {
		if b["type"] == "tool_use" {
			useID = b["id"]
		}
	}
	if useID != "t1" || condBlocks(t, f, 4, 2)[0]["tool_use_id"] != "t1" {
		t.Fatalf("пара вызова t1 после сжатия: tool_use %v", useID)
	}
	if len(reqMessages(t, f.req(4))) != 9 {
		t.Fatalf("сообщений в 5-м запросе: %d", len(reqMessages(t, f.req(4))))
	}
	if condCount(t, res) != 1 {
		t.Fatalf("condensations: %v", condCount(t, res))
	}
}

func TestCondenseAtThreshold(t *testing.T) {
	f, res := condRun(t, nil,
		fakeOK(fakeMessage("tool_use", "", fakeToolUse("t1", "read_file", `{"path":"big.txt"}`))),
		condReadSmall("t2", ""),
		condReadSmall("t3", ""),
		condReadSmall("t4", condUsage(700)),
		fakeOK(fakeMessage("end_turn", "", fakeText("ок"))),
	)
	if !strings.Contains(condResult(t, f, 4, 2, 0), strings.Repeat("x", 5000)) {
		t.Fatal("на пороге вывод должен остаться целым")
	}
	if condCount(t, res) != 0 {
		t.Fatalf("condensations: %v", condCount(t, res))
	}
}

func TestCondenseSmallResultKept(t *testing.T) {
	f, _ := condRun(t, nil,
		fakeOK(fakeMessage("tool_use", "", fakeToolUse("t1", "write_file", `{"path":"a.txt","content":"a"}`))),
		condReadSmall("t2", ""),
		condReadSmall("t3", ""),
		condReadSmall("t4", condUsage(701)),
		fakeOK(fakeMessage("end_turn", "", fakeText("ок"))),
	)
	before := condResult(t, f, 3, 2, 0)
	if len(before) > 256 {
		t.Fatalf("предпосылка: результат write_file %d байт", len(before))
	}
	if after := condResult(t, f, 4, 2, 0); after != before {
		t.Fatalf("короткий результат изменился: %q → %q", before, after)
	}
}

func TestCondenseIdempotent(t *testing.T) {
	f, res := condRun(t, nil,
		fakeOK(fakeMessage("tool_use", "", fakeToolUse("t1", "read_file", `{"path":"big.txt"}`))),
		condReadSmall("t2", ""),
		condReadSmall("t3", ""),
		condReadSmall("t4", condUsage(701)),
		condReadSmall("t5", condUsage(701)),
		fakeOK(fakeMessage("end_turn", "", fakeText("ок"))),
	)
	for i := 1; i <= 2; i++ {
		if !condSameMsg(t, f, 5, i, 4, i) {
			t.Fatalf("повторное сжатие изменило сообщение %d", i)
		}
	}
	if condCount(t, res) != 2 {
		t.Fatalf("condensations: %v", condCount(t, res))
	}
}

func TestCondenseLongSkill(t *testing.T) {
	body := strings.Repeat("a", 30000)
	f, _ := condRun(t, []executor.SkillRef{{Name: "big", Body: body}},
		fakeOK(fakeMessage("tool_use", "", fakeToolUse("t1", "invoke_skill", `{"name":"big"}`))),
		condReadSmall("t2", ""),
		condReadSmall("t3", ""),
		condReadSmall("t4", condUsage(701)),
		fakeOK(fakeMessage("end_turn", "", fakeText("ок"))),
	)
	got := condResult(t, f, 4, 2, 0)
	if !strings.HasPrefix(got, strings.Repeat("a", 20000)) || strings.HasPrefix(got, strings.Repeat("a", 20001)) {
		t.Fatalf("сохранено не 20000 байт скилла: длина %d", len(got))
	}
	if !strings.Contains(got, "[skill condensed: 20000 bytes shown of 30000]") {
		t.Fatalf("нет строки сжатия скилла: %q", got[20000:])
	}
}

func TestCondenseSkillBudget(t *testing.T) {
	var refs []executor.SkillRef
	var calls []string
	for i := 1; i <= 6; i++ {
		name := "s" + string(rune('0'+i))
		refs = append(refs, executor.SkillRef{Name: name, Body: strings.Repeat(string(rune('0'+i)), 20000)})
		calls = append(calls, fakeToolUse("k"+name, "invoke_skill", `{"name":"`+name+`"}`))
	}
	f, _ := condRun(t, refs,
		fakeOK(fakeMessage("tool_use", "", calls...)),
		condReadSmall("t2", ""),
		condReadSmall("t3", ""),
		condReadSmall("t4", condUsage(701)),
		fakeOK(fakeMessage("end_turn", "", fakeText("ок"))),
	)
	if got := condResult(t, f, 4, 2, 0); !strings.Contains(got, "reload it with invoke_skill") {
		t.Fatalf("s1 вне бюджета должен быть заменён отметкой: %.80q", got)
	}
	for j := 1; j < 6; j++ {
		if got := condResult(t, f, 4, 2, j); got != refs[j].Body {
			t.Fatalf("скилл %s в бюджете изменён: длина %d", refs[j].Name, len(got))
		}
	}
}

func TestCondenseRepeatedSkill(t *testing.T) {
	f, _ := condRun(t, []executor.SkillRef{{Name: "go-style", Body: "ОШИБКИ-ЧЕРЕЗ-W"}},
		fakeOK(fakeMessage("tool_use", "", fakeToolUse("t1", "invoke_skill", `{"name":"go-style"}`))),
		fakeOK(fakeMessage("tool_use", "", fakeToolUse("t2", "invoke_skill", `{"name":"go-style"}`))),
		condReadSmall("t3", ""),
		condReadSmall("t4", ""),
		condReadSmall("t5", condUsage(701)),
		fakeOK(fakeMessage("end_turn", "", fakeText("ок"))),
	)
	if got := condResult(t, f, 5, 2, 0); !strings.Contains(got, "reload it with invoke_skill") {
		t.Fatalf("первый вызов должен быть заменён отметкой: %q", got)
	}
	if got := condResult(t, f, 5, 4, 0); got != "ОШИБКИ-ЧЕРЕЗ-W" {
		t.Fatalf("последний вызов должен сохранить тело: %q", got)
	}
}

func TestCondenseAssistantMessages(t *testing.T) {
	content := strings.Repeat("c", 5000)
	f, _ := condRun(t, nil,
		fakeOK(fakeMessage("tool_use", "", condThinking, `{"type":"redacted_thinking","data":"x"}`, fakeText("пишу"),
			fakeToolUse("t1", "write_file", `{"path":"a.txt","content":"`+content+`"}`))),
		condReadSmall("t2", ""),
		condReadSmall("t3", ""),
		fakeOK(fakeMessage("tool_use", condUsage(701), condThinking,
			fakeToolUse("t4", "read_file", `{"path":"small.txt"}`))),
		fakeOK(fakeMessage("end_turn", "", fakeText("ок"))),
	)
	var use map[string]any
	text := false
	for _, b := range condBlocks(t, f, 4, 1) {
		switch b["type"] {
		case "text":
			text = text || b["text"] == "пишу"
		case "thinking", "redacted_thinking":
			t.Fatal("в старом ответе остался thinking")
		case "tool_use":
			use = b
		}
	}
	if use == nil || !text {
		t.Fatalf("в старом ответе пропал tool_use или текст: %v", condBlocks(t, f, 4, 1))
	}
	in, _ := use["input"].(map[string]any)
	if in["path"] != "a.txt" || in["content"] != "[condensed: 5000 bytes]" {
		t.Fatalf("вход write_file после сжатия: %v", in)
	}
	fresh := condBlocks(t, f, 4, 7)
	if len(fresh) == 0 || fresh[0]["type"] != "thinking" {
		t.Fatalf("свежий ответ изменён: %v", fresh)
	}
}

func TestNoCondenseCounterZero(t *testing.T) {
	_, res := condRun(t, nil, fakeOK(fakeMessage("end_turn", "", fakeText("ок"))))
	if condCount(t, res) != 0 {
		t.Fatalf("condensations: %v", condCount(t, res))
	}
}
