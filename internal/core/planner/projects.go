package planner

// Выбор подпроекта планировщиком (swarm-subprojects): список подпроектов в
// промпте, поле project схемы — перечень их каталогов.

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/openfibe/openfibe/internal/core/toolchain"
)

// ProjectLimit — сколько подпроектов получает планировщик.
const ProjectLimit = 100

// Offered — подпроекты, которые получает планировщик: первые ProjectLimit.
func Offered(ps []toolchain.Toolchain) []toolchain.Toolchain {
	if len(ps) > ProjectLimit {
		return ps[:ProjectLimit]
	}
	return ps
}

// SchemaForProjects — схема ответа с полем project: перечень каталогов
// предложенных подпроектов; pkgs — пакеты Go от каталога подпроекта.
func SchemaForProjects(ps []toolchain.Toolchain) string {
	m := schemaMap()
	if m == nil {
		return ""
	}
	dirs := []string{}
	for _, p := range Offered(ps) {
		dirs = append(dirs, p.Dir)
	}
	props, _ := m["properties"].(map[string]any)
	props["pkgs"] = map[string]any{
		"type":        "array",
		"description": "for a go project: Go packages relative to the project directory, of the form ./path or ./path/...; the project directory itself is \"./\"; empty for other toolchains",
		"items":       map[string]any{"type": "string"},
	}
	props["project"] = map[string]any{
		"type":        "string",
		"description": "directory of the repository project the task belongs to",
		"enum":        dirs,
	}
	req, _ := m["required"].([]any)
	m["required"] = append(req, "project")
	raw, err := json.Marshal(m)
	if err != nil {
		return ""
	}
	return string(raw)
}

// schemaMap — схема с pkgs как изменяемый объект; nil — сбой разбора.
func schemaMap() map[string]any {
	var m map[string]any
	if err := json.Unmarshal([]byte(schemaWith(true)), &m); err != nil {
		return nil
	}
	return m
}

// schemaWithPkgs — схема набора go с другим описанием pkgs (единственный подпроект).
func schemaWithPkgs(desc string) string {
	m := schemaMap()
	if m == nil {
		return ""
	}
	props, _ := m["properties"].(map[string]any)
	props["pkgs"] = map[string]any{"type": "array", "description": desc, "items": map[string]any{"type": "string"}}
	raw, err := json.Marshal(m)
	if err != nil {
		return ""
	}
	return string(raw)
}

// ValidateProject — набор подпроекта плана; ошибка называет project.
func ValidateProject(p Plan, ps []toolchain.Toolchain) (*toolchain.Toolchain, error) {
	if strings.TrimSpace(p.Project) == "" {
		return nil, errors.New("project: choose the project the task belongs to")
	}
	for _, tc := range Offered(ps) {
		if tc.Dir == p.Project {
			return &tc, nil
		}
	}
	return nil, fmt.Errorf("project: %q is not one of the repository projects", p.Project)
}

// writeProjectRules — раздел промпта о подпроектах: список, правила гейта и тестов.
func writeProjectRules(b *strings.Builder, in PromptInput) {
	offered := Offered(in.Projects)
	total := max(in.ProjectsTotal, len(in.Projects))
	b.WriteString("The repository has several projects and no project in its root. Choose the one the task belongs to and set project to its directory")
	if total > len(offered) {
		fmt.Fprintf(b, " (the first %d of %d projects are listed)", len(offered), total)
	}
	b.WriteString(":\n")
	var names []string
	for _, p := range offered {
		fmt.Fprintf(b, "- %s (%s)\n", p.Dir, p.Name)
		if !containsString(names, p.Name) {
			names = append(names, p.Name)
		}
	}
	b.WriteString("The swarm works in one project: its check runs in the project directory. If the task needs several projects, choose the one where its main change is.\n\n")

	b.WriteString("Gate rules:\n")
	b.WriteString("- for a go project, pkgs are the Go packages affected by the task, relative to the project directory, of the form ./path or ./path/...; the package in the project directory is \"./\";\n")
	b.WriteString("- for other toolchains leave pkgs empty: the gate is the check command of the project toolchain;\n")
	if strings.TrimSpace(in.ConfigGateCmd) != "" {
		b.WriteString("- the repository sets gate_cmd: ")
		b.WriteString(in.ConfigGateCmd)
		b.WriteString(" — it runs in the repository root and is the gate of every project without pkgs; propose it verbatim or leave gate_cmd empty, any other gate_cmd is not allowed;\n")
	} else {
		b.WriteString("- leave gate_cmd empty: the configuration does not set it;\n")
	}
	b.WriteString("- gate_mode regression is only for refactoring that does not change behavior; it is not allowed for bugfix and feature.\n\n")

	b.WriteString("Task text rules:\n")
	b.WriteString("- name the project directory in the task text;\n")
	b.WriteString("- the test files already in the repository are frozen: a candidate that changes them is disqualified, so never ask to edit or extend them;\n")
	b.WriteString("- if the task needs tests, ask for a new test file inside the project directory and give it a name that does not exist yet;\n")
	for _, n := range names {
		if tc, ok := toolchain.Builtin(n); ok && tc.TestHint != "" {
			fmt.Fprintf(b, "- %s: %s\n", n, tc.TestHint)
		}
	}
	b.WriteString("\n")
}
