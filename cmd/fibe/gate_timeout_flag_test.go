package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// captureStderr подменяет os.Stderr на время fn и возвращает код и вывод.
func captureStderr(t *testing.T, fn func() int) (int, string) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stderr
	os.Stderr = w
	done := make(chan string)
	go func() {
		data, _ := io.ReadAll(r)
		done <- string(data)
	}()
	code := fn()
	os.Stderr = old
	_ = w.Close()
	out := <-done
	_ = r.Close()
	return code, out
}

func TestRunNegativeGateTimeoutIsUsageError(t *testing.T) {
	missingSpec := filepath.Join(t.TempDir(), "нет-такого.md")
	code, out := captureStderr(t, func() int {
		return cmdRun([]string{"--gate-timeout", "-1", "--spec", missingSpec, "--repo", t.TempDir()})
	})
	if code != 2 {
		t.Fatalf("fibe run --gate-timeout -1: ожидали код 2, получили %d\n%s", code, out)
	}
	if !strings.Contains(out, "--gate-timeout") || !strings.Contains(out, "-1") {
		t.Fatalf("сообщение должно называть флаг --gate-timeout и значение -1: %q", out)
	}
	if strings.Contains(out, "--spec") || strings.Contains(out, "нет-такого.md") {
		t.Fatalf("отрицательный срок должен отвергаться до чтения --spec: %q", out)
	}
}

func TestDoctorNegativeGateTimeoutIsUsageError(t *testing.T) {
	code, out := captureStderr(t, func() int {
		return cmdDoctor([]string{"--gate-timeout", "-1", "--repo", t.TempDir()})
	})
	if code != 2 {
		t.Fatalf("fibe doctor --gate-timeout -1: ожидали код 2, получили %d\n%s", code, out)
	}
	if !strings.Contains(out, "--gate-timeout") || !strings.Contains(out, "-1") {
		t.Fatalf("сообщение должно называть флаг --gate-timeout и значение -1: %q", out)
	}
}

// Допустимый срок разбирается: fibe run доходит до чтения --spec и падает на нём (код 1, не 2).
func TestRunAcceptsGateTimeoutFlag(t *testing.T) {
	missingSpec := filepath.Join(t.TempDir(), "нет-такого.md")
	code, out := captureStderr(t, func() int {
		return cmdRun([]string{"--gate-timeout", "1", "--spec", missingSpec, "--repo", t.TempDir()})
	})
	if code != 1 || !strings.Contains(out, "--spec") {
		t.Fatalf("fibe run --gate-timeout 1 с несуществующим --spec: ожидали код 1 и ошибку чтения --spec, получили %d\n%s", code, out)
	}
}

// funcDecl находит функцию верхнего уровня main.go.
func funcDecl(t *testing.T, file *ast.File, name string) *ast.FuncDecl {
	t.Helper()
	for _, d := range file.Decls {
		if fd, ok := d.(*ast.FuncDecl); ok && fd.Recv == nil && fd.Name.Name == name {
			return fd
		}
	}
	t.Fatalf("функция %s не найдена в main.go", name)
	return nil
}

// definesGateTimeoutFlag сообщает, объявляет ли функция флаг "gate-timeout".
func definesGateTimeoutFlag(fd *ast.FuncDecl) bool {
	found := false
	ast.Inspect(fd.Body, func(n ast.Node) bool {
		ce, ok := n.(*ast.CallExpr)
		if !ok || len(ce.Args) == 0 {
			return true
		}
		if lit, ok := ce.Args[0].(*ast.BasicLit); ok && lit.Kind == token.STRING {
			if v, err := strconv.Unquote(lit.Value); err == nil && v == "gate-timeout" {
				found = true
			}
		}
		return true
	})
	return found
}

// Тест исходников: флаг объявлен у run и doctor, срок уходит в RunSpec и в Doctor.
func TestGateTimeoutFlagIsWired(t *testing.T) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "main.go", nil, 0)
	if err != nil {
		t.Fatalf("разбор main.go: %v", err)
	}
	runFn := funcDecl(t, file, "cmdRun")
	doctorFn := funcDecl(t, file, "cmdDoctor")
	selectFn := funcDecl(t, file, "cmdSelect")
	if !definesGateTimeoutFlag(runFn) || !definesGateTimeoutFlag(doctorFn) {
		t.Fatalf("флаг --gate-timeout должен быть объявлен у cmdRun и cmdDoctor")
	}
	if definesGateTimeoutFlag(selectFn) {
		t.Fatalf("fibe select гейтов не запускает — флаг --gate-timeout ему не нужен")
	}

	hasGateTimeoutKey := false
	ast.Inspect(runFn.Body, func(n ast.Node) bool {
		cl, ok := n.(*ast.CompositeLit)
		if !ok {
			return true
		}
		sel, ok := cl.Type.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "RunSpec" {
			return true
		}
		for _, el := range cl.Elts {
			if kv, ok := el.(*ast.KeyValueExpr); ok {
				if id, ok := kv.Key.(*ast.Ident); ok && id.Name == "GateTimeout" {
					hasGateTimeoutKey = true
				}
			}
		}
		return true
	})
	if !hasGateTimeoutKey {
		t.Fatalf("cmdRun должен передавать срок гейта в RunSpec.GateTimeout")
	}

	// Срок доходит до движка полем DoctorOptions.GateTimeout (change doctor-cheap:
	// обе ветки doctor идут через DoctorWith).
	doctorTimeout := false
	ast.Inspect(doctorFn.Body, func(n ast.Node) bool {
		cl, ok := n.(*ast.CompositeLit)
		if !ok {
			return true
		}
		sel, ok := cl.Type.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "DoctorOptions" {
			return true
		}
		for _, el := range cl.Elts {
			if kv, ok := el.(*ast.KeyValueExpr); ok {
				if id, ok := kv.Key.(*ast.Ident); ok && id.Name == "GateTimeout" {
					doctorTimeout = true
				}
			}
		}
		return true
	})
	if !doctorTimeout {
		t.Fatalf("cmdDoctor должен передавать срок гейта в DoctorOptions.GateTimeout")
	}
}
