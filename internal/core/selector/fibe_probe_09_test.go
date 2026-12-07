package selector

import "testing"

// Команда ячейки: вложенные каталоги, кавычка в имени, файл без фильтра.
func TestProbeCellCmdEdges(t *testing.T) {
	src := []byte("package p_test\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) {}\n")
	want := "go test -count=1 -run '^(TestA)$' './a/b c/d'"
	if got := probeCellCmd("a/b c/d/fibe_probe_01_test.go", src); got != want {
		t.Errorf("вложенный каталог: %q, want %q", got, want)
	}
	want = `go test -count=1 -run '^(TestA)$' './it'\''s'`
	if got := probeCellCmd("it's/fibe_probe_01_test.go", src); got != want {
		t.Errorf("кавычка: %q, want %q", got, want)
	}
	// Непарсящийся файл — без -run.
	if got := probeCellCmd("fibe_probe_01_test.go", []byte("не go")); got != "go test -count=1 ." {
		t.Errorf("корень без фильтра: %q", got)
	}
	if got := probeCellCmd("sub/fibe_probe_01_test.go", []byte("не go")); got != "go test -count=1 './sub'" {
		t.Errorf("каталог без фильтра: %q", got)
	}
	if got := shellQuote(""); got != "''" {
		t.Errorf("shellQuote(\"\") = %q", got)
	}
	if got := shellQuote("''"); got != `''\'''\'''` {
		t.Errorf("shellQuote(двойная кавычка) = %q", got)
	}
}
