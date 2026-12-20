package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/openfibe/openfibe/internal/core/workspace"
)

func TestRefusalOf(t *testing.T) {
	ref, err := refusalOf(fmt.Errorf("wrap: %w", &workspace.Refusal{
		Kind: workspace.RefusalBranchInOtherWorktr, Path: "/x", Missing: true, Err: errors.New("cause"),
	}))
	if err != nil || ref == nil {
		t.Fatalf("refusalOf = %+v, %v", ref, err)
	}
	if ref.Kind != "branch_in_other_worktree" || ref.Path != "/x" || !ref.Missing {
		t.Errorf("refusal = %+v", ref)
	}
	other := errors.New("boom")
	if ref, err := refusalOf(other); ref != nil || !errors.Is(err, other) {
		t.Errorf("plain error: %+v, %v", ref, err)
	}
	if ref, err := refusalOf(nil); ref != nil || err != nil {
		t.Errorf("nil: %+v, %v", ref, err)
	}
}

func TestRevealCommand(t *testing.T) {
	name, args := RevealCommand("darwin", "/a b")
	if name != "open" || !slices.Equal(args, []string{"--", "/a b"}) {
		t.Errorf("darwin: %s %q", name, args)
	}
	if name, _ := RevealCommand("linux", "/a"); name != "xdg-open" {
		t.Errorf("linux: %s", name)
	}
}

func TestWorkspaceAPINotReady(t *testing.T) {
	a, _ := NewWorkspaceAPI()
	if _, err := a.Overview(context.Background(), "/x"); err == nil {
		t.Error("overview without service must fail")
	}
}
