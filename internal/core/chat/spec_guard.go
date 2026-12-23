package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/native/tools"
)

const pendingPreview = history.PendingSpecPreview

func implementationCommand(text string) (string, bool) {
	match := regexp.MustCompile("(?i)^/?(?:openspec[ -](?:apply(?:-change)?|implement)|opsx[: -]apply)(?:\\s+(.+))?$").FindStringSubmatch(strings.TrimSpace(text))
	if match == nil {
		return "", false
	}
	if len(strings.Fields(match[1])) != 1 {
		return "", true
	}
	return match[1], true
}

func (s *Service) requestImplementation(ctx context.Context, id, change string, f *history.Follow, explicit bool) error {
	if !specArtifact(change, taskFile(change)) {
		change = ""
	}
	r, err := s.SpecStatus(ctx, id)
	if err != nil {
		return err
	}
	if explicit && f == nil {
		existing, e := s.opts.Store.Follow(ctx, id)
		if e != nil {
			return e
		}
		if r.Pending != nil || existing.Enabled() {
			return errors.New("cancel the pending request or turn off carry to end before starting another implementation")
		}
	}
	if r.State == "checking" {
		return errors.New("finish the current review first")
	}
	if !explicit && r.State != "" && r.State != "cancelled" {
		if change == "" {
			return nil
		}
		if r.Change != change {
			if r.Change != "" || r.State != "select" || r.Pending != nil {
				return errors.New("cancel the current implementation before selecting another change")
			}
		} else if r.Pending != nil || (r.State != "select" && r.State != "stale") {
			return nil
		}
	}
	_, err = s.opts.Store.UpdateSpec(ctx, id, change, r.Revision, func(v *history.SpecReview) error {
		v.Interrupt("select", "specify the change with implement_spec or in Spec review")
		if change != "" {
			v.Reason = pendingPreview
		}
		v.Pending = f
		v.Method = "direct"
		if f != nil {
			v.Method = "follow"
		}
		return nil
	})
	return err
}

func (r *turnRun) specSignal(ctx context.Context, c toolCall) error {
	if r.model.mode == ModePlan {
		return errors.New("switch to Build first")
	}
	var in struct{ Name, Change string }
	if err := json.Unmarshal(c.Input, &in); err != nil {
		return fmt.Errorf("read spec selection: %w", err)
	}
	if c.Name == "invoke_skill" && in.Name != "openspec-apply-change" {
		return nil
	}
	if err := r.s.requestImplementation(ctx, r.d.id, in.Change, nil, false); err != nil {
		return err
	}
	if specArtifact(in.Change, taskFile(in.Change)) {
		r.reviewChange.Store(&in.Change)
	}
	return nil
}

func (s *Service) specGuard(ctx context.Context, id, method string, start bool) error {
	r, err := s.SpecStatus(ctx, id)
	if err != nil {
		return err
	}
	if r.State == "" || r.State == "cancelled" {
		if method == "follow" {
			return errors.New("review the selected change before continuing")
		}
		return nil
	}
	if method == "local" {
		return errors.New("spec implementation requires independent review, use Build")
	}
	a := r.Latest()
	if a == nil || r.State != "approved" && r.State != "active" {
		return fmt.Errorf("finish spec review before implementation: %s", r.Reason)
	}
	if r.Pending != nil && method != "follow" {
		return errors.New("wait for carry to end to start")
	}
	if r.State == "active" && method != a.Method && a.Method != "follow" {
		return errors.New("request a separate spec review for this execution method")
	}
	if r.State == "approved" {
		if method != a.Method && a.Method != "follow" {
			err = errors.New("execution method changed, request a new review")
		} else {
			current, _, _, _, e := s.prepareSpec(ctx, r, len(r.Attempts)-1)
			if e != nil {
				err = e
			} else if current.Snapshot != a.Snapshot {
				err = errors.New("reviewed inputs changed before implementation")
			}
		}
	} else {
		x, e := s.execution(ctx, id, 0, 0)
		if e != nil {
			return e
		}
		t, e := s.opts.Store.Tree(ctx, id)
		if e != nil {
			return e
		}
		base, _, e := specBase(ctx, x.Repo, t, r)
		if e != nil {
			err = e
		} else if base.BranchSHA != a.BranchSHA || base.Generation != a.Generation {
			err = errors.New("integration branch or chat copy changed")
		} else {
			p, plan, e := specPlan(ctx, x.Repo, r)
			if e != nil {
				err = e
			} else if plan != a.Plan || specHash([]any{p.Requirements, p.Missing}) != a.Requirements {
				err = errors.New("plan or related requirements changed")
			}
		}
	}
	if err != nil {
		_, e := s.opts.Store.UpdateSpec(context.WithoutCancel(ctx), id, r.Change, r.Revision, func(v *history.SpecReview) error { v.Interrupt("stale", err.Error()); return nil })
		return errors.Join(err, e)
	}
	if start && r.State == "approved" && r.Pending == nil {
		_, err = s.opts.Store.UpdateSpec(ctx, id, r.Change, r.Revision, func(v *history.SpecReview) error {
			v.State, v.Reason = "active", "implementation started"
			v.Objections = nil
			v.Pending = nil
			return nil
		})
	}
	return err
}

