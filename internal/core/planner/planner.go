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

// schema строит JSON-схему ответа планировщика: все поля плана required,
// class — enum store.Classes, workflow — enum ["best_of_n"], gate_mode — enum режимов гейта.
func schema() string {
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
			"class":     prop{Type: "string", Description: "класс задачи из перечня журнала", Enum: store.Classes},
			"workflow":  prop{Type: "string", Description: "воркфлоу выполнения", Enum: []string{WorkflowBestOfN}},
			"gate_mode": prop{Type: "string", Description: "режим гейта", Enum: []string{"red_green", "regression"}},
			"pkgs":      prop{Type: "array", Description: "пакеты Go вида ./путь или ./путь/... (пусто, если задан gate_cmd)", Items: &items{Type: "string"}},
			"gate_cmd":  prop{Type: "string", Description: "явная команда гейта (пусто, если задан pkgs)"},
			"task":      prop{Type: "string", Description: "текст задачи для роя"},
			"rationale": prop{Type: "string", Description: "обоснование плана"},
		},
		Required:   []string{"class", "workflow", "gate_mode", "pkgs", "gate_cmd", "task", "rationale"},
		Additional: false,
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
}

// CheckPolicy проверяет план на инварианты продукта поверх Validate:
// regression не допускается для bugfix/feature (RED→GREEN, AGENTS.md §2.1);
// gate_cmd допустим только дословно совпадающим с gate_cmd конфигурации —
// произвольная команда из ответа модели в оболочку не попадает.
func CheckPolicy(p Plan, pol Policy) []error {
	var errs []error
	if p.GateMode == "regression" && (p.Class == "bugfix" || p.Class == "feature") {
		errs = append(errs, fmt.Errorf("gate_mode: regression недопустим для класса %s — нужен red_green (RED на базе)", p.Class))
	}
	if cmd := strings.TrimSpace(p.GateCmd); cmd != "" {
		want := strings.TrimSpace(pol.ConfigGateCmd)
		switch {
		case want == "":
			errs = append(errs, errors.New("gate_cmd: в конфигурации нет gate_cmd — задайте гейт через pkgs"))
		case cmd != want:
			errs = append(errs, fmt.Errorf("gate_cmd: допустим только gate_cmd конфигурации %q", want))
		}
	}
	return errs
}

// Validate проверяет план против каталога repoDir; nil — план валиден.
// Ошибки копятся все сразу, порядок — по полям плана.
func Validate(p Plan, repoDir string) []error {
	var errs []error
	// 1. class: непустой и из перечня журнала.
	if strings.TrimSpace(p.Class) == "" {
		errs = append(errs, errors.New("class: класс задачи обязателен"))
	} else if err := store.ValidateClass(p.Class); err != nil {
		errs = append(errs, fmt.Errorf("class: %w", err))
	}
	// 2. workflow: в этой версии поддерживается только best_of_n.
	switch {
	case p.Workflow == WorkflowBestOfN:
	case containsString(DesignWorkflows, p.Workflow):
		errs = append(errs, fmt.Errorf("workflow: узел %q не поддерживается в этой версии (поддерживается: best_of_n)", p.Workflow))
	default:
		errs = append(errs, fmt.Errorf("workflow: неизвестный узел %q", p.Workflow))
	}
	// 3. gate_mode: только red_green или regression.
	if p.GateMode != "red_green" && p.GateMode != "regression" {
		errs = append(errs, fmt.Errorf("gate_mode: ожидается red_green или regression, получено %q", p.GateMode))
	}
	// 4. гейт: ровно одно из непустого pkgs и непустого gate_cmd.
	hasPkgs := len(p.Pkgs) > 0
	hasCmd := strings.TrimSpace(p.GateCmd) != ""
	switch {
	case hasPkgs && hasCmd:
		errs = append(errs, errors.New("гейт: задайте либо pkgs, либо gate_cmd, а не оба"))
	case !hasPkgs && !hasCmd:
		errs = append(errs, errors.New("гейт: нужен pkgs или gate_cmd"))
	}
	// 5. каждый пакет — относительный путь внутри репозитория с .go-файлами.
	for _, pkg := range p.Pkgs {
		if err := validatePkg(pkg, repoDir); err != nil {
			errs = append(errs, fmt.Errorf("pkgs: %q — %w", pkg, err))
		}
	}
	// 6. task: текст задачи для роя непуст.
	if strings.TrimSpace(p.Task) == "" {
		errs = append(errs, errors.New("task: текст задачи для роя пуст"))
	}
	return errs
}

// validatePkg проверяет один пакет плана: начинается с ./, без сегмента ..,
// без пробелов и запрещённых символов; суффикс /... (или сам ./...) отрезается,
// остаток — каталог в repoDir: при суффиксе .go-файл ищется рекурсивно (кроме
// .git, .fibe, vendor, testdata), иначе — прямо в каталоге.
func validatePkg(pkg, repoDir string) error {
	if !strings.HasPrefix(pkg, "./") {
		return errors.New("пакет должен начинаться с ./")
	}
	for _, seg := range strings.Split(filepath.ToSlash(pkg), "/") {
		if seg == ".." {
			return errors.New("пакет не должен содержать сегмента ..")
		}
	}
	if strings.Contains(pkg, " ") || strings.ContainsAny(pkg, forbiddenPkgChars) || !pkgCharsRe.MatchString(pkg) {
		return fmt.Errorf("пакет не должен содержать пробелов и символов, кроме букв, цифр и . _ / - (%s запрещены)", forbiddenPkgChars)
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
		return errors.New("каталог пакета не найден в репозитории")
	}
	entries, rErr := os.ReadDir(dir)
	if rErr != nil {
		return fmt.Errorf("чтение каталога пакета: %w", rErr)
	}
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".go") {
			return nil
		}
	}
	return errors.New("в пакете нет .go-файлов")
}

