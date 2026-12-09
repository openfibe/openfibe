package main

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/bench"
)

// add-fibe-bench (ревью ddd5b80): относительный каталог бенча, сбой конфига,
// лишние позиционные аргументы.

func TestBenchCmdDefaultOutRealEngine(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("нет go в PATH")
	}
	src, base, commit := bcliSource(t)
	tasks := bcliTasksFile(t, base, commit, "rel1")
	t.Setenv("FIBE_JOURNAL", filepath.Join(t.TempDir(), "journal.db"))
	cwd := t.TempDir()
	t.Chdir(cwd)
	code, stdout, stderr := bcliRun(t, benchDeps{Exec: bcliExec{}, Prober: bcliProber{}, Config: bcliCfg()},
		"--tasks", tasks, "--repo", src, "--cheap", "--n", "1", "--gate-timeout", "2")
	if code != 0 {
		t.Fatalf("код %d\n%s\n%s", code, stdout, stderr)
	}
	matches, _ := filepath.Glob(filepath.Join(cwd, ".fibe", "bench", "profile-*", bench.ResultFile))
	if len(matches) != 1 {
		t.Fatalf("bench.json в каталоге по умолчанию: %v", matches)
	}
	res, err := bench.ReadResult(matches[0])
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Tasks) != 1 || res.Tasks[0].Error != "" || res.Tasks[0].Green != 1 {
		t.Fatalf("задача с каталогом по умолчанию: %+v", res.Tasks)
	}
	if !filepath.IsAbs(res.SrcRepo) || !filepath.IsAbs(res.Tasks[0].RunDir) {
		t.Fatalf("пути в bench.json не абсолютные: src_repo %q, run_dir %q", res.SrcRepo, res.Tasks[0].RunDir)
	}
}

func TestBenchCmdRelativeRepo(t *testing.T) {
	src, base, commit := bcliSource(t)
	tasks := bcliTasksFile(t, base, commit, "t1")
	t.Chdir(filepath.Dir(src))
	r := &bcliRunner{green: 1}
	out := filepath.Join(t.TempDir(), "b")
	if code, _, stderr := bcliRun(t, benchDeps{Runner: r, Config: bcliCfg()}, "--tasks", tasks, "--repo", filepath.Base(src), "--out", out); code != 0 {
		t.Fatalf("код %d: %s", code, stderr)
	}
	res, err := bench.ReadResult(filepath.Join(out, bench.ResultFile))
	if err != nil {
		t.Fatal(err)
	}
	if res.SrcRepo != src {
		t.Fatalf("src_repo %q, ожидался %q", res.SrcRepo, src)
	}
	if !filepath.IsAbs(r.specs[0].RepoRoot) {
		t.Fatalf("RepoRoot не абсолютный: %q", r.specs[0].RepoRoot)
	}
}

// bcliBrokenHome подменяет HOME каталогом с неразбираемым глобальным конфигом.
func bcliBrokenHome(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	bcliWrite(t, home, ".config/fibe/profiles.yaml", "profiles: [не: yaml\n")
	t.Setenv("HOME", home)
	t.Chdir(t.TempDir())
}

func TestBenchCmdConfigErrorExit1(t *testing.T) {
	src, base, commit := bcliSource(t)
	tasks := bcliTasksFile(t, base, commit, "t1")
	bcliBrokenHome(t)
	r := &bcliRunner{green: 1}
	code, _, stderr := bcliRun(t, benchDeps{Runner: r}, "--tasks", tasks, "--repo", src, "--out", filepath.Join(t.TempDir(), "b"))
	if code != 1 || !strings.Contains(stderr, "load config") {
		t.Fatalf("сбой конфига: код %d, stderr %q", code, stderr)
	}
	if len(r.specs) != 0 {
		t.Fatal("движок не должен вызываться при сбое конфига")
	}
}

func TestBenchCompareIgnoresConfig(t *testing.T) {
	a := bcliBaseline(t, "balanced", 1)
	bcliBrokenHome(t)
	code, _, stderr := bcliRun(t, benchDeps{}, "compare", a, a)
	if code != 0 || stderr != "" {
		t.Fatalf("compare не читает конфиг: код %d, stderr %q", code, stderr)
	}
}

func TestBenchCmdRejectsPositionalArgs(t *testing.T) {
	src, base, commit := bcliSource(t)
	tasks := bcliTasksFile(t, base, commit, "t1")
	r := &bcliRunner{}
	code, _, stderr := bcliRun(t, benchDeps{Runner: r, Config: bcliCfg()}, "--tasks", tasks, "--repo", src, "--out", filepath.Join(t.TempDir(), "b"), "stray", "--cheap")
	if code != 2 || !strings.Contains(stderr, "stray") || len(r.specs) != 0 {
		t.Fatalf("лишний аргумент: код %d, stderr %q, вызовов %d", code, stderr, len(r.specs))
	}
}
