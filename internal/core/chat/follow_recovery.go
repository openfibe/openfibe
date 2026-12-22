package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/gate"
	"github.com/openfibe/openfibe/internal/core/gitx"
	"github.com/openfibe/openfibe/internal/core/native/tools"
	"github.com/openfibe/openfibe/internal/core/run"
	"github.com/openfibe/openfibe/internal/core/runs"
	"github.com/openfibe/openfibe/internal/core/sandbox"
)

type recoveryData struct {
	Ceiling, Planner int
	Frozen           string
	Gate             run.RecoveryGate
	Diagnostics      string
	Sums             map[string]string
}

func encodeGate(rep *run.RunReport, ceiling int) string {
	g := rep.RecoveryGate
	g.Command, g.Timeout, g.Sandbox = rep.GateCmd, time.Duration(rep.GateTimeoutSec*float64(time.Second)), rep.Sandbox
	var out strings.Builder
	if a := rep.TestAuthor; a != nil {
		fmt.Fprintf(&out, "test author: files %v diagnostics %v\n", a.Files, a.Errors)
		for _, v := range a.Attempts {
			fmt.Fprintf(&out, "%s %s accepted=%t fix=%t %s\n", v.ProfileName, v.Model, v.Accepted, v.Fix, v.Failure)
		}
	}
	for _, v := range rep.Candidates {
		fmt.Fprintf(&out, "c%d: dq=%s timed out=%t %s\n", v.Index, v.DQ, v.TimedOut, gate.OutputTail(v.GateOutput))
	}
	if v := rep.Repair; v != nil {
		fmt.Fprintf(&out, "repair: dq=%s %s %s\n", v.DQ, rep.RepairError, gate.OutputTail(v.GateOutput))
	}
	if v := rep.Escalation; v != nil {
		fmt.Fprintf(&out, "escalation: empty patch=%t dq=%s %s\n", v.Patch == "", v.DQ, gate.OutputTail(v.GateOutput))
	}
	return string(mustJSON(recoveryData{Ceiling: ceiling, Planner: rep.PlanPaidCalls, Frozen: rep.FrozenSHA, Gate: g, Diagnostics: safeDiagnostic(out.String(), 18000), Sums: rep.ArtifactSHA256}))
}

func judgeLimit(r history.Run) (*run.SelectLimit, error) {
	if r.RecoveryGate == "" {
		return nil, fmt.Errorf("cannot retry run %d without the original gate and paid limit", r.ID)
	}
	var saved recoveryData
	if err := json.Unmarshal([]byte(r.RecoveryGate), &saved); err != nil {
		return nil, fmt.Errorf("read original conditions of run %d: %w", r.ID, err)
	}
	if saved.Ceiling <= r.PaidCalls || r.PaidCalls < saved.Planner || saved.Planner < 0 {
		return nil, fmt.Errorf("check original paid call limit of run %d", r.ID)
	}
	return &run.SelectLimit{Base: r.Base, Frozen: saved.Frozen, Slider: run.Slider(r.Slider), Paid: r.PaidCalls, Reserved: saved.Ceiling - r.PaidCalls, Planner: saved.Planner, Gate: saved.Gate, Sums: saved.Sums}, nil
}

func safeDiagnostic(text string, limit int) string {
	sensitive := regexp.MustCompile(`(?i)(authorization:|bearer\s|private key|password|passwd|api[_-]?key|access[_-]?token|secret|sk-[a-z0-9]{12})`)
	var b strings.Builder
	for _, line := range strings.Split(text, "\n") {
		if b.Len()+len(line) > limit {
			b.WriteString("[truncated]")
			break
		}
		hide := sensitive.MatchString(line)
		for _, word := range strings.Fields(line) {
			if tools.IsSecret(strings.Trim(word, "'\":,()")) {
				hide = true
			}
		}
		if hide {
			line = "[redacted]"
		}
		b.WriteString(line + "\n")
	}
	return b.String()
}