// checkGoFilesRecursive проверяет, что в каталоге dir (рекурсивно, пропуская
// .git, .fibe, vendor, testdata) есть хотя бы один .go-файл.
func checkGoFilesRecursive(dir string) error {
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return errors.New("каталог пакета не найден в репозитории")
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
		return fmt.Errorf("чтение каталога пакета: %w", wErr)
	}
	if !found {
		return errors.New("в пакете нет .go-файлов")
	}
	return nil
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
			return Plan{}, fmt.Errorf("разбор структурированного ответа планировщика: %w", err)
		}
		return p, nil
	}
	if strings.TrimSpace(res.ResultText) == "" {
		return Plan{}, errors.New("планировщик вернул пустой ответ")
	}
	var p Plan
	if err := json.Unmarshal([]byte(res.ResultText), &p); err != nil {
		return Plan{}, fmt.Errorf("разбор текстового ответа планировщика: %w", err)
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
}

// BuildPrompt строит промпт планировщика (design §1). В историю журнала попадают
// только ячейки с признаком достаточности данных (Reliable).
func BuildPrompt(in PromptInput) string {
	var b strings.Builder
	b.WriteString("Ты — планировщик OpenFibe. Прочитай репозиторий через Read/Grep/Glob и построй план задачи.\n")
	b.WriteString("Ничего не меняй: ты работаешь в режиме только чтения и возвращаешь план по заданной JSON-схеме.\n\n")

	b.WriteString("Задача:\n")
	b.WriteString(in.Request)
	b.WriteString("\n\n")

	if strings.TrimSpace(in.AgentsMD) != "" {
		b.WriteString("AGENTS.md репозитория (правила для агентов):\n")
		b.WriteString(in.AgentsMD)
		b.WriteString("\n\n")
	}

	b.WriteString("Ползунок: ")
	b.WriteString(in.Slider)
	b.WriteString("\n")
	b.WriteString("Активная локальная модель: ")
	b.WriteString(in.StandModel)
	fmt.Fprintf(&b, " (optimal_jobs=%d)\n\n", in.OptimalJobs)

	b.WriteString("Классы задачи (class):\n")
	for _, h := range classHints {
		fmt.Fprintf(&b, "- %s — %s\n", h.class, h.hint)
	}
	b.WriteString("\n")
	b.WriteString("Поддерживаемые воркфлоу:\n")
	b.WriteString("- best_of_n — N локальных кандидатов с разными ракурсами, гейт, судья; ")
	b.WriteString("при зелёной базе в red_green сначала пишется падающий тест (test_author)\n\n")

	b.WriteString("Правила гейта:\n")
	b.WriteString("- pkgs — затронутые задачей Go-пакеты вида ./путь или ./путь/...;\n")
	b.WriteString("- gate_mode regression — только для рефакторинга без изменения поведения; для bugfix и feature он недопустим.\n")
	if strings.TrimSpace(in.ConfigGateCmd) != "" {
		b.WriteString("- в репозитории задан gate_cmd: ")
		b.WriteString(in.ConfigGateCmd)
		b.WriteString(" — предложи его дословно, если pkgs не покрывают задачу; другой gate_cmd недопустим.\n")
	} else {
		b.WriteString("- gate_cmd оставь пустым: в конфигурации его нет, гейт задаётся только через pkgs.\n")
	}
	b.WriteString("\n")

	b.WriteString("История журнала (только ячейки с достаточными данными):\n")
	reliable := 0
	for _, c := range in.History {
		if !c.Reliable {
			continue
		}
		reliable++
		fmt.Fprintf(&b, "- %s/%s/%s/%s: n=%d, готово=%d, отбраковка судьёй=%d, repair=%d, эскалация=%d, ср. платных=%.1f\n",
			c.Class, c.Workflow, c.LocalModel, c.Executor, c.N,
			c.Statuses["READY_FOR_REVIEW"], c.JudgeRejectedGreen, c.Repairs, c.Escalations, c.AvgPaidCalls)
	}
	if reliable == 0 {
		b.WriteString("Истории с достаточными данными нет.\n")
	}
	b.WriteString("\n")

	if len(in.PrevErrors) > 0 {
		b.WriteString("Предыдущий план отвергнут валидатором:\n")
		for _, e := range in.PrevErrors {
			fmt.Fprintf(&b, "- %s\n", e)
		}
		b.WriteString("Исправь и верни план заново.\n")
	}
	return b.String()
}

// classHint — подсказка класса задачи для меню промпта планировщика.
type classHint struct{ class, hint string }

// classHints — подсказки к перечню store.Classes (порядок — как в store.Classes).
var classHints = []classHint{
	{class: "bugfix", hint: "дефект в существующем поведении"},
	{class: "feature", hint: "новая функциональность"},
	{class: "refactor", hint: "рефакторинг без изменения поведения"},
	{class: "test", hint: "только тесты"},
	{class: "config_docs", hint: "конфигурация и документация"},
	{class: "perf_sec", hint: "производительность и безопасность"},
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
		return fmt.Errorf("разрешение корня репозитория: %w", err)
	}
	rel, err := filepath.Rel(root, real)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return errors.New("каталог пакета вне репозитория (символическая ссылка наружу)")
	}
	return nil
}
