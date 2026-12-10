package gitx_test

import (
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/gitx"
)

// Зонд: TextPatch убирает тело двоичного патча до следующего diff --git.
func TestProbeTextPatchOmitsBinaryBody(t *testing.T) {
	patch := "diff --git a/x.bin b/x.bin\nindex 111..222 100644\nGIT binary patch\nliteral 3\nzcmeAS\n\nliteral 0\nHcmV?d00001\n\ndiff --git a/y.go b/y.go\n--- a/y.go\n+++ b/y.go\n@@ -1 +1 @@\n-a\n+b\n"
	got := gitx.TextPatch(patch)
	for _, bad := range []string{"literal 3", "zcmeAS", "HcmV?d00001"} {
		if strings.Contains(got, bad) {
			t.Errorf("тело двоичного патча осталось (%q):\n%s", bad, got)
		}
	}
	for _, want := range []string{"GIT binary patch", "(binary content omitted)", "diff --git a/y.go b/y.go", "+b\n", "diff --git a/x.bin b/x.bin"} {
		if !strings.Contains(got, want) {
			t.Errorf("нет %q:\n%s", want, got)
		}
	}
	if strings.Count(got, "(binary content omitted)") != 1 {
		t.Errorf("заглушка должна быть одна:\n%s", got)
	}
}

// Зонд: двоичный блок в конце патча; строки, лишь содержащие признак, не считаются им.
func TestProbeTextPatchEdges(t *testing.T) {
	plain := "diff --git a/a b/a\n+GIT binary patch\n+ GIT binary patch x\n+payload\n"
	if got := gitx.TextPatch(plain); got != plain {
		t.Errorf("патч без признака изменён:\n%s", got)
	}
	if got := gitx.TextPatch(""); got != "" {
		t.Errorf("пустой патч: %q", got)
	}
	tail := "diff --git a/b b/b\nGIT binary patch\nliteral 2\nabcd\n"
	got := gitx.TextPatch(tail)
	if strings.Contains(got, "literal 2") || strings.Contains(got, "abcd") || !strings.Contains(got, "(binary content omitted)") {
		t.Errorf("двоичный хвост: %q", got)
	}
	two := "diff --git a/1 b/1\nGIT binary patch\nliteral 1\nA\n\ndiff --git a/2 b/2\nGIT binary patch\nliteral 1\nB\n"
	got = gitx.TextPatch(two)
	if strings.Count(got, "(binary content omitted)") != 2 || strings.Contains(got, "literal") {
		t.Errorf("два двоичных блока: %q", got)
	}
}
