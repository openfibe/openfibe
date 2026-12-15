package native

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/toolchain"
)

// prefer-swarm-for-code 2.1, спека native-executor «Кандидат знает о долгой проверке».
func TestLongCheckNote(t *testing.T) {
	for _, tc := range []struct {
		name         string
		check, limit time.Duration
		want         []string
	}{
		{"дольше срока", 3*time.Minute + 40*time.Second + 300*time.Millisecond, 0, []string{"3m40s", "2m0s", "Do not run the whole check", "the gate runs it"}},
		{"ровно срок", 2 * time.Minute, 0, []string{"took 2m0s"}},
		{"свой срок исполнителя", 30 * time.Second, 10 * time.Second, []string{"30s", "10s"}},
		{"быстрая", 20 * time.Second, 0, nil},
		{"неизвестна", 0, 0, nil},
	} {
		model, srv := newFakeModel(t, fakeOK(fakeMessage("end_turn", "", fakeText("ок"))))
		req := testRequest(t, srv)
		req.SystemAppend, req.CheckDuration = "append-xyz", tc.check
		ex := New(Options{TerminalTimeout: tc.limit})
		if _, err := ex.Run(context.Background(), req); err != nil {
			t.Fatal(err)
		}
		system, _ := model.reqs[0]["system"].(string)
		if !strings.Contains(system, "append-xyz") || strings.Contains(system, "whole check") != (tc.want != nil) {
			t.Errorf("%s: промпт %q", tc.name, system)
		}
		for _, w := range tc.want {
			if !strings.Contains(system, w) {
				t.Errorf("%s: нет %q в %q", tc.name, w, system)
			}
		}
	}
}

// Сценарий «Оборванная проверка кандидата»: команда не запрещена, срок прежний.
func TestLongCheckStillRuns(t *testing.T) {
	_, srv := newFakeModel(t, queueCommand("sleep 20"), fakeOK(fakeMessage("end_turn", "", fakeText("ок"))))
	req := testRequest(t, srv)
	req.Toolchain = &toolchain.Toolchain{Name: "custom", Commands: []string{"sleep"}}
	req.CheckDuration = time.Minute
	res, err := New(Options{TerminalTimeout: 300 * time.Millisecond}).Run(context.Background(), req)
	if err != nil || !strings.Contains(string(res.RawOutput), "timed out after 300ms") {
		t.Fatalf("%v: %s", err, res.RawOutput)
	}
}
