package native

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// add-full-transcript: полный транскрипт при сжатии истории.

// ftParse разбирает транскрипт и возвращает его поля и сообщения.
func ftParse(t *testing.T, name string, raw []byte) (map[string]any, []any) {
	t.Helper()
	var tr map[string]any
	if err := json.Unmarshal(raw, &tr); err != nil {
		t.Fatalf("%s: не JSON: %v", name, err)
	}
	msgs, ok := tr["messages"].([]any)
	if !ok {
		t.Fatalf("%s: нет messages", name)
	}
	return tr, msgs
}

// Сценарий «Сжатый прогон»: RawOutput сжат, FullOutput хранит историю до сжатия.
func TestFullTranscriptWhenCondensed(t *testing.T) {
	f, res := condRun(t, nil,
		fakeOK(fakeMessage("tool_use", "", condThinking, fakeToolUse("t1", "read_file", `{"path":"big.txt"}`))),
		condReadSmall("t2", ""),
		condReadSmall("t3", ""),
		condReadSmall("t4", condUsage(701)),
		fakeOK(fakeMessage("end_turn", "", fakeText("ок"))),
	)
	big := strings.Repeat("x", 5000)
	raw := string(res.RawOutput)
	if !strings.Contains(raw, "[output condensed: ") || strings.Contains(raw, big) || strings.Contains(raw, "думаю") {
		t.Fatalf("RawOutput должен остаться сжатым: отметка=%v файл=%v thinking=%v",
			strings.Contains(raw, "[output condensed: "), strings.Contains(raw, big), strings.Contains(raw, "думаю"))
	}
	if len(res.FullOutput) == 0 {
		t.Fatal("после сжатия FullOutput не должен быть пустым")
	}
	full := string(res.FullOutput)
	for _, want := range []string{"task-prompt-xyz", big, "думаю"} {
		if !strings.Contains(full, want) {
			t.Fatalf("FullOutput должен содержать %.20q", want)
		}
	}
	if strings.Contains(full, "[output condensed: ") {
		t.Fatal("в FullOutput не должно быть отметок сжатия")
	}
	rawTr, rawMsgs := ftParse(t, "RawOutput", res.RawOutput)
	fullTr, fullMsgs := ftParse(t, "FullOutput", res.FullOutput)
	for _, key := range []string{"model", "system", "result_text", "is_error", "condensations"} {
		if !sameJSON(t, rawTr[key], fullTr[key]) {
			t.Fatalf("поле %s транскриптов расходится: %v и %v", key, rawTr[key], fullTr[key])
		}
	}
	if fullTr["condensations"] != float64(1) {
		t.Fatalf("condensations: %v", fullTr["condensations"])
	}
	if len(rawMsgs) != 10 || len(fullMsgs) != 10 {
		t.Fatalf("сообщений: сжатый %d, полный %d, ожидали по 10", len(rawMsgs), len(fullMsgs))
	}
	// Полная история — то, что модель получала до сжатия (4-й запрос), и то, что было после.
	before := reqMessages(t, f.req(3))
	for i := range before {
		if !sameJSON(t, fullMsgs[i], before[i]) {
			t.Fatalf("сообщение %d полного транскрипта отличается от отправленного до сжатия", i)
		}
	}
	for i := len(before); i < len(fullMsgs); i++ {
		if !sameJSON(t, fullMsgs[i], rawMsgs[i]) {
			t.Fatalf("сообщение %d (после сжатия) в транскриптах расходится", i)
		}
	}
	// RawOutput и запросы к модели от полного транскрипта не зависят.
	after := reqMessages(t, f.req(4))
	for i := range after {
		if !sameJSON(t, rawMsgs[i], after[i]) {
			t.Fatalf("сообщение %d сжатого транскрипта отличается от отправленного модели", i)
		}
	}
}

