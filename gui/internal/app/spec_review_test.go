package app

import (
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/chat"
)

func TestSpecReviewBinding(t *testing.T) {
	ctx := t.Context()
	core := relOpen(t, "http://127.0.0.1:1")
	api := &ChatAPI{svc: core.Chat}
	x, err := api.Create(ctx, relGitRepo(t))
	if err != nil {
		t.Fatal(err)
	}
	_, err = api.PreviewSpec(ctx, x.ID, chat.SpecSelection{Change: "demo", Branch: "main", Authors: []string{"human"}})
	if err == nil || !strings.Contains(err.Error(), "spec_review") {
		t.Fatal(err)
	}
	v, err := api.SpecStatus(ctx, x.ID)
	if err != nil || v.Change != "demo" || v.Branch != "main" || len(v.Authors) != 1 || v.Spent != 0 {
		t.Fatal(v, err)
	}
	if api.ReviewSpec(ctx, x.ID, "invalid") == nil {
		t.Fatal("invalid consent")
	}
	if _, err = api.CommitPlan(ctx, x.ID, "stale"); err == nil {
		t.Fatal("stale commit")
	}
	if err = api.CancelSpec(ctx, x.ID, v.Revision); err != nil {
		t.Fatal(err)
	}
	if _, err = api.MergeArchive(ctx, x.ID, ""); err == nil {
		t.Fatal("missing archive proof")
	}
}
