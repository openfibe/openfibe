package run

import (
	"context"
	"fmt"
	"strings"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/gitx"
	"github.com/openfibe/openfibe/internal/core/sandbox"
)

// CheckSandbox — проверка перед работой в песочнице: сначала доверие к конфигу
// репозитория, затем сама песочница. Без песочницы проверять нечего.
func CheckSandbox(ctx context.Context, env sandbox.Env, cfg *config.Config) error {
	if env == nil {
		return nil
	}
	if err := CheckRepoTrust(ctx, cfg); err != nil {
		return err
	}
	return env.Check(ctx)
}

// CheckRepoTrust проверяет, не задаёт ли отслеживаемый git .fibe/profiles.yaml
// программы и адреса: чужой конфиг не решает, что исполнится на машине.
func CheckRepoTrust(ctx context.Context, cfg *config.Config) error {
	if cfg == nil || len(cfg.RepoExec) == 0 {
		return nil
	}
	// Вне репозитория (и без git) свой файл не отличить от пришедшего с чужим архивом.
	st, err := gitx.StateOf(ctx, cfg.RepoDir)
	if err != nil {
		return err
	}
	if st == gitx.StateOutside || st == gitx.StateMissing {
		return fmt.Errorf(".fibe/profiles.yaml of a folder without a git repository sets %s: move the profile to the shared config (~/.config/fibe/profiles.yaml)", strings.Join(cfg.RepoExec, ", "))
	}
	tracked, err := gitx.NewRepo(cfg.RepoDir).TracksFibeConfig(ctx)
	if err != nil {
		return err
	}
	if tracked {
		return fmt.Errorf(".fibe/profiles.yaml is tracked by git and sets %s: move the profile to the shared config (~/.config/fibe/profiles.yaml) or untrack the file", strings.Join(cfg.RepoExec, ", "))
	}
	return nil
}
