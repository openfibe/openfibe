package bench_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/bench"
)

func TestProbe06ReadResultEnglishErrors(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "none.json")
	_, err := bench.ReadResult(missing)
	if err == nil || !strings.HasPrefix(err.Error(), "read result "+missing+": ") {
		t.Fatalf("read: %v", err)
	}
	bad := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(bad, []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = bench.ReadResult(bad)
	if err == nil || !strings.HasPrefix(err.Error(), "parse result "+bad+": ") {
		t.Fatalf("parse: %v", err)
	}
}

func TestProbe06WriteResultEnglishErrors(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "f")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	// родитель — обычный файл: создание каталога невозможно
	err := bench.WriteResult(filepath.Join(file, "sub", "r.json"), &bench.Result{})
	if err == nil || !strings.HasPrefix(err.Error(), "create directory "+filepath.Join(file, "sub")+": ") {
		t.Fatalf("mkdir: %v", err)
	}
}
