package chat

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/review"
	"github.com/openfibe/openfibe/internal/core/run"
)

func reviewReadiness(stage config.Stage, p TaskPolicyData, head string, records []history.StageAttempt) StageReadiness {
	return evaluateReviews(stage, p, head, records, nil)
}

// Число запусков сохраняется при смене адреса, модели, SHA и лимита.
// Подтверждение push обновляется отдельно от вердиктов.
func evaluateReviews(stage config.Stage, p TaskPolicyData, head string, records []history.StageAttempt, profiles map[string]config.Profile) StageReadiness {
	out := StageReadiness{ID: stage.ID, Limit: stage.Review.CallLimit(), Status: Incomplete}
	hash := StageDefinitionHash(stage)
	approved := map[string]bool{}
	reports := map[string]StageReview{}
	states := map[string]TaskReviewer{}
	var blockers []string
	var running bool
	var pushReason string
	if head == "" {
		blockers = append(blockers, "review needs a git commit")
	}
	if !p.LocalReview && (p.RemoteURL == "" || p.Branch == "") {
		blockers = append(blockers, "set the review server URL and branch")
	}
	if !p.AllowExternal {
		blockers = append(blockers, "authorize external review for this target")
	}
	// Подтверждение относится к цели задачи, а не к составу пары или базе.
	for _, a := range records {
		var q StageRequest
		if json.Unmarshal(a.Request, &q) != nil || q.Stage.Review == nil {
			continue
		}
		if q.Reviewer != "" && a.StageID == stage.ID {
			out.Calls++
		}
		if q.LocalReview != p.LocalReview || q.RemoteURL != p.RemoteURL || q.Branch != p.Branch || q.TargetVersion != p.TargetVersion {
			continue
		}
		var result StageResult
		valid := json.Unmarshal(a.Result, &result) == nil
		if q.Reviewer == "" {
			if p.LocalReview || q.Stage.ID != a.StageID || q.DefinitionHash != StageDefinitionHash(q.Stage) {
				continue
			}
			out.PushSHA, pushReason = "", ""
			if a.State == "running" {
				running = true
				continue
			}
			if !a.EndedAt.IsZero() && a.State != "interrupted" {
				out.PushChecked = a.EndedAt.UTC().Format(time.RFC3339)
			}
			if valid && result.Outcome == "push" && len(result.Reviews) == 0 {
				pushReason = result.Reason
				if a.State == "passed" && q.SHA == head && result.PushSHA == head {
					out.PushSHA = head
				}
			}
			continue
		}
		if a.StageID != stage.ID || q.SHA != head || !slices.Contains(stage.Review.Reviewers, q.Reviewer) {
			continue
		}
		// Повтор технической ошибки не отменяет уже вынесенного требования правок.
		if valid && len(result.Reviews) == 1 {
			rep := result.Reviews[0]
			if rep.SHA == head && rep.Reviewer == q.Reviewer && requiresFix(rep) {
				reports[q.Reviewer] = rep
				out.needsFix = true
				states[q.Reviewer] = TaskReviewer{Name: q.Reviewer, Model: q.Model, Family: q.Family, State: "failed", Reason: "fix the required findings in a new commit"}
				approved[q.Reviewer] = false
				continue
			}
		}
		if requiresFix(reports[q.Reviewer]) || q.Base != p.BaseSHA || q.DefinitionHash != hash || StageDefinitionHash(q.Stage) != hash {
			continue
		}
		if profiles != nil {
			prof := profiles[q.Reviewer]
			if q.Model != prof.Model || q.Family != prof.Family {
				continue
			}
		}
		out.AttemptID = a.ID
		states[q.Reviewer] = TaskReviewer{Name: q.Reviewer, Model: q.Model, Family: q.Family, State: a.State, Reason: result.Reason}
		approved[q.Reviewer] = false
		delete(reports, q.Reviewer)
		if a.State == "running" {
			running = true
			continue
		}
		if !valid || len(result.Reviews) != 1 || q.Family == "" || q.Model == "" || result.ResponseModel != q.Model {
			continue
		}
		rep := result.Reviews[0]
		if rep.Reviewer != q.Reviewer || rep.SHA != head {
			continue
		}
		reports[q.Reviewer] = rep
		approved[q.Reviewer] = a.State == "passed" && result.Outcome == "passed" && ((!p.LocalReview && result.PushSHA == head) || (p.LocalReview && result.PushSHA == "")) && rep.Verdict == "approve" &&
			!slices.ContainsFunc(rep.Severities, func(s string) bool { return s != "Minor" }) &&
			!slices.ContainsFunc(rep.Findings, func(f review.Finding) bool { return f.Severity != "Minor" })
	}
	for _, name := range stage.Review.Reviewers {
		if !approved[name] {
			out.MissingReviewers = append(out.MissingReviewers, name)
		}
		if v, ok := reports[name]; ok {
			out.Reports = append(out.Reports, v)
		}
		state, ok := states[name]
		if !ok {
			prof := profiles[name]
			state = TaskReviewer{Name: name, Model: prof.Model, Family: prof.Family, State: "pending"}
		}
		if state.State == "blocked" || state.State == "denied" {
			blockers = append(blockers, name+": "+state.Reason)
		}
		out.Reviewers = append(out.Reviewers, state)
	}
	if !running && len(out.MissingReviewers) > 0 && out.Limit-out.Calls < len(out.MissingReviewers) {
		blockers = append(blockers, fmt.Sprintf("increase the review limit (%d of %d)", out.Calls, out.Limit))
	}
	switch {
	case len(blockers) > 0:
		out.Status, out.Reason = Blocked, strings.Join(blockers, ", ")
	case running:
		out.Reason = "review in progress"
	case out.needsFix:
		out.Reason = "fix the required findings in a new commit"
	case !p.LocalReview && out.PushSHA != head:
		out.Reason = firstNonEmpty(pushReason, "confirm push of the current commit")
	case len(out.MissingReviewers) > 0:
		out.Reason = "obtain approval without required findings from " + strings.Join(out.MissingReviewers, ", ")
	default:
		out.Status = Complete
	}
	return out
}

