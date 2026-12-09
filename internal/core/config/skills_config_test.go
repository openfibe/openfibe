package config

import (
	"strings"
	"testing"
)

// add-skills-loader: skills.allow_shell читается только из глобального слоя (design §2).

func TestSkillsAllowShellFromGlobalLayer(t *testing.T) {
	g, r := writeLayers(t, "skills:\n  allow_shell: [ver, net]\n", "gate_timeout_min: 3\n")
	cfg, err := Load(g, r)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if strings.Join(cfg.Skills.AllowShell, ",") != "ver,net" {
		t.Fatalf("allow_shell из глобального слоя: %v", cfg.Skills.AllowShell)
	}
}

func TestSkillsAllowShellInRepoLayerIsError(t *testing.T) {
	g, r := writeLayers(t, "skills:\n  allow_shell: [ver]\n", "skills:\n  allow_shell: [x]\n")
	_, err := Load(g, r)
	if err == nil || !strings.Contains(err.Error(), "allow_shell") || !strings.Contains(err.Error(), "shared config") {
		t.Fatalf("allow_shell в репозитории — ошибка про глобальный конфиг, получили %v", err)
	}
	if _, err := Load("", r); err == nil {
		t.Fatalf("без глобального слоя allow_shell репозитория — тоже ошибка")
	}
}

func TestSkillsEmptyRepoBlockIsFine(t *testing.T) {
	g, r := writeLayers(t, "skills:\n  allow_shell: [ver]\n", "skills: {}\n")
	cfg, err := Load(g, r)
	if err != nil {
		t.Fatalf("пустой блок skills в репозитории допустим: %v", err)
	}
	if strings.Join(cfg.Skills.AllowShell, ",") != "ver" {
		t.Fatalf("глобальный allow_shell сохраняется: %v", cfg.Skills.AllowShell)
	}
}
