// Package planner — планировщик автономных входов fibe plan / fibe do (дизайн §5.9):
// формат плана, детерминированный валидатор и построение промпта планировщика.
// Пакет зависит только от стандартной библиотеки, executor (ExecResult) и store
// (Classes, Cell); ввода-вывода, кроме чтения каталогов в Validate, нет;
// в stdout/stderr не печатает и от run/cmd не зависит.
package planner

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/store"
	"github.com/openfibe/openfibe/internal/core/toolchain"
)

// Plan — план задачи, построенный планировщиком (дизайн §5.9).
type Plan struct {
	Class     string   `json:"class"`
	Workflow  string   `json:"workflow"`
	GateMode  string   `json:"gate_mode"`
	Pkgs      []string `json:"pkgs"`
	GateCmd   string   `json:"gate_cmd"`
	Task      string   `json:"task"`
	Rationale string   `json:"rationale"`
	// Project — каталог подпроекта, выбранный планировщиком (swarm-subprojects);
	// пусто — набор корня.
	Project string `json:"project,omitempty"`
}

// Saved — план в файле: поля Plan на верхнем уровне плюс контекст планирования.
type Saved struct {
	Plan
	TaskID    string `json:"task_id"`
	Slider    string `json:"slider"`
	BaseSHA   string `json:"base_sha"` // базовый коммит планирования (для сведения, не сверяется)
	PaidCalls int    `json:"paid_calls"`
	Request   string `json:"request"` // исходный текст задачи
}

// WorkflowBestOfN — единственный поддерживаемый в этой версии узел.
const WorkflowBestOfN = "best_of_n"

// DesignWorkflows — узлы дизайна §5.5, ещё не поддерживаемые этой версией.
var DesignWorkflows = []string{"fanout", "integrate", "worker_critic", "solo", "ensemble_review"}

// JSONSchema — строгая схема ответа планировщика; собирается через encoding/json
// из store.Classes, чтобы перечень классов не дублировался. Это инициализация
// переменной, а не init(), так что правило «без init()» соблюдено.
var JSONSchema = schema()

// SchemaFor — схема ответа по набору инструментов (swarm-any-language): у go и
// без набора — JSONSchema, у других наборов поля pkgs нет.
func SchemaFor(tc *toolchain.Toolchain) string {
	if isGo(tc) && tc != nil && tc.Dir != "" {
		return schemaWithPkgs("Go packages relative to the project directory " + tc.Dir + "/, of the form ./path or ./path/...; the project directory itself is \"./\" (empty if gate_cmd is set)")
	}
	if isGo(tc) {
		return JSONSchema
	}
	return schemaWith(false)
}

// isGo — набор go или набор не задан (прежнее поведение).
func isGo(tc *toolchain.Toolchain) bool { return tc == nil || tc.Name == "go" }

// schema — схема ответа для набора go (с полем pkgs).
func schema() string { return schemaWith(true) }

// schemaWith строит JSON-схему ответа планировщика: все поля плана required,
// class — enum store.Classes, workflow — enum ["best_of_n"], gate_mode — enum режимов гейта;
// withPkgs == false — без поля pkgs.
func schemaWith(withPkgs bool) string {
	type items struct {
		Type string `json:"type"`
	}
	type prop struct {
		Type        string   `json:"type"`
		Description string   `json:"description,omitempty"`
		Enum        []string `json:"enum,omitempty"`
		Items       *items   `json:"items,omitempty"`
	}
	s := struct {
		Type       string          `json:"type"`
		Properties map[string]prop `json:"properties"`
		Required   []string        `json:"required"`
		Additional bool            `json:"additionalProperties"`
	}{
		Type: "object",
		Properties: map[string]prop{
			"class":     prop{Type: "string", Description: "task class from the journal list", Enum: store.Classes},
			"workflow":  prop{Type: "string", Description: "execution workflow", Enum: []string{WorkflowBestOfN}},
			"gate_mode": prop{Type: "string", Description: "gate mode", Enum: []string{"red_green", "regression"}},
			"pkgs":      prop{Type: "array", Description: "Go packages of the form ./path or ./path/...; the root package is \"./\" (empty if gate_cmd is set)", Items: &items{Type: "string"}},
			"gate_cmd":  prop{Type: "string", Description: "explicit gate command (empty if pkgs is set)"},
			"task":      prop{Type: "string", Description: "task text for the swarm"},
			"rationale": prop{Type: "string", Description: "rationale of the plan"},
		},
		Required:   []string{"class", "workflow", "gate_mode", "pkgs", "gate_cmd", "task", "rationale"},
		Additional: false,
	}
	if !withPkgs {
		delete(s.Properties, "pkgs")
		s.Properties["gate_cmd"] = prop{Type: "string", Description: "the config gate_cmd verbatim, or empty: the gate is then the project check command"}
		s.Required = []string{"class", "workflow", "gate_mode", "gate_cmd", "task", "rationale"}
	}
	raw, err := json.Marshal(s)
	if err != nil {
		// Схема состоит только из строк и срезов строк: сериализация не может упасть.
		return ""
	}
	return string(raw)
}