func authorsOf(authors []history.TaskAuthor) []string {
	var fs []string
	for _, a := range authors {
		fs = append(fs, a.Family)
	}
	return fs
}

func (s *Service) reviewers(ctx context.Context, cfg *config.Config, stage config.Stage, authors []history.TaskAuthor) ([]config.Profile, error) {
	if err := run.CheckRepoTrust(ctx, cfg); err != nil {
		return nil, err
	}
	for _, a := range authors {
		if strings.TrimSpace(a.Family) == "" {
			return nil, fmt.Errorf("identify the unknown author family for %s", a.Source)
		}
	}
	families := authorsOf(authors)
	var profiles []config.Profile
	for _, name := range stage.Review.Reviewers {
		prof, ok := cfg.Profiles[name]
		if !ok {
			return nil, fmt.Errorf("configure missing reviewer %q", name)
		}
		prof.Name = name
		if err := review.CheckReviewer(prof, families); err != nil {
			return nil, err
		}
		if s.opts.Reviewer == nil {
			switch prof.Kind {
			case config.KindAPI:
				if _, why := s.apiKey(ctx, prof); why != "" {
					return nil, fmt.Errorf("check reviewer %s: %s", name, why)
				}
			case config.KindCodexSub:
				if why := codexMissing(prof); why != "" {
					return nil, fmt.Errorf("check reviewer %s: %s", name, why)
				}
			case config.KindClaudeSub, config.KindCLITemplate:
				if why := s.claudeMissing(prof); why != "" {
					return nil, fmt.Errorf("check reviewer %s: %s", name, why)
				}
			default:
				return nil, fmt.Errorf("choose an external paid reviewer for %q", name)
			}
		}
		families = append(families, prof.Family)
		for _, other := range profiles {
			if strings.EqualFold(strings.TrimSpace(other.Model), strings.TrimSpace(prof.Model)) {
				return nil, fmt.Errorf("choose different models for reviewers %q and %q", other.Name, name)
			}
		}
		profiles = append(profiles, prof)
	}
	return profiles, nil
}

func requiresFix(r StageReview) bool {
	required := func(s string) bool { return s == "Important" || s == "Critical" }
	return slices.ContainsFunc(r.Severities, required) || slices.ContainsFunc(r.Findings, func(f review.Finding) bool { return required(f.Severity) })
}
