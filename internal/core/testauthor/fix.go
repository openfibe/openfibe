package testauthor

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/build/constraint"
	"go/parser"
	"go/token"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/openfibe/openfibe/internal/core/gitx"
)

const formatRule = "- Print structs, slices of structs and maps with %+v, never %q or %s."

type Correction struct {
	Frozen string
	Files  map[string][]byte
	Errors []Diagnostic
}

func (c Correction) prompt(task string) string {
	var b strings.Builder
	b.WriteString("You are the test author (test_author). Fix only the listed errors in the named test files. Do not change the implementation or other files. Do not remove, weaken or skip checks. Preserve side effects, including calls that create tasks or start turns, when removing unused assignments. Do not commit. The implementation is absent here.\n" + formatRule + "\nTask:\n" + task + "\nErrors:\n")
	for _, d := range c.Errors {
		fmt.Fprintf(&b, "%s:%d: %s\n", d.File, d.Line, d.Message)
	}
	return b.String()
}

type declaration struct{ dir, pkg, name string }

// Учитываем только новые объявления, которых не будет на гейте.
// Утраченная правка существующего помощника не удаляет его объявление.
func declarations(files map[string][]byte) map[declaration]string {
	out := map[declaration]string{}
	for p, data := range files {
		if !strings.HasSuffix(p, ".go") {
			continue
		}
		f, _ := parser.ParseFile(token.NewFileSet(), p, data, 0)
		if f == nil || f.Scope == nil {
			continue
		}
		for name := range f.Scope.Objects {
			out[declaration{path.Dir(p), f.Name.Name, name}] = p
		}
	}
	return out
}

func (c Correction) collect(ctx context.Context, ws *gitx.Workspace, changes gitx.WorkspaceChanges, a *Attempt) (map[string][]byte, string, error) {
	files := maps.Clone(c.Files)
	a.Files = slices.Sorted(maps.Keys(files))
	allowed := map[string]bool{}
	for _, d := range c.Errors {
		if _, ok := files[d.File]; ok {
			allowed[d.File] = true
		}
	}
	discarded := map[string][]byte{}
	changed := false
	var failures []string
	for _, p := range changes.Deleted {
		if allowed[p] {
			failures = append(failures, "deleted test "+p)
		} else {
			a.IgnoredFiles = append(a.IgnoredFiles, p)
		}
	}
	for _, p := range slices.Concat(changes.Added, changes.Modified) {
		if !allowed[p] {
			a.IgnoredFiles = append(a.IgnoredFiles, p)
			if !strings.HasSuffix(p, ".go") {
				continue
			}
		}
		data, err := ws.ReadStaged(ctx, p)
		if errors.Is(err, gitx.ErrNotRegularFile) {
			if allowed[p] {
				failures = append(failures, "not a regular test file: "+p)
			}
			continue
		}
		if err != nil {
			return nil, "", fmt.Errorf("read test correction %s: %w", p, err)
		}
		if !allowed[p] {
			discarded[p] = data
			continue
		}
		if !bytes.Equal(files[p], data) {
			changed = true
			files[p] = data
		}
	}
	slices.Sort(a.IgnoredFiles)
	if len(failures) > 0 {
		return files, strings.Join(failures, "; "), nil
	}
	if !changed {
		return files, "test not changed", nil
	}
	lost := declarations(discarded)
	if len(lost) > 0 {
		kept := maps.Clone(files)
		for _, p := range changes.Modified {
			if _, ok := discarded[p]; !ok || kept[p] != nil {
				continue
			}
			data, err := ws.ReadBaseFile(ctx, p)
			if err != nil {
				return nil, "", err
			}
			kept[p] = data
		}
		for id := range declarations(kept) {
			delete(lost, id)
		}
	}
	for _, p := range a.Files {
		if !allowed[p] {
			continue
		}
		if reason := checkFile(p, c.Files[p], files[p], lost); reason != "" {
			return files, p + ": " + reason, nil
		}
	}
	return files, "", nil
}

type safeguards struct {
	tests           map[string]bool
	checks, skips   int
	testChecks      map[string]int
	returns         map[string]int
	invalidReceiver bool
	constraints     []string
}

func receiverName(e ast.Expr) string {
	switch x := ast.Unparen(e).(type) {
	case *ast.StarExpr:
		return receiverName(x.X)
	case *ast.IndexExpr:
		return receiverName(x.X)
	case *ast.IndexListExpr:
		return receiverName(x.X)
	case *ast.Ident:
		return x.Name
	}
	return "?"
}

