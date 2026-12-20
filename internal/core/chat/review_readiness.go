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
	if p.RemoteURL == "" || p.Branch == "" {
		blockers = append(blockers, "set the review server URL and branch")
	}
	if !p.AllowExternal {
		blockers = append(blockers, "authorize external review for this target")
	}
	for _, a := range records {
		if a.StageID != stage.ID {
			continue
		}
		var q StageRequest
		matches := q.matches(a.Request, stage, hash)
		if q.Reviewer != "" {
			out.Calls++
		}
		if !matches || q.RemoteURL != p.RemoteURL || q.Branch != p.Branch || q.TargetVersion != p.TargetVersion || q.Base != "" && q.Base != p.BaseSHA {
			continue
		}
		if q.Reviewer == "" && !a.EndedAt.IsZero() && a.State != "interrupted" {
			out.PushChecked = a.EndedAt.UTC().Format(time.RFC3339)
		}
		if q.SHA != head {
			// Более поздний ответ про другую версию отменяет прежнее подтверждение.
			if q.Reviewer == "" {
				out.PushSHA = ""
				pushReason = ""
			}
			continue
		}
		out.AttemptID = a.ID
		var v StageResult
		valid := json.Unmarshal(a.Result, &v) == nil
		if q.Reviewer == "" {
			out.PushSHA = ""
			pushReason = v.Reason
			if valid && a.State != "running" && a.State != "interrupted" {
				out.PushSHA = v.PushSHA
			}
			if a.State == "blocked" || a.State == "denied" {
				blockers = append(blockers, "resolve review restriction: "+v.Reason)
			}
		} else if profiles != nil {
			prof := profiles[q.Reviewer]
			if q.Model != prof.Model || q.Family != prof.Family {
				continue
			}
		}
		if q.Reviewer != "" {
			states[q.Reviewer] = TaskReviewer{Name: q.Reviewer, Model: q.Model, Family: q.Family, State: a.State, Reason: v.Reason}
			approved[q.Reviewer] = false
			delete(reports, q.Reviewer)
		}
		running = a.State == "running"
		if !valid || a.State != "passed" && q.Reviewer == "" {
			continue
		}
		seen := map[string]bool{}
		for _, v := range v.Reviews {
			if q.Reviewer != "" && q.Reviewer != v.Reviewer {
				continue
			}
			approved[v.Reviewer] = a.State == "passed" && !seen[v.Reviewer] && v.SHA == head && v.Verdict == "approve" && !slices.ContainsFunc(v.Severities, func(s string) bool { return s != "Minor" })
			seen[v.Reviewer] = true
			reports[v.Reviewer] = v
		}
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
	case out.PushSHA != head:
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
		profiles = append(profiles, prof)
	}
	return profiles, nil
}
