package chat

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/gitx"
	"github.com/openfibe/openfibe/internal/core/review"
	"github.com/openfibe/openfibe/internal/core/toolchain"
)

// Статусы задачи и её этапов.

const (
	Unassessed string = "Unassessed"
	Blocked    string = "Blocked"
	Incomplete string = "Incomplete"
	Complete   string = "Complete"
)

// TaskPolicyData — снимок настроек в TaskPolicy.Policy. Пути и имя профиля
// хранятся отдельно. База меняется только явным выбором пользователя.
type TaskPolicyData struct {
	Profile                    config.StageProfile
	BaseSHA, RemoteURL, Branch string
	AllowExternal, LocalReview bool
	TargetVersion              int
	InitialHead, InitialInputs string
}

// WithProfile сохраняет адрес, разрешение и базу при смене профиля или путей.
func (p TaskPolicyData) WithProfile(profile config.StageProfile) TaskPolicyData {
	p.Profile = profile
	return p
}

// WithRemote не переносит разрешение на другую ветку или сервер.
func (p TaskPolicyData) WithRemote(url, branch string) TaskPolicyData {
	if p.RemoteURL != url || p.Branch != branch {
		p.AllowExternal = false
		if p.RemoteURL != "" || p.Branch != "" {
			p.TargetVersion++
		}
	}
	p.RemoteURL, p.Branch = url, branch
	return p
}

// StageRequest и StageResult — формат журнала. Отсутствие кода выхода
// отличается от успешного выхода. В журнале нет вывода процесса.
type StageRequest struct {
	Turn                          int
	Stage                         config.Stage
	DefinitionHash, BeforeHash    string
	SHA, RemoteURL, Branch        string
	Base, Reviewer, Model, Family string
	LocalReview                   bool
	TargetVersion                 int
}

type StageResult struct {
	ResponseModel             string
	Outcome                   string
	ExitCode                  *int
	Sandbox                   bool
	AfterHash                 string
	ChangedFiles              []string
	Reason                    string
	PushSHA                   string
	Reviews                   []StageReview
	InputTokens, OutputTokens int
}

// StageReview — результат уже разобранного ответа обязательного ревьюера.
type StageReview struct {
	Reviewer, SHA, Verdict string
	Severities             []string
	Findings               []review.Finding
}

type StageReadiness struct {
	needsFix                      bool
	Command                       []string
	Dir                           string
	TimeoutMin                    int
	ID                            string
	Status                        string
	Reason                        string
	AttemptID                     int64
	ChangedFiles                  []string
	Sandbox                       bool
	MissingReviewers              []string
	Calls, Limit                  int
	PushSHA, PushChecked, Outcome string
	ExitCode                      *int
	Reports                       []StageReview
	Reviewers                     []TaskReviewer
}

type TaskReviewer struct{ Name, Model, Family, State, Reason string }

type TaskReadiness struct {
	scopeChecked                                  bool
	inputs                                        string
	Authors                                       []history.TaskAuthor
	ExternalChanges                               bool
	TaskID                                        int64
	Version                                       int
	Status                                        string
	Stages                                        []StageReadiness
	Reasons, Warnings                             []string
	ExtraPaths, UncommittedOutside, ChangedChecks []string
	ChecksUnavailable, BaseSHA, HeadSHA           string
}

func (r *TaskReadiness) issue(status string, reason string) {
	if status == Blocked || r.Status == Complete {
		r.Status = status
	}
	r.Reasons = append(r.Reasons, reason)
}

// Лимит ограничивает новые запуски и не отменяет прежние одобрения.
func definition(st config.Stage) config.Stage {
	if st.Review != nil {
		r := *st.Review
		r.MaxCalls = 0
		st.Review = &r
	}
	return st
}

// StageDefinitionHash учитывает границы аргументов и порядок ревьюеров.
// В определение не входят версия политики, база и настройка песочницы.
func StageDefinitionHash(stage config.Stage) string {
	stage = definition(stage)
	data, err := json.Marshal(stage)
	if err != nil {
		return ""
	}
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])
}

