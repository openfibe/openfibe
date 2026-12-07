package selector

import "testing"

// Граничные случаи итоговой строки провала сборки.
func TestProbeIsBuildFailureEdges(t *testing.T) {
	cases := []struct {
		name string
		out  string
		want bool
	}{
		{"без перевода строки в конце", "FAIL\texample.com/x [build failed]", true},
		{"CRLF", "FAIL\texample.com/x [setup failed]\r\n", true},
		{"хвостовые пробелы", "FAIL\texample.com/x [build failed]  \n", true},
		{"с отступом — не итоговая строка", "  FAIL\texample.com/x [build failed]\n", false},
		{"внутри строки лога", "    log: FAIL example.com/x [build failed]\n", false},
		{"нет пакета", "FAIL [build failed]\n", false},
		{"лишний текст после", "FAIL\texample.com/x [build failed] extra\n", false},
		{"другая причина", "FAIL\texample.com/x [timeout]\n", false},
		{"просто слова", "build failed\n", false},
		{"пусто", "", false},
		{"после обычного провала", "--- FAIL: T\nFAIL\nFAIL\texample.com/x\t0.1s\nFAIL\texample.com/y [build failed]\n", true},
	}
	for _, c := range cases {
		if got := isBuildFailure(c.out); got != c.want {
			t.Errorf("%s: isBuildFailure(%q) = %v, want %v", c.name, c.out, got, c.want)
		}
	}
}