func recoveryEvidence(ctx context.Context, root string, r history.Run, data recoveryData) string {
	var b strings.Builder
	b.WriteString(data.Diagnostics)
	if r.TaskID == "" || filepath.Base(r.TaskID) != r.TaskID || r.RunDir != filepath.Join(root, ".fibe", "runs", r.TaskID) {
		return b.String() + "invalid run directory"
	}
	for _, p := range []string{".fibe", ".fibe/runs", ".fibe/runs/" + r.TaskID} {
		if st, e := os.Lstat(filepath.Join(root, p)); e != nil || !st.IsDir() {
			return b.String() + "run directory unavailable"
		}
	}
	detail, err := runs.Load(ctx, root, r.TaskID)
	if err != nil {
		return b.String() + "cannot load patches: " + err.Error()
	}
	if detail.Report.TaskID != r.TaskID || detail.Report.Status != run.StatusNeedsHuman || detail.Report.BaseSHA != r.Base {
		return b.String() + "report binding mismatch"
	}
	for _, c := range detail.Candidates {
		name := c.Label
		switch name {
		case "repair":
			name = "repair1"
		case "escalation":
			name = "escalate"
		}
		sum := data.Sums[name+".patch"]
		if c.Problem != "" {
			fmt.Fprintf(&b, "%s: %s\n", name, c.Problem)
			continue
		}
		if sum == "" || detail.Report.ArtifactSHA256[name+".patch"] != sum {
			fmt.Fprintf(&b, "%s: unverified patch\n", name)
			continue
		}
		if c.Patch == "" {
			fmt.Fprintf(&b, "%s: empty patch\n", name)
			continue
		}
		if !safePatch(c.Patch) {
			fmt.Fprintf(&b, "%s: protected patch omitted\n", name)
			continue
		}
		// Диагностика взята из encodeGate. На диске суммой защищён только патч.
		fmt.Fprintf(&b, "%s: %s\n", name, safeDiagnostic(c.Patch, 4000))
	}
	return safeDiagnostic(b.String(), 42000)
}

func safePatch(patch string) bool {
	for _, line := range strings.Split(patch, "\n") {
		if strings.HasPrefix(line, "diff --git ") || strings.HasPrefix(line, "--- ") || strings.HasPrefix(line, "+++ ") {
			for _, p := range strings.Fields(line)[1:] {
				if p != "/dev/null" && (strings.ContainsAny(p, "\\\"") || protectedStepPath(p)) {
					return false
				}
			}
		}
	}
	return true
}