// TaskReadiness читает активную задачу без запуска модели и без кэша.
// Внешние данные берутся только из журнала.
func (s *Service) TaskReadiness(ctx context.Context, id string) (TaskReadiness, error) {
	task, ok, err := s.opts.Store.ActiveTask(ctx, id)
	if err != nil {
		return TaskReadiness{}, fmt.Errorf("read active task: %w", err)
	}
	if !ok || task.Policy.Profile == "" {
		return TaskReadiness{Status: Unassessed, TaskID: task.ID, Version: task.Policy.Version}, nil
	}
	x, err := s.execution(ctx, id, 0, 0)
	if err != nil {
		return TaskReadiness{}, fmt.Errorf("locate task worktree: %w", err)
	}
	attempts, err := s.opts.Store.StageAttempts(ctx, id, task.ID)
	if err != nil {
		return TaskReadiness{}, fmt.Errorf("read task attempts: %w", err)
	}
	var isTest func(string) bool
	cfg, err := s.opts.Config(x.Repo)
	if err != nil {
		return TaskReadiness{}, fmt.Errorf("load task configuration: %w", err)
	}
	tc, tcErr := toolchain.Resolve(ctx, x.Repo, cfg)
	if tcErr == nil {
		isTest = tc.IsTest
	}
	authors, err := s.opts.Store.TaskAuthors(ctx, id, task.ID)
	if err != nil {
		return TaskReadiness{}, err
	}
	r, err := evaluateTask(ctx, x.Repo, task, attempts, isTest, func(st config.Stage, p TaskPolicyData, head string, rows []history.StageAttempt) StageReadiness {
		v := evaluateReviews(st, p, head, rows, cfg.Profiles)
		if _, err := s.reviewers(ctx, cfg, st, authors); err != nil {
			v.Status = Blocked
			v.Reason = strings.Trim(v.Reason+", "+err.Error(), ", ")
		}
		return v
	})
	r.Authors = authors
	if err == nil {
		if r.inputs == "" && len(r.Stages) > 0 {
			if inputs, e := CaptureStageInputs(ctx, x.Repo); e == nil {
				r.inputs = inputs.Hash
			} else {
				r.Warnings = append(r.Warnings, "cannot identify external edits: "+e.Error())
			}
		}
		last, e := s.opts.Store.TaskWork(ctx, id, task.ID)
		if e != nil {
			return TaskReadiness{}, e
		}
		if last.Head == "" && last.Inputs == "" {
			var initial TaskPolicyData
			if e := json.Unmarshal(task.Policy.Policy, &initial); e != nil {
				return TaskReadiness{}, e
			}
			last.Head, last.Inputs = initial.InitialHead, initial.InitialInputs
		}
		r.ExternalChanges = last.External || last.Head != "" && last.Head != r.HeadSHA || last.Inputs != "" && r.inputs != "" && last.Inputs != r.inputs
	}
	if tcErr != nil && r.ChecksUnavailable == noTaskToolchain {
		r.ChecksUnavailable = fmt.Sprintf("cannot identify tests: %v", tcErr)
	}
	return r, err
}

// EvaluateTask проверяет только рабочую копию и записи ядра. Состояние хода,
// текст ответа и отметки плана не являются подтверждениями этапов.
func EvaluateTask(ctx context.Context, root string, task history.Task, attempts []history.StageAttempt, isTest func(string) bool) (TaskReadiness, error) {
	return evaluateTask(ctx, root, task, attempts, isTest, reviewReadiness)
}

type reviewAssessment func(config.Stage, TaskPolicyData, string, []history.StageAttempt) StageReadiness

func evaluateTask(ctx context.Context, root string, task history.Task, attempts []history.StageAttempt, isTest func(string) bool, assess reviewAssessment) (TaskReadiness, error) {
	r := TaskReadiness{TaskID: task.ID, Version: task.Policy.Version, Status: Unassessed}
	if task.Policy.Profile == "" {
		return r, nil
	}
	r.Status = Complete
	var policy TaskPolicyData
	if err := json.Unmarshal(task.Policy.Policy, &policy); err != nil || task.Policy.Version < 1 {
		r.issue(Blocked, "select a valid task profile")
		return r, nil
	}
	if err := policy.Profile.Validate(task.Policy.Profile); err != nil {
		r.issue(Blocked, "select a valid task profile: "+err.Error())
		return r, nil
	}
	r.BaseSHA = policy.BaseSHA
	_, info, rulesErr := repoRules(root)
	if rulesErr != nil || info.state != ruleOK {
		reason := "load the complete AGENTS.md file"
		if info.state != "" {
			reason += " (" + info.state + ")"
		}
		if policy.Profile.RequireFullRules {
			r.issue(Blocked, reason)
		} else {
			r.Warnings = append(r.Warnings, reason)
		}
	}
	state, err := gitx.StateOf(ctx, root)
	if err != nil || state == gitx.StateMissing {
		r.issue(Blocked, "check git and the task folder")
		r.ChecksUnavailable = "cannot inspect task folder"
	} else if err := r.inspectScope(ctx, root, state, task.Policy.Paths, policy.Profile.Stages, isTest); err != nil {
		r.issue(Blocked, "check task repository: "+err.Error())
		r.ChecksUnavailable = "cannot compare task files"
	}
	var inputs StageInputs
	if slices.ContainsFunc(policy.Profile.Stages, func(st config.Stage) bool { return st.Review == nil }) {
		r.Warnings = append(r.Warnings, "command inputs exclude ignored untracked files and openspec change task lists")
		if err == nil && state != gitx.StateMissing {
			inputs, err = captureStageInputs(ctx, root, state)
			if err != nil {
				r.issue(Incomplete, "cannot capture command inputs: "+err.Error())
			}
		}
	}
	r.inputs = inputs.Hash
	// Попытки других задач и будущих версий не участвуют в оценке.
	var records []history.StageAttempt
	for _, a := range attempts {
		if a.SessionID == task.SessionID && a.TaskID == task.ID && a.Version >= 1 && a.Version <= task.Policy.Version {
			records = append(records, a)
		}
	}
	slices.SortStableFunc(records, func(a, b history.StageAttempt) int { return cmp.Compare(a.ID, b.ID) })
	for _, stage := range policy.Profile.Stages {
		var status StageReadiness
		if stage.Review == nil {
			status = commandReadiness(stage, inputs.Hash, records)
			status.Command, status.Dir, status.TimeoutMin = stage.Command, stage.Dir, stage.TimeoutMin
		} else {
			status = assess(stage, policy, r.HeadSHA, records)
		}
		r.Stages = append(r.Stages, status)
		if status.Status != Complete {
			r.issue(status.Status, "stage "+stage.ID+": "+status.Reason)
		}
	}
	if err := ctx.Err(); err != nil {
		return TaskReadiness{}, err
	}
	return r, nil
}

