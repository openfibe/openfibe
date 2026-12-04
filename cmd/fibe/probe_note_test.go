package main

import (
	"io"
	"os"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/run"
	"github.com/openfibe/openfibe/internal/core/selector"
)

// captureSummary перехватывает stdout на время вызова fn.
func captureSummary(t *testing.T, fn func()) string {
	t.Helper()
	orig := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	done := make(chan string, 1)
	go func() {
		data, _ := io.ReadAll(r)
		done <- string(data)
	}()
	func() {
		defer func() {
			os.Stdout = orig
			_ = w.Close()
		}()
		fn()
	}()
	out := <-done
	_ = r.Close()
	return out
}

func tamperLines(out string) []string {
	var lines []string
	for _, l := range strings.Split(out, "\n") {
		if strings.Contains(l, "проигнорированы") {
			lines = append(lines, l)
		}
	}
	return lines
}

// Нет проигнорированных изменений либо зонды не запускались — строки нет.
func TestProbeTamperNoteEmpty(t *testing.T) {
	cases := map[string]*run.RunReport{
		"nil-отчёт":             nil,
		"зонды не запускались":  {TaskID: "x", Status: run.StatusReadyForReview},
		"матрица без нарушений": {TaskID: "x", Probes: &selector.ProbeMatrix{FileNames: []string{"fibe_probe_02_test.go"}}},
		"пустой список":         {TaskID: "x", Probes: &selector.ProbeMatrix{TamperedFiles: []string{}}},
	}
	for name, rep := range cases {
		if got := probeTamperNote(rep); got != "" {
			t.Fatalf("%s: ожидали пустую строку, получили %q", name, got)
		}
	}
}

// Есть проигнорированные изменения — одна строка со словом «проигнорированы» и всеми путями.
func TestProbeTamperNoteListsAllPaths(t *testing.T) {
	rep := &run.RunReport{TaskID: "x", Probes: &selector.ProbeMatrix{
		TamperedFiles: []string{"a/fibe_probe_01_test.go", "b/util.go"},
	}}
	got := probeTamperNote(rep)
	for _, want := range []string{"проигнорированы", "a/fibe_probe_01_test.go", "b/util.go"} {
		if !strings.Contains(got, want) {
			t.Fatalf("строка %q должна содержать %q", got, want)
		}
	}
	if strings.Contains(got, "\n") {
		t.Fatalf("probeTamperNote возвращает одну строку без перевода строки: %q", got)
	}
}

// Сводка fibe run печатает строку ровно один раз и только при наличии нарушений.
func TestPrintRunSummaryShowsTamperNoteOnce(t *testing.T) {
	tampered := &run.RunReport{TaskID: "x", Status: run.StatusReadyForReview, Probes: &selector.ProbeMatrix{
		FileNames:     []string{"fibe_probe_02_test.go"},
		TamperedFiles: []string{"a/fibe_probe_01_test.go", "b/util.go"},
	}}
	lines := tamperLines(captureSummary(t, func() { printRunSummary(tampered) }))
	if len(lines) != 1 {
		t.Fatalf("ожидали ровно одну строку со словом «проигнорированы», получили %d: %q", len(lines), lines)
	}
	for _, want := range []string{"a/fibe_probe_01_test.go", "b/util.go"} {
		if !strings.Contains(lines[0], want) {
			t.Fatalf("строка сводки %q должна содержать %q", lines[0], want)
		}
	}

	for name, rep := range map[string]*run.RunReport{
		"зонды не запускались": {TaskID: "x", Status: run.StatusReadyForReview},
		"нарушений нет":        {TaskID: "x", Status: run.StatusReadyForReview, Probes: &selector.ProbeMatrix{FileNames: []string{"fibe_probe_02_test.go"}}},
	} {
		if lines := tamperLines(captureSummary(t, func() { printRunSummary(rep) })); len(lines) != 0 {
			t.Fatalf("%s: сводка не должна содержать строки со словом «проигнорированы», получили %q", name, lines)
		}
	}
}