// Сценарий «Прогон без сжатия»: порог не превышен — полного транскрипта нет.
func TestFullTranscriptEmptyWithoutCondensation(t *testing.T) {
	_, res := condRun(t, nil,
		fakeOK(fakeMessage("tool_use", "", condThinking, fakeToolUse("t1", "read_file", `{"path":"big.txt"}`))),
		condReadSmall("t2", ""),
		condReadSmall("t3", ""),
		condReadSmall("t4", condUsage(700)),
		fakeOK(fakeMessage("end_turn", "", fakeText("ок"))),
	)
	if condCount(t, res) != 0 {
		t.Fatalf("предпосылка: condensations %v", condCount(t, res))
	}
	if len(res.FullOutput) != 0 {
		t.Fatalf("без сжатия FullOutput должен быть пустым, получили %d байт", len(res.FullOutput))
	}
}

// Сценарий «Сбой после сжатия»: порог сработал дважды, затем 400 — полная история цела.
func TestFullTranscriptOnFailureAfterCondensation(t *testing.T) {
	_, res := condRun(t, nil,
		fakeOK(fakeMessage("tool_use", "", condThinking, fakeToolUse("t1", "read_file", `{"path":"big.txt"}`))),
		condReadSmall("t2", ""),
		condReadSmall("t3", ""),
		condReadSmall("t4", condUsage(701)),
		condReadSmall("t5", condUsage(701)),
		fakeReply{status: 400, body: `{"error":"bad"}`},
	)
	if !res.IsError {
		t.Fatalf("ожидали признак ошибки: %+v", res.ResultText)
	}
	big := strings.Repeat("x", 5000)
	if strings.Contains(string(res.RawOutput), big) {
		t.Fatal("RawOutput должен остаться сжатым")
	}
	fullTr, fullMsgs := ftParse(t, "FullOutput", res.FullOutput)
	full := string(res.FullOutput)
	if !strings.Contains(full, big) || !strings.Contains(full, "думаю") || strings.Contains(full, "[output condensed: ") {
		t.Fatal("FullOutput после двух сжатий должен хранить исходные сообщения")
	}
	if fullTr["is_error"] != true || fullTr["condensations"] != float64(2) {
		t.Fatalf("is_error=%v condensations=%v", fullTr["is_error"], fullTr["condensations"])
	}
	if len(fullMsgs) != 11 {
		t.Fatalf("сообщений в полном транскрипте %d, ожидали 11", len(fullMsgs))
	}
}

// Сценарий «Срок после сжатия»: модель молчит после сжатия — полный транскрипт есть и при TimedOut.
func TestFullTranscriptOnTimeoutAfterCondensation(t *testing.T) {
	_, srv := newFakeModel(t,
		fakeOK(fakeMessage("tool_use", "", condThinking, fakeToolUse("t1", "read_file", `{"path":"big.txt"}`))),
		condReadSmall("t2", ""),
		condReadSmall("t3", ""),
		condReadSmall("t4", condUsage(701)),
		fakeReply{hang: true},
	)
	req := testRequest(t, srv)
	req.Profile.ContextWindow = 1000
	req.Timeout = 2 * time.Second
	big := strings.Repeat("x", 5000)
	if err := os.WriteFile(filepath.Join(req.WorkDir, "big.txt"), []byte(big), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(req.WorkDir, "small.txt"), []byte("s"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := testExecutor().Run(context.Background(), req)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !res.TimedOut {
		t.Fatalf("ожидался TimedOut: %q", res.ResultText)
	}
	if strings.Contains(string(res.RawOutput), big) {
		t.Fatal("RawOutput должен остаться сжатым")
	}
	fullTr, fullMsgs := ftParse(t, "FullOutput", res.FullOutput)
	if !strings.Contains(string(res.FullOutput), big) || fullTr["condensations"] != float64(1) {
		t.Fatalf("FullOutput при истёкшем сроке: файл цел=%v condensations=%v",
			strings.Contains(string(res.FullOutput), big), fullTr["condensations"])
	}
	if len(fullMsgs) != 9 {
		t.Fatalf("сообщений в полном транскрипте %d, ожидали 9", len(fullMsgs))
	}
}
