package bench

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/gate"
	"github.com/openfibe/openfibe/internal/core/gitx"
	"github.com/openfibe/openfibe/internal/core/run"
	"github.com/openfibe/openfibe/internal/core/sandbox"
)

// TaskRunner — узкий интерфейс прогона задачи; его реализует *run.Engine.
type TaskRunner interface {
	RunTask(ctx context.Context, spec run.RunSpec) (*run.RunReport, error)
}

// Options задаёт параметры прогона бенча.
type Options struct {
	TasksPath    string
	SrcRepo      string
	OutDir       string
	Executor     string // --executor; пусто — исполнитель профиля
	Slider       run.Slider
	N            int
	AgentTimeout time.Duration
	GateTimeout  time.Duration
	Config       *config.Config
	// Sandbox — среда исполнения задач бенча (design add-sandbox §6): проверяется
	// один раз до первой задачи и уходит в RunSpec каждой задачи;
	// nil — машина пользователя.
	Sandbox sandbox.Env
	// OnTaskDone вызывается после каждой задачи (номер с 1); nil — no-op.
	OnTaskDone func(i, total int, tr TaskResult)
}

// Result — содержимое bench.json.
type Result struct {
	Executor string     `json:"executor"`
	Slider   run.Slider `json:"slider"`
	N        int        `json:"n"`
	// Mode — действующие параметры режима (spec run-modes); в файлах до add-gui
	// поля нет.
	Mode        *config.Mode `json:"mode,omitempty"`
	TasksPath   string       `json:"tasks_path"`
	SrcRepo     string       `json:"src_repo"`
	StartedAt   time.Time    `json:"started_at"`
	Interrupted bool         `json:"interrupted"`
	// StandUnavailable — бенч остановлен: локальный стенд стал недоступен
	// (прерывание контекста важнее: при Interrupted признак ложен).
	StandUnavailable bool         `json:"stand_unavailable"`
	Tasks            []TaskResult `json:"tasks"`
	Summary          Summary      `json:"summary"`
	Comparison       *Comparison  `json:"comparison,omitempty"`
}

