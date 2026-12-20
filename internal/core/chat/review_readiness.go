package chat

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/config"
)

// Оценка не обращается к серверу. Подтверждение push и вердикты
// исполнитель записывает для конкретных адреса, ветки и коммита.
func reviewReadiness(stage config.Stage, p TaskPolicyData, head string, records []history.StageAttempt) StageReadiness {
	out := StageReadiness{ID: stage.ID, Status: Blocked}
	var blockers []string
	if head == "" {
		blockers = append(blockers, "review needs a git commit")
	}
	if p.RemoteURL == "" || p.Branch == "" {
		blockers = append(blockers, "set the review server URL and branch")
	}
	if !p.AllowExternal {
		blockers = append(blockers, "authorize external review for this target")
	}
	if len(blockers) > 0 {
		out.Reason = strings.Join(blockers, ", ")
		return out
	}
	hash := StageDefinitionHash(stage)
	reviewers := stage.Review.Reviewers
	approved := map[string]bool{}
	var pushed, passed bool
	var blocked string
	for _, a := range records {
		var req StageRequest
		if !req.matches(a.Request, stage, hash) || req.SHA != head || req.RemoteURL != p.RemoteURL || req.Branch != p.Branch {
			continue
		}
		out.AttemptID = a.ID
		var result StageResult
		valid := json.Unmarshal(a.Result, &result) == nil
		if a.State == "blocked" || a.State == "denied" {
			blocked = "resolve the review restriction and retry"
			if result.Reason != "" {
				blocked += ": " + result.Reason
			}
			continue
		}
		passed = a.State == "passed" && valid
		if !valid || a.State == "running" || a.State == "interrupted" || a.State == "cancelled" {
			passed = false
			continue
		}
		blocked = ""
		pushed = result.PushSHA == head
		if !pushed {
			continue
		}
		seen := make(map[string]bool)
		for _, v := range result.Reviews {
			if !slices.Contains(reviewers, v.Reviewer) || seen[v.Reviewer] {
				passed = false
				continue
			}
			seen[v.Reviewer] = true
			approved[v.Reviewer] = v.SHA == head && v.Verdict == "approve" && !slices.ContainsFunc(v.Severities, func(s string) bool { return s != "Minor" })
		}
	}
	for _, name := range reviewers {
		if !approved[name] {
			out.MissingReviewers = append(out.MissingReviewers, name)
		}
	}
	switch {
	case blocked != "":
		out.Reason = blocked
	case !pushed:
		out.Status, out.Reason = Incomplete, "confirm push of the current commit"
	case len(out.MissingReviewers) != 0:
		out.Status, out.Reason = Incomplete, "obtain approval without required findings from "+strings.Join(out.MissingReviewers, ", ")
	case !passed:
		out.Status, out.Reason = Incomplete, "retry the incomplete review"
	default:
		out.Status = Complete
	}
	return out
}
