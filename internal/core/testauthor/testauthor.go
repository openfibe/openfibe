// Package testauthor создаёт воспроизводящие тесты и исправляет их собственные
// ошибки. После каждой принятой правки гейт на исходной базе должен быть RED.
package testauthor

import (
	"context"
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/gate"
	"github.com/openfibe/openfibe/internal/core/gitx"
	"github.com/openfibe/openfibe/internal/core/sandbox"
	"github.com/openfibe/openfibe/internal/core/timing"
	"github.com/openfibe/openfibe/internal/core/toolchain"
)

// AgentExecutor — узкий интерфейс исполнителя на стороне testauthor.
type AgentExecutor interface {
	Run(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error)
}

// Options — параметры одной попытки test_author.
type Options struct {
	OnStart         func()
	Fallback        bool
	PreviousFailure string
	TaskID          string
	TaskPrompt      string
	BaseCommit      string // коммит, на котором гейт зелёный
	Attempt         int    // номер попытки: 1, 2 или 3
	Profile         config.Profile
	GateCmd         string
	GateTimeout     time.Duration
	AgentTimeout    time.Duration
	// Sandbox — среда исполнения попытки и её гейта (design add-sandbox §6);
	// nil — машина пользователя.
	Sandbox sandbox.Env
	// OnProgress получает ход агента попытки; nil — не нужен.
	OnProgress func(executor.AgentProgress)
	// Toolchain — набор инструментов проекта (swarm-any-language): тестовые
	// файлы, промпт и разбор; nil — набор go.
	Toolchain *toolchain.Toolchain
	// UsageSink — приёмник наблюдений расхода попыток test_author
	// (complete-token-accounting); nil — учёт не ведётся.
	UsageSink executor.UsageSink
}

// Attempt — итог одной попытки test_author (элемент test_author.attempts в report.json).
type Attempt struct {
	Module       string            `json:"-"`
	Fix          bool              `json:"fix,omitempty"`
	Fallback     bool              `json:"fallback,omitempty"`
	Contents     map[string][]byte `json:"-"`
	Attempt      int               `json:"attempt"`
	Lane         config.Lane       `json:"lane"`
	ProfileName  string            `json:"profile"`
	Model        string            `json:"model,omitempty"`
	Family       string            `json:"family,omitempty"`
	Files        []string          `json:"files,omitempty"`         // новые тестовые файлы, по алфавиту
	IgnoredFiles []string          `json:"ignored_files,omitempty"` // отброшенные пути, по алфавиту
	Accepted     bool              `json:"accepted"`
	Failure      string            `json:"failure,omitempty"`
	CommitSHA    string            `json:"commit_sha,omitempty"` // коммит Files поверх BaseCommit
	InputTokens  int               `json:"input_tokens"`
	OutputTokens int               `json:"output_tokens"`
	DurationSec  float64           `json:"duration_sec"`
	Patch        string            `json:"-"` // дифф BaseCommit..CommitSHA
	GateOutput   string            `json:"-"`
	GateStarted  bool              `json:"-"`
	// GateDuration — сколько шёл гейт с тестами попытки.
	GateDuration time.Duration `json:"-"`
}

