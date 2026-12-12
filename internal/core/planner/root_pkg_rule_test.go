package planner

import (
	"strings"
	"testing"
)

// autonomous-plan: пакет вида ./…; корень репозитория — "./". Живой прогон cheap
// (add-gui 5.6) потерял единственную попытку планировщика на pkgs = ["."].
func TestPlannerPromptRootPackage(t *testing.T) {
	p := BuildPrompt(PromptInput{Request: "Fix Reverse"})
	if !strings.Contains(p, `the package in the repository root is "./", never "."`) {
		t.Errorf("подсказки о корневом пакете нет:\n%s", p)
	}
	if !strings.Contains(schema(), `the root package is \"./\"`) {
		t.Errorf("в схеме нет корневого пакета:\n%s", schema())
	}
	if err := validatePkg(".", t.TempDir()); err == nil {
		t.Error(`"." прошёл валидатор: контракт autonomous-plan требует ./…`)
	}
}
