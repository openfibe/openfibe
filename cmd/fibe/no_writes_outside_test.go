package main

import (
	"path/filepath"
	"testing"
)

// Замороженный тест change'а no-writes-outside, сценарий «Полный список»:
// GIT_REFERENCE_BACKEND (git 2.54) в --local-env-vars не входит.
func TestHookGitEnvDropsReferenceBackend(t *testing.T) {
	repo := geRepo(t)
	dump := filepath.Join(t.TempDir(), "env")
	// Формат по умолчанию без адреса: git fibe с ним работает и до правки.
	geDoctor(t, repo, "env > '"+dump+"'", []string{"GIT_REFERENCE_BACKEND=files"})
	if v, ok := geEnv(t, dump)["GIT_REFERENCE_BACKEND"]; ok {
		t.Errorf("гейт получил GIT_REFERENCE_BACKEND=%s", v)
	}
}
