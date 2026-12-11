package bench_test

import (
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/bench"
)

// Зонд: промпт бенча — английский шаблон дословно; русская формулировка задачи не переводится.
func TestProbe11PromptEnglishTemplate(t *testing.T) {
	task := bench.Task{Msg: "починить Add\n\nCo-Authored-By: x", Pkgs: []string{"./a", "./b"}, Failing: []string{"TestA", "TestB"}}
	got := bench.Prompt(task)
	for _, w := range []string{
		"A task in a Go repository: fix the code so that the tests pass.\n\nTask description:\nпочинить Add\n",
		"Currently failing: TestA, TestB\nPackages: ./a ./b\nCheck (must turn green): " + bench.GateCmd(task) + "\n\nRules:\n",
		"- do not change existing *_test.go files or testdata: editing them counts as a failure;\n",
		"- do not commit and do not switch branches;\n",
		"- finish when the check is green, and say in two lines what you changed.\n",
	} {
		if !strings.Contains(got, w) {
			t.Errorf("prompt lacks %q\n%s", w, got)
		}
	}
	if strings.Contains(got, "Co-Authored-By") {
		t.Errorf("trailer kept")
	}
	build := bench.Prompt(bench.Task{Msg: "m", Red: "build", Pkgs: []string{"./a"}})
	if !strings.Contains(build, "Currently failing: the package does not build: the tests refer to something the code does not have yet\n") {
		t.Errorf("build note: %s", build)
	}
}
