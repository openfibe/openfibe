package config

import (
	"strings"
	"testing"
)

func TestReviewLimit(t *testing.T) {
	example := func(v string) string {
		return strings.Replace(appStagesValidExample, "reviewers:", "max_calls: "+v+"\n          reviewers:", 1)
	}
	for _, x := range []string{"0", "1", "-1", "3.5"} {
		appStagesExpectError(t, example(x), "max_calls")
	}
	for data, want := range map[string]int{appStagesValidExample: 4, example("5"): 5} {
		if got := appStagesLoad(t, data).StageProfiles["mr"].Stages[1].Review.CallLimit(); got != want {
			t.Fatal(got)
		}
	}
}