// unavailableReason возвращает причину отказа агента: обрезанный текст ответа
// либо «таймаут»/«флаг ошибки исполнителя». Логика дублирует
// selector.agentUnavailableReason (приватная); вынос в общий пакет — follow-up.
func unavailableReason(res executor.ExecResult) string {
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

// goToolchain — набор go: прежние правила попытки, когда набор не передан.
func goToolchain() toolchain.Toolchain {
	tc, _ := toolchain.Builtin("go")
	return tc
}

// authorPromptFor — промпт по набору: у go правило формата, у других — шаблоны
// тестовых файлов и test_hint набора вместо правила о *_test.go.
func authorPromptFor(task string, tc toolchain.Toolchain) string {
	if tc.GoSyntax {
		return authorPrompt(task)
	}
	rule := "- Create only new test files matching: " + strings.Join(tc.Tests, ", ") + "."
	if tc.TestHint != "" {
		rule += "\n- " + tc.TestHint
	}
	return strings.Replace(basePrompt(task), "- Create only new *_test.go files and new files in testdata/.", rule, 1)
}

// authorPrompt строит промпт автора воспроизводящих тестов.
func authorPrompt(task string) string { return basePrompt(task) + "\n" + formatRule }
func basePrompt(task string) string {
	return fmt.Sprintf(`You are the author of reproducing tests (test_author).
Write a failing test that reproduces the task: the required behavior is not implemented yet.

Task:
%s

Rules:
- Create only new *_test.go files and new files in testdata/.
- Do not change or delete existing files.
- Do not write the implementation.
- The test must fail on the current code because the required behavior does not exist yet.
- Name new symbols the way the task names them.
- Do not run git commit.
- Do not create symbolic links.`, task)
}

// Run выполняет одну попытку test_author. Отклонённая попытка — Accepted == false
// с причиной в Failure и nil-ошибкой; ошибка — только отмена контекста
// (errors.Is(err, context.Canceled)) либо системный сбой (git, файловая система).
func Run(ctx context.Context, repo *gitx.Repo, exec AgentExecutor, opts Options) (Attempt, error) {
	return attempt(ctx, repo, exec, opts, nil)
}

// Fix исправляет собственные ошибки принятого набора на замороженной базе.
func Fix(ctx context.Context, repo *gitx.Repo, exec AgentExecutor, opts Options, fix Correction) (Attempt, error) {
	return attempt(ctx, repo, exec, opts, &fix)
}

func attempt(ctx context.Context, repo *gitx.Repo, exec AgentExecutor, opts Options, fix *Correction) (Attempt, error) {
	base := opts.BaseCommit
	if fix != nil {
		base = fix.Frozen
	}
	start := time.Now()
	a := Attempt{
		Attempt: opts.Attempt, Fix: fix != nil, Fallback: opts.Fallback,
		Lane:        opts.Profile.Lane,
		ProfileName: opts.Profile.Name,
		Model:       opts.Profile.Model,
		Family:      opts.Profile.Family,
	}
	// reject оформляет отклонённую попытку: CommitSHA обнуляется (висящий коммит
	// безвреден), а Patch сохраняется — при отказе на гейте он нужен для
	// test_author<N>.patch; при отказах до коммита Patch и так пуст.
	reject := func(reason string) (Attempt, error) {
		a.Accepted = false
		a.Failure = reason
		a.CommitSHA = ""
		a.DurationSec = time.Since(start).Seconds()
		return a, nil
	}

	// 1. Рабочая копия на BaseCommit: всегда git worktree (нужен ChangesSince),
	// независимо от --isolated-snapshot — как у probe_author.
	name := fmt.Sprintf("test-author%d", opts.Attempt)
	ws, err := repo.CreateWorkspace(ctx, gitx.WorkspaceOptions{
		TaskID:     opts.TaskID,
		Name:       name,
		BaseCommit: base,
		WithDeps:   true,
	})
	if err != nil {
		a.DurationSec = time.Since(start).Seconds()
		return a, fmt.Errorf("create working copy %s: %w", name, err)
	}
	defer func() { _ = ws.Cleanup(context.Background()) }()

	// 2. Промпт начинается маркером (test_author): тесты-стабы отличают вызов
	// test_author от probe_author по этой подстроке.
	tc := goToolchain()
	if opts.Toolchain != nil {
		tc = *opts.Toolchain
	}
	if tc.GoSyntax && fix == nil {
		raw, readErr := ws.ReadStaged(ctx, path.Join(tc.Dir, "go.mod"))
		if readErr != nil && !errors.Is(readErr, gitx.ErrNotRegularFile) {
			return a, readErr
		}
		for line := range strings.SplitSeq(string(raw), "\n") {
			if fields := strings.Fields(line); len(fields) >= 2 && fields[0] == "module" {
				a.Module = strings.Trim(fields[1], "\\\"")
				break
			}
		}
	}
	prompt := authorPromptFor(opts.TaskPrompt, tc)
	if fix != nil {
		prompt = fix.prompt(opts.TaskPrompt)
	} else if opts.PreviousFailure != "" {
		prompt += "\nThe previous attempt was rejected: " + opts.PreviousFailure
	}
	if err := ctx.Err(); err != nil {
		return a, err
	}
	if opts.OnStart != nil {
		opts.OnStart()
	}

	// 3. Запуск агента.
	ctx = timing.Agent(ctx, "test_author", 0)
	execCtx, finish := timing.Begin(ctx, "executor")
	res, err := exec.Run(execCtx, executor.ExecRequest{
		WorkDir:    ws.Path,
		Prompt:     prompt,
		Profile:    opts.Profile,
		Mode:       executor.ModeTestOnly,
		Timeout:    opts.AgentTimeout,
		Sandbox:    opts.Sandbox,
		OnProgress: opts.OnProgress,
		Toolchain:  opts.Toolchain,
		// Учёт попыток test_author (complete-token-accounting).
		UsageSink:  opts.UsageSink,
		UsageOwner: fmt.Sprintf("test-author-%d", opts.Attempt),
		UsageRole:  "test_author",
	})
	finish(timing.Completed(ctx, err, res.TimedOut, res.IsError || res.ExitCode != 0))
	a.InputTokens = res.InputTokens
	a.OutputTokens = res.OutputTokens
	if err != nil {
		// Отмена контекста — ошибка вызывающего, а не отказ попытки.
		if ctxErr := ctx.Err(); ctxErr != nil {
			a.DurationSec = time.Since(start).Seconds()
			return a, fmt.Errorf("test_author agent interrupted: %w", ctxErr)
		}
		if errors.Is(err, sandbox.ErrTainted) || errors.Is(err, sandbox.ErrRuntime) {
			return a, fmt.Errorf("test_author environment: %w", err)
		}
		// Упавший локальный стенд не должен мешать платной попытке: отказ попытки.
		return reject(fmt.Sprintf("run agent: %v", err))
	}
	if res.IsError || res.TimedOut {
		return reject("agent unavailable: " + unavailableReason(res))
	}

	// CLI может оставить частичный файл и завершиться до ответа с IsError.
	if res.ExitCode != 0 {
		return reject(fmt.Sprintf("agent unavailable: exit code %d", res.ExitCode))
	}

	// 4. Учитываются только новые файлы *_test.go и testdata/; правки базы и
	// новые нетестовые файлы отбрасываются и называются в отчёте (как у probe_author).
	changes, err := ws.ChangesSince(ctx, base)
	if err != nil {
		a.DurationSec = time.Since(start).Seconds()
		return a, fmt.Errorf("list test_author changes: %w", err)
	}
	var fileMap map[string][]byte
	var failure string
	if fix != nil {
		fileMap, failure, err = fix.collect(ctx, ws, changes, &a)
		if err != nil {
			return a, err
		}
	} else {
		ignored := append(append([]string{}, changes.Modified...), changes.Deleted...)
		fileMap = make(map[string][]byte, len(changes.Added))
		for _, rel := range changes.Added {
			if !tc.IsTest(rel) {
				ignored = append(ignored, rel)
				continue
			}
			// Новые файлы читаются из индекса git (ChangesSince уже выполнил
			// git add -A), а не с диска: символическая ссылка на файле хоста не
			// раскрывается, и окна между проверкой типа файла и чтением нет
			// (follow-up D-019). Не обычный файл — отбрасывается при любом имени.
			data, rErr := ws.ReadStaged(ctx, rel)
			if errors.Is(rErr, gitx.ErrNotRegularFile) {
				ignored = append(ignored, rel)
				continue
			}
			if rErr != nil {
				a.DurationSec = time.Since(start).Seconds()
				return a, fmt.Errorf("read new file %s: %w", rel, rErr)
			}
			a.Files = append(a.Files, rel)
			fileMap[rel] = data
		}
		sort.Strings(a.Files)
		sort.Strings(ignored)
		a.IgnoredFiles = ignored

		// 5. Без нового *_test.go попытка отклонена; каждый новый *_test.go
		// разбирается синтаксически, гейт при ошибке разбора не запускается.
		// У других наборов годится любой новый тестовый файл, синтаксис не
		// проверяется (swarm-any-language, решение 6).
		var hasTest bool
		for _, rel := range a.Files {
			if !tc.GoSyntax || strings.HasSuffix(rel, "_test.go") {
				hasTest = true
				break
			}
		}
		if !hasTest {
			return reject("no new tests")
		}
		fset := token.NewFileSet()
		for _, rel := range a.Files {
			if !tc.GoSyntax || !strings.HasSuffix(rel, "_test.go") {
				continue
			}
			if _, pErr := parser.ParseFile(fset, rel, fileMap[rel], parser.SkipObjectResolution); pErr != nil {
				return reject(fmt.Sprintf("syntax error in %s: %v", rel, pErr))
			}
		}

	}
	// 6. Коммит всего набора поверх исходной базы без отброшенных правок.
	sha, commitPatch, err := repo.CommitFiles(ctx, gitx.CommitFilesOptions{
		TaskID:  opts.TaskID,
		Name:    name + "-commit",
		Parent:  opts.BaseCommit,
		Files:   fileMap,
		Message: fmt.Sprintf("fibe: test_author tests %s", opts.TaskID),
	})
	if err != nil {
		a.DurationSec = time.Since(start).Seconds()
		return a, fmt.Errorf("commit test_author tests: %w", err)
	}
	a.CommitSHA = sha
	a.Patch = commitPatch
	if failure != "" {
		return reject(failure)
	}

	// 7. Гейт RED на чистой рабочей копии коммита тестов.
	gateWS, err := repo.CreateWorkspace(ctx, gitx.WorkspaceOptions{
		TaskID:     opts.TaskID,
		Name:       name + "-gate",
		BaseCommit: sha,
		WithDeps:   true,
	})
	if err != nil {
		a.DurationSec = time.Since(start).Seconds()
		return a, fmt.Errorf("create working copy %s-gate: %w", name, err)
	}
	defer func() { _ = gateWS.Cleanup(context.Background()) }()

	a.GateStarted = true
	gateCtx, endGate := timing.Begin(ctx, "red_gate")
	gRes, err := gate.RunIn(gateCtx, opts.Sandbox, gateWS.Path, opts.GateCmd, opts.GateTimeout)
	endGate(timing.Completed(ctx, err, gRes.TimedOut, gRes.Passed))
	a.GateOutput, a.GateDuration = gRes.Output, gRes.Duration
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			a.DurationSec = time.Since(start).Seconds()
			return a, fmt.Errorf("test_author gate interrupted: %w", ctxErr)
		}
		a.DurationSec = time.Since(start).Seconds()
		return a, fmt.Errorf("run gate of test_author attempt: %w", err)
	}
	switch {
	case gRes.TimedOut:
		return reject(fmt.Sprintf("gate timed out after %s", opts.GateTimeout))
	case gRes.Passed:
		return reject("tests do not fail on the base: task is not reproduced")
	}

	a.Accepted = true
	a.Contents = fileMap
	a.DurationSec = time.Since(start).Seconds()
	return a, nil
}
