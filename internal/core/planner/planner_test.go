package planner

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/store"
)

// add-plan-and-do: план, валидатор, промпт планировщика (design §1).

// plRepo — каталог-репозиторий: calc/calc.go, empty/ (без .go), sub/deep/x.go, main.go в корне.
func plRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{
		"main.go":         "package main\n",
		"calc/calc.go":    "package calc\n",
		"empty/README.md": "нет кода\n",
		"sub/deep/x.go":   "package deep\n",
	}
	for name, content := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func validPlan() Plan {
	return Plan{
		Class:     "bugfix",
		Workflow:  WorkflowBestOfN,
		GateMode:  "red_green",
		Pkgs:      []string{"./calc"},
		Task:      "Почини функцию Add",
		Rationale: "дефект в calc",
	}
}

func errText(errs []error) string {
	var parts []string
	for _, e := range errs {
		parts = append(parts, e.Error())
	}
	return strings.Join(parts, "\n")
}

// --- схема ---

func TestJSONSchemaShape(t *testing.T) {
	var s struct {
		Type       string   `json:"type"`
		Required   []string `json:"required"`
		Properties map[string]struct {
			Type  string   `json:"type"`
			Enum  []string `json:"enum"`
			Items *struct {
				Type string `json:"type"`
			} `json:"items"`
		} `json:"properties"`
	}
	if err := json.Unmarshal([]byte(JSONSchema), &s); err != nil {
		t.Fatalf("JSONSchema — невалидный JSON: %v", err)
	}
	if s.Type != "object" {
		t.Fatalf("type = %q", s.Type)
	}
	req := append([]string(nil), s.Required...)
	sort.Strings(req)
	want := []string{"class", "gate_cmd", "gate_mode", "pkgs", "rationale", "task", "workflow"}
	if !reflect.DeepEqual(req, want) {
		t.Fatalf("required = %v, ожидали %v", req, want)
	}
	if !reflect.DeepEqual(s.Properties["class"].Enum, store.Classes) {
		t.Fatalf("enum class = %v, ожидали store.Classes", s.Properties["class"].Enum)
	}
	if !reflect.DeepEqual(s.Properties["workflow"].Enum, []string{"best_of_n"}) {
		t.Fatalf("enum workflow = %v", s.Properties["workflow"].Enum)
	}
	if !reflect.DeepEqual(s.Properties["gate_mode"].Enum, []string{"red_green", "regression"}) {
		t.Fatalf("enum gate_mode = %v", s.Properties["gate_mode"].Enum)
	}
	if p := s.Properties["pkgs"]; p.Type != "array" || p.Items == nil || p.Items.Type != "string" {
		t.Fatalf("pkgs должен быть массивом строк: %+v", p)
	}
}

// --- валидатор ---

func TestValidateValidPlan(t *testing.T) {
	if errs := Validate(validPlan(), plRepo(t)); len(errs) != 0 {
		t.Fatalf("валидный план отвергнут:\n%s", errText(errs))
	}
}

func TestValidateCollectsAllErrors(t *testing.T) {
	p := validPlan()
	p.Class = "docs"
	p.Task = "  "
	p.Pkgs = []string{"../other"}
	errs := Validate(p, plRepo(t))
	if len(errs) != 3 {
		t.Fatalf("ожидали три ошибки, получили %d:\n%s", len(errs), errText(errs))
	}
	all := errText(errs)
	for _, want := range []string{"class", "task", "../other"} {
		if !strings.Contains(all, want) {
			t.Fatalf("ошибки должны называть %q:\n%s", want, all)
		}
	}
}

func TestValidateEmptyClassRejected(t *testing.T) {
	p := validPlan()
	p.Class = ""
	errs := Validate(p, plRepo(t))
	if len(errs) != 1 || !strings.Contains(errs[0].Error(), "class") {
		t.Fatalf("пустой класс в плане недопустим: %v", errs)
	}
}

