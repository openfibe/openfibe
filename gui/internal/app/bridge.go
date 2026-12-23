package app

import (
	"context"
	"encoding/json"

	"github.com/openfibe/openfibe/internal/core/chat"
	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/gitx"
	"github.com/openfibe/openfibe/internal/core/snapshot"
)

// ChatAPI — методы диалогов для фронтенда (привязка Wails). Правил продукта здесь
// нет: каждый метод передаёт вызов chat.Service как есть.
type ChatAPI struct {
	svc *chat.Service
}

// NewChatAPI — привязка для окна и функция, подключающая к ней сервис. Окно
// создаётся раньше ядра: второй экземпляр приложения завершается в
// application.New и не должен открыть sessions.db (его Recover пометил бы ходы
// первого прерванными).
func NewChatAPI() (*ChatAPI, func(*chat.Service)) {
	a := &ChatAPI{}
	return a, func(svc *chat.Service) { a.svc = svc }
}

// Open — снимок диалога с его Seq: окно применяет только события новее.
func (a *ChatAPI) Open(ctx context.Context, id string) (chat.State, error) {
	return a.svc.Open(ctx, id)
}

func (a *ChatAPI) Create(ctx context.Context, repo string) (history.Session, error) {
	return a.svc.Create(ctx, repo)
}

func (a *ChatAPI) Worktree(ctx context.Context, id, action, token string, paths []string) (chat.TreeView, error) {
	return a.svc.Worktree(ctx, id, action, token, paths)
}

func (a *ChatAPI) Trees(ctx context.Context, project string) ([]chat.TreeView, error) {
	return a.svc.Trees(ctx, project)
}

func (a *ChatAPI) List(ctx context.Context, repo, query string) ([]history.Session, error) {
	return a.svc.List(ctx, repo, query)
}

// Send — сообщение с картинками; данные картинок приходят строкой base64.
func (a *ChatAPI) Send(ctx context.Context, id, text string, images []chat.ImageInput) error {
	return a.svc.SendRouted(ctx, id, "auto", text, images)
}

// SendRouted — явный выбор способа работы до обращения к оркестратору.
func (a *ChatAPI) SendRouted(ctx context.Context, id, route, text string, images []chat.ImageInput) error {
	return a.svc.SendRouted(ctx, id, route, text, images)
}
func (a *ChatAPI) ApplyLocal(ctx context.Context, id string, turn int, checksum string) (chat.ApplyResult, error) {
	return a.svc.ApplyLocal(ctx, id, turn, checksum)
}

// Image — картинка диалога по ссылке из истории.
func (a *ChatAPI) Image(ctx context.Context, id, image string) (chat.ImageData, error) {
	return a.svc.Image(ctx, id, image)
}

// ImageLimits — пределы картинок ядра для поля ввода.
func (a *ChatAPI) ImageLimits() chat.ImageLimits { return chat.Limits() }

func (a *ChatAPI) Stop(ctx context.Context, id string) error { return a.svc.Stop(ctx, id) }

func (a *ChatAPI) Unqueue(ctx context.Context, id string, queued int64) error {
	return a.svc.Unqueue(ctx, id, queued)
}

func (a *ChatAPI) Answer(ctx context.Context, id string, card int64, answers []chat.Answer) error {
	return a.svc.Answer(ctx, id, card, answers)
}

func (a *ChatAPI) Decide(ctx context.Context, id string, card int64, dec chat.Decision) error {
	return a.svc.Decide(ctx, id, card, dec)
}

func (a *ChatAPI) Reject(ctx context.Context, id string, card int64) error {
	return a.svc.Reject(ctx, id, card)
}

func (a *ChatAPI) SetDraft(ctx context.Context, id, draft string) error {
	return a.svc.SetDraft(ctx, id, draft)
}

func (a *ChatAPI) SetMode(ctx context.Context, id, mode string) error {
	return a.svc.SetMode(ctx, id, mode)
}

// SetPermissions выбирает режим разрешений диалога (chat-permissions).
func (a *ChatAPI) SetPermissions(ctx context.Context, id, perm string) error {
	return a.svc.SetPermissions(ctx, id, perm)
}

func (a *ChatAPI) SetModel(ctx context.Context, id, model string) error {
	return a.svc.SetModel(ctx, id, model)
}

func (a *ChatAPI) SetEffort(ctx context.Context, id, model, level string) error {
	return a.svc.SetEffort(ctx, id, model, level)
}

