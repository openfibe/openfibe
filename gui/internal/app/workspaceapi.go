package app

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"time"

	"github.com/openfibe/openfibe/internal/core/chat"
	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/gitx"
	"github.com/openfibe/openfibe/internal/core/proc"
	"github.com/openfibe/openfibe/internal/core/workspace"
)

// WorkspaceAPI — ветки и ворктри проекта (привязка Wails поверх internal/core/workspace).
// Отказ ядра приходит полем результата: ошибка Wails дошла бы до окна только строкой.
type WorkspaceAPI struct {
	svc *workspace.Service
}

// Refusal — отказ действия без цепочки ошибок: вид и параметры для текста окна.
type Refusal struct {
	Kind      string
	Count     int
	Path      string
	Missing   bool
	By        string
	RunID     int64
	State     string
	Reason    string
	GitStderr string
}

// OverviewResult — сводка проекта или отказ её построить.
type OverviewResult struct {
	Overview workspace.Overview
	Refusal  *Refusal
}

// ActionResult — итог действия: отказ, путь созданного ворктри и предупреждения.
type ActionResult struct {
	Refusal  *Refusal
	Path     string
	Warnings []workspace.Warning
}

// RemovePlanResult — план удаления для подтверждения или отказ.
type RemovePlanResult struct {
	Plan    *workspace.RemovalPlan
	Refusal *Refusal
}

// PrunePlanResult — план очистки отсутствующих ворктри или отказ.
type PrunePlanResult struct {
	Plan    *workspace.PrunePlan
	Refusal *Refusal
}

// newWorkspace собирает сервис веток и ворктри: git и действия — с реестром
// блокировок роя, сеансы и прогоны — из истории, ходы и замок записи — из чата.
func newWorkspace(locks *gitx.WorktreeLocks, st *history.Store, svc *chat.Service) *workspace.Service {
	return workspace.New(workspace.NewGit(locks), workspace.HistorySessions(st), workspace.HistoryRuns(st), svc, time.Now).
		WithInspector(workspace.NewInspector(locks)).
		WithBranchOps(workspace.NewBranchOps(locks)).
		WithCopyLocks(svc).
		WithWorktreeOps(workspace.NewWorktreeOps(locks)).
		WithRemoveOps(workspace.NewRemoveOps(locks)).
		WithPruneOps(workspace.NewPruneOps(locks))
}

// NewWorkspaceAPI — привязка для окна и функция, задающая сервис ядра.
func NewWorkspaceAPI() (*WorkspaceAPI, func(*workspace.Service)) {
	a := &WorkspaceAPI{}
	return a, func(s *workspace.Service) { a.svc = s }
}

// refusalOf переводит отказ ядра в результат окна; прочая ошибка возвращается как есть.
func refusalOf(err error) (*Refusal, error) {
	if err == nil {
		return nil, nil
	}
	var r *workspace.Refusal
	if !errors.As(err, &r) {
		return nil, err
	}
	return &Refusal{
		Kind: string(r.Kind), Count: r.Count, Path: r.Path, Missing: r.Missing, By: r.By,
		RunID: r.RunID, State: r.State, Reason: r.Reason, GitStderr: r.GitStderr,
	}, nil
}

func (a *WorkspaceAPI) service() (*workspace.Service, error) {
	if a.svc == nil {
		return nil, errors.New("workspace service is not ready")
	}
	return a.svc, nil
}

// Overview — ветки и ворктри проекта dir.
func (a *WorkspaceAPI) Overview(ctx context.Context, dir string) (OverviewResult, error) {
	s, err := a.service()
	if err != nil {
		return OverviewResult{}, err
	}
	ov, err := s.Overview(ctx, dir)
	ref, err := refusalOf(err)
	if err != nil {
		return OverviewResult{}, fmt.Errorf("workspace overview: %w", err)
	}
	return OverviewResult{Overview: ov, Refusal: ref}, nil
}

// Switch переключает рабочую копию dir на ветку branch.
func (a *WorkspaceAPI) Switch(ctx context.Context, dir, branch string) (ActionResult, error) {
	s, err := a.service()
	if err != nil {
		return ActionResult{}, err
	}
	ref, err := refusalOf(s.Switch(ctx, dir, branch))
	if err != nil {
		return ActionResult{}, fmt.Errorf("switch branch: %w", err)
	}
	return ActionResult{Refusal: ref}, nil
}

// CreateBranch создаёт ветку name от HEAD рабочей копии dir и переключается на неё.
func (a *WorkspaceAPI) CreateBranch(ctx context.Context, dir, name string) (ActionResult, error) {
	s, err := a.service()
	if err != nil {
		return ActionResult{}, err
	}
	ref, err := refusalOf(s.CreateBranch(ctx, dir, name))
	if err != nil {
		return ActionResult{}, fmt.Errorf("create branch: %w", err)
	}
	return ActionResult{Refusal: ref}, nil
}

