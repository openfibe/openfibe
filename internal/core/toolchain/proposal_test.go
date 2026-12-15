package toolchain

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/config"
)

// Change swarm-unknown-toolchain 1.3: проверка предложенного набора (спека chat-swarm,
// требования «Отказ в предложении набора», «Набор на карточке», «Предупреждения о наборе»).

func mavenTC(tests ...string) config.ToolchainConfig {
	return config.ToolchainConfig{Name: "custom", Check: "make check", Tests: tests}
}

// Сценарий «Проект на Maven»: число файлов под каждым шаблоном и в целом.
func TestCheckProposalCountsTestsPerPattern(t *testing.T) {
	repo := tcRepo(t, []string{"pom.xml", "src/main/java/A.java", "src/test/java/ATest.java", "src/test/java/BTest.java", "src/it/CIT.java"})
	p, err := CheckProposal(context.Background(), repo, "HEAD", mavenTC("src/test/**", "src/it/**", "docs/**"))
	if err != nil {
		t.Fatal(err)
	}
	want := []PatternCount{{"src/test/**", 2}, {"src/it/**", 1}, {"docs/**", 0}}
	if !slices.Equal(p.Tests, want) || p.TestFiles != 3 || p.Unprotected != 0 || len(p.UnprotectedSample) != 0 {
		t.Fatalf("proposal = %+v", p)
	}
}

// Сценарий «Шаблон мимо тестов»: тесты предложены в test/**, а лежат в src/test/.
func TestCheckProposalPatternMissesTests(t *testing.T) {
	repo := tcRepo(t, []string{"pom.xml", "src/test/java/ATest.java"})
	_, err := CheckProposal(context.Background(), repo, "HEAD", mavenTC("test/**"))
	if err == nil || !strings.Contains(err.Error(), `"test/**"`) {
		t.Fatalf("err = %v, want it to name the pattern test/**", err)
	}
}

// Сценарий «Скрытая вторая строка»: перевод строки в команде проверки.
func TestCheckProposalHiddenSecondLine(t *testing.T) {
	repo := tcRepo(t, []string{"pom.xml", "src/test/java/ATest.java"})
	for field, mut := range map[string]func(*config.ToolchainConfig){
		"toolchain.check": func(c *config.ToolchainConfig) { c.Check = "make check\nrm -rf ." },
		"toolchain.setup": func(c *config.ToolchainConfig) { c.Setup = "mvn -q\x1bfetch" },
		"toolchain.env":   func(c *config.ToolchainConfig) { c.Env = []string{"A=1\r\nB=2"} },
	} {
		tc := mavenTC("src/test/**")
		mut(&tc)
		_, err := CheckProposal(context.Background(), repo, "HEAD", tc)
		if err == nil || !strings.Contains(err.Error(), field) {
			t.Fatalf("%s: err = %v, want it to name the field", field, err)
		}
	}
}

// Правила ключа toolchain проверяются и здесь: набор без check отвергается.
func TestCheckProposalKeyRules(t *testing.T) {
	repo := tcRepo(t, []string{"src/test/java/ATest.java"})
	_, err := CheckProposal(context.Background(), repo, "HEAD", config.ToolchainConfig{Name: "custom", Tests: []string{"src/test/**"}})
	if err == nil || !strings.Contains(err.Error(), "toolchain.check") {
		t.Fatalf("err = %v", err)
	}
}

// Сценарий «Незащищённые тесты»: e2e/src/test/java/PayTest.java не под src/test/**.
func TestCheckProposalUnprotectedTests(t *testing.T) {
	repo := tcRepo(t, []string{"src/test/java/ATest.java", "e2e/src/test/java/PayTest.java", "src/main/java/Main.java"})
	p, err := CheckProposal(context.Background(), repo, "HEAD", mavenTC("src/test/**"))
	if err != nil {
		t.Fatal(err)
	}
	if p.Unprotected != 1 || !slices.Equal(p.UnprotectedSample, []string{"e2e/src/test/java/PayTest.java"}) {
		t.Fatalf("proposal = %+v", p)
	}
}

// Похожие на тест — по каталогу или имени без расширения; в пример — не больше пяти путей.
func TestCheckProposalUnprotectedLooksLikeTest(t *testing.T) {
	files := []string{"keep/ok_test.go"}
	for i := 0; i < 7; i++ {
		files = append(files, fmt.Sprintf("x/spec/f%d.rb", i))
	}
	files = append(files, "a/FooSpec.kt", "a/testHelper.py", "a/main.go", "a/contest.txt.bak")
	repo := tcRepo(t, files)
	p, err := CheckProposal(context.Background(), repo, "HEAD", mavenTC("keep/**"))
	if err != nil {
		t.Fatal(err)
	}
	// 7 в каталоге spec, FooSpec, testHelper; «main.go» не тест, «contest.txt.bak» — расширение .bak, имя «contest.txt».
	if p.Unprotected != 9 || len(p.UnprotectedSample) != 5 {
		t.Fatalf("unprotected = %d, sample = %v", p.Unprotected, p.UnprotectedSample)
	}
	for _, s := range p.UnprotectedSample {
		if strings.HasPrefix(s, "keep/") || s == "a/main.go" {
			t.Fatalf("sample contains %q", s)
		}
	}
}

// Невидимый или разворачивающий текст символ: на карточке команда выглядела бы не так, как выполняется.
func TestCheckProposalInvisibleCharacters(t *testing.T) {
	for _, r := range []rune{0x202E, 0x200B, 0x2066, 0x2028, 0x2029, 0xFEFF} {
		if !hasControl("make " + string(r) + "check") {
			t.Errorf("U+%04X is not rejected", r)
		}
	}
	if hasControl("make check -Dname=тест") {
		t.Error("ordinary text is rejected")
	}
}
