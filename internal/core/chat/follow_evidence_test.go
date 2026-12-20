package chat

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/run"
	"github.com/openfibe/openfibe/internal/core/swarm"
)

func TestFollowRecoveryEvidence(t *testing.T) {
	root := t.TempDir()
	r := history.Run{TaskID: "r1", Base: "base", RunDir: filepath.Join(root, ".fibe", "runs", "r1")}
	if err := os.MkdirAll(r.RunDir, 0700); err != nil {
		t.Fatal(err)
	}
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(r.RunDir, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	report := run.RunReport{TaskID: r.TaskID, BaseSHA: r.Base, Status: run.StatusNeedsHuman, ArtifactSHA256: map[string]string{}}
	for i, body := range []string{"original", "diff --git a/file b/file\n+valid-solution", "diff --git a/.env.local b/.env.local\n+never-send-this"} {
		name := fmt.Sprintf("c%d.patch", i+1)
		report.Candidates = append(report.Candidates, swarm.CandidateResult{Index: i + 1})
		report.ArtifactSHA256[name] = fmt.Sprintf("%x", sha256.Sum256([]byte(body)))
		write(name, body)
	}
	write("report.json", string(mustJSON(report)))
	write("c1.patch", "tampered-content")
	report.Candidates[1].GateOutput = "file.go:12: failure\npassword=private-value"
	var data recoveryData
	if err := json.Unmarshal([]byte(encodeGate(&report, 5)), &data); err != nil {
		t.Fatal(err)
	}
	write("c2.gate.log", "tampered-log")
	text := recoveryEvidence(t.Context(), root, r, data)
	if !strings.Contains(text, "does not match") || !strings.Contains(text, "valid-solution") || !strings.Contains(text, "file.go:12") {
		t.Fatal(text)
	}
	for _, bad := range []string{"tampered-log", "private-value", "tampered-content", "never-send-this"} {
		if strings.Contains(text, bad) {
			t.Fatal(text)
		}
	}
	r.RunDir = t.TempDir()
	if strings.Contains(recoveryEvidence(t.Context(), root, r, data), "valid-solution") {
		t.Fatal("accepted a different run path")
	}
}
