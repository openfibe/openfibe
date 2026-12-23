package chat

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/chat/history"
)

func TestArchiveStrictDiagnostics(t *testing.T) {
	run := func(...string) ([]byte, error) {
		return []byte(`{"items":[{"id":"x","type":"spec","valid":false,"issues":[{"level":"WARNING","path":"requirements[1]","message":"long"}]}]}`), nil
	}
	before, err := strictIssues(run, "x", "spec", "### Requirement: One\n### Requirement: Two\n")
	if err != nil || len(before) != 1 {
		t.Fatal(before, err)
	}
	after, err := strictIssues(run, "x", "spec", "### Requirement: One\n### Requirement: Three\n")
	if err != nil || specHash(before) == specHash(after) {
		t.Fatal(after, err)
	}
	if _, err = strictIssues(run, "x", "spec", "### Requirement: One\n"); err == nil {
		t.Fatal("unknown requirement")
	}
}

func TestArchiveScopeAndIsolation(t *testing.T) {
	for _, mode := range []string{"success", "foreign", "document", "error", "warning"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			scope := archiveScope{From: "openspec/changes/demo/", To: "openspec/changes/archive/2026-01-01-demo/", Specs: []string{"openspec/specs/x/spec.md"}}
			write := func(name, body string) {
				t.Helper()
				p := filepath.Join(dir, name)
				if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(p, []byte(body), 0600); err != nil {
					t.Fatal(err)
				}
			}
			write(scope.From+"tasks.md", "- [x] done")
			run := func(args ...string) ([]byte, error) {
				if args[0] == "validate" {
					if mode == "warning" && args[1] == "x" {
						return []byte(`{"items":[{"id":"x","type":"spec","issues":[{"level":"WARNING","path":"requirements[0]","message":"new warning"}]}]}`), nil
					}
					return []byte(fmt.Sprintf(`{"items":[{"id":%q,"type":%q,"valid":true,"issues":[]}]}`, args[1], args[3])), nil
				}
				if mode == "error" {
					return nil, errors.New("CLI unavailable")
				}
				if err := os.MkdirAll(filepath.Join(dir, "openspec/changes/archive"), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(filepath.Join(dir, scope.From), filepath.Join(dir, scope.To)); err != nil {
					t.Fatal(err)
				}
				write(scope.Specs[0], "### Requirement: Added\n")
				if mode == "foreign" {
					write("extra", "bad")
				}
				if mode == "document" {
					write(scope.To+"tasks.md", "different")
				}
				return nil, nil
			}
			_, err := synchronizeArchive(dir, "demo", scope, run)
			if (err == nil) != (mode == "success") {
				t.Fatal(mode, err)
			}
		})
	}
}

