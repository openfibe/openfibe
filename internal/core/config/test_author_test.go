package config

import (
	"slices"
	"strings"
	"testing"
)

func TestTestAuthorMode(t *testing.T) {
	for _, tc := range []struct {
		mode, name string
		ok         bool
	}{{"balanced", "gpt", true}, {"quality", "gpt", true}, {"cheap", "gpt", false}, {"balanced", "stand", false}, {"quality", "api-judge", false}, {"quality", "missing", false}} {
		cfg, err := jpLoad(t, "  "+tc.mode+":\n    paid: gpt\n    test_author: "+tc.name+"\n")
		if !tc.ok {
			if err == nil || !strings.Contains(err.Error(), "test_author") {
				t.Errorf("%v: %v", tc, err)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		m, err := cfg.Mode(tc.mode)
		if err != nil || m.TestAuthor != tc.name || m.Paid != tc.name || !slices.Contains(cfg.Uses(tc.name), "modes."+tc.mode+".test_author") {
			t.Fatal(m, err)
		}
	}
}
