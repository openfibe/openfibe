package run

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/openfibe/openfibe/internal/core/swarm"
)

// Ревью 8b38489: транскрипт агента (вывод инструментов, в том числе terminal)
// может содержать секреты рабочей копии — файл читает только владелец.
func TestRawTranscriptOwnerOnly(t *testing.T) {
	rep := &RunReport{RunDir: t.TempDir(), Candidates: []swarm.CandidateResult{{Index: 1, RawOutput: []byte(`{"messages":[]}`)}}}
	_ = saveArtifacts(rep)
	fi, err := os.Stat(filepath.Join(rep.RunDir, "c1.raw.json"))
	if err != nil {
		t.Fatalf("c1.raw.json: %v", err)
	}
	if perm := fi.Mode().Perm(); perm != 0o600 {
		t.Fatalf("права c1.raw.json %o, ожидались 600", perm)
	}
}

func TestRawTranscriptOwnerOnlyOnRerun(t *testing.T) {
	rep := &RunReport{RunDir: t.TempDir(), Candidates: []swarm.CandidateResult{{Index: 1, RawOutput: []byte(`{}`)}}}
	path := filepath.Join(rep.RunDir, "c1.raw.json")
	if err := os.WriteFile(path, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = saveArtifacts(rep)
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := fi.Mode().Perm(); perm != 0o600 {
		t.Fatalf("права c1.raw.json после повторного прогона %o, ожидались 600", perm)
	}
}
