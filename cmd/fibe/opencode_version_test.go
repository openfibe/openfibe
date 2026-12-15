package main

import (
	"bytes"
	"io"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/native"
)

// «Передача версии»: имя клиента строится из той же версии, что и fibe version.
func TestOCGoVersionShared(t *testing.T) {
	var out bytes.Buffer
	if code := cmdVersion(nil, &out, io.Discard); code != 0 {
		t.Fatalf("код %d", code)
	}
	v := buildVersion()
	if v == "" || !strings.Contains(out.String(), v) {
		t.Fatalf("версия вывода %q, buildVersion() %q", out.String(), v)
	}
	want := "openfibe/dev"
	if v != "(devel)" {
		want = "openfibe/" + strings.TrimPrefix(v, "v")
	}
	if ua := native.UserAgent(v); ua != want {
		t.Fatalf("UserAgent(%q) = %q, ожидалось %q", v, ua, want)
	}
}