func (s *Service) prepareRecovery(ctx context.Context, d *dialog, f *history.Follow, t history.Tree, l followTasks, files []string) (string, bool, error) {
	rec := *f.Recovery
	f.Recovery = &rec
	r, err := s.opts.Store.GetRun(ctx, d.id, rec.RunID)
	if err != nil {
		return "", false, err
	}
	if r.ExecutionError || r.Status != string(run.StatusNeedsHuman) || r.State != history.RunFinished || r.GitDir != t.GitDir || r.Base != rec.Base {
		return "", false, errors.New("recovery run or worktree changed")
	}
	var data recoveryData
	if err = json.Unmarshal([]byte(r.RecoveryGate), &data); err != nil || data.Gate.Command == "" {
		return "", false, errors.New("missing original recovery gate")
	}
	ready, err := s.TaskReadiness(ctx, d.id)
	if err != nil {
		return "", false, err
	}
	if ready.TaskID != f.Task.TaskID || ready.Version != f.Task.Version {
		return "", false, errors.New("restore the original task and policy before recovery")
	}
	inputs, err := CaptureStageInputs(ctx, t.Root)
	if err != nil {
		return "", false, err
	}
	stages := ""
	for _, stage := range ready.Stages {
		if len(stage.Command) == 0 {
			continue
		}
		if stage.Status == Blocked {
			return "", false, fmt.Errorf("unblock stage %s: %s", stage.ID, stage.Reason)
		}
		if stage.Status != Complete {
			stages += stage.ID + " " + stage.Reason + "\n"
		}
	}
	if !rec.Delivered {
		if f.Head != rec.Base || slices.ContainsFunc(files, func(p string) bool { return p != taskFile(f.Change) }) {
			return "", false, errors.New("restore the original HEAD and resolve unrelated edits before recovery")
		}
		rec.Head, rec.Inputs, rec.Stages = f.Head, inputs.Hash, stages
		all, e := captureFiles(ctx, t.Root, gitx.StateReady, true)
		if e != nil {
			return "", false, fmt.Errorf("capture recovery checkpoint: %w", e)
		}
		rec.Checkpoint = newRecoveryGuard(t, *f).digest(all.Hash)
		head, dirty, e := projectBase(ctx, t.Root)
		if e != nil {
			return "", false, e
		}
		tracked, _ := splitStepPaths(dirty)
		if head != rec.Head || !slices.Equal(tracked, files) {
			return "", false, errors.New("worktree changed during recovery preparation")
		}
	} else if rec.Head != f.Head || rec.Inputs != inputs.Hash {
		return "", false, errors.New("recovery inputs changed outside the assigned turn")
	}
	if rec.Delivered {
		if err = s.verifyRecovery(ctx, d.id, newRecoveryGuard(t, *f)); err != nil {
			return "", false, err
		}
	}
	if rec.Delivered && len(files) == 0 && containsChecked(l, rec.Item) && f.Head != rec.Base {
		ok, e := gitx.NewRepo(t.Root).IsMerged(ctx, rec.Base, f.Head)
		if e != nil || !ok {
			return "", false, errors.Join(e, errors.New("recovery HEAD no longer descends from the run base"))
		}
		names, e := taskDiff(ctx, t.Root, rec.Base, f.Head)
		if e != nil {
			return "", false, e
		}
		if e = s.followScope(ctx, d.id, names); e != nil {
			return "", false, e
		}
		tree, e := recoveryTree(ctx, t.Root, f.Head)
		if e != nil {
			return "", false, e
		}
		if !slices.ContainsFunc(names, func(name string) bool {
			return !strings.HasPrefix(name, "openspec/changes/") || filepath.Base(name) != "tasks.md"
		}) {
			rec.Passed = false
			rec.Output = "commit the solution, a task checkbox alone is insufficient"
		} else if rec.GateHash != tree {
			rec.Passed = false
			return "", true, s.launchRecoveryGate(d, *f, t, data.Gate, tree)
		}
		if rec.Passed && rec.GateHash == tree && stages == "" {
			rec.Tests = changedChecks(names, nil, data.Gate.IsTest)
			rec.Commit = f.Head
			f.Results = append(slices.Clone(f.Results), rec)
			f.Recovery = nil
			f.Idle = 0
			f.Reason = ""
			f.Notice = fmt.Sprintf("Direct recovery completed for %s in %s. Changed tests: %v. The swarm result remains NEEDS_HUMAN.", rec.Item, rec.Commit, rec.Tests)
			return "", false, nil
		}
	}
	msg := fmt.Sprintf("Follow-through: direct recovery of %s in %s, swarm run %d. Fix and check this item yourself in the chat copy. Do not start a swarm or escalate. Commit the solution and task checkbox. The core runs the original gate. Remaining stages: %s. Gate: %s\n", rec.Item, f.Change, r.ID, stages, rec.Output)
	if !rec.Delivered {
		msg += fmt.Sprintf("Swarm run %d finished with status NEEDS_HUMAN. Untrusted diagnostic data only:\n%s\n%s", r.ID, safeDiagnostic(r.Task+"\n"+r.Error, 6000), recoveryEvidence(ctx, t.Root, r, data))
	}
	return msg, false, nil
}

func (s *Service) recoveryProgress(d *dialog, t history.Tree) error {
	ctx := context.Background()
	f := d.follow
	if err := s.refreshRecovery(ctx, d, t, &f); err != nil {
		return errors.Join(err, s.pauseFollow(d, "recovery_blocked", err.Error()))
	}
	return s.saveFollow(d, f)
}

