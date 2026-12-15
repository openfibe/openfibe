// Package toolchain — набор инструментов проекта: команда проверки, тестовые
// файлы, подготовка рабочей копии и команды кандидата (swarm-any-language,
// спека project-toolchain). Один источник правды о языке проекта для роя.
package toolchain

import (
	"context"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/gitx"
)

// ErrNoToolchain — у проекта нет набора; текст ошибки Resolve — причина.
var ErrNoToolchain = errors.New("no toolchain")

// Toolchain — действующий набор инструментов проекта.
type Toolchain struct {
	Name     string   // go | node | python | rust | custom
	Check    string   // команда проверки (гейт)
	Tests    []string // шаблоны тестовых файлов: * в сегменте, ** на любую глубину
	Setup    string   // подготовка рабочей копии базы; "" — нет
	Deps     []string // каталоги зависимостей от корня, клонируются из базы
	Commands []string // записи белого списка terminal кандидата
	Env      []string // окружение команд набора (офлайн менеджера пакетов)
	TestHint string   // строка для промптов о том, как пишутся тесты
	Serial   bool     // кандидаты роя идут по одному (общий ресурс проверки, например Docker)
	Probes   bool     // зонды probe_author (только go)
	GoSyntax bool     // test_author разбирает *_test.go (только go)
	Source   string   // "config" | "manifest <файлы>"
	// Dir — каталог подпроекта от корня через '/'; "" — корень (swarm-subprojects).
	Dir string
}

const goCheck = "go build ./... && go vet ./... && go test -count=1 ./..."

// Lock-файл node решает, ставить ли зависимости ровно по нему.
const (
	nodeLock         = "package-lock.json"
	nodeSetupLocked  = "npm ci --no-audit --no-fund"
	nodeSetupNoLock  = "npm install --no-audit --no-fund"
	nameCustom       = config.ToolchainCustom
	sourceConfig     = "config"
	sourceManifest   = "manifest "
	toolchainKeyHint = "set the toolchain key in .fibe/profiles.yaml"
)

// builtins — встроенные наборы по порядку подсказки; manifests — их манифесты,
// weak — слабые манифесты: действуют, только если в каталоге нет других.
var builtins = []struct {
	tc        Toolchain
	manifests []string
	weak      []string
}{
	{Toolchain{
		Name:     "go",
		Check:    goCheck,
		Tests:    []string{"**/*_test.go", "**/testdata/**"},
		Commands: []string{"go", "gofmt"},
		TestHint: "Tests are Go files named *_test.go in the package they test; fixtures go in testdata/.",
		Probes:   true,
		GoSyntax: true,
	}, []string{"go.mod"}, nil},
	{Toolchain{
		Name:     "node",
		Check:    "npm test",
		Tests:    []string{"**/*.test.*", "**/*.spec.*", "**/__tests__/**"},
		Setup:    nodeSetupLocked,
		Deps:     []string{"node_modules"},
		Commands: []string{"npm test", "npm run", "npx"},
		Env:      []string{"npm_config_offline=true"},
		TestHint: "Tests are files named *.test.* or *.spec.* (or placed under __tests__/), run by npm test; use the test framework the project already uses.",
	}, []string{"package.json"}, nil},
	{Toolchain{
		Name:     "python",
		Check:    "python -m pytest -q",
		Tests:    []string{"**/test_*.py", "**/*_test.py", "**/tests/**", "**/conftest.py"},
		Commands: []string{"python -m pytest", "pytest"},
		Env:      []string{"PIP_NO_INDEX=1"},
		TestHint: "Tests are pytest files named test_*.py or *_test.py (or placed under tests/), run by python -m pytest.",
	}, []string{"pyproject.toml", "setup.py", "setup.cfg", "pytest.ini"}, []string{"requirements.txt"}},
	{Toolchain{
		Name:     "rust",
		Check:    "cargo test",
		Tests:    []string{"tests/**", "benches/**"},
		Setup:    "cargo fetch",
		Commands: []string{"cargo build", "cargo test", "cargo check", "cargo fmt", "cargo clippy"},
		Env:      []string{"CARGO_NET_OFFLINE=true"},
		TestHint: "Tests are integration tests in tests/*.rs, run by cargo test; tests inside src/ are not protected, put new tests in tests/.",
	}, []string{"Cargo.toml"}, nil},
}

