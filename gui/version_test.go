package main

import (
	"bytes"
	"runtime"
	"testing"
)

// Сценарий «Проверка запуском» (release): приложение называет версию без окна.
func TestAppVersionPrintsLine(t *testing.T) {
	var out bytes.Buffer
	if !appVersion([]string{"--version"}, "v1.2.3", &out) {
		t.Fatal("--version was not handled")
	}
	want := "fibe-app v1.2.3 " + runtime.GOOS + "/" + runtime.GOARCH + " " + runtime.Version() + "\n"
	if out.String() != want {
		t.Fatalf("got %q, want %q", out.String(), want)
	}
}

func TestAppVersionDevelWithoutStamp(t *testing.T) {
	var out bytes.Buffer
	appVersion([]string{"--version"}, "", &out)
	want := "fibe-app (devel) " + runtime.GOOS + "/" + runtime.GOARCH + " " + runtime.Version() + "\n"
	if out.String() != want {
		t.Fatalf("got %q, want %q", out.String(), want)
	}
}

// Прочие аргументы (Finder на старых macOS передаёт -psn_…) окно не останавливают.
func TestAppVersionIgnoresOtherArgs(t *testing.T) {
	for _, args := range [][]string{nil, {"-psn_0_12345"}, {"--version", "x"}, {"version"}} {
		var out bytes.Buffer
		if appVersion(args, "v1.2.3", &out) {
			t.Fatalf("args %q: handled as --version", args)
		}
		if out.Len() != 0 {
			t.Fatalf("args %q: printed %q", args, out.String())
		}
	}
}
