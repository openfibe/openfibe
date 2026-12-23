package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/native/tools"
)

var stageSpec = tools.Spec{Name: "run_stage", Description: "Run a required stage of the active task by its exact id in Build mode. Review requires prior user authorization. Never retry a denied action without user authorization.", InputSchema: json.RawMessage(`{"type":"object","properties":{"id":{"type":"string"}},"required":["id"],"additionalProperties":false}`)}

func (s *Service) activeStage(ctx context.Context, id string, ref history.TaskRef, name string) (history.Task, TaskPolicyData, config.Stage, error) {
	t, ok, err := s.opts.Store.ActiveTask(ctx, id)
	var p TaskPolicyData
	if err != nil {
		return t, p, config.Stage{}, err
	}
	if !ok || ref.TaskID != t.ID || ref.Version != t.Policy.Version || t.Policy.Profile == "" {
		return t, p, config.Stage{}, errors.New("no matching active task policy")
	}
	if err := json.Unmarshal(t.Policy.Policy, &p); err != nil {
		return t, p, config.Stage{}, fmt.Errorf("read stage policy: %w", err)
	}
	if err := p.Profile.Validate(t.Policy.Profile); err != nil {
		return t, p, config.Stage{}, err
	}
	for _, st := range p.Profile.Stages {
		if st.ID == name {
			return t, p, st, nil
		}
	}
	return t, p, config.Stage{}, errors.New("unknown stage for the active task")
}

func (s *Service) startStage(ctx context.Context, t history.Task, q StageRequest) (history.StageAttempt, error) {
	q.DefinitionHash = StageDefinitionHash(q.Stage)
	return s.opts.Store.StartStageAttempt(ctx, history.StageAttempt{SessionID: t.SessionID, TaskID: t.ID, Version: t.Policy.Version, StageID: q.Stage.ID, Request: mustJSON(q)})
}

func (r *turnRun) stageTool(ctx context.Context, raw json.RawMessage) tools.Result {
	fail := func(err error) tools.Result { return tools.Result{Content: err.Error(), IsError: true} }
	if r.model.mode == ModePlan {
		return fail(errors.New("switch to Build mode to run a stage"))
	}
	var in map[string]string
	if json.Unmarshal(raw, &in) != nil || len(in) != 1 || in["id"] == "" {
		return fail(errors.New("provide only a stage id"))
	}
	if err := r.lockCopy(ctx); err != nil {
		return fail(err)
	}
	defer r.unlockCopy()
	t, p, st, err := r.s.activeStage(ctx, r.d.id, r.model.task, in["id"])
	if err != nil {
		return fail(err)
	}
	r.d.mu.Lock()
	carry := r.d.follow
	r.d.mu.Unlock()
	if carry.Enabled() && carry.Phase != "" && (carry.State != "active" || carry.FinalStage != st.ID || carry.Task != r.model.task || userHead(ctx, r.model.repo) != carry.Head) {
		return fail(errors.New("wait for the next required stage"))
	}
	if err := r.s.specGuard(ctx, r.d.id, "direct", false); err != nil {
		return fail(err)
	}
	var result tools.Result
	if st.Review != nil {
		result, err = r.s.runReview(ctx, r.d, r.model.repo, t, p, st, false, false)
	} else {
		result, err = r.commandStage(ctx, t, st)
	}
	if err != nil {
		result.IsError = true
		if result.Content != "" {
			result.Content += "\n"
		}
		result.Content += err.Error()
	}
	ready, err := r.s.TaskReadiness(context.WithoutCancel(ctx), t.SessionID)
	if err != nil {
		return fail(err)
	}
	result.Content += "\n" + taskNote(ready)
	return result
}

func (r *turnRun) commandStage(ctx context.Context, t history.Task, st config.Stage) (tools.Result, error) {
	// После отказа повтор в том же ходе не должен вызвать новую карточку.
	rows, err := r.s.opts.Store.StageAttempts(ctx, t.SessionID, t.ID)
	if err != nil {
		return tools.Result{}, err
	}
	for i := len(rows) - 1; i >= 0; i-- {
		a := rows[i]
		if a.StageID != st.ID || a.Version != t.Policy.Version {
			continue
		}
		var q StageRequest
		if a.State == "denied" && json.Unmarshal(a.Request, &q) == nil && q.Turn == r.turn {
			return tools.Result{}, errors.New("stage denied, wait for a new user action")
		}
		break
	}
	before, err := CaptureStageInputs(ctx, r.model.repo)
	if err != nil {
		return tools.Result{}, err
	}
	a, err := r.s.startStage(ctx, t, StageRequest{Stage: st, Turn: r.turn, BeforeHash: before.Hash})
	if err != nil {
		return tools.Result{}, err
	}
	r.d.mu.Lock()
	r.s.emit(r.d, Event{Kind: EventTask})
	r.d.mu.Unlock()
	out := r.set.StageCommand(ctx, st.Command, st.Dir, time.Duration(st.TimeoutMin)*time.Minute)
	bg := context.WithoutCancel(ctx)
	after, captureErr := CaptureStageInputs(bg, r.model.repo)
	v := StageResult{Outcome: out.Outcome, ExitCode: out.ExitCode, Sandbox: out.Sandbox, AfterHash: after.Hash}
	if captureErr == nil {
		v.ChangedFiles = ChangedStageFiles(before, after)
	}
	state := "failed"
	switch out.Outcome {
	case "exit":
		if *out.ExitCode == 0 && captureErr == nil && before.Hash == after.Hash {
			state = "passed"
		}
	case "denied", "blocked":
		v.Reason = out.Result.Content
		state = out.Outcome
	case "timeout", "cancelled":
		state = out.Outcome
	}
	err = r.s.opts.Store.FinishStageAttempt(bg, t.SessionID, a.ID, state, mustJSON(v))
	r.d.mu.Lock()
	r.s.emit(r.d, Event{Kind: EventTask})
	r.d.mu.Unlock()
	out.Result.IsError = state != "passed"
	return out.Result, errors.Join(err, captureErr)
}