// forbiddenPkgChars — символы, запрещённые в пакетах гейта (аргумент уходит в оболочку).
const forbiddenPkgChars = ";&|`$'\"<>"

// pkgCharsRe — белый список символов пакета гейта: аргумент уходит в sh -c,
// поэтому допускаются только буквы, цифры и . _ / - (правка по ревью 46b8f7f).
var pkgCharsRe = regexp.MustCompile(`^[A-Za-z0-9._/-]+$`)

// Policy — ограничения плана, которые зависят не от дерева, а от конфигурации.
type Policy struct {
	// ConfigGateCmd — gate_cmd конфигурации; только он допустим как gate_cmd плана.
	ConfigGateCmd string
	// NoPkgs — набор не go: pkgs недоступен, гейт — команда набора.
	NoPkgs bool
}

// CheckPolicy проверяет план на инварианты продукта поверх Validate:
// regression не допускается для bugfix/feature (RED→GREEN, AGENTS.md §2.1);
// gate_cmd допустим только дословно совпадающим с gate_cmd конфигурации —
// произвольная команда из ответа модели в оболочку не попадает.
func CheckPolicy(p Plan, pol Policy) []error {
	var errs []error
	if p.GateMode == "regression" && (p.Class == "bugfix" || p.Class == "feature") {
		errs = append(errs, fmt.Errorf("gate_mode: regression is not allowed for class %s — red_green is required (RED on the base)", p.Class))
	}
	if cmd := strings.TrimSpace(p.GateCmd); cmd != "" {
		want := strings.TrimSpace(pol.ConfigGateCmd)
		switch {
		case want == "" && pol.NoPkgs:
			errs = append(errs, errors.New("gate_cmd: the config has no gate_cmd — leave gate_cmd empty, the project toolchain check is the gate"))
		case want == "":
			errs = append(errs, errors.New("gate_cmd: the config has no gate_cmd — set the gate through pkgs"))
		case cmd != want:
			errs = append(errs, fmt.Errorf("gate_cmd: only the config gate_cmd %q is allowed", want))
		}
	}
	return errs
}

// Validate проверяет план против каталога repoDir; nil — план валиден.
// Ошибки копятся все сразу, порядок — по полям плана.
func Validate(p Plan, repoDir string) []error {
	return ValidateFor(p, repoDir, nil)
}

// ValidateFor — Validate по набору инструментов проекта: у не-go pkgs
// отвергается, а план без pkgs и gate_cmd допустим (гейт — check набора).
func ValidateFor(p Plan, repoDir string, tc *toolchain.Toolchain) []error {
	var errs []error
	// 1. class: непустой и из перечня журнала.
	if strings.TrimSpace(p.Class) == "" {
		errs = append(errs, errors.New("class: task class is required"))
	} else if err := store.ValidateClass(p.Class); err != nil {
		errs = append(errs, fmt.Errorf("class: %w", err))
	}
	// 2. workflow: в этой версии поддерживается только best_of_n.
	switch {
	case p.Workflow == WorkflowBestOfN:
	case containsString(DesignWorkflows, p.Workflow):
		errs = append(errs, fmt.Errorf("workflow: node %q is not supported in this version (supported: best_of_n)", p.Workflow))
	default:
		errs = append(errs, fmt.Errorf("workflow: unknown node %q", p.Workflow))
	}
	// 3. gate_mode: только red_green или regression.
	if p.GateMode != "red_green" && p.GateMode != "regression" {
		errs = append(errs, fmt.Errorf("gate_mode: expected red_green or regression, got %q", p.GateMode))
	}
	// 4. гейт: ровно одно из непустого pkgs и непустого gate_cmd.
	hasPkgs := len(p.Pkgs) > 0
	hasCmd := strings.TrimSpace(p.GateCmd) != ""
	switch {
	case !isGo(tc):
		if hasPkgs {
			errs = append(errs, fmt.Errorf("pkgs: Go packages are allowed only in Go projects, the project toolchain is %s: leave pkgs out", tc.Name))
		}
	case hasPkgs && hasCmd:
		errs = append(errs, errors.New("gate: set either pkgs or gate_cmd, not both"))
	case !hasPkgs && !hasCmd:
		errs = append(errs, errors.New("gate: pkgs or gate_cmd is required"))
	}
	// 5. каждый пакет — относительный путь внутри репозитория с .go-файлами.
	for _, pkg := range p.Pkgs {
		if !isGo(tc) {
			break
		}
		if err := validatePkg(pkg, projectRoot(repoDir, tc)); err != nil {
			if tc != nil && tc.Dir != "" {
				errs = append(errs, fmt.Errorf("pkgs: %q (relative to the project directory %s/) — %w", pkg, tc.Dir, err))
				continue
			}
			errs = append(errs, fmt.Errorf("pkgs: %q — %w", pkg, err))
		}
	}
	// 6. task: текст задачи для роя непуст.
	if strings.TrimSpace(p.Task) == "" {
		errs = append(errs, errors.New("task: swarm task text is empty"))
	}
	return errs
}

