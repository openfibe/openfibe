package main

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// Зонд: в main.go подсказка выводится только через writeSelectHint(os.Stderr, rep, err).
func TestProbeMainUsesWriteSelectHint(t *testing.T) {
	b, err := os.ReadFile("main.go")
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
	if n := strings.Count(src, "writeSelectHint(os.Stderr, rep, err)"); n != 2 {
		t.Fatalf("ожидали 2 вызова writeSelectHint(os.Stderr, rep, err), получили %d", n)
	}
	calls := regexp.MustCompile(`\bselectHint\(`).FindAllStringIndex(src, -1)
	if len(calls) != 2 {
		t.Fatalf("selectHint( должна встречаться дважды (объявление и вызов в writeSelectHint), получили %d", len(calls))
	}
}