func TestValidateWorkflows(t *testing.T) {
	repo := plRepo(t)
	if !reflect.DeepEqual(DesignWorkflows, []string{"fanout", "integrate", "worker_critic", "solo", "ensemble_review"}) {
		t.Fatalf("DesignWorkflows = %v", DesignWorkflows)
	}
	for _, w := range DesignWorkflows {
		p := validPlan()
		p.Workflow = w
		errs := Validate(p, repo)
		if len(errs) != 1 || !strings.Contains(errs[0].Error(), w) || !strings.Contains(errs[0].Error(), "is not supported in this version") {
			t.Fatalf("узел %s: ожидали одну ошибку «не поддерживается в этой версии», получили %v", w, errs)
		}
	}
	p := validPlan()
	p.Workflow = "magic"
	if errs := Validate(p, repo); len(errs) != 1 || !strings.Contains(errs[0].Error(), "magic") {
		t.Fatalf("неизвестный узел: %v", errs)
	}
}

func TestValidateGateMode(t *testing.T) {
	repo := plRepo(t)
	for _, m := range []string{"red_green", "regression"} {
		p := validPlan()
		p.GateMode = m
		if errs := Validate(p, repo); len(errs) != 0 {
			t.Fatalf("gate_mode %s: %v", m, errs)
		}
	}
	p := validPlan()
	p.GateMode = "none"
	if errs := Validate(p, repo); len(errs) != 1 || !strings.Contains(errs[0].Error(), "gate_mode") {
		t.Fatalf("gate_mode none: %v", errs)
	}
}

func TestValidateGateExactlyOne(t *testing.T) {
	repo := plRepo(t)
	both := validPlan()
	both.GateCmd = "make test"
	none := validPlan()
	none.Pkgs = nil
	blank := validPlan()
	blank.Pkgs = []string{}
	blank.GateCmd = "   "
	for name, p := range map[string]Plan{"оба": both, "ни одного": none, "пустые": blank} {
		if errs := Validate(p, repo); len(errs) != 1 {
			t.Fatalf("%s: ожидали одну ошибку гейта, получили %v", name, errs)
		}
	}
	cmdOnly := validPlan()
	cmdOnly.Pkgs = nil
	cmdOnly.GateCmd = "make test"
	if errs := Validate(cmdOnly, repo); len(errs) != 0 {
		t.Fatalf("только gate_cmd допустим: %v", errs)
	}
}

func TestValidatePkgs(t *testing.T) {
	repo := plRepo(t)
	ok := []string{"./calc", "./", "./...", "./sub/...", "./calc/..."}
	bad := []string{"calc", "./calc/../calc", "./nodir", "./empty", "./sub", "./calc;rm", "./calc x", "/abs/calc", "./calc/$x"}
	for _, pkg := range ok {
		p := validPlan()
		p.Pkgs = []string{pkg}
		if errs := Validate(p, repo); len(errs) != 0 {
			t.Fatalf("пакет %q допустим: %v", pkg, errs)
		}
	}
	for _, pkg := range bad {
		p := validPlan()
		p.Pkgs = []string{pkg}
		errs := Validate(p, repo)
		if len(errs) != 1 || !strings.Contains(errs[0].Error(), pkg) {
			t.Fatalf("пакет %q должен быть отвергнут ошибкой, называющей его: %v", pkg, errs)
		}
	}
}

// --- гейт, разбор, сохранённый план ---

func TestGateCommand(t *testing.T) {
	p := validPlan()
	p.Pkgs = []string{"./a", "./b/..."}
	if got, want := p.GateCommand(), "go build ./... && go vet ./a ./b/... && go test -count=1 ./a ./b/..."; got != want {
		t.Fatalf("GateCommand() = %q, ожидали %q", got, want)
	}
	p.Pkgs = nil
	p.GateCmd = "make test"
	if got := p.GateCommand(); got != "make test" {
		t.Fatalf("GateCommand() с gate_cmd = %q", got)
	}
}

func TestParse(t *testing.T) {
	raw, _ := json.Marshal(validPlan())
	got, err := Parse(executor.ExecResult{StructuredOutput: raw})
	if err != nil || !reflect.DeepEqual(got, validPlan()) {
		t.Fatalf("Parse(StructuredOutput) = %+v, %v", got, err)
	}
	got, err = Parse(executor.ExecResult{ResultText: string(raw)})
	if err != nil || !reflect.DeepEqual(got, validPlan()) {
		t.Fatalf("Parse(ResultText) = %+v, %v", got, err)
	}
	if _, err := Parse(executor.ExecResult{ResultText: "не JSON"}); err == nil {
		t.Fatalf("неразбираемый ответ должен давать ошибку")
	}
	if _, err := Parse(executor.ExecResult{}); err == nil {
		t.Fatalf("пустой ответ должен давать ошибку")
	}
}

