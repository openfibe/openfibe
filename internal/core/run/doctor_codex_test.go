package run

import (
	"context"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/codex/codextest"
	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/sandbox"
)

// codex-subscription 3.3: doctor проверяет codex, когда его ведут платные роли
// (design §9), сценарии stand-profiles «Все платные роли на ChatGPT», «Назначен
// codex без входа», «codex не назначен», «codex и режим cheap».

func dcCodexCheck(t *testing.T, rep *DoctorReport) (DoctorCheck, bool) {
	t.Helper()
	for _, c := range rep.Checks {
		if c.Name == "cli:codex" {
			return c, true
		}
	}
	return DoctorCheck{}, false
}

// dcCodexCfg — локальный профиль на native с платной ролью codex_sub.
func dcCodexCfg(t *testing.T, s codextest.Script, modes config.Modes) *config.Config {
	t.Helper()
	cfg := dcConfig(config.ExecutorNative)
	gpt := roleGPT()
	gpt.Program = codextest.Install(t, s)
	cfg.Profiles["gpt"] = gpt
	cfg.DefaultPaid = "gpt"
	cfg.Modes = modes
	return cfg
}

// Сценарий «Все платные роли на ChatGPT».
func TestDoctorAllPaidRolesOnChatGPT(t *testing.T) {
	dcPath(t, "git", "go")
	modes := config.Modes{Balanced: &config.ModeSettings{Reviewers: []string{"gpt"}}}
	cfg := dcCodexCfg(t, codextest.Script{Login: codextest.SignedIn}, modes)
	rep := dcDoctor(cfg, false)
	c := dcClaude(t, rep)
	if !c.OK || !strings.Contains(c.Details, "not needed") {
		t.Fatalf("все платные роли на codex: claude не обязателен: %+v", c)
	}
	cc, ok := dcCodexCheck(t, rep)
	if !ok || !cc.OK {
		t.Fatalf("проверка cli:codex должна быть успешной: %+v", rep.Checks)
	}
	if !rep.OK {
		t.Fatalf("отчёт должен быть успешным: %+v", rep.Checks)
	}
	if _, launched := codextest.Exec(t); launched {
		t.Fatal("doctor не должен запускать модель")
	}
	if l, ok := codextest.Login(t); !ok || len(l.Args) != 2 || l.Args[0] != "login" || l.Args[1] != "status" {
		t.Fatalf("вход должен проверяться командой login status: %v", l.Args)
	}
}

// Сценарий «Назначен codex без входа».
func TestDoctorCodexWithoutLogin(t *testing.T) {
	dcPath(t, "git", "go")
	modes := config.Modes{Balanced: &config.ModeSettings{Judge: "gpt"}}
	cfg := dcCodexCfg(t, codextest.Script{Login: "Not logged in\n", LoginExit: 1}, modes)
	rep := dcDoctor(cfg, false)
	cc, ok := dcCodexCheck(t, rep)
	if !ok || cc.OK {
		t.Fatalf("проверка cli:codex должна быть неуспешной: %+v", rep.Checks)
	}
	if !strings.Contains(cc.Details, "codex login") {
		t.Fatalf("текст отказа должен содержать %q: %q", "codex login", cc.Details)
	}
	if rep.OK {
		t.Fatal("отчёт без входа codex не может быть успешным")
	}
	if _, launched := codextest.Exec(t); launched {
		t.Fatal("doctor не должен запускать модель")
	}
}

// С песочницей программу codex из чужого конфига doctor не запускает (add-sandbox §10).
func TestDoctorCodexUntrustedRepo(t *testing.T) {
	bin := codextest.Install(t, codextest.Script{})
	repo := t.TempDir()
	rtGit(t, repo, "init", "-q")
	cfg := rtConfig(t, repo, "default_paid: gpt\nprofiles:\n  gpt:\n    kind: codex_sub\n    family: gpt\n    lane: paid\n    program: "+bin+"\n", rtStaged)
	doctor := func(env sandbox.Env) DoctorCheck {
		rep := NewEngine(nil, uxProber()).DoctorWith(context.Background(), DoctorOptions{Config: cfg, Sandbox: env})
		c, ok := dcCodexCheck(t, rep)
		if !ok {
			t.Fatalf("нет проверки cli:codex: %+v", rep.Checks)
		}
		return c
	}
	if c := doctor(&rsbxEnv{}); c.OK || !strings.Contains(c.Details, "tracked by git") {
		t.Errorf("cli:codex = %+v", c)
	}
	if _, ok := codextest.Login(t); ok {
		t.Error("программа репозитория запущена")
	}
	// Без песочницы тот же конфиг действует, как у fibe bench.
	if c := doctor(nil); !c.OK {
		t.Errorf("без песочницы: %+v", c)
	}
}

// Сценарий «codex не назначен»: профиль описан и ведёт диалог — проверки нет.
func TestDoctorCodexNotAssigned(t *testing.T) {
	dcPath(t, "git", "go")
	cfg := dcConfig(config.ExecutorNative)
	gpt := roleGPT()
	gpt.Program = codextest.Install(t, codextest.Script{Login: codextest.SignedIn})
	cfg.Profiles["gpt"] = gpt
	cfg.Modes = config.Modes{Balanced: &config.ModeSettings{Orchestrator: "gpt"}}
	rep := dcDoctor(cfg, false)
	if cc, ok := dcCodexCheck(t, rep); ok {
		t.Fatalf("codex не назначен роли, проверки cli:codex быть не должно: %+v", cc)
	}
	// Прежний сценарий «Без флага claude обязателен»: платная роль — claude.
	c := dcClaude(t, rep)
	if c.OK || !strings.Contains(c.Details, "not found in PATH") {
		t.Fatalf("claude-sonnet в платной роли обязателен: %+v", c)
	}
}

// Сценарий «codex и режим cheap»: fibe run --cheap планировщика не зовёт.
func TestDoctorCodexCheapPlannerNotChecked(t *testing.T) {
	dcPath(t, "git", "go")
	modes := config.Modes{Cheap: &config.ModeSettings{Planner: "gpt"}}
	cfg := dcCodexCfg(t, codextest.Script{Login: codextest.SignedIn}, modes)
	rep := dcDoctor(cfg, true)
	if cc, ok := dcCodexCheck(t, rep); ok {
		t.Fatalf("--cheap не проверяет codex: %+v", cc)
	}
	if c := dcClaude(t, rep); !c.OK || !strings.Contains(c.Details, "not needed") {
		t.Fatalf("--cheap с native: %+v", c)
	}
}
