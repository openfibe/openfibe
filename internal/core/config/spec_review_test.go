package config

import "testing"

func TestSpecReviewSettings(t *testing.T) {
	s, e := parseApp("app.yaml", []byte("{}"))
	if e != nil || s.SpecReview != nil {
		t.Fatal(s, e)
	}
	data := []byte("spec_review: {reviewers: [a, b]}")
	s, e = parseApp("app.yaml", data)
	if e != nil || s.SpecReview == nil || s.SpecReview.CallLimit() != 4 || checkAppOnlyKeys(data) == nil {
		t.Fatal(s, e)
	}
	for _, bad := range []string{"reviewers: [a, a]", "reviewers: [a]", "reviewers: [a,b], max_calls: 0", "reviewers: [a,b], max_calls: 1"} {
		if _, e := parseApp("app.yaml", []byte("spec_review: {"+bad+"}")); e == nil {
			t.Fatal(bad)
		}
	}
}