func TestSavedJSONIsFlat(t *testing.T) {
	raw, err := json.Marshal(Saved{Plan: validPlan(), TaskID: "p1", Slider: "balanced", BaseSHA: "abc", PaidCalls: 2, Request: "починить"})
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"class", "workflow", "gate_mode", "pkgs", "gate_cmd", "task", "rationale", "task_id", "slider", "base_sha", "paid_calls", "request"} {
		if _, ok := m[k]; !ok {
			t.Fatalf("в JSON сохранённого плана нет поля %q: %s", k, raw)
		}
	}
	if _, ok := m["Plan"]; ok {
		t.Fatalf("поля плана должны быть на верхнем уровне: %s", raw)
	}
	if m["paid_calls"].(float64) != 2 || m["task_id"] != "p1" {
		t.Fatalf("значения: %s", raw)
	}
}

// --- промпт ---

func TestBuildPromptContents(t *testing.T) {
	in := PromptInput{
		Request:       "починить Add",
		AgentsMD:      "ПРАВИЛО-АГЕНТОВ-42",
		Slider:        "balanced",
		StandModel:    "qwen/q",
		OptimalJobs:   3,
		ConfigGateCmd: "make check-all",
	}
	p := BuildPrompt(in)
	for _, want := range append([]string{"починить Add", "ПРАВИЛО-АГЕНТОВ-42", "balanced", "qwen/q", "3", "best_of_n", "make check-all"}, store.Classes...) {
		if !strings.Contains(p, want) {
			t.Fatalf("промпт должен содержать %q:\n%s", want, p)
		}
	}
	if !strings.Contains(p, "Истории с достаточными данными нет.") {
		t.Fatalf("без истории промпт должен прямо это сказать:\n%s", p)
	}
	if strings.Contains(p, "отвергнут валидатором") {
		t.Fatalf("на первой попытке нет ошибок предыдущего плана:\n%s", p)
	}
}

func TestBuildPromptHistoryOnlyReliable(t *testing.T) {
	in := PromptInput{
		Request: "x", Slider: "balanced", StandModel: "m", OptimalJobs: 1,
		History: []store.Cell{
			{Class: "bugfix", Workflow: "best_of_n", LocalModel: "model-RELIABLE", N: 12, Reliable: true, Statuses: map[string]int{"READY_FOR_REVIEW": 9}},
			{Class: "feature", Workflow: "best_of_n", LocalModel: "model-THIN", N: 3, Reliable: false, Statuses: map[string]int{}},
		},
	}
	p := BuildPrompt(in)
	if !strings.Contains(p, "model-RELIABLE") || !strings.Contains(p, "n=12") {
		t.Fatalf("достаточная ячейка должна попасть в промпт:\n%s", p)
	}
	if strings.Contains(p, "model-THIN") {
		t.Fatalf("ячейка ниже порога не должна попадать в промпт:\n%s", p)
	}
	if strings.Contains(p, "Истории с достаточными данными нет.") {
		t.Fatalf("при достаточной ячейке строки «нет истории» быть не должно:\n%s", p)
	}

	in.History = in.History[1:]
	if p := BuildPrompt(in); !strings.Contains(p, "Истории с достаточными данными нет.") || strings.Contains(p, "model-THIN") {
		t.Fatalf("только ячейки ниже порога — истории нет:\n%s", p)
	}
}

func TestBuildPromptPrevErrors(t *testing.T) {
	p := BuildPrompt(PromptInput{Request: "x", PrevErrors: []string{"class: ОШИБКА-КЛАССА", "task: ОШИБКА-ЗАДАЧИ"}})
	for _, want := range []string{"отвергнут валидатором", "ОШИБКА-КЛАССА", "ОШИБКА-ЗАДАЧИ"} {
		if !strings.Contains(p, want) {
			t.Fatalf("промпт повторной попытки должен содержать %q:\n%s", want, p)
		}
	}
}
