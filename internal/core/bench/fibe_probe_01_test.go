package bench_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/bench"
)

// probeLine строит строку набора с подменой отдельных полей.
func probeLine(commit, red, tests, pkgs string) string {
	return fmt.Sprintf(`{"id":"t1","commit":%q,"base":"abcdef0","msg":"m","tests":%s,"srcs":["a.go"],"pkgs":%s,"red":%q,"failing":[],"fix_lines":3}`,
		commit, tests, pkgs, red)
}

func TestProbeLoadTasksBoundaries(t *testing.T) {
	ok := []string{
		probeLine("abcdef0", "test", `["p/x_test.go"]`, `["./p"]`),
		probeLine(strings.Repeat("a", 40), "build", `["p/x_test.go"]`, `["./..."]`),
		probeLine("abcdef0", "test", `["p/x_test.go"]`, `["./a-b/c_d.e"]`),
	}
	for _, l := range ok {
		if _, err := bench.LoadTasks(strings.NewReader(l + "\n")); err != nil {
			t.Errorf("должна приниматься %s: %v", l, err)
		}
	}
	bad := map[string]string{
		"коммит 6 символов":    probeLine("abcdef", "test", `["p/x_test.go"]`, `["./p"]`),
		"коммит 41 символ":     probeLine(strings.Repeat("a", 41), "test", `["p/x_test.go"]`, `["./p"]`),
		"коммит заглавные":     probeLine("ABCDEF0", "test", `["p/x_test.go"]`, `["./p"]`),
		"red иное":             probeLine("abcdef0", "lint", `["p/x_test.go"]`, `["./p"]`),
		"tests пуст":           probeLine("abcdef0", "test", `[]`, `["./p"]`),
		"pkgs пуст":            probeLine("abcdef0", "test", `["p/x_test.go"]`, `[]`),
		"абсолютный тест":      probeLine("abcdef0", "test", `["/etc/x_test.go"]`, `["./p"]`),
		"неочищенный тест":     probeLine("abcdef0", "test", `["p//x_test.go"]`, `["./p"]`),
		"тест с ./":            probeLine("abcdef0", "test", `["./p/x_test.go"]`, `["./p"]`),
		"тест с .. внутри":     probeLine("abcdef0", "test", `["p/../x_test.go"]`, `["./p"]`),
		"пакет без ./":         probeLine("abcdef0", "test", `["p/x_test.go"]`, `["p"]`),
		"пакет с ..":           probeLine("abcdef0", "test", `["p/x_test.go"]`, `["./a/../b"]`),
		"пакет с пробелом":     probeLine("abcdef0", "test", `["p/x_test.go"]`, `["./a b"]`),
		"пакет с подстановкой": probeLine("abcdef0", "test", `["p/x_test.go"]`, `["./$(id)"]`),
	}
	for name, l := range bad {
		if _, err := bench.LoadTasks(strings.NewReader(l + "\n")); err == nil {
			t.Errorf("%s: набор должен отвергаться", name)
		} else if !strings.HasPrefix(err.Error(), "строка 1: ") {
			t.Errorf("%s: ошибка без префикса «строка 1: »: %v", name, err)
		}
	}
}

func TestProbeLoadTasksLineNumberCountsBlankLines(t *testing.T) {
	good := probeLine("abcdef0", "test", `["p/x_test.go"]`, `["./p"]`)
	badLine := strings.Replace(probeLine("abcdef0", "lint", `["p/x_test.go"]`, `["./p"]`), `"t1"`, `"t2"`, 1)
	in := good + "\n\n\n" + badLine + "\n"
	_, err := bench.LoadTasks(strings.NewReader(in))
	if err == nil || !strings.HasPrefix(err.Error(), "строка 4: ") {
		t.Fatalf("ожидалась ошибка «строка 4: », получено %v", err)
	}
}

func TestProbeLoadTasksUnknownFieldsAndOrder(t *testing.T) {
	l1 := `{"id":"b","commit":"abcdef0","base":"abcdef1","extra":{"x":1},"tests":["a_test.go"],"pkgs":["./"],"red":"test"}`
	l2 := strings.Replace(l1, `"id":"b"`, `"id":"a"`, 1)
	ts, err := bench.LoadTasks(strings.NewReader(l1 + "\n" + l2))
	if err != nil {
		t.Fatal(err)
	}
	if len(ts) != 2 || ts[0].ID != "b" || ts[1].ID != "a" {
		t.Fatalf("порядок файла нарушен: %+v", ts)
	}
}

func TestProbeGateCmdPackageOrder(t *testing.T) {
	g := bench.GateCmd(bench.Task{Pkgs: []string{"./z", "./a", "./..."}})
	want := "go build ./... && go vet ./z ./a ./... && go test -count=1 ./z ./a ./..."
	if g != want {
		t.Fatalf("гейт = %q", g)
	}
	if strings.Contains(g, "-timeout") {
		t.Fatal("гейт не должен задавать -timeout")
	}
}
