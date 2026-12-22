package app

import (
	"fmt"

	"github.com/openfibe/openfibe/internal/core/config"
)

// SaveToolchain записывает принятый набор роя в .fibe/profiles.yaml проекта: ключ
// toolchain целиком, срок проверки — ключом gate_timeout_min, только если он больше
// нуля. Остальное содержимое файла сохраняется. Запись идёт под замком экрана настроек.
func (c *Core) SaveToolchain(repo string, tc config.ToolchainConfig, gateTimeoutMin int) error {
	c.configMu.Lock()
	defer c.configMu.Unlock()
	cur, err := config.ReadFile(config.RepoPath(repo))
	if err != nil {
		return err
	}
	cfg, err := config.Load(c.Paths.GlobalDir, repo)
	if err != nil {
		return fmt.Errorf("check current toolchain: %w", err)
	}
	if cfg.Toolchain != nil {
		return fmt.Errorf("save toolchain: a toolchain is already configured")
	}
	return c.saveToolchainAt(repo, cur.Version, tc, gateTimeoutMin)
}

// saveToolchainAt пишет набор, если версия файла проекта — base; замок взят.
func (c *Core) saveToolchainAt(repo, base string, tc config.ToolchainConfig, gateTimeoutMin int) error {
	if err := tc.Validate(); err != nil {
		return fmt.Errorf("save toolchain: %w", err)
	}
	edits := []config.Edit{{Key: []string{"toolchain"}, Value: toolchainValue(tc)}}
	if gateTimeoutMin > 0 {
		edits = append(edits, config.Edit{Key: []string{"gate_timeout_min"}, Value: gateTimeoutMin})
	}
	_, err := config.Save(c.Paths.GlobalDir, repo, true, base, edits)
	return err
}

// toolchainValue — набор как значение ключа: только заданные поля.
func toolchainValue(tc config.ToolchainConfig) map[string]any {
	v := map[string]any{}
	set := func(k, s string) {
		if s != "" {
			v[k] = s
		}
	}
	list := func(k string, l []string) {
		if len(l) > 0 {
			v[k] = anys(l)
		}
	}
	set("name", tc.Name)
	set("check", tc.Check)
	list("tests", tc.Tests)
	set("setup", tc.Setup)
	list("deps", tc.Deps)
	list("commands", tc.Commands)
	list("env", tc.Env)
	set("test_hint", tc.TestHint)
	if tc.Serial {
		v["serial"] = true
	}
	return v
}

func anys(l []string) []any {
	out := make([]any, len(l))
	for i, s := range l {
		out[i] = s
	}
	return out
}