// Включается явно при проверке установленного CLI, работает только в t.TempDir.
func TestInstalledOpenSpecArchive(t *testing.T) {
	bin, node := os.Getenv("OPENFIBE_TEST_OPENSPEC"), os.Getenv("OPENFIBE_TEST_NODE")
	if bin == "" {
		t.Skip("no CLI selected")
	}
	root := t.TempDir()
	dir := filepath.Join(root, "project")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	scope := archiveScope{From: "openspec/changes/demo/", To: "openspec/changes/archive/" + time.Now().Format("2006-01-02") + "-demo/", Specs: []string{"openspec/specs/demo/spec.md"}}
	for name, body := range map[string]string{"tasks.md": "- [x] 1.1 Complete task\n", "proposal.md": "## Why\nTesting a complete change.\n## What Changes\n- Add tests\n", "specs/demo/spec.md": "## Purpose\n\nThis specification documents how the example is validated during a migration.\n\n## ADDED Requirements\n\n### Requirement: Example\nThe system SHALL validate the example.\n\n#### Scenario: Completion\n- **WHEN** the example is complete\n- **THEN** validation succeeds\n"} {
		p := filepath.Join(dir, scope.From, name)
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	tr := history.Tree{Path: dir}
	cli, err := inspectCLI(t.Context(), tr, bin, node)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	after, err := synchronizeArchive(dir, "demo", scope, archiveRunner(ctx, tr, dir, cli))
	if err != nil || !strings.Contains(after[scope.Specs[0]].Body, "Example") {
		t.Fatal(err)
	}
}

func TestArchiveOwnerAndInstallation(t *testing.T) {
	dir, err := os.MkdirTemp("", "openfibe-archive-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	if err = os.WriteFile(filepath.Join(dir, ".owner"), []byte("one"), 0600); err != nil {
		t.Fatal(err)
	}
	if cleanArchiveTemp("two", dir) == nil {
		t.Fatal("wrong owner")
	}
	if err = cleanArchiveTemp("one", dir); err != nil {
		t.Fatal(err)
	}
	if err = cleanArchiveTemp("one", dir); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	tr := history.Tree{Path: root}
	bin := filepath.Join(t.TempDir(), "fibe-test")
	if err = os.WriteFile(bin, []byte("test"), 0700); err != nil {
		t.Fatal(err)
	}
	trust, err := inspectCLI(t.Context(), tr, bin, "")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(bin, []byte("changed"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err = archiveRunner(t.Context(), tr, root, trust)("validate"); err == nil || !strings.Contains(err.Error(), "confirm") {
		t.Fatal(err)
	}
	if _, err = inspectCLI(t.Context(), history.Tree{Path: filepath.Dir(bin)}, bin, ""); err == nil {
		t.Fatal("trusted project executable")
	}
}

func TestSpecReviewDecisions(t *testing.T) {
	for _, tc := range []struct{ state, verdict, want string }{
		{"passed", "approve", "approved"}, {"failed", "approve", "fix"}, {"failed", "concerns", "fix"}, {"failed", "incomplete", "incomplete"}, {"timeout", "", "incomplete"},
	} {
		v := history.SpecReview{Attempts: []history.SpecAttempt{{Plan: "A", Calls: []history.SpecCall{
			{State: "passed", Verdict: "approve", Findings: []byte(`[{"severity":"Minor"}]`)},
			{State: tc.state, Verdict: tc.verdict, Findings: []byte(`[]`)},
		}}}}
		if tc.state == "failed" && tc.verdict == "approve" {
			v.Latest().Calls[1].Findings = []byte(`[{"severity":"Important","file":"api.go"}]`)
		}
		if err := decideSpec(&v, StageInputs{}); err != nil || v.State != tc.want {
			t.Fatal(tc, v, err)
		}
	}
}

func TestArchiveRejectsJSONExitFailure(t *testing.T) {
	dir := t.TempDir()
	pkg := t.TempDir()
	if e := os.Mkdir(filepath.Join(pkg, "bin"), 0700); e != nil {
		t.Fatal(e)
	}
	bin := filepath.Join(pkg, "bin", "openspec.js")
	if e := os.WriteFile(filepath.Join(pkg, "package.json"), []byte(`{"name":"@fission-ai/openspec","version":"test"}`), 0600); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(bin, []byte("#!/bin/sh\necho '{\"error\":\"failed to sync\"}'\nexit 1\n"), 0700); e != nil {
		t.Fatal(e)
	}
	tr := history.Tree{Path: dir}
	cli, e := inspectCLI(t.Context(), tr, bin, "/bin/sh")
	if e != nil {
		t.Fatal(e)
	}
	run := archiveRunner(t.Context(), tr, dir, cli)
	if _, e = run("archive", "demo", "--json"); e == nil || !strings.Contains(e.Error(), "failed to sync") {
		t.Fatal(e)
	}
	if _, e = run("validate", "demo", "--strict", "--json"); e != nil {
		t.Fatal(e)
	}
}

func TestArchiveTransitiveDependencies(t *testing.T) {
	// inspectCLI передаёт в проверку зависимостей канонический путь.
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	pkg := filepath.Join(root, "app")
	dir := filepath.Join(pkg, "dist", "cli")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	entry := filepath.Join(dir, "main.js")
	write := func(base, body string) {
		t.Helper()
		if err := os.MkdirAll(base, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(base, "package.json"), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(pkg, `{"name":"@fission-ai/openspec","version":"1","dependencies":{"a":"1"}}`)
	write(filepath.Join(pkg, "node_modules", "a"), `{"dependencies":{"b":"1"}}`)
	write(filepath.Join(root, "node_modules", "b"), `{}`)
	if _, _, err := npmInstallation(t.Context(), entry); err == nil {
		t.Fatal("external module accepted")
	}
	write(filepath.Join(pkg, "node_modules", "b"), `{}`)
	if base, _, err := npmInstallation(t.Context(), entry); err != nil || base != pkg {
		t.Fatal(base, err)
	}
}