// validatePkg проверяет один пакет плана: начинается с ./, без сегмента ..,
// без пробелов и запрещённых символов; суффикс /... (или сам ./...) отрезается,
// остаток — каталог в repoDir: при суффиксе .go-файл ищется рекурсивно (кроме
// .git, .fibe, vendor, testdata), иначе — прямо в каталоге.
func validatePkg(pkg, repoDir string) error {
	if !strings.HasPrefix(pkg, "./") {
		return errors.New("package must start with ./")
	}
	for _, seg := range strings.Split(filepath.ToSlash(pkg), "/") {
		if seg == ".." {
			return errors.New("package must not contain a .. segment")
		}
	}
	if strings.Contains(pkg, " ") || strings.ContainsAny(pkg, forbiddenPkgChars) || !pkgCharsRe.MatchString(pkg) {
		return fmt.Errorf("package must not contain spaces or characters other than letters, digits and . _ / - (%s are forbidden)", forbiddenPkgChars)
	}
	recursive := strings.HasSuffix(pkg, "/...")
	dir := filepath.Join(repoDir, strings.TrimSuffix(pkg, "/..."))
	if err := insideRepo(dir, repoDir); err != nil {
		return err
	}
	if recursive {
		return checkGoFilesRecursive(dir)
	}
	return checkGoFilesFlat(dir)
}

// checkGoFilesFlat проверяет, что dir — каталог с хотя бы одним .go-файлом прямо в нём.
func checkGoFilesFlat(dir string) error {
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return errors.New("package directory not found in the repository")
	}
	entries, rErr := os.ReadDir(dir)
	if rErr != nil {
		return fmt.Errorf("read package directory: %w", rErr)
	}
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".go") {
			return nil
		}
	}
	return errors.New("package has no .go files")
}

// checkGoFilesRecursive проверяет, что в каталоге dir (рекурсивно, пропуская
// .git, .fibe, vendor, testdata) есть хотя бы один .go-файл.
func checkGoFilesRecursive(dir string) error {
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return errors.New("package directory not found in the repository")
	}
	found := false
	wErr := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", ".fibe", "vendor", "testdata":
				return fs.SkipDir
			}
			return nil
		}
		if !found && strings.HasSuffix(d.Name(), ".go") {
			found = true
			return fs.SkipAll
		}
		return nil
	})
	if wErr != nil && !found {
		return fmt.Errorf("read package directory: %w", wErr)
	}
	if !found {
		return errors.New("package has no .go files")
	}
	return nil
}

// projectRoot — каталог проекта: корень репозитория или каталог подпроекта.
func projectRoot(repoDir string, tc *toolchain.Toolchain) string {
	if tc == nil || tc.Dir == "" {
		return repoDir
	}
	return filepath.Join(repoDir, filepath.FromSlash(tc.Dir))
}

// GateCommandFor — GateCommand в каталоге набора tc: гейт из pkgs исполняется
// в каталоге подпроекта, gate_cmd конфига — в корне, как раньше.
func (p Plan) GateCommandFor(tc *toolchain.Toolchain) string {
	if len(p.Pkgs) > 0 && tc != nil {
		return tc.Cmd(p.GateCommand())
	}
	return p.GateCommand()
}

