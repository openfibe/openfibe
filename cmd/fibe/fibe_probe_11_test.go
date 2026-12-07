package main

import (
	"flag"
	"io"
	"strings"
	"testing"
)

func probe11FS() (*flag.FlagSet, *string, *bool) {
	fs := flag.NewFlagSet("select", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	id := fs.String("id", "", "")
	js := fs.Bool("json", false, "")
	fs.String("repo", "", "")
	return fs, id, js
}

func TestProbeParseSelectArgsPositionalAndFlags(t *testing.T) {
	fs, _, js := probe11FS()
	got, err := parseSelectArgs(fs, []string{"demo", "--json"})
	if err != nil || got != "demo" || !*js {
		t.Fatalf("got %q err=%v json=%v", got, err, *js)
	}
	fs, _, _ = probe11FS()
	got, err = parseSelectArgs(fs, []string{"--json", "demo", "--repo", "x"})
	if err != nil || got != "demo" {
		t.Fatalf("got %q err=%v", got, err)
	}
	fs, _, _ = probe11FS()
	got, err = parseSelectArgs(fs, []string{"--id", "abc"})
	if err != nil || got != "abc" {
		t.Fatalf("got %q err=%v", got, err)
	}
}

func TestProbeParseSelectArgsErrors(t *testing.T) {
	for _, args := range [][]string{
		{"--id", "a", "b"},
		{"a", "b"},
		{"a", "--json", "b", "c"},
		{"a", "--bogus"},
	} {
		fs, _, _ := probe11FS()
		_, err := parseSelectArgs(fs, args)
		if err == nil {
			t.Fatalf("%v: ожидали ошибку", args)
		}
	}
	fs, _, _ := probe11FS()
	_, err := parseSelectArgs(fs, []string{"a", "b", "c"})
	if err == nil || !strings.Contains(err.Error(), "лишние аргументы") || !strings.Contains(err.Error(), "b") {
		t.Fatalf("ошибка: %v", err)
	}
}

func TestProbeParseSelectArgsNoID(t *testing.T) {
	fs, _, _ := probe11FS()
	got, err := parseSelectArgs(fs, []string{"--id", ""})
	if err == nil && got != "" {
		t.Fatalf("пустой --id — незаданный, получили %q", got)
	}
	fs, _, _ = probe11FS()
	got, err = parseSelectArgs(fs, nil)
	if err == nil && got != "" {
		t.Fatalf("получили %q", got)
	}
}
