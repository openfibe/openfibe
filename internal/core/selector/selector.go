// Package selector реализует отбор победителя среди зелёных кандидатов:
// дедупликацию диффов, детерминированный выбор по приоритету ракурсов в --cheap,
// слепые тесты-зонды (probe_author) и кросс-семейного судью-компаратора (judge).
package selector

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/openfibe/openfibe/internal/core/toolchain"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/gate"
	"github.com/openfibe/openfibe/internal/core/gitx"
	"github.com/openfibe/openfibe/internal/core/sandbox"
	"github.com/openfibe/openfibe/internal/core/swarm"
	"github.com/openfibe/openfibe/internal/core/timing"
)

// AgentExecutor — узкий интерфейс исполнителя на стороне selector.
type AgentExecutor interface {
	Run(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error)
}

// ErrAgentUnavailable — сентинел: платный агент вернул отказ (флаг ошибки, в том числе
// лимит подписки) либо таймаут вместо ответа. Вызывающий различает это через errors.Is.
var ErrAgentUnavailable = errors.New("agent unavailable")

// agentUnavailableReason возвращает причину отказа платного агента: обрезанный текст
// ответа либо «таймаут». Используется только при IsError || TimedOut.
func agentUnavailableReason(res executor.ExecResult) string {
	reason := strings.TrimSpace(res.ResultText)
	if reason == "" {
		reason = "timeout"
		if !res.TimedOut {
			reason = "executor error flag"
		}
	}
	// Обрезаем по рунам, а не по байтам: кириллический текст не должен
	// превращаться в невалидный UTF-8.
	const limit = 300
	if rs := []rune(reason); len(rs) > limit {
		reason = string(rs[:limit]) + "…"
	}
	return reason
}

// judgeExitReason строит причину недоступности судьи при ненулевом коде выхода
// исполнителя без разбираемого ответа: код выхода и текст ответа (обрезанный
// до 300 рун через agentUnavailableReason), если текст непуст.
func judgeExitReason(res executor.ExecResult) string {
	reason := fmt.Sprintf("exit code %d", res.ExitCode)
	if strings.TrimSpace(res.ResultText) != "" {
		reason += ": " + agentUnavailableReason(res)
	}
	return reason
}

// UniqueGroup объединяет зелёных кандидатов с идентичным нормализованным диффом.
type UniqueGroup struct {
	Label          string                `json:"label"`
	Representative swarm.CandidateResult `json:"representative"`
	MemberIndices  []int                 `json:"member_indices"`
}

