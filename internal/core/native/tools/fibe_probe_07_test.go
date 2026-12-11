package tools_test

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/native/tools"
)

var cyr07 = regexp.MustCompile(`[\x{0400}-\x{04FF}]`)

// Зонд: описания и схемы всех инструментов — без кириллицы, схемы остаются валидным JSON; ключевые описания дословно.
func TestProbe07SpecsEnglish(t *testing.T) {
	s, err := tools.New(tools.Options{Root: t.TempDir(), Mode: executor.ModeImplement})
	if err != nil {
		t.Fatal(err)
	}
	specs := s.Specs()
	if len(specs) != 7 {
		t.Fatalf("specs: %d", len(specs))
	}
	desc := map[string]string{}
	for _, sp := range specs {
		desc[sp.Name] = sp.Description
		if cyr07.MatchString(sp.Description) || cyr07.MatchString(string(sp.InputSchema)) {
			t.Errorf("%s: Cyrillic in spec", sp.Name)
		}
		var v map[string]any
		if err := json.Unmarshal(sp.InputSchema, &v); err != nil {
			t.Errorf("%s: schema invalid: %v", sp.Name, err)
		}
	}
	if desc["attempt_completion"] != "Finish the agent's work and report the summary." {
		t.Errorf("attempt_completion: %q", desc["attempt_completion"])
	}
	if desc["glob"] != "Find files by a path pattern; a ** segment matches any number of directories." {
		t.Errorf("glob: %q", desc["glob"])
	}
	if !strings.Contains(desc["terminal"], "`go` works without network access, `go get` and `go install` are unavailable; `rm` deletes only files you created with write_file.") ||
		!strings.Contains(desc["terminal"], "composition (;, &&, |, >) is forbidden") {
		t.Errorf("terminal: %q", desc["terminal"])
	}
	for _, sp := range specs {
		if sp.Name == "read_file" && !strings.Contains(string(sp.InputSchema), `"description":"number of lines, 0 means to the end of the file"`) {
			t.Errorf("read_file schema: %s", sp.InputSchema)
		}
	}
	ro, _ := tools.New(tools.Options{Root: t.TempDir(), Mode: executor.ModeReadOnly})
	if len(ro.Specs()) != 5 {
		t.Errorf("readonly specs: %d", len(ro.Specs()))
	}
}
