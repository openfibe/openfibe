package skills_test

import (
	"testing"

	"github.com/openfibe/openfibe/internal/core/skills"
)

// Зонд: вид ограждения должен совпадать, незакрытый блок тянется до конца.
func TestProbeFenceKindsAndUnclosed(t *testing.T) {
	cases := []struct {
		name string
		body string
		want int
	}{
		{"тильды внутри бэктиков", "```\n~~~\n!`a`\n~~~\n!`b`\n```\n!`c`\n", 1},
		{"незакрытый блок", "!`x`\n~~~\n!`y`\n!`z`\n", 1},
		{"бэктики внутри тильд", "~~~\n!`a`\n```\n!`b`\n~~~\n!`c`\n", 1},
	}
	for _, c := range cases {
		s, err := skills.Parse("d", []byte("---\nname: d\n---\n"+c.body))
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if s.ShellCmds != c.want {
			t.Fatalf("%s: ждали %d вставок вне блоков, получили %d", c.name, c.want, s.ShellCmds)
		}
	}
}
