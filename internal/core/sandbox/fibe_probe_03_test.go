package sandbox_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strconv"
	"testing"
	"unicode"
)

// Зонд: в строковых литералах sandbox.go не должно остаться кириллицы.
func TestProbeNoCyrillicLiterals_sandbox(t *testing.T) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "sandbox.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	ast.Inspect(f, func(n ast.Node) bool {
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
