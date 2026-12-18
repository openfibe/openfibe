// Пакет tooldiag — диагностика отмен инструментов (diagnose-tool-context-cancellation):
// типизированные события хронологии вызова и локальный JSONL-журнал. Эти тесты
// фиксируют контракт: включение через OPENFIBE_TOOL_DIAGNOSTICS=1, безопасные поля,
// права 0600, ограниченная ротация и ограниченная неблокирующая очередь.
package tooldiag

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// repoRoot — корень рабочей копии: вверх от каталога теста до go.mod.
func repoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		up := filepath.Dir(dir)
		if up == dir {
			t.Fatal("go.mod not found above the test")
		}
		dir = up
	}
}

// Включение только при OPENFIBE_TOOL_DIAGNOSTICS=1: прочее — выключено.
func TestToolDiagnosticsGate(t *testing.T) {
	for _, set := range []string{"", "0", "true", "2", "yes"} {
		t.Setenv(EnvGate, set)
		if Enabled() {
			t.Errorf("OPENFIBE_TOOL_DIAGNOSTICS=%q: диагностика включена, нужно только =1", set)
		}
	}
	t.Setenv(EnvGate, "1")
	if !Enabled() {
		t.Error("OPENFIBE_TOOL_DIAGNOSTICS=1: диагностика не включилась")
	}
}

// SinkFor по настройке запуска: выключено — nil без ошибки; журнал недоступен —
// рабочий приёмник и ошибка, чтобы вызывающий предупредил пользователя и продолжил.
func TestToolDiagnosticsSinkFor(t *testing.T) {
	t.Setenv(EnvGate, "0")
	sink, err := SinkFor(t.TempDir())
	if sink != nil || err != nil {
		t.Fatalf("выключенный режим: sink %v, err %v", sink, err)
	}
	t.Setenv(EnvGate, "1")
	sink, err = SinkFor(t.TempDir())
	if err != nil || sink == nil {
		t.Fatalf("включённый режим: sink %v, err %v", sink, err)
	}
	sink.Emit(Event{At: time.Now().UTC(), Kind: KindNotice})
	if err := sink.(*Logger).Close(); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	blocker := filepath.Join(dir, "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	sink, err = SinkFor(blocker) // каталогом быть не может
	if err == nil {
		t.Fatal("недоступный журнал не назван ошибкой")
	}
	if sink == nil {
		t.Fatal("nil sink: предупреждение пользователю нечем отправить и нельзя продолжать")
	}
	sink.Emit(Event{At: time.Now().UTC(), Kind: KindNotice}) // не падает и не блокируется
}

// Журнал — JSONL вне рабочей копии, файл 0600, строки — только безопасные поля события.
func TestToolDiagnosticsLoggerPermissions(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "tool-diagnostics.jsonl")
	l, err := NewLogger(path)
	if err != nil {
		t.Fatal(err)
	}
	evs := []Event{
		{At: time.Now().UTC(), Turn: "turn-1", Call: "call-1", Tool: "read_file", Kind: KindCallStart},
		{At: time.Now().UTC(), Since: 3 * time.Millisecond, Turn: "turn-1", Call: "call-1", Tool: "read_file", Kind: KindCallEnd, Outcome: OutcomeOK},
	}
	for _, ev := range evs {
		l.Emit(ev)
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("права журнала %v, нужно 0600", st.Mode().Perm())
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != len(evs) {
		t.Fatalf("строк %d, нужно %d: %q", len(lines), len(evs), data)
	}
	for i, line := range lines {
		var got Event
		if err := json.Unmarshal([]byte(line), &got); err != nil {
			t.Fatalf("строка %d не JSON: %q", i, line)
		}
		if got.Kind != evs[i].Kind || got.Turn != evs[i].Turn || got.Call != evs[i].Call {
			t.Errorf("строка %d: %+v, нужно %+v", i, got, evs[i])
		}
	}
	// Журнал не оставляет лишних файлов в каталоге.
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("файлов в каталоге %d, нужно 1", len(entries))
	}
}

// Ротация ограничена: объём и число файлов журнала не растут без предела.
func TestToolDiagnosticsRotation(t *testing.T) {
	dir := t.TempDir()
	l, err := NewLogger(filepath.Join(dir, "tool.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	for range 30000 {
		l.Emit(Event{At: now, Turn: strings.Repeat("t", 40), Call: strings.Repeat("c", 40),
			Tool: strings.Repeat("x", 40), Kind: KindPhaseStart, Phase: PhaseSnapshot})
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var total int64
	for _, e := range entries {
		st, err := e.Info()
		if err != nil {
			t.Fatal(err)
		}
		if st.Mode().Perm() != 0o600 {
			t.Errorf("%s: права %v, нужно 0600", e.Name(), st.Mode().Perm())
		}
		total += st.Size()
	}
	if len(entries) > 4 || total > 4<<20 {
		t.Fatalf("журнал не ротирован: %d файлов, %d байт", len(entries), total)
	}
}

// Очередь ограничена и неблокирующая: пропуски допустимы, но должны быть учтены —
// либо строк меньше числа отправленных, либо есть отметка неполной хронологии.
func TestToolDiagnosticsQueueOverflowAccounted(t *testing.T) {
	dir := t.TempDir()
	l, err := NewLogger(filepath.Join(dir, "tool.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	const burst = 100000
	for range burst {
		l.Emit(Event{At: now, Kind: KindPhaseStart, Phase: PhaseExcludes})
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	lines, missed := 0, false
	for _, e := range entries {
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(string(data), "\n") {
			if strings.TrimSpace(line) == "" {
				continue
			}
			lines++
			var ev Event
			if json.Unmarshal([]byte(line), &ev) == nil && ev.Missed {
				missed = true
			}
		}
	}
	if lines == 0 || !missed {
		t.Fatalf("очередь не ограничена: записаны все %d событий, пропуски не учтены", burst)
	}
}

// Журнал по умолчанию — вне рабочей копии: в каталоге данных пользователя.
func TestToolDiagnosticsDefaultPathOutsideWorkingCopy(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	p := DefaultPath()
	if p == "" {
		t.Fatal("DefaultPath пуст")
	}
	if !strings.HasPrefix(p, home) {
		t.Fatalf("журнал %s не под каталогом данных %s", p, home)
	}
	if root := repoRoot(t); strings.HasPrefix(p, root) {
		t.Fatalf("журнал %s внутри рабочей копии %s", p, root)
	}
}

// ID вызова и хода: безопасный локальный идентификатор и передача до снимка через контекст.
func TestToolDiagnosticsCallContext(t *testing.T) {
	ctx := WithCall(context.Background(), "turn-7", "call-3")
	turn, call := CallOf(ctx)
	if turn != "turn-7" || call != "call-3" {
		t.Fatalf("CallOf: %q %q", turn, call)
	}
	if turn, call := CallOf(context.Background()); turn != "" || call != "" {
		t.Fatalf("пустой контекст: %q %q", turn, call)
	}
	seen := map[string]bool{}
	for range 100 {
		id := NewID()
		if id == "" || seen[id] {
			t.Fatalf("NewID: пустой или повторяющийся %q", id)
		}
		seen[id] = true
	}
}

func TestToolDiagnosticsWriteFailure(t *testing.T) {
	l, err := NewLogger(filepath.Join(t.TempDir(), "log"))
	if err != nil {
		t.Fatal(err)
	}
	if err := l.f.Close(); err != nil {
		t.Fatal(err)
	}
	l.Emit(Event{Kind: KindNotice})
	if l.Close() == nil || !l.Failed() {
		t.Fatal("ошибка записи не обнаружена")
	}
}