func (q *StageRequest) matches(raw json.RawMessage, stage config.Stage, hash string) bool {
	return json.Unmarshal(raw, q) == nil && hash != "" && q.DefinitionHash == hash && reflect.DeepEqual(definition(q.Stage), definition(stage))
}

func commandReadiness(stage config.Stage, current string, records []history.StageAttempt) StageReadiness {
	out := StageReadiness{ID: stage.ID, Status: Incomplete, Reason: "run this stage"}
	if current == "" {
		out.Reason = "command inputs are unavailable"
		return out
	}
	hash := StageDefinitionHash(stage)
	// Попытки идут по номеру запуска. Сохраняем последнюю решающую отдельно:
	// отмена, отказ и прерывание повтора не отменяют предыдущий успех.
	var decisive *StageReadiness
	var running bool
	for _, a := range records {
		var req StageRequest
		if a.StageID != stage.ID || !req.matches(a.Request, stage, hash) {
			continue
		}
		var result StageResult
		err := json.Unmarshal(a.Result, &result)
		if req.BeforeHash != current {
			if err == nil && result.AfterHash == current && len(result.ChangedFiles) > 0 {
				running = false
				out = commandChanged(stage.ID, a.ID, result)
				if result.Outcome == "exit" || a.State == "timeout" {
					changed := out
					decisive = &changed
				}
			} else if out.AttemptID == 0 {
				out.Reason = "inputs changed, run this stage again"
			}
			continue
		}
		v := StageReadiness{ID: stage.ID, AttemptID: a.ID, Status: Incomplete, Reason: a.State, Sandbox: result.Sandbox, Outcome: result.Outcome, ExitCode: result.ExitCode, ChangedFiles: result.ChangedFiles}
		running = a.State == "running"
		switch a.State {
		case "running":
			v.Outcome = "running"
		// Текущий запуск ещё может изменить результат.
		case "denied", "blocked":
			v.Status = Blocked
			v.Reason = "resolve the permission or environment restriction and retry"
			if result.Reason != "" {
				v.Reason += ": " + result.Reason
			}
		case "cancelled", "interrupted":
		case "timeout":
			v.Reason = "command timed out"
			decisive = &v
		default:
			if err == nil && a.State == "failed" && result.Outcome == "launch_error" {
				v.Reason = "command failed to start"
				break
			}
			switch {
			case err != nil || result.Outcome != "exit" || result.ExitCode == nil:
				v.Reason = "missing or invalid command result"
			case len(result.ChangedFiles) > 0:
				v = commandChanged(stage.ID, a.ID, result)
			case *result.ExitCode != 0:
				v.Reason = fmt.Sprintf("command exited with code %d", *result.ExitCode)
			case a.State != "passed":
				v.Reason = "command did not pass"
			case result.AfterHash != current:
				v.Reason = "command inputs changed or could not be confirmed"
			default:
				v.Status, v.Reason = Complete, ""
			}
			decisive = &v
		}
		out = v
	}
	if decisive != nil && !running && (decisive.Status == Complete || out.Status != Blocked) {
		return *decisive
	}
	return out
}

func commandChanged(id string, attemptID int64, result StageResult) StageReadiness {
	return StageReadiness{ID: id, AttemptID: attemptID, Status: Incomplete, Outcome: result.Outcome, ExitCode: result.ExitCode,
		Reason: "command changed inputs: " + strings.Join(result.ChangedFiles, ", "), ChangedFiles: result.ChangedFiles, Sandbox: result.Sandbox}
}

// Блок записывается вместе с сообщением, чтобы история Native сохраняла префикс.
func taskNote(r TaskReadiness) string {
	var b strings.Builder
	fmt.Fprintf(&b, "[OpenFibe task progress, source: stage journal and working copy]\nTask %d, policy %d: %s", r.TaskID, r.Version, r.Status)
	if r.Status == Complete {
		b.WriteString(" (required stages passed)")
	}
	for _, reason := range r.Reasons {
		fmt.Fprintf(&b, "\n- %s", reason)
	}
	if r.Status != Complete {
		b.WriteString("\nUse run_stage with the listed stage id in Build mode. Only the current task progress applies. Do not retry a denied action without user authorization.")
	}
	return b.String()
}
