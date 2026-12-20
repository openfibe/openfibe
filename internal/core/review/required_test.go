package review_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/review"
)

type requiredStub func(context.Context, executor.ExecRequest) (executor.ExecResult, error)

func (f requiredStub) Run(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
	return f(ctx, req)
}

func TestRequiredReport(t *testing.T) {
	in := review.RequiredInput{Profile: config.Profile{Family: "A", Model: "m", Lane: config.LanePaid}, AuthorFamilies: []string{"x", "y"}, Base: "base", SHA: "sha", Patch: "diff-data"}
	const good = `{"model":"m","sha":"sha","verdict":"approve","findings":[]}`
	for _, tc := range []struct {
		raw, state string
		err        error
	}{
		{strings.Replace(good, "[]", `[{"severity":"Minor","text":"note","file":"a"}]`, 1), "failed", nil},
		{good, "passed", nil}, {good + "{}", "failed", nil}, {"{}", "failed", nil},
		{strings.Replace(good, `"m"`, `"x"`, 1), "failed", nil},
		{strings.Replace(good, `:"sha"`, `:"old"`, 1), "failed", nil},
		{"", "timeout", context.DeadlineExceeded}, {"", "cancelled", context.Canceled}, {"", "failed", errors.New("network")}, {"", "blocked", errors.New("quota exceeded")}, {"", "blocked", errors.New("403 forbidden")},
		{"Critical", "failed", nil}, {"Important", "failed", nil}, {"Minor", "passed", nil}, {"unknown", "failed", nil},
	} {
		raw := tc.raw
		if tc.err == nil && !strings.HasPrefix(raw, "{") {
			raw = strings.Replace(good, "[]", `[{"severity":"`+raw+`","file":"a","line":1,"text":"problem"}]`, 1)
		}
		stub := requiredStub(func(_ context.Context, r executor.ExecRequest) (executor.ExecResult, error) {
			if !strings.Contains(r.Prompt, "diff-data") || strings.Contains(r.Prompt, "no veto") || r.Mode != executor.ModeReadOnly || r.JSONSchema == "" {
				t.Fatal(r)
			}
			return executor.ExecResult{ResponseModel: r.Profile.Model, StructuredOutput: []byte(raw), InputTokens: 5, OutputTokens: 2}, tc.err
		})
		got := review.RunRequired(t.Context(), stub, in)
		if got.State != tc.state || got.InputTokens != 5 || got.OutputTokens != 2 {
			t.Fatal(tc, got)
		}
	}
	in.AuthorFamilies = append(in.AuthorFamilies, "a")
	if got := review.RunRequired(t.Context(), nil, in); got.State != "blocked" {
		t.Fatal(got)
	}
}

func TestRequiredModelEvidence(t *testing.T) {
	in := review.RequiredInput{Profile: config.Profile{Family: "one", Model: "m", Lane: config.LanePaid}, SHA: "sha"}
	for _, model := range []string{"", "another"} {
		stub := requiredStub(func(_ context.Context, r executor.ExecRequest) (executor.ExecResult, error) {
			return executor.ExecResult{ResponseModel: model, StructuredOutput: []byte(`{"model":"m","sha":"sha","verdict":"approve","findings":[]}`)}, nil
		})
		if v := review.RunRequired(t.Context(), stub, in); v.State != "blocked" {
			t.Fatal(v)
		}
	}
}