func (a *ChatAPI) SetSlider(ctx context.Context, id, slider string) error {
	return a.svc.SetSlider(ctx, id, slider)
}

func (a *ChatAPI) SetTitle(ctx context.Context, id, title string) error {
	return a.svc.SetTitle(ctx, id, title)
}

func (a *ChatAPI) Compact(ctx context.Context, id string) error { return a.svc.Compact(ctx, id) }

func (a *ChatAPI) Delete(ctx context.Context, id string) error { return a.svc.Delete(ctx, id) }

func (a *ChatAPI) Fork(ctx context.Context, id string, message int64) (history.Session, error) {
	return a.svc.Fork(ctx, id, message)
}

// Models — профили, которые можно выбрать моделью диалога в проекте repo.
func (a *ChatAPI) Models(ctx context.Context, repo string) ([]chat.ModelChoice, error) {
	return a.svc.Models(ctx, repo)
}

// Helpers — готовность поиска и роя диалога: предупреждение над полем ввода.
func (a *ChatAPI) Helpers(ctx context.Context, id string) (chat.Helpers, error) {
	return a.svc.Helpers(ctx, id)
}

// Skills — скиллы для подсказки после «/».
func (a *ChatAPI) Skills(ctx context.Context, repo string) ([]chat.SkillChoice, error) {
	return a.svc.Skills(ctx, repo)
}

// Files — файлы рабочей копии для подсказки после «@».
func (a *ChatAPI) Files(ctx context.Context, repo string) ([]string, error) {
	return a.svc.Files(ctx, repo)
}

// ActionDiffs — дифы правок диалога для ленты.
func (a *ChatAPI) ActionDiffs(ctx context.Context, id string) ([]chat.ActionDiff, error) {
	return a.svc.ActionDiffs(ctx, id)
}

// WorkingChanges — незакоммиченные изменения проекта.
func (a *ChatAPI) WorkingChanges(ctx context.Context, repo string) (chat.Changes, error) {
	return a.svc.WorkingChanges(ctx, repo)
}

// SessionChanges — изменения рабочей копии, сделанные диалогом.
func (a *ChatAPI) SessionChanges(ctx context.Context, id string) (chat.Changes, error) {
	return a.svc.SessionChanges(ctx, id)
}

func (a *ChatAPI) AgentTranscript(ctx context.Context, id string, agent int64) (json.RawMessage, error) {
	return a.svc.AgentTranscript(ctx, id, agent)
}

func (a *ChatAPI) PreviewRevert(ctx context.Context, id string, message int64) (chat.RevertPreview, error) {
	return a.svc.PreviewRevert(ctx, id, message)
}

func (a *ChatAPI) Revert(ctx context.Context, id string, message int64, kind history.RevertKind, shown []snapshot.PathPlan, overwrite []string) (chat.RevertResult, error) {
	return a.svc.Revert(ctx, id, message, kind, shown, overwrite)
}

func (a *ChatAPI) RetryRevert(ctx context.Context, id string) (chat.RevertResult, error) {
	return a.svc.RetryRevert(ctx, id)
}

func (a *ChatAPI) Unrevert(ctx context.Context, id string, overwrite []string) (chat.RevertResult, error) {
	return a.svc.Unrevert(ctx, id, overwrite)
}

// SwarmReady — можно ли передать задачу рою и чего из git не хватает.
func (a *ChatAPI) SwarmReady(ctx context.Context, repo string) chat.SwarmReady {
	return a.svc.SwarmReady(ctx, repo)
}

// SwarmBase — что войдёт в первый коммит проекта; ничего не создаёт.
func (a *ChatAPI) SwarmBase(ctx context.Context, repo string) (gitx.FirstCommit, error) {
	return a.svc.SwarmBase(ctx, repo)
}

// CreateSwarmBase создаёт репозиторий и первый коммит из показанных файлов; зовётся
// только с согласия пользователя.
func (a *ChatAPI) CreateSwarmBase(ctx context.Context, repo string, files []string) (chat.SwarmReady, error) {
	return a.svc.CreateSwarmBase(ctx, repo, files)
}

func (a *ChatAPI) ProposeSwarm(ctx context.Context, id, task string) (history.Run, error) {
	return a.svc.ProposeSwarm(ctx, id, task)
}

func (a *ChatAPI) EditSwarm(ctx context.Context, id string, runID int64, task, slider string) error {
	return a.svc.EditSwarm(ctx, id, runID, task, slider)
}