// GateCommand — команда гейта плана: при Pkgs —
// "go build ./... && go vet <pkgs через пробел> && go test -count=1 <pkgs через пробел>",
// иначе GateCmd.
func (p Plan) GateCommand() string {
	if len(p.Pkgs) > 0 {
		pkgs := strings.Join(p.Pkgs, " ")
		return fmt.Sprintf("go build ./... && go vet %s && go test -count=1 %s", pkgs, pkgs)
	}
	return p.GateCmd
}

// Parse разбирает ответ планировщика: StructuredOutput, а если он пуст — ResultText.
func Parse(res executor.ExecResult) (Plan, error) {
	if len(res.StructuredOutput) > 0 {
		var p Plan
		if err := json.Unmarshal(res.StructuredOutput, &p); err != nil {
			return Plan{}, fmt.Errorf("parse structured planner response: %w", err)
		}
		return p, nil
	}
	if strings.TrimSpace(res.ResultText) == "" {
		return Plan{}, errors.New("planner returned an empty response")
	}
	var p Plan
	if err := json.Unmarshal([]byte(res.ResultText), &p); err != nil {
		return Plan{}, fmt.Errorf("parse text planner response: %w", err)
	}
	return p, nil
}

// PromptInput — всё, что получает планировщик.
type PromptInput struct {
	Request       string
	AgentsMD      string
	Slider        string
	StandModel    string
	OptimalJobs   int
	ConfigGateCmd string       // gate_cmd из конфига (пусто — нет)
	History       []store.Cell // ячейки журнала репозитория (в промпт идут только Reliable)
	PrevErrors    []string     // ошибки предыдущей попытки (пусто на первой)
	// Toolchain — набор инструментов проекта; nil — go (swarm-any-language).
	Toolchain *toolchain.Toolchain
	// Projects — подпроекты на выбор (swarm-subprojects); непусто — планировщик
	// выбирает project, Toolchain не используется. ProjectsTotal — их общее число.
	Projects      []toolchain.Toolchain
	ProjectsTotal int
}

