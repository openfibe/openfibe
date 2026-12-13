package planner

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/toolchain"
)

// swarm-subprojects: выбор подпроекта планировщиком.

// subprojects — подпроекты frontend (node) и svc/api (go), как их строит toolchain.
func subprojects(t *testing.T) []toolchain.Toolchain {
	t.Helper()
	dir := t.TempDir()
	for _, f := range []string{"frontend/package.json", "svc/api/go.mod", "svc/api/handler/h.go"} {
		p := filepath.Join(dir, f)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("package handler\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	gitInit(t, dir)
	ps, err := toolchain.Projects(t.Context(), dir, "")
	if err != nil || len(ps) != 2 {
		t.Fatalf("projects: %v %v", ps, err)
	}
	return ps
}

// Спека autonomous-plan «Пакеты Go подпроекта».
func TestValidateSubprojectPkgs(t *testing.T) {
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, "svc/api/handler"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "svc/api/handler/h.go"), []byte("package handler\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tc := goSubproject("svc/api")
	p := validPlan()
	p.Project = "svc/api"
	p.Pkgs = []string{"./handler"}
	if errs := ValidateFor(p, repo, &tc); len(errs) != 0 {
		t.Fatalf("valid subproject plan: %s", errText(errs))
	}
	if got, want := p.GateCommandFor(&tc), "cd './svc/api' && go build ./... && go vet ./handler && go test -count=1 ./handler"; got != want {
		t.Fatalf("GateCommandFor = %q, want %q", got, want)
	}
	// Пакет от корня репозитория — не пакет подпроекта.
	p.Pkgs = []string{"./svc/api/handler"}
	if errs := ValidateFor(p, repo, &tc); !strings.Contains(errText(errs), "pkgs") {
		t.Fatalf("root-relative package must be rejected: %s", errText(errs))
	}
	// gate_cmd конфига исполняется в корне, как раньше.
	p.Pkgs, p.GateCmd = nil, "make check"
	if got := p.GateCommandFor(&tc); got != "make check" {
		t.Fatalf("GateCommandFor with gate_cmd = %q", got)
	}
	if got := p.GateCommandFor(nil); got != "make check" {
		t.Fatalf("GateCommandFor(nil) = %q", got)
	}
}

func goSubproject(dir string) toolchain.Toolchain {
	tc, _ := toolchain.Builtin("go")
	tc.Dir = dir
	return tc
}

// Спека autonomous-plan «Подпроект не из списка».
func TestValidateProject(t *testing.T) {
	ps := subprojects(t)
	p := validPlan()
	p.Project = "frontend"
	tc, err := ValidateProject(p, ps)
	if err != nil || tc.Name != "node" || tc.Dir != "frontend" {
		t.Fatalf("frontend: %+v %v", tc, err)
	}
	for _, bad := range []string{"other", ""} {
		p.Project = bad
		if _, err := ValidateProject(p, ps); err == nil || !strings.HasPrefix(err.Error(), "project:") {
			t.Fatalf("project %q: %v", bad, err)
		}
	}
}

// Спека autonomous-plan «Промпт и схема с подпроектами».
func TestPromptAndSchemaWithProjects(t *testing.T) {
	ps := subprojects(t)
	prompt := BuildPrompt(PromptInput{Request: "fix the page", Slider: "balanced", Projects: ps, ProjectsTotal: len(ps)})
	for _, w := range []string{"frontend (node)", "svc/api (go)", "project"} {
		if !strings.Contains(prompt, w) {
			t.Fatalf("prompt lacks %q:\n%s", w, prompt)
		}
	}
	var s struct {
		Properties map[string]struct {
			Enum []string `json:"enum"`
		} `json:"properties"`
		Required []string `json:"required"`
	}
	if err := json.Unmarshal([]byte(SchemaForProjects(ps)), &s); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(s.Properties["project"].Enum, []string{"frontend", "svc/api"}) || !slices.Contains(s.Required, "project") || !slices.Contains(s.Required, "pkgs") {
		t.Fatalf("schema: %+v", s)
	}
	// В схеме не больше ProjectLimit каталогов, промпт называет общее число.
	var many []toolchain.Toolchain
	for i := range ProjectLimit + 5 {
		tc := ps[0]
		tc.Dir = fmt.Sprintf("p%03d", i)
		many = append(many, tc)
	}
	if err := json.Unmarshal([]byte(SchemaForProjects(many)), &s); err != nil || len(s.Properties["project"].Enum) != ProjectLimit {
		t.Fatalf("schema enum of %d, err %v", len(s.Properties["project"].Enum), err)
	}
	prompt = BuildPrompt(PromptInput{Request: "x", Projects: many, ProjectsTotal: len(many)})
	if !strings.Contains(prompt, fmt.Sprintf("first %d of %d", ProjectLimit, len(many))) || strings.Contains(prompt, fmt.Sprintf("p%03d", ProjectLimit)) {
		t.Fatalf("prompt must list only the first %d projects and name the total", ProjectLimit)
	}
	// Старые планы без project читаются, корневой план поле не пишет.
	raw, _ := json.Marshal(validPlan())
	if strings.Contains(string(raw), "project") {
		t.Fatalf("root plan JSON has project: %s", raw)
	}
}

// gitInit — репозиторий с одним коммитом всех файлов dir.
func gitInit(t *testing.T, dir string) {
	t.Helper()
	for _, args := range [][]string{{"init", "-q"}, {"add", "-A"}, {"commit", "-q", "-m", "init"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
}

// Единственный Go-подпроект (ревью): промпт, схема и ошибка пакета называют
// каталог подпроекта, пакеты отсчитываются от него.
func TestSingleGoSubprojectPlanner(t *testing.T) {
	tc := goSubproject("backend")
	prompt := BuildPrompt(PromptInput{Request: "fix", Toolchain: &tc})
	if !strings.Contains(prompt, "relative to the project directory backend/") {
		t.Fatalf("prompt does not name the project directory:\n%s", prompt)
	}
	if s := SchemaFor(&tc); !strings.Contains(s, "backend/") {
		t.Fatalf("schema does not name the project directory: %s", s)
	}
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, "backend/handler"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "backend/handler/h.go"), []byte("package handler\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	p := validPlan()
	p.Pkgs = []string{"./backend/handler"}
	if errs := ValidateFor(p, repo, &tc); !strings.Contains(errText(errs), "project directory backend/") {
		t.Fatalf("error does not name the project directory: %s", errText(errs))
	}
	p.Pkgs = []string{"./handler"}
	if errs := ValidateFor(p, repo, &tc); len(errs) != 0 {
		t.Fatalf("valid: %s", errText(errs))
	}
	// У корневого go — прежние тексты.
	g, _ := toolchain.Builtin("go")
	if SchemaFor(&g) != JSONSchema || strings.Contains(BuildPrompt(PromptInput{Request: "fix", Toolchain: &g}), "project directory") {
		t.Fatal("root go prompt or schema changed")
	}
}