func (a *ChatAPI) EditSwarmToolchain(ctx context.Context, id string, runID int64, tc chat.SwarmToolchain) error {
	return a.svc.EditSwarmToolchain(ctx, id, runID, tc)
}

func (a *ChatAPI) AcceptSwarmToolchain(ctx context.Context, id string, runID int64) error {
	return a.svc.AcceptSwarmToolchain(ctx, id, runID)
}

func (a *ChatAPI) ConfirmSwarm(ctx context.Context, id string, runID int64) error {
	return a.svc.ConfirmSwarm(ctx, id, runID)
}

func (a *ChatAPI) RejectSwarm(ctx context.Context, id string, runID int64, comment string) error {
	return a.svc.RejectSwarm(ctx, id, runID, comment)
}

func (a *ChatAPI) StopSwarm(ctx context.Context, id string, runID int64) error {
	return a.svc.StopSwarm(ctx, id, runID)
}

func (a *ChatAPI) ReselectSwarm(ctx context.Context, id string, runID int64) error {
	return a.svc.ReselectSwarm(ctx, id, runID)
}

func (a *ChatAPI) ApplySwarm(ctx context.Context, id string, runID int64) (chat.ApplyResult, error) {
	return a.svc.ApplySwarm(ctx, id, runID)
}

func (a *ChatAPI) TaskPanel(ctx context.Context, id string) (chat.TaskPanel, error) {
	return a.svc.TaskPanel(ctx, id)
}
func (a *ChatAPI) Instructions(ctx context.Context, id string) (chat.InstructionSnapshot, error) {
	return a.svc.Instructions(ctx, id)
}
func (a *ChatAPI) SaveTask(ctx context.Context, id string, in chat.TaskSettings) error {
	return a.svc.SaveTask(ctx, id, in)
}
func (a *ChatAPI) SelectTask(ctx context.Context, id string, taskID int64) error {
	return a.svc.SelectTask(ctx, id, taskID)
}
func (a *ChatAPI) CloseTask(ctx context.Context, id string, ref history.TaskRef) error {
	return a.svc.CloseTask(ctx, id, ref)
}
func (a *ChatAPI) ReviewTask(ctx context.Context, id string, ref history.TaskRef, stage string, checkOnly bool) error {
	return a.svc.ReviewTask(ctx, id, ref, stage, checkOnly)
}

func (a *ChatAPI) FollowOptions(ctx context.Context, id string) (chat.FollowOptions, error) {
	return a.svc.FollowOptions(ctx, id)
}
func (a *ChatAPI) EnableFollow(ctx context.Context, id, change string, limit int, profile string, selected int64) error {
	return a.svc.EnableFollow(ctx, id, change, limit, profile, selected)
}
func (a *ChatAPI) ControlFollow(ctx context.Context, id, action string, limit int) error {
	return a.svc.ControlFollow(ctx, id, action, limit)
}
func (a *ChatAPI) CleanupCopy(ctx context.Context, id, token string) (history.Cleanup, error) {
	return a.svc.CleanupCopy(ctx, id, token)
}

func (a *ChatAPI) SpecStatus(ctx context.Context, id string) (history.SpecReview, error) {
	return a.svc.SpecStatus(ctx, id)
}
func (a *ChatAPI) PreviewSpec(ctx context.Context, id string, in chat.SpecSelection) (history.SpecReview, error) {
	return a.svc.PreviewSpec(ctx, id, in)
}
func (a *ChatAPI) ReviewSpec(ctx context.Context, id, snapshot string) error {
	return a.svc.ReviewSpec(ctx, id, snapshot)
}
func (a *ChatAPI) CancelSpec(ctx context.Context, id string, revision int64) error {
	return a.svc.CancelSpec(ctx, id, revision)
}
func (a *ChatAPI) CommitPlan(ctx context.Context, id, token string) (chat.PlanCommit, error) {
	return a.svc.CommitPlan(ctx, id, token)
}
func (a *ChatAPI) ArchiveCLI(ctx context.Context, id, bin, node, confirm string) (history.CLITrust, error) {
	return a.svc.ArchiveCLI(ctx, id, bin, node, confirm)
}
func (a *ChatAPI) MergeArchive(ctx context.Context, id, token string) (chat.ArchiveMerge, error) {
	return a.svc.MergeArchive(ctx, id, token)
}
