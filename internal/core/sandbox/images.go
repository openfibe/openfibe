package sandbox

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/openfibe/openfibe/internal/core/proc"
)

// official — официальный образ набора инструментов и метка для скачивания; ""
// — стандартный образ не годится: в python нет pytest (settings-autofill, решение 2).
var official = map[string]struct{ repo, tag string }{
	"go":     {"golang", "1"},
	"node":   {"node", "lts"},
	"python": {"python", ""},
	"rust":   {"rust", "1"},
}

// Images — образы, уже скачанные программой runtime, в её порядке (новые первыми).
// exec nil — proc.Run.
func Images(ctx context.Context, runtime string, exec func(ctx context.Context, name string, args ...string) (proc.Result, error)) ([]string, error) {
	if exec == nil {
		exec = func(ctx context.Context, name string, args ...string) (proc.Result, error) {
			return proc.Run(ctx, "", nil, nil, proc.DefaultGracePeriod, name, args...)
		}
	}
	res, err := exec(ctx, runtime, "image", "ls", "--format", "{{.Repository}}:{{.Tag}}")
	// proc.Run отдаёт ненулевой код вместе с ошибкой; причина — в stderr программы.
	if err == nil && res.ExitCode != 0 {
		err = fmt.Errorf("exit code %d", res.ExitCode)
	}
	if err != nil {
		if detail := strings.TrimSpace(string(res.Stderr)); detail != "" {
			return nil, fmt.Errorf("list %s images: %s: %w", runtime, detail, err)
		}
		return nil, fmt.Errorf("list %s images: %w", runtime, err)
	}
	var out []string
	for line := range strings.Lines(string(res.Stdout)) {
		line = strings.TrimSpace(line)
		if line != "" && !strings.Contains(line, "<none>") && !slices.Contains(out, line) {
			out = append(out, line)
		}
	}
	return out, nil
}

// Suggest — первый из images официальный образ набора toolchain; "" — такого нет.
func Suggest(toolchain string, images []string) string {
	o, ok := official[toolchain]
	if !ok {
		return ""
	}
	for _, image := range images {
		// Podman называет образы с реестром: docker.io/library/golang.
		if repo, _, _ := strings.Cut(strings.TrimPrefix(image, "docker.io/library/"), ":"); repo == o.repo {
			return image
		}
	}
	return ""
}

// PullCommand — команда, которой скачать образ набора toolchain; "" — предложить нечего.
func PullCommand(runtime, toolchain string) string {
	o := official[toolchain]
	if o.tag == "" {
		return ""
	}
	return runtime + " pull " + o.repo + ":" + o.tag
}
