package skills_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"strconv"
	"strings"
	"testing"
	"unicode"
)

// Зонд: в строковых литералах skills.go кириллица допустима только в skillBlockHeader.
func TestProbeNoCyrillicLiterals_skills(t *testing.T) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "skills.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	ast.Inspect(f, func(n ast.Node) bool {
		if vs, ok := n.(*ast.ValueSpec); ok {
			for _, nm := range vs.Names {
				if nm.Name == "skillBlockHeader" {
					return false
				}
			}
		}
		bl, ok := n.(*ast.BasicLit)
		if !ok || bl.Kind != token.STRING {
			return true
		}
		s, err := strconv.Unquote(bl.Value)
		if err != nil {
			return true
		}
		for _, r := range s {
			if unicode.Is(unicode.Cyrillic, r) {
				t.Errorf("%s: russian literal %q", fset.Position(bl.Pos()), s)
				break
			}
		}
		return true
	})
}

// Заголовок блока для модели остаётся русским.
func TestProbeSkillHeaderStaysRussian(t *testing.T) {
	src, err := os.ReadFile("skills.go")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(src), `"\n\n## Скиллы проекта\n\nСледуй указаниям скиллов ниже. "`) {
		t.Fatal("skillBlockHeader must stay Russian byte for byte")
	}
}