// NormalizePatch нормализует unified-дифф для дедупликации (убирает хэши index,
// номера строк @@, пустые строки и чисто комментариевые строки //).
func NormalizePatch(patch string) string {
	var out []string
	for _, raw := range strings.Split(patch, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "index ") || strings.HasPrefix(line, "@@ ") {
			continue
		}
		if strings.HasPrefix(line, "+") && !strings.HasPrefix(line, "+++") {
			trimmed := strings.TrimSpace(strings.TrimPrefix(line, "+"))
			if trimmed == "" || strings.HasPrefix(trimmed, "//") {
				continue
			}
			out = append(out, "+"+trimmed)
			continue
		}
		if strings.HasPrefix(line, "-") && !strings.HasPrefix(line, "---") {
			trimmed := strings.TrimSpace(strings.TrimPrefix(line, "-"))
			if trimmed == "" || strings.HasPrefix(trimmed, "//") {
				continue
			}
			out = append(out, "-"+trimmed)
			continue
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

// Deduplicate отбирает только зелёных недисквалифицированных кандидатов и схлопывает
// семантически идентичные диффы, присваивая уникальным группам анонимные метки A, B, C...
func Deduplicate(candidates []swarm.CandidateResult) []UniqueGroup {
	byKey := make(map[string]int)
	var groups []UniqueGroup
	for _, c := range candidates {
		if !c.GatePassed || c.DQ != "" {
			continue
		}
		key := NormalizePatch(c.Patch)
		if idx, ok := byKey[key]; ok {
			groups[idx].MemberIndices = append(groups[idx].MemberIndices, c.Index)
			continue
		}
		label := string(rune('A' + len(groups)))
		byKey[key] = len(groups)
		groups = append(groups, UniqueGroup{
			Label:          label,
			Representative: c,
			MemberIndices:  []int{c.Index},
		})
	}
	return groups
}

// SelectCheap выбирает победителя в режиме --cheap без вызова судьи и БЕЗ min(diff_lines):
// у первых трёх ракурсов свой приоритет, остальные идут в порядке назначения.
func SelectCheap(candidates []swarm.CandidateResult) (*JudgeVerdict, error) {
	groups := Deduplicate(candidates)
	if len(groups) == 0 {
		return nil, errors.New("no green candidates")
	}
	rank := func(l swarm.Lens) int {
		order := [...]swarm.Lens{
			swarm.LensContract, swarm.LensBoundary, swarm.LensSurgical, swarm.LensSimplicity,
			swarm.LensReliability, swarm.LensSecurity, swarm.LensArchitecture, swarm.LensPerformance,
		}
		for i, lens := range order {
			if lens == l {
				return i
			}
		}
		return len(order)
	}
	best := groups[0]
	for _, g := range groups[1:] {
		if rank(g.Representative.Lens) < rank(best.Representative.Lens) {
			best = g
		}
	}
	return &JudgeVerdict{
		Verdict:     "winner",
		WinnerLabel: best.Label,
		WinnerIndex: best.Representative.Index,
		Unjudged:    true,
		Summary:     fmt.Sprintf("--cheap mode (UNJUDGED): angle %s selected without calling the judge", best.Representative.Lens),
	}, nil
}

// ShouldRunProbes определяет, нужно ли запускать слепой probe_author.
func ShouldRunProbes(slider string, forceProbes bool, green []swarm.CandidateResult) bool {
	if forceProbes || slider == "quality" {
		return true
	}
	if slider == "cheap" || len(green) == 0 {
		return false
	}
	lines := make([]int, 0, len(green))
	for _, c := range green {
		if len(c.SourceFiles) >= 3 {
			return true
		}
		lines = append(lines, c.DiffLines)
	}
	sort.Ints(lines)
	median := lines[len(lines)/2]
	return median > 150
}

// ProbeMatrix содержит сгенерированные слепые файлы зондов и результаты их прогона.
type ProbeMatrix struct {
	Files map[string][]byte `json:"-"`
	// Sources — все собранные зонды (в том числе не попавшие в Files);
	// сохраняется в каталог прогона (design keep-probe-files §1).
	Sources map[string][]byte `json:"-"`
	// Logs — вывод ячейки по зонду и номеру кандидата, только для результата не pass.
	Logs          map[string]map[int]string `json:"-"`
	FileNames     []string                  `json:"file_names,omitempty"`
	SkippedFiles  []string                  `json:"skipped_files,omitempty"`
	TamperedFiles []string                  `json:"tampered_files,omitempty"` // Modified ∪ Deleted относительно FrozenBase, отсортированы
	Results       map[string]map[int]string `json:"results,omitempty"`        // probeFile -> candidateIndex -> pass|fail|compile_error
	ExecResult    executor.ExecResult       `json:"exec_result"`
}

// PassingFilesFor возвращает только те файлы зондов, которые прошли (status=="pass") на candidateIndex.
func (pm *ProbeMatrix) PassingFilesFor(candidateIndex int) map[string][]byte {
	if pm == nil {
		return nil
	}
	out := make(map[string][]byte)
	for file, resByCand := range pm.Results {
		if resByCand[candidateIndex] == "pass" {
			if content, ok := pm.Files[file]; ok {
				out[file] = content
			}
		}
	}
	return out
}

// ProbeOptions задаёт параметры генерации и прогона слепых тестов-зондов.
type ProbeOptions struct {
	OnStart      func()
	Toolchain    *toolchain.Toolchain
	TaskID       string
	TaskPrompt   string
	FrozenBase   string
	AuthorFamily string
	ProbeProfile config.Profile
	Groups       []UniqueGroup
	Timeout      time.Duration
	GateTimeout  time.Duration
	// Sandbox — среда исполнения ячеек зондов (design add-sandbox §6);
	// nil — машина пользователя.
	Sandbox sandbox.Env
	// OnExecResult получает ответ исполнителя сразу после вызова автора зондов, в том
	// числе при отказе и ошибке: токены отказавшего агента не теряются (cli-run
	// «Счёт вызовов и токенов прогона»). nil — не нужен.
	OnExecResult func(executor.ExecResult)
	// UsageSink — приёмник наблюдений расхода попыток probe_author
	// (complete-token-accounting); nil — учёт не ведётся.
	UsageSink executor.UsageSink
}

// probeAuthorPrompt строит промпт автора зондов.
func probeAuthorPrompt(task string) string {
	return fmt.Sprintf(`You are an independent author of probe tests (probe_author).
Write additional edge-case tests from the task statement, without seeing the candidates' implementations.

Task:
%s

Rules:
- Do NOT change existing code files or *_test.go files.
- Existing fibe_probe_*_test.go files are probes of past tasks: they must not be changed or deleted; give new files free numbers (within the directory).
- Create 2 to 5 separate files, strictly ONE PROBE PER FILE, with names like fibe_probe_01_test.go, fibe_probe_02_test.go in the target package.
- Prefer an external package (package <pkg>_test); rely only on the public API of the package and the requirements of the task.
- Do not run git commit.`, task)
}

// RunBlindProbes запускает probe_author на чистой базе (без патчей кандидатов),
// собирает файлы fibe_probe_*_test.go и проверяет каждый файл отдельно на каждом зелёном кандидате.
func RunBlindProbes(ctx context.Context, repo *gitx.Repo, exec AgentExecutor, opts ProbeOptions) (*ProbeMatrix, error) {
	if err := swarm.ValidateCrossFamily(opts.AuthorFamily, opts.ProbeProfile.Family, "probe_author"); err != nil {
		return nil, err
	}

	probeWS, err := repo.CreateWorkspace(ctx, gitx.WorkspaceOptions{
		TaskID:     opts.TaskID,
		Name:       "probe-author",
		BaseCommit: opts.FrozenBase,
		WithDeps:   true,
	})
	if err != nil {
		return nil, fmt.Errorf("create worktree for probe_author: %w", err)
	}
	defer func() { _ = probeWS.Cleanup(context.Background()) }()

	prompt := probeAuthorPrompt(opts.TaskPrompt)

	agentCtx := timing.Agent(ctx, "probe_author", 0)
	execRes, err := executor.RunTestWriter(agentCtx, exec, opts.OnStart, executor.ExecRequest{
		Toolchain: opts.Toolchain,
		WorkDir:   probeWS.Path,
		Prompt:    prompt,
		Profile:   opts.ProbeProfile,
		Mode:      executor.ModeTestOnly,
		Timeout:   opts.Timeout,
		Sandbox:   opts.Sandbox,
		// Учёт попыток probe_author (complete-token-accounting).
		UsageSink:  opts.UsageSink,
		UsageOwner: opts.TaskID,
		UsageRole:  "probe_author",
	})
	if opts.OnExecResult != nil {
		opts.OnExecResult(execRes)
	}
	if err != nil {
		return nil, fmt.Errorf("run probe_author: %w", err)
	}

	// Отказ платного агента распознаём до разбора и до сбора файлов зондов.
	if execRes.IsError || execRes.TimedOut {
		return nil, fmt.Errorf("probe_author unavailable: %w: %s", ErrAgentUnavailable, agentUnavailableReason(execRes))
	}

	// Зондами прогона считаются только новые относительно FrozenBase файлы;
	// правки probe_author в файлах базы игнорируются, но фиксируются в отчёте.
	changes, err := probeWS.ChangesSince(ctx, opts.FrozenBase)
	if err != nil {
		return nil, fmt.Errorf("list probe_author changes: %w", err)
	}

	pm := &ProbeMatrix{
		Files:      make(map[string][]byte),
		Logs:       make(map[string]map[int]string),
		Results:    make(map[string]map[int]string),
		ExecResult: execRes,
	}
	if tampered := append(append([]string{}, changes.Modified...), changes.Deleted...); len(tampered) > 0 {
		sort.Strings(tampered)
		pm.TamperedFiles = tampered
	}

	// Читаем из индекса только Added-пути по шаблону имени зонда; прочие новые
	// файлы (в том числе под .gitignore — их git и так не показывает) игнорируются.
	// Чтение из индекса, а не с диска: символическая ссылка на файле хоста
	// не раскрывается и в матрицу не попадает (follow-up D-019); не обычный
	// файл — непригодный зонд, попадает в skipped_files.
	rawProbes := make(map[string][]byte)
	for _, rel := range changes.Added {
		if !isProbeFileName(rel) {
			continue
		}
		data, rErr := probeWS.ReadStaged(ctx, rel)
		if errors.Is(rErr, gitx.ErrNotRegularFile) {
			pm.SkippedFiles = append(pm.SkippedFiles, rel)
			continue
		}
		if rErr != nil {
			return nil, fmt.Errorf("read new probe %s: %w", rel, rErr)
		}
		rawProbes[rel] = data
	}
	sort.Strings(pm.SkippedFiles)
	// Sources всегда не-nil: даже без зондов старый каталог прогона удаляется (design §2).
	pm.Sources = rawProbes
	if len(rawProbes) == 0 {
		return pm, nil
	}

	probeNames := make([]string, 0, len(rawProbes))
	for name := range rawProbes {
		probeNames = append(probeNames, name)
	}
	sort.Strings(probeNames)

	// Подготавливаем по одному временному worktree на каждого уникального зелёного кандидата.
	candWS := make(map[int]*gitx.Workspace, len(opts.Groups))
	defer func() {
		for _, ws := range candWS {
			_ = ws.Cleanup(context.Background())
		}
	}()

	for _, g := range opts.Groups {
		idx := g.Representative.Index
		ws, err := repo.CreateWorkspace(ctx, gitx.WorkspaceOptions{
			TaskID:     opts.TaskID,
			Name:       fmt.Sprintf("probe-eval-c%d", idx),
			BaseCommit: opts.FrozenBase,
			WithDeps:   true,
		})
		if err != nil {
			return nil, fmt.Errorf("probe evaluation worktree for c%d: %w", idx, err)
		}
		candWS[idx] = ws
		if strings.TrimSpace(g.Representative.Patch) != "" {
			if _, applyErr := gitx.Run(ctx, ws.Path, nil, []byte(g.Representative.Patch), "apply", "--whitespace=nowarn"); applyErr != nil {
				return nil, fmt.Errorf("apply patch of c%d for probe evaluation: %w", idx, applyErr)
			}
		}
	}

	gateTimeout := opts.GateTimeout
	if gateTimeout <= 0 {
		gateTimeout = 2 * time.Minute
	}

	// taintedCand — кандидаты, чья рабочая копия заразилась в ячейке зондов:
	// все их следующие ячейки получают fail без записи файла и без гейта
	// (design add-sandbox §13) — git на машине в такой копии не запускается.
	taintedCand := make(map[int]bool, len(opts.Groups))

	// Проверяем каждый файл зонда отдельно, чтобы ошибка компиляции одного файла не ломала остальные.
	for _, rel := range probeNames {
		content := rawProbes[rel]
		resByCand := make(map[int]string, len(opts.Groups))
		allCompileErr := true

		cmd := probeCellCmd(rel, content)

		for _, g := range opts.Groups {
			idx := g.Representative.Index
			ws := candWS[idx]
			// setLog записывает лог ячейки с результатом не pass (design keep-probe-files §1).
			setLog := func(text string) {
				if pm.Logs[rel] == nil {
					pm.Logs[rel] = make(map[int]string)
				}
				pm.Logs[rel][idx] = text
			}
			if taintedCand[idx] {
				resByCand[idx] = "fail"
				allCompileErr = false
				setLog(fmt.Sprintf("probe not run: working copy of c%d is tainted", idx))
				continue
			}
			// Путь зонда мог стать ссылкой: патч кандидата сделал каталог ссылкой
			// наружу либо код кандидата в предыдущей ячейке занял имя следующего
			// зонда. Пишем только внутрь рабочей копии (design add-sandbox §14):
			// при подменённом пути ячейка — fail, без записи файла и без гейта.
			if probePathCompromised(ws.Path, rel) {
				resByCand[idx] = "fail"
				allCompileErr = false
				setLog("probe not run: path is not a regular file inside the working copy")
				continue
			}
			target := filepath.Join(ws.Path, filepath.FromSlash(rel))
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return nil, err
			}
			if err := os.WriteFile(target, content, 0o644); err != nil {
				return nil, err
			}

			gRes, runErr := executor.ProjectCommand(ctx, opts.Toolchain != nil && opts.Toolchain.Serial, func() (gate.Result, error) { return gate.RunIn(ctx, opts.Sandbox, ws.Path, cmd, gateTimeout) })
			_ = os.Remove(target)

			if runErr != nil {
				// Заражение копии — fail этой ячейки, а не отказ шага
				// (design add-sandbox §13): кандидат помечается, и все его
				// следующие ячейки получают fail без записи и без гейта.
				if errors.Is(runErr, sandbox.ErrTainted) {
					taintedCand[idx] = true
					resByCand[idx] = "fail"
					allCompileErr = false
					setLog(probeCellLog(gRes, runErr))
					continue
				}
				// Сбой песочницы — отказ шага зондов, а не «зонд не компилируется»:
				// иначе исправный зонд молча ушёл бы в skipped_files.
				if errors.Is(runErr, sandbox.ErrRuntime) {
					return nil, fmt.Errorf("probe cell %s on c%d: %w", rel, idx, runErr)
				}
				// Прочая ошибка запуска: лог ячейки — вывод гейта и текст ошибки.
				setLog(probeCellLog(gRes, runErr))
				resByCand[idx] = "compile_error"
				continue
			}
			if gRes.Passed {
				resByCand[idx] = "pass"
				allCompileErr = false
			} else if isBuildFailure(gRes.Output) {
				resByCand[idx] = "compile_error"
				setLog(probeCellLog(gRes, nil))
			} else {
				resByCand[idx] = "fail"
				allCompileErr = false
				setLog(probeCellLog(gRes, nil))
			}
		}

		if allCompileErr {
			pm.SkippedFiles = append(pm.SkippedFiles, rel)
			continue
		}
		pm.Files[rel] = content
		pm.FileNames = append(pm.FileNames, rel)
		pm.Results[rel] = resByCand
	}

	return pm, nil
}

// probeCellLog — текст лога ячейки: вывод гейта, при ошибке запуска — её текст;
// к истёкшему сроку добавляется строка probe timed out (design keep-probe-files §1).
func probeCellLog(res gate.Result, runErr error) string {
	parts := make([]string, 0, 3)
	if res.Output != "" {
		parts = append(parts, res.Output)
	}
	if runErr != nil {
		parts = append(parts, runErr.Error())
	}
	if res.TimedOut {
		parts = append(parts, "probe timed out")
	}
	return strings.Join(parts, "\n")
}

// probePathCompromised проверяет путь зонда rel внутри рабочей копии root перед
// записью файла (design add-sandbox §14): любой существующий компонент —
// символическая ссылка, не-каталог в середине пути или не обычный файл на месте
// самого зонда делают запись небезопасной. Несуществующий компонент — путь
// свободен, запись идёт как прежде.
func probePathCompromised(root, rel string) bool {
	parts := strings.Split(filepath.ToSlash(rel), "/")
	cur := root
	for i, part := range parts {
		cur = filepath.Join(cur, part)
		info, err := os.Lstat(cur)
		if err != nil {
			// Компонента нет — всё, что глубже, тоже нет: путь свободен.
			return false
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return true
		}
		if i < len(parts)-1 {
			if !info.IsDir() {
				return true
			}
			continue
		}
		// На месте самого зонда — только обычный файл (или ничего).
		if !info.Mode().IsRegular() {
			return true
		}
	}
	return false
}

// isProbeFileName определяет, что последний компонент пути (через «/»)
// подходит под шаблон имени зонда fibe_probe_*_test.go.
func isProbeFileName(rel string) bool {
	base := path.Base(filepath.ToSlash(rel))
	return strings.HasPrefix(base, "fibe_probe_") && strings.HasSuffix(base, "_test.go")
}

// buildFailureRe сопоставляет только итоговую строку go test о провале пакета:
// «FAIL <пакет> [build failed]» или «FAIL <пакет> [setup failed]» с начала строки.
// Путь пакета может содержать пробелы: go печатает его как есть, даже когда каталог —
// недопустимый путь импорта («FAIL example.com/demo/odd dir [setup failed]»), поэтому
// путь — «.+», а не «\S+». Эти слова внутри лога теста — обычный провал теста, не ошибка сборки.
var buildFailureRe = regexp.MustCompile("(?m)^FAIL[ \t]+.+ \\[(build|setup) failed\\]\\s*$")

func isBuildFailure(output string) bool {
	return buildFailureRe.MatchString(output)
}

// shellQuote берёт строку в одинарные кавычки по правилам POSIX shell:
// одинарная кавычка внутри заменяется закрытием кавычек, экранированием и открытием.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// probeCellCmd собирает команду ячейки матрицы зондов: пакет — «.» для зонда
// в корне, иначе экранированный каталог файла зонда (путь пишет probe_author,
// то есть ответ модели; символы оболочки в имени каталога не должны исполняться).
// Фильтр -run считается один раз на файл: в ячейке выполняются только тесты
// этого зонда, а не все тесты пакета. Неразбираемый файл идёт без фильтра —
// сборка всё равно упадёт (compile_error).
func probeCellCmd(rel string, content []byte) string {
	pkg := "."
	if dir := filepath.ToSlash(filepath.Dir(rel)); dir != "." && dir != "" {
		pkg = shellQuote("./" + dir)
	}
	if pattern, ok := probeRunFilter(content); ok {
		return "go test -count=1 -run '" + pattern + "' " + pkg
	}
	return "go test -count=1 " + pkg
}

// probeRunFilter возвращает значение флага -run для файла зонда: регулярное
// выражение, совпадающее ровно с именами его верхнеуровневых функций
// Test*, Fuzz*, Example* без получателя (кроме TestMain). ok == false — файл
// не разобран, фильтр не применяется.
func probeRunFilter(src []byte) (pattern string, ok bool) {
	file, err := parser.ParseFile(token.NewFileSet(), "", src, parser.SkipObjectResolution)
	if err != nil {
		return "", false
	}
	var names []string
	for _, decl := range file.Decls {
		fn, isFunc := decl.(*ast.FuncDecl)
		if !isFunc || fn.Recv != nil || fn.Name == nil {
			continue
		}
		name := fn.Name.Name
		if !strings.HasPrefix(name, "Test") && !strings.HasPrefix(name, "Fuzz") && !strings.HasPrefix(name, "Example") {
			continue
		}
		if name == "TestMain" {
			continue
		}
		names = append(names, name)
	}
	if len(names) == 0 {
		return "^$", true
	}
	// Имена — идентификаторы Go, метасимволов регулярных выражений в них нет,
	// экранирование не нужно.
	return "^(" + strings.Join(names, "|") + ")$", true
}

// JudgeJSONSchema задаёт строгую JSON-схему ответа судьи-компаратора.
const JudgeJSONSchema = `{"type":"object","properties":{"verdict":{"type":"string","enum":["winner","all_incomplete"]},"winner":{"type":"string"},"candidates":{"type":"array","items":{"type":"object","properties":{"id":{"type":"string"},"status":{"type":"string","enum":["complete","incomplete","buggy"]},"defects":{"type":"array","items":{"type":"string"}}},"required":["id","status","defects"]}},"summary":{"type":"string"}},"required":["verdict","winner","candidates","summary"]}`

// JudgeCandidateReview хранит разбор одного кандидата от судьи.
type JudgeCandidateReview struct {
	ID      string   `json:"id"`
	Status  string   `json:"status"`
	Defects []string `json:"defects"`
}

// JudgeVerdict хранит итоговый вердикт кросс-семейного судьи.
type JudgeVerdict struct {
	Verdict     string                 `json:"verdict"`
	WinnerLabel string                 `json:"winner"`
	WinnerIndex int                    `json:"winner_index,omitempty"`
	Unjudged    bool                   `json:"unjudged,omitempty"`
	Candidates  []JudgeCandidateReview `json:"candidates,omitempty"`
	Summary     string                 `json:"summary"`
	ExecResult  executor.ExecResult    `json:"exec_result,omitempty"`
}

// AllDefectsSummary собирает список всех найденных судьёй дефектов для передачи в repair(1).
func (v *JudgeVerdict) AllDefectsSummary() string {
	if v == nil {
		return ""
	}
	var parts []string
	for _, c := range v.Candidates {
		for _, d := range c.Defects {
			parts = append(parts, fmt.Sprintf("- [%s/%s] %s", c.ID, c.Status, d))
		}
	}
	if len(parts) == 0 && v.Summary != "" {
		return v.Summary
	}
	return strings.Join(parts, "\n")
}

// JudgeOptions задаёт параметры вызова судьи-компаратора.
type JudgeOptions struct {
	TaskID       string
	TaskPrompt   string
	FrozenBase   string
	AuthorFamily string
	JudgeProfile config.Profile
	Groups       []UniqueGroup
	Probes       *ProbeMatrix
	Timeout      time.Duration
	// Sandbox — среда исполнения запроса судьи (design add-sandbox §6): среда
	// уходит и в режим только чтения; nil — машина пользователя.
	Sandbox sandbox.Env
	// IgnoreRepoSettings — не читать настройки репозитория claude
	// (design sandbox-repo-trust §4).
	IgnoreRepoSettings bool
	// OnExecResult получает ответ исполнителя сразу после вызова судьи, в том числе
	// при отказе и ошибке: токены отказавшего агента не теряются. nil — не нужен.
	OnExecResult func(executor.ExecResult)
	// UsageSink — приёмник наблюдений расхода попыток судьи
	// (complete-token-accounting); nil — учёт не ведётся.
	UsageSink executor.UsageSink
}

// buildJudgePrompt строит промпт судьи-компаратора.
func buildJudgePrompt(opts JudgeOptions, wsPath string) string {
	var sb strings.Builder
	sb.WriteString("You are an independent judge who compares solutions in a Go repository.\n")
	sb.WriteString("The gate tests are already green for every candidate below. Your job is to compare the candidates side by side against the task statement and the repository rules (read the surrounding code with Read/Grep/Glob in the current base directory when needed).\n")
	sb.WriteString("Do NOT prefer a short diff just for its length: a short diff often cuts boundary or channel checks.\n\n")
	sb.WriteString("Task:\n")
	sb.WriteString(opts.TaskPrompt)
	sb.WriteString("\n\n")

	if agentsBytes, rErr := os.ReadFile(filepath.Join(wsPath, "AGENTS.md")); rErr == nil && len(agentsBytes) > 0 {
		sb.WriteString("Repository rules (AGENTS.md):\n")
		sb.Write(agentsBytes)
		sb.WriteString("\n\n")
	}

	if opts.Probes != nil && len(opts.Probes.FileNames) > 0 {
		sb.WriteString("Results of the blind probe tests (candidate × probe matrix):\n")
		for _, pf := range opts.Probes.FileNames {
			sb.WriteString("  " + pf + ":")
			for _, g := range opts.Groups {
				status := opts.Probes.Results[pf][g.Representative.Index]
				sb.WriteString(fmt.Sprintf(" %s=%s", g.Label, status))
			}
			sb.WriteString("\n")
		}
		sb.WriteString("\n")
	}

	for _, g := range opts.Groups {
		// Двоичное содержимое патча в платный запрос не уходит (design own-git-config §2а).
		sb.WriteString(fmt.Sprintf("=== Candidate %s ===\n%s\n\n", g.Label, gitx.TextPatch(g.Representative.Patch)))
	}

	sb.WriteString("Write `summary` and `defects` in English; `verdict`, `winner` and `status` are schema values, use them as is.\n")
	sb.WriteString("If at least one candidate solves the task fully and correctly without significant defects, return verdict=\"winner\" and its label in winner. If every candidate has a significant omission or bug, return verdict=\"all_incomplete\", winner=\"\" and a specific list of defects.\n")

	return sb.String()
}

// Judge запускает кросс-семейного судью в ModeReadOnly внутри чистого базового worktree
// со всеми анонимизированными диффами бок о бок и возвращает структурированный вердикт.
func Judge(ctx context.Context, repo *gitx.Repo, exec AgentExecutor, opts JudgeOptions) (*JudgeVerdict, error) {
	if len(opts.Groups) == 0 {
		return nil, errors.New("no green candidates for the judge")
	}
	if err := swarm.ValidateCrossFamily(opts.AuthorFamily, opts.JudgeProfile.Family, "judge"); err != nil {
		return nil, err
	}

	ws, err := repo.CreateWorkspace(ctx, gitx.WorkspaceOptions{
		TaskID:     opts.TaskID,
		Name:       "judge",
		BaseCommit: opts.FrozenBase,
	})
	if err != nil {
		return nil, fmt.Errorf("create base worktree for judge: %w", err)
	}
	defer func() { _ = ws.Cleanup(context.Background()) }()

	labelToIndex := make(map[string]int, len(opts.Groups))
	for _, g := range opts.Groups {
		labelToIndex[g.Label] = g.Representative.Index
	}

	agentCtx, done := timing.Begin(timing.Agent(ctx, "judge", 0), "executor")
	execRes, err := exec.Run(agentCtx, executor.ExecRequest{
		WorkDir:            ws.Path,
		Prompt:             buildJudgePrompt(opts, ws.Path),
		Profile:            opts.JudgeProfile,
		Mode:               executor.ModeReadOnly,
		JSONSchema:         JudgeJSONSchema,
		Timeout:            opts.Timeout,
		Sandbox:            opts.Sandbox,
		IgnoreRepoSettings: opts.IgnoreRepoSettings,
		// Учёт попыток судьи (complete-token-accounting).
		UsageSink:  opts.UsageSink,
		UsageOwner: opts.TaskID,
		UsageRole:  "judge",
	})
	done(timing.Completed(ctx, err, execRes.TimedOut, execRes.IsError || execRes.ExitCode != 0))
	if opts.OnExecResult != nil {
		opts.OnExecResult(execRes)
	}
	if err != nil {
		return nil, fmt.Errorf("call judge: %w", err)
	}

	// Отказ платного агента (в том числе лимит подписки) — недоступность судьи, а не разбор JSON.
	if execRes.IsError || execRes.TimedOut {
		return nil, fmt.Errorf("judge unavailable: %w: %s", ErrAgentUnavailable, agentUnavailableReason(execRes))
	}

	raw := execRes.StructuredOutput
	if len(raw) == 0 && strings.TrimSpace(execRes.ResultText) != "" {
		raw = []byte(execRes.ResultText)
	}
	var v JudgeVerdict
	if err := json.Unmarshal(raw, &v); err != nil {
		// Ненулевой код выхода при неразбираемом ответе — судья недоступен (нет сети,
		// сбитая авторизация: исполнитель возвращает такой исход без флага ошибки),
		// а не ошибка разбора. Разобравшийся ответ принимается при любом коде.
		if execRes.ExitCode != 0 {
			return nil, fmt.Errorf("judge unavailable: %w: %s", ErrAgentUnavailable, judgeExitReason(execRes))
		}
		return nil, fmt.Errorf("parse judge JSON verdict: %w (raw response: %s)", err, string(raw))
	}
	v.ExecResult = execRes

	switch v.Verdict {
	case "winner":
		idx, ok := labelToIndex[v.WinnerLabel]
		if !ok {
			return nil, fmt.Errorf("judge returned unknown winner label %q", v.WinnerLabel)
		}
		v.WinnerIndex = idx
	case "all_incomplete":
		v.WinnerIndex = 0
	default:
		return nil, fmt.Errorf("invalid judge verdict: %q", v.Verdict)
	}

	return &v, nil
}
