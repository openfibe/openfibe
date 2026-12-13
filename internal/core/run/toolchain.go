package run

// Набор инструментов в прогоне (swarm-any-language, design §2–§3): гейт по
// умолчанию, подготовка рабочей копии базы и клоны зависимостей.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/openfibe/openfibe/internal/core/gate"
	"github.com/openfibe/openfibe/internal/core/gitx"
	"github.com/openfibe/openfibe/internal/core/proc"
	"github.com/openfibe/openfibe/internal/core/sandbox"
	"github.com/openfibe/openfibe/internal/core/toolchain"
)

// ErrNoToolchain — у проекта нет набора инструментов (причина — в тексте ошибки).
var ErrNoToolchain = toolchain.ErrNoToolchain

// ProbesOnlyGo — probes_unavailable у наборов без зондов.
const ProbesOnlyGo = "probes are supported only for Go projects"

// setupTail — сколько последних байт вывода setup попадает в причину отказа.
const setupTail = 2000

// resolveToolchain заполняет spec.Toolchain и гейт по порядку: --gate (или
// --pkgs, только у go) → gate_cmd конфига → команда проверки набора.
func resolveToolchain(ctx context.Context, spec *RunSpec) error {
	if spec.Toolchain == nil {
		var cfg = spec.Config
		tc, err := toolchain.ResolveAt(ctx, spec.RepoRoot, spec.BaseRef, cfg)
		if err != nil {
			return err
		}
		spec.Toolchain = &tc
	}
	pkgs := strings.TrimSpace(spec.Pkgs)
	if pkgs != "" && spec.Toolchain.Name != "go" {
		return fmt.Errorf("--pkgs works only for Go projects, the project toolchain is %s: use --gate", spec.Toolchain.Name)
	}
	if spec.GateCmd == "" && pkgs != "" {
		spec.GateCmd = fmt.Sprintf("go build ./... && go vet %s && go test -count=1 %s", pkgs, pkgs)
	}
	if spec.GateCmd == "" && spec.Config != nil {
		spec.GateCmd = spec.Config.GateCmd
	}
	if spec.GateCmd == "" {
		spec.GateCmd = spec.Toolchain.Check
	}
	return nil
}

// toolchainProgram — программа, которую fibe doctor ищет в PATH: go у набора go
// и без набора, иначе первое слово check (присваивания NAME=… пропускаются).
func toolchainProgram(tc *toolchain.Toolchain) string {
	if tc == nil || tc.Name == "go" {
		return "go"
	}
	for _, w := range strings.Fields(tc.Check) {
		if !strings.Contains(w, "=") {
			return w
		}
	}
	return "go"
}

// checkDepsIgnored отказывает, если каталог зависимостей не скрыт .gitignore:
// иначе он попал бы в дифф кандидата. Путь с '/' на конце: так git
// check-ignore видит и шаблоны «только каталог», когда каталога ещё нет.
func checkDepsIgnored(ctx context.Context, dir string, deps []string) error {
	for _, d := range deps {
		res, err := gitx.Run(ctx, dir, nil, nil, "check-ignore", "-q", "--", strings.TrimSuffix(d, "/")+"/")
		if err != nil && res.ExitCode != 1 {
			return fmt.Errorf("check that %s is ignored by git: %w", d, err)
		}
		if res.ExitCode != 0 {
			return fmt.Errorf("toolchain dependency directory %s is not ignored by .gitignore: add it to .gitignore, otherwise it would end up in every candidate's diff", d)
		}
	}
	return nil
}

// runSetup выполняет setup набора в копии базы dir со сроком гейта. В
// песочнице — отдельный контейнер с сетью (спека sandbox «Контейнер подготовки»).
func runSetup(ctx context.Context, env sandbox.Env, dir, cmd string, timeout time.Duration) (time.Duration, error) {
	if n, ok := env.(sandbox.Networker); ok {
		env = n.WithNetwork()
	}
	res, err := gate.RunIn(ctx, env, dir, cmd, timeout)
	if err != nil {
		return res.Duration, fmt.Errorf("toolchain setup: %w", err)
	}
	if res.Passed {
		return res.Duration, nil
	}
	how := fmt.Sprintf("exit code %d", res.ExitCode)
	if res.TimedOut {
		how = fmt.Sprintf("timed out after %s (raise --gate-timeout or gate_timeout_min)", timeout)
	}
	return res.Duration, fmt.Errorf("toolchain setup failed: %s; output tail:\n%s", how, tail(res.Output, setupTail))
}

// tail — последние n байт s, по границе символа UTF-8.
func tail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	s = s[len(s)-n:]
	for len(s) > 0 && !utf8.RuneStart(s[0]) {
		s = s[1:]
	}
	return s
}

// cloneDeps клонирует каталоги deps из подготовленной копии src в новую копию
// dst: копия с общими блоками (APFS clonefile, reflink), где ФС это умеет,
// иначе обычная. Каталога в src нет (setup его не создал) — пропуск.
func cloneDeps(ctx context.Context, src, dst string, deps []string) error {
	for _, d := range deps {
		from := filepath.Join(src, filepath.FromSlash(d))
		if _, err := os.Lstat(from); errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			return fmt.Errorf("clone dependencies %s: %w", d, err)
		}
		to := filepath.Join(dst, filepath.FromSlash(d))
		if err := os.RemoveAll(to); err != nil {
			return fmt.Errorf("clone dependencies %s: %w", d, err)
		}
		if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
			return fmt.Errorf("clone dependencies %s: %w", d, err)
		}
		var fast []string
		switch runtime.GOOS {
		case "darwin":
			fast = []string{"-cR"}
		case "linux":
			fast = []string{"-R", "--reflink=auto"}
		}
		if fast != nil {
			if res, err := proc.Run(ctx, "", nil, nil, proc.DefaultGracePeriod, "cp", append(fast, from, to)...); err == nil && res.ExitCode == 0 {
				continue
			}
			if ctx.Err() != nil {
				return fmt.Errorf("clone dependencies %s: %w", d, ctx.Err())
			}
			_ = os.RemoveAll(to)
		}
		res, err := proc.Run(ctx, "", nil, nil, proc.DefaultGracePeriod, "cp", "-R", from, to)
		if err != nil || res.ExitCode != 0 {
			return errors.Join(err, fmt.Errorf("clone dependencies %s: cp: %s", d, strings.TrimSpace(string(res.Stderr))))
		}
	}
	return nil
}
