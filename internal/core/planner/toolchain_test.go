package planner

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/toolchain"
)

// swarm-any-language: план по набору инструментов.

func tcpPlan() Plan {
	return Plan{Class: "bugfix", Workflow: WorkflowBestOfN, GateMode: "red_green", Task: "fix slug"}
}

// «План в проекте не на Go».
func TestValidateNonGoPlanWithoutGate(t *testing.T) {
	py, _ := toolchain.Builtin("python")
	if errs := ValidateFor(tcpPlan(), t.TempDir(), &py); len(errs) != 0 {
		t.Fatalf("errs = %v", errs)
	}
	if GateCommand := tcpPlan().GateCommand(); GateCommand != "" {
		t.Fatalf("gate = %q, want empty: the run takes the toolchain check", GateCommand)
	}
	// У go план без гейта по-прежнему ошибка.
	if errs := ValidateFor(tcpPlan(), t.TempDir(), nil); len(errs) != 1 {
		t.Fatalf("go errs = %v", errs)
	}
}

// «Пакеты Go в проекте не на Go».
func TestValidateNonGoRejectsPkgs(t *testing.T) {
	node, _ := toolchain.Builtin("node")
	p := tcpPlan()
	p.Pkgs = []string{"./src"}
	errs := ValidateFor(p, t.TempDir(), &node)
	if len(errs) != 1 || !strings.Contains(errs[0].Error(), "pkgs") {
		t.Fatalf("errs = %v", errs)
	}
}

func TestSchemaForNonGo(t *testing.T) {
	node, _ := toolchain.Builtin("node")
	var s struct {
		Properties map[string]any `json:"properties"`
		Required   []string       `json:"required"`
	}
	if err := json.Unmarshal([]byte(SchemaFor(&node)), &s); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Properties["pkgs"]; ok || strings.Contains(strings.Join(s.Required, ","), "pkgs") {
		t.Fatalf("schema has pkgs: %+v", s)
	}
	g, _ := toolchain.Builtin("go")
	if SchemaFor(&g) != JSONSchema || SchemaFor(nil) != JSONSchema {
		t.Fatal("go schema changed")
	}
}

// Правило о тестах в промпте — по набору; у go промпт прежний.
func TestPromptTestsRuleByToolchain(t *testing.T) {
	node, _ := toolchain.Builtin("node")
	for _, prev := range [][]string{nil, {"pkgs: bad"}} {
		p := BuildPrompt(PromptInput{Request: "r", Toolchain: &node, PrevErrors: prev})
		if !strings.Contains(p, "**/*.test.*") || strings.Contains(p, "_test.go") || strings.Contains(p, "pkgs: the Go packages") ||
			!strings.Contains(p, "never ask to edit or extend them") || !strings.Contains(p, "ask for a new test file") || !strings.Contains(p, "npm test") {
			t.Fatalf("prompt:\n%s", p)
		}
	}
	g, _ := toolchain.Builtin("go")
	if BuildPrompt(PromptInput{Request: "r", Toolchain: &g}) != BuildPrompt(PromptInput{Request: "r"}) {
		t.Fatal("go prompt changed")
	}
}

// Ошибка gate_cmd у проекта не на Go не советует pkgs: повтор с pkgs отверг бы
// валидатор, а каждый повтор — платный вызов.
func TestCheckPolicyGateCmdHintByToolchain(t *testing.T) {
	p := tcpPlan()
	p.GateCmd = "make test"
	errs := CheckPolicy(p, Policy{NoPkgs: true})
	if len(errs) != 1 || strings.Contains(errs[0].Error(), "pkgs") || !strings.Contains(errs[0].Error(), "toolchain") {
		t.Fatalf("non-go errs = %v", errs)
	}
	if errs := CheckPolicy(p, Policy{}); len(errs) != 1 || !strings.Contains(errs[0].Error(), "pkgs") {
		t.Fatalf("go errs = %v", errs)
	}
}