// BuildPrompt строит промпт планировщика (design §1). В историю журнала попадают
// только ячейки с признаком достаточности данных (Reliable).
func BuildPrompt(in PromptInput) string {
	var b strings.Builder
	b.WriteString("You are the OpenFibe planner. Read the repository with Read/Grep/Glob and build a plan for the task.\n")
	b.WriteString("Do not change anything: you work in read-only mode and return a plan that follows the given JSON schema.\n\n")

	b.WriteString("Task:\n")
	b.WriteString(in.Request)
	b.WriteString("\n\n")

	if strings.TrimSpace(in.AgentsMD) != "" {
		b.WriteString("AGENTS.md of the repository (rules for agents):\n")
		b.WriteString(in.AgentsMD)
		b.WriteString("\n\n")
	}

	b.WriteString("Slider: ")
	b.WriteString(in.Slider)
	b.WriteString("\n")
	b.WriteString("Active local model: ")
	b.WriteString(in.StandModel)
	fmt.Fprintf(&b, " (optimal_jobs=%d)\n\n", in.OptimalJobs)

	b.WriteString("Task classes (class):\n")
	for _, h := range classHints {
		fmt.Fprintf(&b, "- %s — %s\n", h.class, h.hint)
	}
	b.WriteString("\n")
	b.WriteString("Supported workflows:\n")
	b.WriteString("- best_of_n: N local candidates with different angles, the gate, the judge; ")
	b.WriteString("when the base is green in red_green mode, a failing test is written first (test_author)\n\n")

	if len(in.Projects) > 0 {
		writeProjectRules(&b, in)
	} else if isGo(in.Toolchain) {
		b.WriteString("Gate rules:\n")
		if tc := in.Toolchain; tc != nil && tc.Dir != "" {
			fmt.Fprintf(&b, "- the project is in %s/: its check runs there; pkgs: the Go packages affected by the task, relative to the project directory %s/, of the form ./path or ./path/...; the package in the project directory is \"./\", never \".\";\n", tc.Dir, tc.Dir)
		} else {
			b.WriteString("- pkgs: the Go packages affected by the task, of the form ./path or ./path/...; the package in the repository root is \"./\", never \".\";\n")
		}
		b.WriteString("- gate_mode regression is only for refactoring that does not change behavior; it is not allowed for bugfix and feature.\n")
		if strings.TrimSpace(in.ConfigGateCmd) != "" {
			b.WriteString("- the repository sets gate_cmd: ")
			b.WriteString(in.ConfigGateCmd)
			b.WriteString(" — propose it verbatim if pkgs do not cover the task; any other gate_cmd is not allowed.\n")
		} else {
			b.WriteString("- leave gate_cmd empty: the configuration does not set it, the gate is defined only by pkgs.\n")
		}
		b.WriteString("\n")

		b.WriteString("Task text rules:\n")
		b.WriteString("- the *_test.go files and testdata already in the repository are frozen: a candidate that changes them is disqualified, so never ask to edit or extend them;\n")
		b.WriteString("- if the task needs tests, ask for a new *_test.go file and give it a name that does not exist yet.\n")
		b.WriteString("\n")
	} else {
		tc := in.Toolchain
		tests := strings.Join(tc.Tests, ", ")
		fmt.Fprintf(&b, "Gate rules (the project toolchain is %s):\n", tc.Name)
		if strings.TrimSpace(in.ConfigGateCmd) != "" {
			b.WriteString("- the repository sets gate_cmd: ")
			b.WriteString(in.ConfigGateCmd)
			b.WriteString(" — it is the gate; propose it verbatim or leave gate_cmd empty, any other gate_cmd is not allowed;\n")
		} else {
			fmt.Fprintf(&b, "- the gate is the project check command %s: leave gate_cmd empty;\n", tc.Check)
		}
		b.WriteString("- gate_mode regression is only for refactoring that does not change behavior; it is not allowed for bugfix and feature.\n\n")

		b.WriteString("Task text rules:\n")
		fmt.Fprintf(&b, "- the test files already in the repository (%s) are frozen: a candidate that changes them is disqualified, so never ask to edit or extend them;\n", tests)
		fmt.Fprintf(&b, "- if the task needs tests, ask for a new test file matching %s and give it a name that does not exist yet.\n", tests)
		if tc.TestHint != "" {
			b.WriteString("- ")
			b.WriteString(tc.TestHint)
			b.WriteString("\n")
		}
		b.WriteString("\n")
	}

	b.WriteString("Journal history (only cells with sufficient data):\n")
	reliable := 0
	for _, c := range in.History {
		if !c.Reliable {
			continue
		}
		reliable++
		fmt.Fprintf(&b, "- %s/%s/%s/%s: n=%d, ready=%d, rejected by judge=%d, repair=%d, escalation=%d, avg paid=%.1f\n",
			c.Class, c.Workflow, c.LocalModel, c.Executor, c.N,
			c.Statuses["READY_FOR_REVIEW"], c.JudgeRejectedGreen, c.Repairs, c.Escalations, c.AvgPaidCalls)
	}
	if reliable == 0 {
		b.WriteString("No history with sufficient data.\n")
	}
	b.WriteString("\n")

	if len(in.PrevErrors) > 0 {
		b.WriteString("The previous plan was rejected by the validator:\n")
		for _, e := range in.PrevErrors {
			fmt.Fprintf(&b, "- %s\n", e)
		}
		b.WriteString("Fix it and return the plan again.\n")
	}
	return b.String()
}

// classHint — подсказка класса задачи для меню промпта планировщика.
type classHint struct{ class, hint string }

// classHints — подсказки к перечню store.Classes (порядок — как в store.Classes).
var classHints = []classHint{
	{class: "bugfix", hint: "a defect in existing behavior"},
	{class: "feature", hint: "new functionality"},
	{class: "refactor", hint: "refactoring that does not change behavior"},
	{class: "test", hint: "tests only"},
	{class: "config_docs", hint: "configuration and documentation"},
	{class: "perf_sec", hint: "performance and security"},
}

// containsString — наличие значения в срезе.
func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// insideRepo проверяет, что dir после разрешения символических ссылок лежит
// внутри repoDir; отсутствующий каталог оставляется следующим проверкам.
func insideRepo(dir, repoDir string) error {
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil
	}
	root, err := filepath.EvalSymlinks(repoDir)
	if err != nil {
		return fmt.Errorf("resolve repository root: %w", err)
	}
	rel, err := filepath.Rel(root, real)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return errors.New("package directory is outside the repository (symbolic link pointing out)")
	}
	return nil
}
