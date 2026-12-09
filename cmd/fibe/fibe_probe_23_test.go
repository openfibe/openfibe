package main

import (
	"path/filepath"
	"strings"
	"testing"
)

// При отборе --only номер и «из скольких» считаются по отобранным задачам.
func TestProbeBenchCmdStandUnavailableWithOnly(t *testing.T) {
	src, base, commit := bcliSource(t)
	tasks := bcliTasksFile(t, base, commit, "t1", "t2", "t3", "t4")
	r := &bstRunner{failID: "t3", ok: bcliRunner{green: 2}}
	code, stdout, stderr := bcliRun(t, benchDeps{Runner: r, Config: bcliCfg()},
		"--tasks", tasks, "--repo", src, "--out", filepath.Join(t.TempDir(), "b"), "--only", "t2,t3,t4")
	if code != 1 || stdout != "" {
		t.Fatalf("код %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	if !strings.Contains(stderr, "stopped at task t3 (2 of 3); rerun with --only t3,t4\n") {
		t.Fatalf("сообщение: %q", stderr)
	}
}