func (r *turnRun) guardWrite(ctx context.Context, name string) error {
	v, err := r.s.SpecStatus(ctx, r.d.id)
	if err != nil {
		return err
	}
	if v.State == "checking" {
		return errors.New("wait for the spec review to finish before editing")
	}
	if r.model.follow && (v.State == "" || v.State == "cancelled" || v.Method != "follow") {
		return errors.New("review the active carry change first")
	}
	if v.State == "" || v.State == "cancelled" {
		if name != "" {
			fields := strings.Split(name, "/")
			if len(fields) >= 4 && specArtifact(fields[2], name) {
				return r.s.opts.Store.RecordPlanAuthor(ctx, r.d.id, fields[2], r.model.profile.Family)
			}
		}
		return nil
	}
	if name != "" && specArtifact(v.Change, name) && v.State != "active" {
		dir, e := os.OpenRoot(r.model.repo)
		if e != nil {
			return fmt.Errorf("check plan path: %w", e)
		}
		defer dir.Close()
		ok, e := inputDirectory(dir, path.Dir(name), map[string]bool{".": true})
		if !ok || e != nil {
			return errors.New("check the plan directory")
		}
		if info, e := dir.Lstat(name); !errors.Is(e, os.ErrNotExist) && (e != nil || !info.Mode().IsRegular()) {
			return errors.New("choose a regular plan file")
		}
		family := r.model.profile.Family
		if !slices.Contains(v.Authors, family) || v.State == "consent" || v.State == "approved" {
			_, err = r.s.opts.Store.UpdateSpec(ctx, v.Session, v.Change, v.Revision, func(a *history.SpecReview) error {
				if !slices.Contains(a.Authors, family) {
					a.Authors = append(a.Authors, family)
				}
				a.Interrupt("select", "review the updated plan")
				return nil
			})
		}
		return err
	}
	return r.s.specGuard(ctx, r.d.id, "direct", true)
}

func implementationTool() tools.Spec {
	return tools.Spec{Name: "implement_spec", Description: "Call before implementing an OpenSpec change requested in natural language. Supply the change name if known. Wait for the user to review and authorize it. Do not use for planning or discussion.", InputSchema: json.RawMessage(`{"type":"object","properties":{"change":{"type":"string"}},"additionalProperties":false}`)}
}

func (s *Service) guardSpecRun(ctx context.Context, id string, runID int64, start bool) error {
	all, err := s.opts.Store.SpecHistory(ctx, id)
	if err != nil {
		return err
	}
	v, err := s.SpecStatus(ctx, id)
	if err != nil {
		return err
	}
	a := v.Latest()
	if v.State != "" && v.State != "cancelled" && a != nil && slices.Contains(a.Runs, runID) {
		return s.specGuard(ctx, id, "swarm", start)
	}
	for _, record := range all {
		for _, attempt := range record.Attempts {
			if slices.Contains(attempt.Runs, runID) {
				return errors.New("the run belongs to a previous spec review, request a fresh review")
			}
		}
	}
	if v.State != "" && v.State != "cancelled" {
		return errors.New("review the spec and request a new run")
	}
	return nil
}

func (s *Service) guardSpecPatch(ctx context.Context, id string, run history.Run, diff []byte) error {
	r, err := s.SpecStatus(ctx, id)
	if err != nil {
		return err
	}
	if a := r.Latest(); a != nil && a.Selected == run.ID && (r.State == "active" || r.State == "approved" && r.Method == "patch") {
		if a.Patch != specHash(fmt.Sprintf("run %d base %s\n%s", run.ID, run.Base, diff)) {
			return errors.New("the reviewed patch changed")
		}
		return s.specGuard(ctx, id, r.Method, true)
	}
	return s.guardSpecRun(ctx, id, run.ID, false)
}