// CreateWorktree создаёт ворктри с новой веткой branch от локальной ветки from.
func (a *WorkspaceAPI) CreateWorktree(ctx context.Context, dir, branch, from string) (ActionResult, error) {
	s, err := a.service()
	if err != nil {
		return ActionResult{}, err
	}
	c, err := s.CreateWorktree(ctx, dir, branch, from)
	ref, err := refusalOf(err)
	if err != nil {
		return ActionResult{}, fmt.Errorf("create worktree: %w", err)
	}
	res := ActionResult{Refusal: ref, Path: c.Path}
	if c.Warning != nil {
		res.Warnings = []workspace.Warning{*c.Warning}
	}
	return res, nil
}

// PlanRemove — план удаления ворктри path для подтверждения.
func (a *WorkspaceAPI) PlanRemove(ctx context.Context, dir, path string) (RemovePlanResult, error) {
	s, err := a.service()
	if err != nil {
		return RemovePlanResult{}, err
	}
	plan, err := s.PlanRemove(ctx, dir, path)
	ref, err := refusalOf(err)
	if err != nil {
		return RemovePlanResult{}, fmt.Errorf("plan worktree removal: %w", err)
	}
	if ref != nil {
		return RemovePlanResult{Refusal: ref}, nil
	}
	return RemovePlanResult{Plan: &plan}, nil
}

// Remove удаляет ворктри по подтверждённому плану.
func (a *WorkspaceAPI) Remove(ctx context.Context, dir string, plan workspace.RemovalPlan) (ActionResult, error) {
	s, err := a.service()
	if err != nil {
		return ActionResult{}, err
	}
	ref, err := refusalOf(s.RemoveWorktree(ctx, dir, plan))
	if err != nil {
		return ActionResult{}, fmt.Errorf("remove worktree: %w", err)
	}
	return ActionResult{Refusal: ref}, nil
}

// PlanPrune — список отсутствующих ворктри для подтверждения очистки.
func (a *WorkspaceAPI) PlanPrune(ctx context.Context, dir string) (PrunePlanResult, error) {
	s, err := a.service()
	if err != nil {
		return PrunePlanResult{}, err
	}
	plan, err := s.PlanPrune(ctx, dir)
	ref, err := refusalOf(err)
	if err != nil {
		return PrunePlanResult{}, fmt.Errorf("plan worktree cleanup: %w", err)
	}
	if ref != nil {
		return PrunePlanResult{Refusal: ref}, nil
	}
	return PrunePlanResult{Plan: &plan}, nil
}

// Prune очищает подтверждённые регистрации; Warnings — оставшиеся (not_pruned).
func (a *WorkspaceAPI) Prune(ctx context.Context, dir string, plan workspace.PrunePlan) (ActionResult, error) {
	s, err := a.service()
	if err != nil {
		return ActionResult{}, err
	}
	left, err := s.PruneMissing(ctx, dir, plan)
	ref, err := refusalOf(err)
	if err != nil {
		return ActionResult{}, fmt.Errorf("clean up worktrees: %w", err)
	}
	return ActionResult{Refusal: ref, Warnings: left}, nil
}

// RevealCommand — команда системного файлового менеджера для каталога path.
func RevealCommand(goos, path string) (string, []string) {
	switch goos {
	case "darwin":
		return "open", []string{"--", path}
	case "windows":
		return "explorer", []string{path}
	default:
		return "xdg-open", []string{path}
	}
}

// revealTimeout — сколько ждём лаунчер файлового менеджера: xdg-open иногда
// не возвращается, пока открытое приложение работает.
const revealTimeout = 10 * time.Second

// Reveal показывает каталог path в системном файловом менеджере. Запуск —
// через proc ядра: своя группа процессов и остановка всей группы по отмене.
func (a *WorkspaceAPI) Reveal(ctx context.Context, path string) error {
	name, args := RevealCommand(runtime.GOOS, path)
	cctx, cancel := context.WithTimeout(ctx, revealTimeout)
	defer cancel()
	res, err := proc.Run(cctx, "", nil, nil, time.Second, name, args...)
	if err == nil && res.ExitCode != 0 && runtime.GOOS != "windows" {
		err = fmt.Errorf("exit code %d", res.ExitCode)
	}
	// Молча проходит только истёкший срок ожидания лаунчера; отмена вызова — ошибка.
	if err != nil && !(errors.Is(cctx.Err(), context.DeadlineExceeded) && ctx.Err() == nil) {
		return fmt.Errorf("show %s in the file manager: %w (%s)", path, err, strings.TrimSpace(string(res.Stderr)))
	}
	return nil
}
