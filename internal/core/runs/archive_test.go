package runs_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/openfibe/openfibe/internal/core/runs"
)

func TestArchiveManifest(t *testing.T) {
	f := newFixture(t)
	ids := map[string]bool{"ok": true, "interrupted": true, "failed": true}
	f.write("ok", "report.json", `{"task_id":"ok","artifact_sha256":{"c1.patch":"`+sum("test")+`"}}`)
	f.write("ok", "c1.patch", "test")
	f.write("interrupted", "c1.gate.log", "log")
	f.write("failed", "reason", "failure")
	dst := t.TempDir()
	hash, err := runs.ArchiveManifest(t.Context(), f.root, ids, dst)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := runs.ArchiveManifest(t.Context(), dst, ids, ""); err != nil || got != hash {
		t.Fatal(got, err)
	}
	if _, err = runs.ArchiveManifest(t.Context(), f.root, ids, dst); err == nil {
		t.Fatal("overwrote archive")
	}
	f.write("ok", "c1.patch", "changed")
	if _, err = runs.ArchiveManifest(t.Context(), f.root, ids, ""); err == nil {
		t.Fatal("checksum")
	}
	f.write("ok", "c1.patch", "test")
	if err = os.Symlink(t.TempDir(), filepath.Join(f.dir("failed"), "link")); err != nil {
		t.Fatal(err)
	}
	if _, err = runs.ArchiveManifest(t.Context(), f.root, ids, ""); err == nil {
		t.Fatal("link")
	}
}
