package toolchain

// Проверка предложенного набора (swarm-unknown-toolchain, спека chat-swarm):
// правила ключа, управляющие символы, число тестовых файлов базового коммита и
// файлы, похожие на тесты, но не попавшие под шаблоны.

import (
	"context"
	"fmt"
	"path"
	"slices"
	"strings"
	"unicode"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/gitx"
)

// sampleLimit — сколько путей незащищённых файлов попадает в предупреждение.
const sampleLimit = 5

// PatternCount — шаблон тестов и число файлов базового коммита под ним.
type PatternCount struct {
	Pattern string
	Files   int
}

// Proposal — что проверка узнала о предложенном наборе.
type Proposal struct {
	Tests             []PatternCount // по шаблонам, в порядке набора
	TestFiles         int            // файлов под любым шаблоном
	Unprotected       int            // похожих на тест файлов вне шаблонов
	UnprotectedSample []string       // до sampleLimit путей из них
}

// testDirs — каталоги, по которым файл считается похожим на тест.
var testDirs = []string{"test", "tests", "__tests__", "spec", "e2e"}

// CheckProposal проверяет предложенный набор tc на коммите ref ("" — HEAD) репозитория repo.
// Ошибка — отказ с причиной, годной оркестратору и пользователю.
func CheckProposal(ctx context.Context, repo, ref string, tc config.ToolchainConfig) (Proposal, error) {
	if err := tc.Validate(); err != nil {
		return Proposal{}, err
	}
	if err := noControl(tc); err != nil {
		return Proposal{}, err
	}
	if ref == "" {
		ref = "HEAD"
	}
	files, err := trackedFiles(ctx, repo, ref)
	if err != nil {
		return Proposal{}, err
	}
	// Действующие шаблоны: у встроенного набора без своих — шаблоны набора.
	patterns := fromConfig(tc, nil).Tests
	var p Proposal
	for _, pat := range patterns {
		n := 0
		for _, f := range files {
			if err := ctx.Err(); err != nil {
				return Proposal{}, fmt.Errorf("check proposal: %w", err)
			}
			if matchAny([]string{pat}, f) {
				n++
			}
		}
		p.Tests = append(p.Tests, PatternCount{Pattern: pat, Files: n})
	}
	protected := Toolchain{Tests: patterns}
	for _, f := range files {
		if err := ctx.Err(); err != nil {
			return Proposal{}, fmt.Errorf("check proposal: %w", err)
		}
		switch {
		case protected.IsTest(f):
			p.TestFiles++
		case looksLikeTest(f):
			p.Unprotected++
			if len(p.UnprotectedSample) < sampleLimit {
				p.UnprotectedSample = append(p.UnprotectedSample, f)
			}
		}
	}
	if p.TestFiles == 0 {
		quoted := make([]string, len(patterns))
		for i, pat := range patterns {
			quoted[i] = fmt.Sprintf("%q", pat)
		}
		return Proposal{}, fmt.Errorf("toolchain.tests: no file of the base commit matches %s; the tests of the project are not protected", strings.Join(quoted, ", "))
	}
	return p, nil
}

// noControl отвергает перевод строки и управляющий символ в любом значении набора.
func noControl(tc config.ToolchainConfig) error {
	one := []struct{ key, val string }{{"check", tc.Check}, {"setup", tc.Setup}, {"test_hint", tc.TestHint}}
	for _, o := range one {
		if hasControl(o.val) {
			return fmt.Errorf("toolchain.%s: must not contain a line break, a control character or an invisible character", o.key)
		}
	}
	lists := []struct {
		key  string
		vals []string
	}{{"tests", tc.Tests}, {"deps", tc.Deps}, {"commands", tc.Commands}, {"env", tc.Env}}
	for _, l := range lists {
		for _, v := range l.vals {
			if hasControl(v) {
				return fmt.Errorf("toolchain.%s: %q must not contain a line break, a control character or an invisible character", l.key, v)
			}
		}
	}
	return nil
}

// hasControl — в s есть перевод строки, управляющий или невидимый символ (Cf: разворот
// текста, нулевая ширина): на карточке значение выглядело бы не так, как выполняется.
func hasControl(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool {
		return unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp)
	})
}

// trackedFiles — все файлы коммита ref в каталоге repo, по порядку путей.
func trackedFiles(ctx context.Context, repo, ref string) ([]string, error) {
	res, err := gitx.Run(ctx, repo, nil, nil, "ls-tree", "-r", "--name-only", "-z", ref+"^{tree}", "--")
	if err != nil || res.ExitCode != 0 {
		msg := strings.TrimSpace(string(res.Stderr))
		if err != nil {
			return nil, fmt.Errorf("list the project files in %s: %s: %w", ref, msg, err)
		}
		return nil, fmt.Errorf("list the project files in %s: %s (exit code %d)", ref, msg, res.ExitCode)
	}
	var out []string
	for _, f := range strings.Split(string(res.Stdout), "\x00") {
		if f != "" {
			out = append(out, f)
		}
	}
	return out, nil
}

// looksLikeTest — файл похож на тест: каталог в пути из testDirs либо имя без
// расширения начинается или кончается на test, tests или spec (без учёта регистра).
func looksLikeTest(slashed string) bool {
	dir, name := path.Split(slashed)
	for _, seg := range strings.Split(strings.Trim(dir, "/"), "/") {
		if slices.Contains(testDirs, seg) {
			return true
		}
	}
	name = strings.ToLower(strings.TrimSuffix(name, path.Ext(name)))
	for _, w := range []string{"test", "tests", "spec"} {
		if strings.HasPrefix(name, w) || strings.HasSuffix(name, w) {
			return true
		}
	}
	return false
}
