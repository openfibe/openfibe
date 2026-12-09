package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// add-sandbox, правки по ревью 8d536ab (I3, design §15): флаг --sandbox каждой
// команды доходит до рантайма. Рантайм подменён исполняемым файлом docker в PATH,
// который пишет свои аргументы в файл; настоящий docker не запускается.

// cwfSetup готовит репозиторий, общий конфиг с sandbox.image и подменный docker.
// inspectExit — код выхода подменного `docker image inspect`. Возвращает путь
// репозитория и путь файла с вызовами рантайма.
func cwfSetup(t *testing.T, inspectExit string) (repo, log string) {
	t.Helper()
	repo = csbRepo(t) // выставляет пустой HOME и журнал во временном каталоге
	home := os.Getenv("HOME")
	cfgDir := filepath.Join(home, ".config", "fibe")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := "sandbox:\n  runtime: docker\n  image: golang:1.27\n"
	if err := os.WriteFile(filepath.Join(cfgDir, "profiles.yaml"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	log = filepath.Join(bin, "calls.log")
	script := "#!/bin/sh\necho \"$@\" >> \"" + log + "\"\nif [ \"$1\" = image ]; then exit " + inspectExit + "; fi\nexit 0\n"
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	return repo, log
}

func cwfCalls(t *testing.T, log string) []string {
	t.Helper()
	data, err := os.ReadFile(log)
	if err != nil {
		return nil
	}
	return strings.Split(strings.TrimSpace(string(data)), "\n")
}

func cwfWantInspect(t *testing.T, cmd, log string) {
	t.Helper()
	for _, line := range cwfCalls(t, log) {
		if line == "image inspect golang:1.27" {
			return
		}
	}
	t.Fatalf("%s --sandbox не дошёл до рантайма (нет `docker image inspect golang:1.27`): %v", cmd, cwfCalls(t, log))
}

func TestCmdRunSandboxReachesRuntime(t *testing.T) {
	repo, log := cwfSetup(t, "1")
	code, stderr := captureStderr(t, func() int {
		return cmdRun([]string{"--sandbox", "--repo", repo, "--prompt", "задача"})
	})
	cwfWantInspect(t, "fibe run", log)
	if code != 1 || !strings.Contains(stderr, "golang:1.27") || !strings.Contains(stderr, "docker pull") {
		t.Fatalf("без образа — код 1 и подсказка загрузки: код %d\n%s", code, stderr)
	}
	csbNoFibeDir(t, repo)
}

func TestCmdDoSandboxReachesRuntime(t *testing.T) {
	repo, log := cwfSetup(t, "1")
	var out, errb bytes.Buffer
	code := cmdDo([]string{"--sandbox", "--repo", repo, "задача"}, &out, &errb)
	cwfWantInspect(t, "fibe do", log)
	if code != 1 || !strings.Contains(errb.String(), "golang:1.27") {
		t.Fatalf("без образа — код 1 и имя образа: код %d\n%s", code, errb.String())
	}
	csbNoFibeDir(t, repo)
}

func TestCmdBenchSandboxReachesRuntimeAndTasks(t *testing.T) {
	_, log := cwfSetup(t, "0")
	src, base, commit := bcliSource(t)
	tasks := bcliTasksFile(t, base, commit, "t1")
	cfg := bcliCfg()
	cfg.Sandbox.Runtime = "docker"
	cfg.Sandbox.Image = "golang:1.27"
	r := &bcliRunner{green: 2}
	code, _, stderr := bcliRun(t, benchDeps{Runner: r, Config: cfg},
		"--sandbox", "--tasks", tasks, "--repo", src, "--out", filepath.Join(t.TempDir(), "b"))
	cwfWantInspect(t, "fibe bench", log)
	if len(r.specs) != 1 {
		t.Fatalf("задача не прогнана: код %d\n%s", code, stderr)
	}
	env := r.specs[0].Sandbox
	if env == nil {
		t.Fatal("fibe bench --sandbox прогнал задачу без среды песочницы")
	}
	if info := env.Info(); info.Runtime != "docker" || info.Image != "golang:1.27" {
		t.Fatalf("среда задачи: %+v", info)
	}
}

func TestCmdBenchWithoutSandboxFlagHasNoEnv(t *testing.T) {
	_, log := cwfSetup(t, "0")
	src, base, commit := bcliSource(t)
	tasks := bcliTasksFile(t, base, commit, "t1")
	cfg := bcliCfg()
	cfg.Sandbox.Image = "golang:1.27"
	r := &bcliRunner{green: 2}
	bcliRun(t, benchDeps{Runner: r, Config: cfg}, "--tasks", tasks, "--repo", src, "--out", filepath.Join(t.TempDir(), "b"))
	if len(r.specs) != 1 || r.specs[0].Sandbox != nil {
		t.Fatalf("без флага среда песочницы не задаётся: %d задач", len(r.specs))
	}
	if calls := cwfCalls(t, log); len(calls) != 0 {
		t.Fatalf("без флага рантайм не вызывается: %v", calls)
	}
}

func TestCmdDoctorSandboxRunsGateInContainer(t *testing.T) {
	repo, log := cwfSetup(t, "0")
	captureStderr(t, func() int {
		return cmdDoctor([]string{"--sandbox", "--repo", repo, "--gate", "echo doctor-gate-marker"})
	})
	cwfWantInspect(t, "fibe doctor", log)
	// Путь репозитория в команде может быть и исходным, и с раскрытыми ссылками
	// (на macOS временный каталог лежит за ссылкой /var -> /private/var).
	real, err := filepath.EvalSymlinks(repo)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range cwfCalls(t, log) {
		if !strings.HasPrefix(line, "run ") || !strings.HasSuffix(line, "sh -c echo doctor-gate-marker") {
			continue
		}
		fields := strings.Fields(line)
		wd := ""
		for i := 0; i+1 < len(fields); i++ {
			if fields[i] == "--workdir" {
				wd = fields[i+1]
			}
		}
		// Гейт doctor идёт во временной рабочей копии HEAD, не в корне репозитория (design §10).
		if wd == "" || wd == repo || wd == real {
			t.Fatalf("гейт doctor --sandbox запущен в корне репозитория: %s", line)
		}
		gitMeta := filepath.Join(wd, ".git")
		if !strings.Contains(line, "-v "+gitMeta+":"+gitMeta+":ro") {
			t.Fatalf("гейт doctor в контейнере без тома .git только на чтение: %s", line)
		}
		if _, statErr := os.Stat(wd); !os.IsNotExist(statErr) {
			t.Fatalf("временная рабочая копия doctor не удалена: %s", wd)
		}
		return
	}
	t.Fatalf("гейт fibe doctor --sandbox не ушёл в контейнер: %v", cwfCalls(t, log))
}
