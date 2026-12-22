package app

import (
	"slices"
	"testing"
)

func TestEffortModeEdits(t *testing.T) {
	api, _, repo := setEnv(t)
	s := api.Load(repo)
	if !slices.Contains(s.Config.Efforts["opus"], "high") || len(s.Config.Efforts["stand"]) != 0 {
		t.Fatal(s.Config.Efforts)
	}
	if err := api.Save(repo, false, s.Config.Global.File.Version, edits(t, `[{"Key":["modes","quality","effort","judge"],"Value":"high"},{"Key":["modes","quality","effort","planner"],"Value":"low"}]`)); err != nil {
		t.Fatal(err)
	}
	s = api.Load(repo)
	if m := s.Config.Modes[2]; m.Effort["judge"] != "high" || m.Effort["planner"] != "low" {
		t.Fatal(m)
	}
	if err := api.Save(repo, false, s.Config.Global.File.Version, edits(t, `[{"Key":["modes","quality","effort","judge"],"Delete":true}]`)); err != nil {
		t.Fatal(err)
	}
	if m := api.Load(repo).Config.Modes[2]; m.Effort["judge"] != "" || m.Effort["planner"] != "low" {
		t.Fatal(m)
	}
}
