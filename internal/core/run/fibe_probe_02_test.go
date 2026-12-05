package run_test

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// Зонд: в select.go не осталось сравнения ошибок записи значением.
func TestProbeSelectNoRetComparison(t *testing.T) {
	b, err := os.ReadFile("select.go")
	if err != nil {
		t.Fatal(err)
	}
	var code []string
	for _, l := range strings.Split(string(b), "\n") {
		if i := strings.Index(l, "//"); i >= 0 {
			l = l[:i]
		}
		code = append(code, l)
	}
	src := strings.Join(code, "\n")
	if re := regexp.MustCompile(`\bret\s*!=\s*\w+`); re.MatchString(src) {
		t.Fatalf("сравнение ret != … должно быть заменено на errors.Is: %q", re.FindString(src))
	}
	if !strings.Contains(src, "errors.Is(ret, ErrSaveArtifacts)") {
		t.Fatal("ожидали errors.Is(ret, ErrSaveArtifacts)")
	}
}