// Привязка к параметру через AST позволяет переименовать t, но не заменить
// вызов t.Fatal на logger.Error или на одноимённый метод затенившей t переменной.
func testParameter(e ast.Expr, pkg string) bool {
	if ptr, ok := ast.Unparen(e).(*ast.StarExpr); ok {
		e = ptr.X
	}
	var typ string
	switch x := ast.Unparen(e).(type) {
	case *ast.SelectorExpr:
		prefix, ok := x.X.(*ast.Ident)
		if !ok || prefix.Name != pkg {
			return false
		}
		typ = x.Sel.Name
	case *ast.Ident:
		if pkg != "." {
			return false
		}
		typ = x.Name
	}
	return typ == "T" || typ == "B" || typ == "TB" || typ == "F"
}

func safeguardsFor(f *ast.File) safeguards {
	g := safeguards{tests: map[string]bool{}, returns: map[string]int{}, testChecks: map[string]int{}}
	pkg := "testing"
	for _, imp := range f.Imports {
		if strings.Trim(imp.Path.Value, "\"`") == "testing" && imp.Name != nil {
			pkg = imp.Name.Name
		}
	}
	params := map[*ast.Object]string{}
	remember := func(scope string, ft *ast.FuncType) {
		index := 0
		for _, field := range ft.Params.List {
			for _, id := range field.Names {
				if id.Obj != nil && testParameter(field.Type, pkg) {
					params[id.Obj] = fmt.Sprintf("%s:%d", scope, index)
				}
				index++
			}
		}
	}
	for _, group := range f.Comments {
		for _, c := range group.List {
			if constraint.IsGoBuild(c.Text) || constraint.IsPlusBuild(c.Text) {
				g.constraints = append(g.constraints, c.Text)
			}
		}
	}
	// Возвраты в помощниках с результатом могут исправлять missing return.
	var walk func(ast.Node, string, bool)
	walk = func(root ast.Node, scope string, count bool) {
		closure := 0
		ast.Inspect(root, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.FuncDecl:
				test := x.Recv == nil && strings.HasPrefix(x.Name.Name, "Test")
				if test && x.Body != nil {
					g.tests[x.Name.Name] = true
				}
				if x.Body != nil {
					key := x.Name.Name
					if x.Recv != nil {
						if x.Recv.NumFields() != 1 {
							g.invalidReceiver = true
							return false
						}
						key = receiverName(x.Recv.List[0].Type) + "." + key
					}
					remember(key, x.Type)
					walk(x.Body, key, test || x.Type.Results == nil)
				}
				return false
			case *ast.FuncLit:
				closure++
				key := fmt.Sprintf("%s#%d", scope, closure)
				remember(key, x.Type)
				walk(x.Body, key, x.Type.Results == nil)
				return false
			case *ast.ReturnStmt:
				if count {
					g.returns[scope]++
				}
			case *ast.CallExpr:
				var method, receiver string
				switch fn := ast.Unparen(x.Fun).(type) {
				case *ast.SelectorExpr:
					method = fn.Sel.Name
					if id, ok := ast.Unparen(fn.X).(*ast.Ident); ok {
						receiver = params[id.Obj]
					}
				case *ast.Ident:
					if fn.Name == "Exit" || fn.Name == "Goexit" {
						method = fn.Name
					}
				}
				switch method {
				case "Error", "Errorf", "Fatal", "Fatalf", "Fail", "FailNow":
					g.checks++
					if receiver != "" {
						g.testChecks[receiver]++
					}
				case "Skip", "Skipf", "SkipNow", "Goexit", "Exit":
					g.skips++
				}
			}
			return true
		})
	}
	walk(f, "", false)
	return g
}

func checkFile(name string, before, after []byte, discarded map[declaration]string) string {
	parse := func(p string, data []byte) (*ast.File, error) {
		return parser.ParseFile(token.NewFileSet(), p, data, parser.ParseComments)
	}
	old, err := parse(name, before)
	if err != nil {
		return err.Error()
	}
	next, err := parse(name, after)
	if err != nil {
		return "syntax error: " + err.Error()
	}
	a, b := safeguardsFor(old), safeguardsFor(next)
	switch {
	case b.invalidReceiver:
		return "invalid method receiver"
	case old.Name.Name != next.Name.Name:
		return "package changed"
	case !slices.Equal(a.constraints, b.constraints):
		return "build constraints changed"
	case b.checks < a.checks:
		return "removed a check"
	case b.skips > a.skips:
		return "added Skip or exit"
	}
	for receiver, n := range a.testChecks {
		if b.testChecks[receiver] < n {
			return "removed a check on a testing parameter"
		}
	}
	for scope, n := range b.returns {
		if n > a.returns[scope] {
			return "added early return in " + scope
		}
	}
	for test := range a.tests {
		if !b.tests[test] {
			return "removed " + test
		}
	}
	for _, id := range next.Unresolved {
		p, missing := discarded[declaration{path.Dir(name), next.Name.Name, id.Name}]
		if missing && !slices.ContainsFunc(old.Unresolved, func(prev *ast.Ident) bool { return prev.Name == id.Name }) {
			return "depends on discarded " + id.Name + " in " + p
		}
	}
	return ""
}
