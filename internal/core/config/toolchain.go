package config

import (
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
)

// ToolchainNames — имена встроенных наборов и custom (swarm-any-language,
// спека project-toolchain «Явный набор в конфиге»). Сами наборы — в пакете
// toolchain: config его не импортирует.
var ToolchainNames = []string{"go", "node", "python", "rust", "custom"}

// ToolchainCustom — имя набора, все поля которого задаёт конфиг.
const ToolchainCustom = "custom"

// ToolchainConfig — ключ toolchain конфига как он записан: поля, не заданные
// явно, берутся из встроенного набора name.
type ToolchainConfig struct {
	Name     string   `yaml:"name,omitempty" json:"name,omitempty"`
	Check    string   `yaml:"check,omitempty" json:"check,omitempty"`
	Tests    []string `yaml:"tests,omitempty" json:"tests,omitempty"`
	Setup    string   `yaml:"setup,omitempty" json:"setup,omitempty"`
	Deps     []string `yaml:"deps,omitempty" json:"deps,omitempty"`
	Commands []string `yaml:"commands,omitempty" json:"commands,omitempty"`
	Env      []string `yaml:"env,omitempty" json:"env,omitempty"`
	TestHint string   `yaml:"test_hint,omitempty" json:"test_hint,omitempty"`
	// Serial — кандидаты роя идут по одному (проверка делит общий ресурс, например Docker).
	Serial bool `yaml:"serial,omitempty" json:"serial,omitempty"`
}

// Validate — правила ключа toolchain для набора, пришедшего не из файла
// (предложение оркестратора, правка на карточке).
func (t ToolchainConfig) Validate() error { return t.validate() }

// validate проверяет ключ toolchain одного слоя; nil — ключа нет.
func (t *ToolchainConfig) validate() error {
	if t == nil {
		return nil
	}
	if t.Name == "" {
		return fmt.Errorf("toolchain.name is required (one of %s)", strings.Join(ToolchainNames, ", "))
	}
	if !slices.Contains(ToolchainNames, t.Name) {
		return fmt.Errorf("toolchain.name: unknown toolchain %q (allowed: %s)", t.Name, strings.Join(ToolchainNames, ", "))
	}
	if t.Name == ToolchainCustom {
		if strings.TrimSpace(t.Check) == "" {
			return errors.New("toolchain.check is required for toolchain custom")
		}
		if len(t.Tests) == 0 {
			return errors.New("toolchain.tests is required for toolchain custom")
		}
	}
	for _, p := range t.Tests {
		if strings.TrimSpace(p) == "" {
			return errors.New("toolchain.tests: empty pattern")
		}
		// Шаблон с «./», «/» в начале или конце либо пустым сегментом не совпал бы
		// ни с одним файлом: заморозка тестов выключилась бы молча.
		if strings.HasPrefix(p, "./") || strings.HasPrefix(p, "/") || strings.HasSuffix(p, "/") || strings.Contains(p, "//") || p != strings.TrimSpace(p) {
			return fmt.Errorf("toolchain.tests: pattern %q must be a path from the repository root without a leading \"./\" or \"/\", a trailing \"/\" or spaces (a directory is written as \"tests/**\")", p)
		}
		if _, err := path.Match(strings.ReplaceAll(p, "**", "*"), ""); err != nil {
			return fmt.Errorf("toolchain.tests: bad pattern %q: %w", p, err)
		}
	}
	for _, d := range t.Deps {
		c := path.Clean(d)
		if d == "" || path.IsAbs(d) || c == "." || c == ".." || strings.HasPrefix(c, "../") || c == ".git" || strings.HasPrefix(c, ".git/") {
			return fmt.Errorf("toolchain.deps: %q must be a directory inside the repository", d)
		}
	}
	for _, e := range t.Env {
		if k, _, ok := strings.Cut(e, "="); !ok || k == "" {
			return fmt.Errorf("toolchain.env: %q is not NAME=value", e)
		}
	}
	for _, c := range t.Commands {
		if len(strings.Fields(c)) == 0 {
			return errors.New("toolchain.commands: empty command")
		}
	}
	return nil
}