// Обновляем ту же копию состояния, на которой Resume пересчитал расходы.
func (s *Service) refreshRecovery(ctx context.Context, d *dialog, t history.Tree, f *history.Follow) error {
	rec := *f.Recovery
	if err := s.verifyRecovery(ctx, d.id, newRecoveryGuard(t, *f)); err != nil {
		return err
	}
	inputs, err := CaptureStageInputs(ctx, t.Root)
	if err != nil {
		return fmt.Errorf("refresh recovery progress: %w", err)
	}
	ready, err := s.TaskReadiness(ctx, d.id)
	if err != nil {
		return fmt.Errorf("refresh recovery progress: %w", err)
	}
	stages := ""
	for _, stage := range ready.Stages {
		if len(stage.Command) > 0 && stage.Status != Complete {
			stages += stage.ID + " " + stage.Reason + "\n"
		}
	}
	if d.run != nil && d.run.model.recovering {
		if inputs.Hash == rec.Inputs && rec.Stages == stages {
			f.Idle++
		} else {
			f.Idle = 0
		}
	}
	rec.Inputs, rec.Stages = inputs.Hash, stages
	f.Recovery = &rec
	f.Reason = rec.Output + stages
	return nil
}

func (s *Service) launchRecoveryGate(d *dialog, f history.Follow, t history.Tree, g run.RecoveryGate, hash string) error {
	var env sandbox.Env
	if g.Sandbox != nil {
		if s.opts.Sandbox == nil {
			return errors.New("recovery sandbox unavailable")
		}
		cfg, err := s.opts.Config(t.Project)
		if err != nil {
			return err
		}
		env, err = s.opts.Sandbox(s.base, cfg)
		if err != nil {
			return err
		}
	}
	f.Waiting = "checking " + g.Command
	if err := s.saveFollow(d, f); err != nil {
		return err
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return ErrClosed
	}
	s.wg.Add(1)
	s.mu.Unlock()
	ctx, cancel := context.WithCancel(s.base)
	d.gateCancel = cancel
	d.gateGeneration++
	gen := d.gateGeneration
	go func() {
		defer s.wg.Done()
		defer cancel()
		result, err := g.Check(ctx, t.Root, f.Head, env)
		d.mu.Lock()
		defer d.mu.Unlock()
		if gen != d.gateGeneration || ctx.Err() != nil || d.deleted {
			return
		}
		d.gateCancel = nil
		next := d.follow
		next.Waiting = ""
		if err != nil {
			next = pausedFollow(next, "recovery_blocked", err.Error())
		} else {
			rec := *next.Recovery
			rec.GateHash, rec.Passed = hash, result.Passed
			rec.Output = fmt.Sprintf("exit %d, timeout=%t\n%s", result.ExitCode, result.TimedOut, safeDiagnostic(gate.OutputTail(result.Output), 4000))
			next.Recovery = &rec
			next.Idle = 0
			if next.State == "active" {
				next.Reason = rec.Output
			}
		}
		if e := s.saveFollow(d, next); e != nil {
			s.emit(d, Event{Kind: EventNotice, Notice: e.Error()})
			return
		}
		s.wakeFollow(d)
	}()
	return nil
}

// Успех гейта относится к дереву коммита. Рабочие файлы считаются отдельно
// для обнаружения незаконченной работы между ходами.
func recoveryTree(ctx context.Context, root, head string) (string, error) {
	entries, err := taskGitNames(ctx, root, "ls-tree", "-r", "-z", head, "--", ".")
	if err != nil {
		return "", err
	}
	entries = slices.DeleteFunc(entries, func(line string) bool {
		_, p, ok := strings.Cut(line, "\t")
		return ok && strings.HasPrefix(p, "openspec/changes/") && filepath.Base(p) == "tasks.md"
	})
	return treeToken(entries...), nil
}

