package skills_test

import (
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/skills"
)

func TestProbeParseEdges(t *testing.T) {
	in := "---\r\ndescription: d\r\ntriggers: [\"  \", \"\", \" Foo \"]\r\n---\r\n\r\n\nтело !`a b` и !`c`\r\nстрока !`не\nзакрыта`\n"
	s, err := skills.Parse("dir-name", []byte(in))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if s.Name != "dir-name" {
		t.Fatalf("пустой name берётся из каталога: %q", s.Name)
	}
	if len(s.Triggers) != 1 || strings.TrimSpace(s.Triggers[0]) != "Foo" {
		t.Fatalf("пустые триггеры отбрасываются: %q", s.Triggers)
	}
	if strings.HasPrefix(s.Body, "\n") || strings.Contains(s.Body, "\r") {
		t.Fatalf("тело: ведущие \\n срезаны, CRLF заменён: %q", s.Body)
	}
	if s.ShellCmds != 2 {
		t.Fatalf("многострочная вставка не считается, ShellCmds=%d", s.ShellCmds)
	}
}

func TestProbeParseErrors(t *testing.T) {
	cases := map[string]string{
		"нет фронтматтера": "# просто текст\n",
		"не закрыт":        "---\nname: x\nтело\n",
		"заглавные":        "---\nname: Bad\n---\n",
		"пробел":           "---\nname: a b\n---\n",
		"длинное":          "---\nname: " + strings.Repeat("a", 65) + "\n---\n",
		"yaml":             "---\nname: [\n---\n",
		"пробел перед ---": " ---\nname: x\n---\n",
	}
	for k, in := range cases {
		if _, err := skills.Parse("d", []byte(in)); err == nil {
			t.Errorf("%s: ожидали ошибку", k)
		}
	}
	for k, in := range map[string]string{
		"64 символа":  "---\nname: " + strings.Repeat("a", 64) + "\n---\n",
		"пустое тело": "---\nname: x\n---\n",
		"чужие поля":  "---\nname: x\nlicense: MIT\nallowed-tools: [a]\n---\nт\n",
	} {
		if _, err := skills.Parse("d", []byte(in)); err != nil {
			t.Errorf("%s: %v", k, err)
		}
	}
}
