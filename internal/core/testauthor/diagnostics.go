package testauthor

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

type Diagnostic struct {
	File    string `json:"file"`
	Line    int    `json:"line"`
	Message string `json:"message"`
}

var (
	location      = regexp.MustCompile(`^(vet: )?([^[:space:]][^:]*):([0-9]+):([0-9]+): (.+)$`)
	independent   = regexp.MustCompile(`^(declared and not used: [\pL_][\pL_\pN]*|"[^"]+" imported and not used|missing return)$`)
	wrongFormat   = regexp.MustCompile(`(?:^| )format %[^ ]+ has arg .+ of wrong type ([^ ]+)$`)
	nilArgument   = regexp.MustCompile(`^cannot use nil as string value in argument to ([\pL_][\pL_\pN]*)$`)
	containerType = regexp.MustCompile(`^(\*|\[[0-9]*\]|map\[(string|bool|byte|rune|u?int(8|16|32|64)?|uintptr|float(32|64)|complex(64|128))\])`)
)

type source struct {
	file *ast.File
	set  *token.FileSet
}

// Sources содержит только принятые тесты, до применения патчей кандидатов.
type Sources struct {
	files       map[string]source
	dir, module string
}

func ParseSources(files map[string][]byte, dir, module string) Sources {
	s := Sources{files: map[string]source{}, dir: dir, module: module}
	for name, data := range files {
		if !strings.HasSuffix(name, "_test.go") {
			continue
		}
		set := token.NewFileSet()
		f, err := parser.ParseFile(set, name, data, 0)
		if err == nil {
			s.files[name] = source{f, set}
		}
	}
	return s
}

func (s Sources) ownsType(name, typ string) bool {
	for {
		prefix := containerType.FindString(typ)
		if prefix == "" {
			break
		}
		typ = typ[len(prefix):]
	}
	f := s.files[name].file
	if i := strings.LastIndexByte(typ, '.'); i >= 0 {
		pkg := typ[:i]
		typ = typ[i+1:]
		sub := path.Dir(strings.TrimPrefix(name, s.dir+"/"))
		// Внешние тесты Go компилирует отдельным пакетом с суффиксом _test.
		expected := path.Join(s.module, sub)
		if strings.HasSuffix(f.Name.Name, "_test") {
			expected += "_test"
		}
		if s.module == "" || pkg != expected {
			return false
		}
	}
	if !token.IsIdentifier(typ) {
		return false
	}
	for p, other := range s.files {
		if path.Dir(p) == path.Dir(name) && other.file.Name.Name == f.Name.Name {
			obj := other.file.Scope.Lookup(typ)
			if obj != nil && obj.Kind == ast.Typ {
				t := obj.Decl.(*ast.TypeSpec)
				return t.TypeParams == nil && !t.Assign.IsValid()
			}
		}
	}
	return false
}

// Разрешение имён парсером ограничено этим файлом. Любая неоднозначность
// оставляет ошибку реализации за пределами разрешённой правки.
func (src source) ownHelper(line, col int, name string) bool {
	f := src.file
	obj := f.Scope.Lookup(name)
	if obj == nil || obj.Kind != ast.Fun {
		return false
	}
	fn, ok := obj.Decl.(*ast.FuncDecl)
	if !ok || fn.Recv != nil || fn.Type.TypeParams != nil {
		return false
	}
	var params []ast.Expr
	for _, p := range fn.Type.Params.List {
		if _, ok := p.Type.(*ast.Ellipsis); ok {
			return false
		}
		for range max(1, len(p.Names)) {
			params = append(params, p.Type)
		}
	}
	found := false
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || len(call.Args) != len(params) {
			return true
		}
		id, ok := call.Fun.(*ast.Ident)
		if !ok || id.Obj != obj {
			return true
		}
		for i, arg := range call.Args {
			pos := src.set.PositionFor(arg.Pos(), false)
			lit, ok := arg.(*ast.Ident)
			if !ok || lit.Name != "nil" || lit.Obj != nil || pos.Line != line || pos.Column != col {
				continue
			}
			if t, ok := params[i].(*ast.Ident); ok && t.Name == "string" && t.Obj == nil {
				found = true
			}
		}
		return true
	})
	return found
}

// Команда проекта может печатать произвольные строки с координатами.
// Без заголовка компилятора проверяем место объявления в самом тесте.
func (src source) declarationAt(line int, msg string) bool {
	at := func(pos token.Pos) bool { return src.set.PositionFor(pos, false).Line == line }
	found := false
	ast.Inspect(src.file, func(n ast.Node) bool {
		if found {
			return false
		}
		switch v := n.(type) {
		case *ast.Ident:
			if at(v.Pos()) && v.Obj != nil && v.Obj.Kind == ast.Var && v.Obj.Pos() == v.Pos() && msg == "declared and not used: "+v.Name {
				found = true
			}
		case *ast.ImportSpec:
			if at(v.Pos()) && v.Name == nil {
				value, err := strconv.Unquote(v.Path.Value)
				found = err == nil && msg == strconv.Quote(value)+" imported and not used"
			}
		case *ast.FuncDecl:
			found = msg == "missing return" && v.Type.Results != nil && v.Body != nil && at(v.Body.Rbrace)
		case *ast.FuncLit:
			found = msg == "missing return" && v.Type.Results != nil && at(v.Body.Rbrace)
		}
		return !found
	})
	return found
}

func (s Sources) Diagnostics(output string, extended bool) []Diagnostic {
	var result []Diagnostic
	compile := false
	for row := range strings.SplitSeq(output, "\n") {
		row = strings.TrimSuffix(row, "\r")
		if strings.HasPrefix(row, "# ") || strings.HasPrefix(row, "FAIL") {
			compile = strings.HasPrefix(row, "# ") && strings.HasSuffix(row, ".test]")
			continue
		}
		m := location.FindStringSubmatch(row)
		if m == nil || !pathIsLocal(m[2]) {
			continue
		}
		file := path.Join(s.dir, m[2])
		src, ok := s.files[file]
		if !ok {
			continue
		}
		line, err := strconv.Atoi(m[3])
		if err != nil || line < 1 || line > src.set.File(src.file.Pos()).LineCount() {
			continue
		}
		col, err := strconv.Atoi(m[4])
		if err != nil || col < 1 {
			continue
		}
		msg := m[5]
		accept := independent.MatchString(msg) && (compile || m[1] != "" || src.declarationAt(line, msg))
		if !accept && extended {
			if h := nilArgument.FindStringSubmatch(msg); h != nil {
				accept = src.ownHelper(line, col, h[1])
			}
		}
		if !accept && !compile && m[1] == "" {
			if typ := wrongFormat.FindStringSubmatch(msg); typ != nil {
				accept = s.ownsType(file, typ[1])
			}
		}
		d := Diagnostic{file, line, msg}
		if accept && !slices.Contains(result, d) {
			result = append(result, d)
		}
	}
	return result
}

func pathIsLocal(p string) bool {
	return !path.IsAbs(p) && !slices.Contains(strings.Split(p, "/"), "..")
}

// Common сохраняет порядок первого гейта, столбцы в сравнение не входят.
func (s Sources) Common(logs []string, extended bool) []Diagnostic {
	var common []Diagnostic
	for i, log := range logs {
		ds := s.Diagnostics(log, extended)
		if i == 0 {
			common = ds
		} else {
			common = slices.DeleteFunc(common, func(d Diagnostic) bool { return !slices.Contains(ds, d) })
		}
		if len(common) == 0 {
			break
		}
	}
	return common
}
