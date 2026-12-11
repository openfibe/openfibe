package main

import (
	"bytes"
	"regexp"
	"runtime"
	"testing"
)

// release-binaries: команда версии.

func TestVersionLine(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := cmdVersion(nil, &out, &errOut); code != 0 {
		t.Fatalf("код %d, stderr: %s", code, errOut.String())
	}
	want := regexp.MustCompile(`^fibe \S+ ` + runtime.GOOS + `/` + runtime.GOARCH + ` ` + regexp.QuoteMeta(runtime.Version()) + `\n$`)
	if !want.MatchString(out.String()) || errOut.Len() != 0 {
		t.Fatalf("stdout %q, stderr %q", out.String(), errOut.String())
	}
}

func TestVersionExtraArgument(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := cmdVersion([]string{"x"}, &out, &errOut); code != 2 {
		t.Fatalf("код %d", code)
	}
	if out.Len() != 0 || errOut.Len() == 0 {
		t.Fatalf("stdout %q, stderr %q", out.String(), errOut.String())
	}
}
