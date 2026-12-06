package selector

import "testing"

// [setup failed] — ошибка сборки, как и «build failed»; обычный провал теста — нет.
func TestFibeProbe05IsBuildFailureSetupFailed(t *testing.T) {
	cases := []struct {
		out  string
		want bool
	}{
		{"FAIL\texample.com/demo [setup failed]\n", true},
		{"FAIL example.com/demo [build failed]\n", true},
		{"--- FAIL: TestX (0.00s)\nFAIL\texample.com/demo\t0.01s\n", false},
		{"", false},
	}
	for _, c := range cases {
		if got := isBuildFailure(c.out); got != c.want {
			t.Errorf("isBuildFailure(%q) = %v, want %v", c.out, got, c.want)
		}
	}
}