// Run прогоняет задачи через TaskRunner: на каждую — снимок в OutDir/tasks/<id>/repo
// и RunTask; после каждой задачи BenchWriter получает результат и bench.json
// перезаписывается атомарно. Ошибка задачи (снимок или RunTask) записывается в её
// результат, бенч продолжается; прерывание контекста записывает задачу со статусом
// INTERRUPTED и останавливает цикл без ошибки; недоступный стенд
// (run.ErrStandUnavailable при неотменённом контексте) также останавливает цикл
// без ошибки, поднимая StandUnavailable результата.
func Run(ctx context.Context, runner TaskRunner, tasks []Task, opts Options) (*Result, error) {
	// Проверка песочницы — один раз до первой задачи и до создания каталога бенча:
	// отказ не оставляет после себя каталог и не прогоняет ни одной задачи.
	if opts.Sandbox != nil {
		if err := run.CheckSandbox(ctx, opts.Sandbox, opts.Config); err != nil {
			return nil, fmt.Errorf("fibe bench: sandbox: %w", err)
		}
	}
	// Пути абсолютные: движок запускает git с cmd.Dir = RepoRoot, и относительный
	// каталог задачи удвоился бы (ревью ddd5b80).
	if opts.OutDir != "" {
		abs, err := filepath.Abs(opts.OutDir)
		if err != nil {
			return nil, fmt.Errorf("bench directory %s: %w", opts.OutDir, err)
		}
		opts.OutDir = abs
	}
	if opts.SrcRepo != "" {
		abs, err := filepath.Abs(opts.SrcRepo)
		if err != nil {
			return nil, fmt.Errorf("task repository %s: %w", opts.SrcRepo, err)
		}
		opts.SrcRepo = abs
	}
	// Параметры режима — те же, что подставит RunTask: -n сильнее режима,
	// зонды бенч включает всегда, кроме cheap.
	slider := opts.Slider
	if slider == "" {
		slider = run.SliderBalanced // как в RunTask
	}
	mode, err := opts.Config.Mode(string(slider))
	if err != nil {
		return nil, fmt.Errorf("fibe bench: %w", err)
	}
	if opts.N > 0 {
		mode.Candidates = opts.N
	}
	if slider != run.SliderCheap {
		mode.Probes = config.ProbesAlways
	}
	maps.DeleteFunc(mode.Effort, func(role, _ string) bool {
		return role == "test_author" || role == "orchestrator" || role == "planner" || strings.HasPrefix(role, "reviewer/")
	})
	mode.TestAuthor = ""
	mode.Reviewers = nil // ревьюеры в бенче не работают (advisory-reviewers)
	if err := ensureOutDir(opts.OutDir); err != nil {
		return nil, err
	}
	res := &Result{
		Mode:      &mode,
		Executor:  opts.Executor,
		Slider:    opts.Slider,
		N:         opts.N,
		TasksPath: opts.TasksPath,
		SrcRepo:   opts.SrcRepo,
		StartedAt: time.Now().UTC(),
	}
	save := func() error {
		res.Summary = Summarize(res.Tasks)
		return WriteResult(filepath.Join(opts.OutDir, ResultFile), res)
	}
	repo := gitx.NewRepo(opts.SrcRepo)
	keep := false
	total := len(tasks)
	for i, t := range tasks {
		if ctx.Err() != nil {
			res.Interrupted = true
			break
		}
		snapDir := filepath.Join(opts.OutDir, "tasks", t.ID, "repo")
		_, snapErr := repo.TaskSnapshot(ctx, snapDir, t.Base, t.Commit, t.Tests)
		var rep *run.RunReport
		var runErr error
		if snapErr == nil {
			rep, runErr = runner.RunTask(ctx, run.RunSpec{
				TaskID:           t.ID,
				RepoRoot:         snapDir,
				TaskPrompt:       Prompt(t),
				Class:            "bugfix",
				BaseRef:          "HEAD",
				GateCmd:          GateCmd(t),
				GateMode:         gate.ModeRedGreen,
				FrozenTests:      t.Tests,
				Slider:           opts.Slider,
				N:                opts.N,
				ExecutorOverride: opts.Executor,
				ForceProbes:      opts.Slider != run.SliderCheap,
				KeepProbes:       &keep,
				SkipReviewers:    true,
				IsolatedSnapshot: true,
				AgentTimeout:     opts.AgentTimeout,
				GateTimeout:      opts.GateTimeout,
				Config:           opts.Config,
				Sandbox:          opts.Sandbox,
			})
		}
		// Исполнитель берётся из флага; без него — из первого отчёта, где он есть.
		if res.Executor == "" && rep != nil && rep.LocalExecutor != "" {
			res.Executor = rep.LocalExecutor
		}
		taskErr := snapErrOr(runErr, snapErr)
		tr := NewTaskResult(t.ID, rep, taskErr)
		if ctx.Err() != nil {
			tr.Status = string(run.StatusInterrupted)
			res.Interrupted = true
			// Ошибка задачи — отмена контекста: называем прерывание, а не шаг,
			// на котором отмена застала задачу; чужие ошибки и пустая остаются.
			if errors.Is(taskErr, context.Canceled) {
				tr.Error = "run interrupted: context canceled"
			}
		} else if errors.Is(runErr, run.ErrStandUnavailable) {
			// Стенд недоступен при неотменённом контексте: задача записана,
			// оставшиеся не запускаются.
			res.StandUnavailable = true
		}
		res.Tasks = append(res.Tasks, tr)
		if opts.OnTaskDone != nil {
			opts.OnTaskDone(i+1, total, tr)
		}
		if err := save(); err != nil {
			return res, err
		}
		if res.Interrupted || res.StandUnavailable {
			break
		}
	}
	return res, nil
}

// snapErrOr возвращает ошибку подготовки задачи: ошибка снимка важнее ошибки прогона.
func snapErrOr(runErr, snapErr error) error {
	if snapErr != nil {
		return snapErr
	}
	return runErr
}

// ensureOutDir проверяет каталог бенча (новый или пустой) и создаёт его.
func ensureOutDir(dir string) error {
	if dir == "" {
		return errors.New("bench directory is not set")
	}
	if fi, err := os.Stat(dir); err == nil {
		if !fi.IsDir() {
			return fmt.Errorf("bench directory %s is not a directory", dir)
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			return fmt.Errorf("read bench directory %s: %w", dir, err)
		}
		if len(entries) > 0 {
			return fmt.Errorf("bench directory %s is not empty", dir)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("check bench directory %s: %w", dir, err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create bench directory %s: %w", dir, err)
	}
	return nil
}