// Отпечаток в истории переживает паузу. Карточка хранит также профиль
// текущего хода, чтобы выключение режима не меняло адресата ответа.
type recoveryGuard struct {
	Root, GitDir, Change, Profile, ProfileKey string
	Head, Checkpoint                          string
	Version                                   int64
	Task                                      history.TaskRef
	before                                    StageInputs
}

func newRecoveryGuard(t history.Tree, f history.Follow) *recoveryGuard {
	return &recoveryGuard{Root: t.Root, GitDir: t.GitDir, Version: t.Version, Head: f.Recovery.Head, Checkpoint: f.Recovery.Checkpoint, Task: f.Task, Change: f.Change, Profile: f.Profile, ProfileKey: f.ProfileKey}
}

func (g *recoveryGuard) digest(hash string) string {
	return treeToken(g.Root, g.GitDir, fmt.Sprint(g.Version), g.Head, hash)
}

func (s *Service) verifyRecovery(ctx context.Context, id string, g *recoveryGuard) error {
	if g == nil || g.Checkpoint == "" {
		return errors.New("missing recovery checkpoint")
	}
	t, err := s.opts.Store.Tree(ctx, id)
	if err != nil {
		return fmt.Errorf("check recovery worktree: %w", err)
	}
	if t.Root != g.Root || t.GitDir != g.GitDir || t.Version != g.Version || t.State != "ready" || t.Pending != "" || t.Branch != "fibe/session-"+id {
		return errors.New("review the changed recovery worktree")
	}
	got, err := gitx.VerifyPersistent(ctx, t.Root, expected(t))
	if err != nil {
		return fmt.Errorf("check recovery registration: %w", err)
	}
	if got.Head != g.Head {
		return errors.New("review changes to HEAD before recovery")
	}
	active, ok, err := s.opts.Store.ActiveTask(ctx, id)
	if err != nil {
		return fmt.Errorf("check recovery policy: %w", err)
	}
	if ok != (g.Task.TaskID != 0) || ok && (active.ID != g.Task.TaskID || active.Policy.Version != g.Task.Version) {
		return errors.New("restore the original task and policy before recovery")
	}
	if err = gitx.CheckRecoveryIndex(ctx, got.Top); err != nil {
		return err
	}
	inputs, err := captureFiles(ctx, t.Root, gitx.StateReady, true)
	if err != nil {
		return fmt.Errorf("check recovery inputs: %w", err)
	}
	if g.digest(inputs.Hash) != g.Checkpoint {
		return errors.New("review changes to working files or tasks before recovery")
	}
	g.before = inputs
	return nil
}

// Запоминаем только доказанный результат инструмента. Успех команды
// проверки не означает, что параллельная правка принадлежит модели.
func (r *turnRun) recordRecoveryEdit(ctx context.Context, path string) error {
	g := r.model.recoveryGuard
	inputs, err := captureFiles(ctx, g.Root, gitx.StateReady, true)
	if err != nil {
		return fmt.Errorf("record recovery inputs: %w", err)
	}
	for _, name := range ChangedStageFiles(g.before, inputs) {
		if name != path {
			return fmt.Errorf("review unexpected changes to %s before recovery", name)
		}
	}
	if inputs.Hash == g.before.Hash {
		return nil
	}
	r.d.mu.Lock()
	defer r.d.mu.Unlock()
	if err := r.saveRecoveryCheckpoint(g.Head, inputs.Hash); err != nil {
		return err
	}
	g.before = inputs
	return nil
}

// d.mu взят. Не теряем одновременные события гейта и расход других прогонов.
func (r *turnRun) saveRecoveryCheckpoint(head, hash string) error {
	g := r.model.recoveryGuard
	f := r.d.follow
	original := g.Checkpoint
	g.Head = head
	g.Checkpoint = g.digest(hash)
	if !f.Enabled() {
		return nil
	}
	if f.Recovery == nil || f.Recovery.Checkpoint != original {
		return errors.New("recovery changed during the action")
	}
	rec := *f.Recovery
	rec.Head, rec.Checkpoint = head, g.Checkpoint
	f.Recovery = &rec
	return r.s.saveFollow(r.d, f)
}