// Builtin — встроенный набор по имени (копия: срезы свои).
func Builtin(name string) (Toolchain, bool) {
	for _, b := range builtins {
		if b.tc.Name == name {
			return clone(b.tc), true
		}
	}
	return Toolchain{}, false
}

func clone(t Toolchain) Toolchain {
	t.Tests = slices.Clone(t.Tests)
	t.Deps = slices.Clone(t.Deps)
	t.Commands = slices.Clone(t.Commands)
	t.Env = slices.Clone(t.Env)
	return t
}

// Resolve определяет набор проекта repo: явный ключ toolchain конфига, иначе
// единственный набор по манифестам, отслеживаемым в HEAD в каталоге repo.
// Ошибка с ErrNoToolchain — причина, почему набора нет.
func Resolve(ctx context.Context, repo string, cfg *config.Config) (Toolchain, error) {
	return ResolveAt(ctx, repo, "HEAD", cfg)
}

// ResolveAt — Resolve по коммиту ref ("" — HEAD): рой работает от него.
func ResolveAt(ctx context.Context, repo, ref string, cfg *config.Config) (Toolchain, error) {
	if ref == "" {
		ref = "HEAD"
	}
	root, err := headEntries(ctx, repo, ref)
	if err != nil {
		return Toolchain{}, err
	}
	if cfg != nil && cfg.Toolchain != nil {
		return fromConfig(*cfg.Toolchain, root), nil
	}
	hits := detect(root)
	switch len(hits) {
	case 0:
		projects, err := Projects(ctx, repo, ref)
		if err != nil {
			return Toolchain{}, err
		}
		switch len(projects) {
		case 0:
			var names []string
			for _, b := range builtins {
				names = append(names, b.manifests...)
				names = append(names, b.weak...)
			}
			return Toolchain{}, fmt.Errorf("%w: no manifest of a known toolchain (%s) is tracked by git in the project root or its subdirectories; %s",
				ErrNoToolchain, strings.Join(names, ", "), toolchainKeyHint)
		case 1:
			return projects[0], nil
		default:
			return Toolchain{}, &ProjectsError{Projects: projects}
		}
	case 1:
		tc := withLock(clone(hits[0].tc), root)
		tc.Source = sourceManifest + strings.Join(hits[0].files, ", ")
		return tc, nil
	default:
		var all []string
		for _, h := range hits {
			all = append(all, h.files...)
		}
		return Toolchain{}, fmt.Errorf("%w: several manifests are tracked in the project root (%s); %s, for example toolchain: {name: %s}",
			ErrNoToolchain, strings.Join(all, ", "), toolchainKeyHint, hits[0].tc.Name)
	}
}

// hit — набор, чьи манифесты есть в каталоге, и эти манифесты.
type hit struct {
	tc    Toolchain
	files []string
}

// detect — наборы по именам файлов каталога: сильные манифесты, а без них — слабые.
func detect(names []string) []hit {
	find := func(weak bool) []hit {
		var hits []hit
		for _, b := range builtins {
			list := b.manifests
			if weak {
				list = b.weak
			}
			var files []string
			for _, m := range list {
				if slices.Contains(names, m) {
					files = append(files, m)
				}
			}
			if len(files) > 0 {
				slices.Sort(files)
				hits = append(hits, hit{b.tc, files})
			}
		}
		return hits
	}
	if hits := find(false); len(hits) > 0 {
		return hits
	}
	return find(true)
}

