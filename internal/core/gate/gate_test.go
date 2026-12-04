package gate

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestManifestDetectsTamperAndAllowsNewTests(t *testing.T) {
	dir := t.TempDir()
	testFile := filepath.Join(dir, "foo_test.go")
	dataFile := filepath.Join(dir, "testdata", "input.json")
	if err := os.MkdirAll(filepath.Dir(dataFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(testFile, []byte("package p\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dataFile, []byte(`{"ok":true}`), 0o644); err != nil {
		t.Fatal(err)
	}

	m, err := BuildManifest(dir, nil)
	if err != nil {
		t.Fatalf("BuildManifest: %v", err)
	}
	if len(m.Hashes) != 2 {
		t.Fatalf("ожидали 2 замороженных файла, получили %d", len(m.Hashes))
	}

	// Новый вспомогательный тест кандидата допускается.
	if err := os.WriteFile(filepath.Join(dir, "helper_test.go"), []byte("package p\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tampered, err := VerifyManifest(dir, m)
	if err != nil || len(tampered) != 0 {
		t.Fatalf("новый тест не должен давать DQ_TEST_TAMPERED: tampered=%v err=%v", tampered, err)
	}

	// Правка существующего теста и удаление testdata -> оба ловятся.
	if err := os.WriteFile(testFile, []byte("package p // hacked\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(dataFile); err != nil {
		t.Fatal(err)
	}
	tampered, err = VerifyManifest(dir, m)
	if err != nil {
		t.Fatalf("VerifyManifest: %v", err)
	}
	if len(tampered) != 2 {
		t.Fatalf("ожидали 2 нарушенных файла, получили %v", tampered)
	}
}

func TestPreflightRedGreenAndRegression(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()

	// В режиме red_green зелёная база должна отвергаться.
	if _, err := Preflight(ctx, dir, ModeRedGreen, "exit 0", 5*time.Second); err == nil {
		t.Fatalf("ожидали отказ Preflight, когда база уже зелёная в red_green")
	}
	// Красная база в red_green -> успех.
	if res, err := Preflight(ctx, dir, ModeRedGreen, "exit 1", 5*time.Second); err != nil || res.Passed {
		t.Fatalf("красная база должна проходить Preflight в red_green: res=%+v err=%v", res, err)
	}
	// В режиме regression зелёная база -> успех, красная -> ошибка.
	if res, err := Preflight(ctx, dir, ModeRegression, "exit 0", 5*time.Second); err != nil || !res.Passed {
		t.Fatalf("зелёная база должна проходить Preflight в regression: res=%+v err=%v", res, err)
	}
	if _, err := Preflight(ctx, dir, ModeRegression, "exit 1", 5*time.Second); err == nil {
		t.Fatalf("красная база должна отвергаться в regression")
	}
}

func TestRunTimeoutKillsProcessGroup(t *testing.T) {
	dir := t.TempDir()
	res, err := Run(context.Background(), dir, "sleep 10", 150*time.Millisecond)
	if err != nil {
		t.Fatalf("таймаут не должен возвращать системную ошибку: %v", err)
	}
	if !res.TimedOut || res.Passed {
		t.Fatalf("ожидали TimedOut=true и Passed=false, получили %+v", res)
	}
}
