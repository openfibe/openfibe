package skills

import (
	"slices"
	"testing"
)

// add-gui 5.9, спека app-settings «Скиллы»: экран показывает команды, которые
// станут выполняться после разрешения шелл-вставок; вставки в блоках кода — не команды.
func TestShellCommands(t *testing.T) {
	s, err := Parse("deploy", []byte("---\nname: deploy\ndescription: d\n---\nВетка: !`git branch --show-current`\n```\n!`rm -rf /`\n```\nСтатус: !`git status -s` и снова !`git branch --show-current`\n"))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"git branch --show-current", "git status -s", "git branch --show-current"}
	if !slices.Equal(s.ShellCommands, want) || s.ShellCmds != 3 {
		t.Errorf("команды: %q (%d)", s.ShellCommands, s.ShellCmds)
	}
}