// fromConfig — набор из ключа toolchain: встроенный с явными полями поверх или custom.
func fromConfig(c config.ToolchainConfig, root []string) Toolchain {
	tc, ok := Builtin(c.Name)
	if !ok {
		tc = Toolchain{Name: nameCustom}
	} else {
		tc = withLock(tc, root)
	}
	if c.Check != "" {
		tc.Check = c.Check
	}
	if len(c.Tests) > 0 {
		tc.Tests = slices.Clone(c.Tests)
	}
	if c.Setup != "" {
		tc.Setup = c.Setup
	}
	if len(c.Deps) > 0 {
		tc.Deps = slices.Clone(c.Deps)
	}
	if len(c.Commands) > 0 {
		tc.Commands = slices.Clone(c.Commands)
	}
	if len(c.Env) > 0 {
		tc.Env = slices.Clone(c.Env)
	}
	if c.TestHint != "" {
		tc.TestHint = c.TestHint
	}
	tc.Serial = c.Serial
	tc.Source = sourceConfig
	return tc
}

// withLock — у node без отслеживаемого lock-файла npm ci упал бы: npm install.
func withLock(tc Toolchain, root []string) Toolchain {
	if tc.Name == "node" && tc.Setup == nodeSetupLocked && !slices.Contains(root, nodeLock) {
		tc.Setup = nodeSetupNoLock
	}
	return tc
}

// headEntries — имена в каталоге repo по коммиту ref (ls-tree без --full-tree
// ограничен текущим каталогом): рой работает от коммита, а не от диска.
func headEntries(ctx context.Context, repo, ref string) ([]string, error) {
	res, err := gitx.Run(ctx, repo, nil, nil, "ls-tree", "--name-only", "-z", ref+"^{tree}", "--")
	if err != nil || res.ExitCode != 0 {
		msg := strings.TrimSpace(string(res.Stderr))
		if err != nil {
			return nil, fmt.Errorf("list the project root in %s: %s: %w", ref, msg, err)
		}
		return nil, fmt.Errorf("list the project root in %s: %s (exit code %d)", ref, msg, res.ExitCode)
	}
	var out []string
	for _, n := range strings.Split(string(res.Stdout), "\x00") {
		if n != "" {
			out = append(out, n)
		}
	}
	return out, nil
}

// Describe — «node (manifest package.json)».
func (t Toolchain) Describe() string {
	return t.Name + " (" + t.Source + ")"
}

// IsTest — путь (через '/', от корня) тестового файла набора. У подпроекта —
// ещё свои шаблоны от его каталога и шаблоны «**/…» всех встроенных наборов
// (спека project-toolchain «Тесты подпроекта под Hash Lock»).
func (t Toolchain) IsTest(slashed string) bool {
	slashed = strings.Trim(slashed, "/")
	if matchAny(t.Tests, slashed) {
		return true
	}
	if t.Dir == "" {
		return false
	}
	if rest, ok := strings.CutPrefix(slashed, t.Dir+"/"); ok && matchAny(t.Tests, rest) {
		return true
	}
	return matchAny(anywhere(), slashed)
}

// matchAny — путь подходит под один из шаблонов; шаблон без '/' — в любом каталоге.
func matchAny(patterns []string, slashed string) bool {
	segs := strings.Split(slashed, "/")
	for _, p := range patterns {
		if !strings.Contains(p, "/") {
			p = "**/" + p
		}
		if matchSegs(strings.Split(p, "/"), segs) {
			return true
		}
	}
	return false
}

// matchSegs: ** — ноль и более сегментов, остальное — path.Match по сегменту.
func matchSegs(pat, segs []string) bool {
	for len(pat) > 0 {
		if pat[0] == "**" {
			for i := 0; i <= len(segs); i++ {
				if matchSegs(pat[1:], segs[i:]) {
					return true
				}
			}
			return false
		}
		if len(segs) == 0 {
			return false
		}
		if ok, err := path.Match(pat[0], segs[0]); err != nil || !ok {
			return false
		}
		pat, segs = pat[1:], segs[1:]
	}
	return len(segs) == 0
}
