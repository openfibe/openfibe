package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/config"
)

type TaskItem struct {
	ID                 int64
	Title, FinalStatus string
}
type TaskSettings struct {
	Ref                                        history.TaskRef
	Title, Profile, BaseSHA, RemoteURL, Branch string
	Paths                                      []string
	AllowExternal, LocalReview                 bool
}
type TaskPanel struct {
	Tasks    []TaskItem
	Profiles []string
	Active   TaskSettings
	Ready    TaskReadiness
	Busy     bool
}

func (s *Service) TaskPanel(ctx context.Context, id string) (TaskPanel, error) {
	var out TaskPanel
	d, err := s.lock(ctx, id)
	if err != nil {
		return out, err
	}
	out.Busy = d.busy()
	d.mu.Unlock()
	app, err := s.app()
	if err != nil {
		return out, err
	}
	for name := range app.StageProfiles {
		out.Profiles = append(out.Profiles, name)
	}
	slices.Sort(out.Profiles)
	tasks, err := s.opts.Store.Tasks(ctx, id)
	if err != nil {
		return out, err
	}
	for _, t := range tasks {
		out.Tasks = append(out.Tasks, TaskItem{ID: t.ID, Title: t.Title, FinalStatus: t.FinalStatus})
		if t.Active {
			var p TaskPolicyData
			if err := json.Unmarshal(t.Policy.Policy, &p); err != nil {
				return out, fmt.Errorf("read task settings: %w", err)
			}
			out.Active = TaskSettings{Ref: history.TaskRef{TaskID: t.ID, Version: t.Policy.Version}, Title: t.Title, Profile: t.Policy.Profile, BaseSHA: p.BaseSHA, RemoteURL: p.RemoteURL, Branch: p.Branch, Paths: t.Policy.Paths, LocalReview: p.LocalReview, AllowExternal: p.AllowExternal}
		}
	}
	out.Ready, err = s.TaskReadiness(ctx, id)
	if err == nil && (out.Ready.TaskID != out.Active.Ref.TaskID || out.Ready.Version != out.Active.Ref.Version) {
		return TaskPanel{}, errors.New("task changed, refresh task settings")
	}
	return out, err
}

// SaveTask принимает только имя профиля. Определения этапов берутся из app.yaml.
func (s *Service) SaveTask(ctx context.Context, id string, in TaskSettings) error {
	d, err := s.lock(ctx, id)
	if err != nil {
		return err
	}
	defer d.mu.Unlock()
	if d.busy() {
		return history.ErrTurnRunning
	}
	app, err := s.app()
	if err != nil {
		return err
	}
	var profile config.StageProfile
	if in.Profile != "" {
		var ok bool
		if profile, ok = app.StageProfile(in.Profile); !ok {
			return errors.New("choose a configured stage profile")
		}
		if err = profile.Validate(in.Profile); err != nil {
			return err
		}
	}
	var paths []string
	for _, path := range in.Paths {
		if !filepath.IsLocal(path) || strings.ContainsAny(path, "\\\x00") || slices.Contains(strings.Split(path, "/"), "..") {
			return fmt.Errorf("choose a relative task path inside the project: %q", path)
		}
		paths = append(paths, filepath.ToSlash(filepath.Clean(path)))
	}
	slices.Sort(paths)
	x, err := s.execution(ctx, id, 0, 0)
	if err != nil {
		return err
	}
	var p TaskPolicyData
	creating := in.Ref.TaskID == 0
	if creating {
		p.BaseSHA = userHead(ctx, x.Repo)
		p.InitialHead = p.BaseSHA
		inputs, err := CaptureStageInputs(ctx, x.Repo)
		if err != nil {
			return err
		}
		p.InitialInputs = inputs.Hash
	} else {
		task, ok, err := s.opts.Store.ActiveTask(ctx, id)
		if err != nil {
			return err
		}
		if !ok || task.ID != in.Ref.TaskID || task.Policy.Version != in.Ref.Version {
			return errors.New("task changed, refresh task settings")
		}
		if err = json.Unmarshal(task.Policy.Policy, &p); err != nil {
			return fmt.Errorf("read current task settings: %w", err)
		}
	}
	if in.BaseSHA == "HEAD" {
		in.BaseSHA = userHead(ctx, x.Repo)
		if in.BaseSHA == "" {
			return errors.New("choose a valid task base")
		}
	}
	if in.BaseSHA != "" {
		p.BaseSHA = in.BaseSHA
	}
	url, branch := strings.TrimSpace(in.RemoteURL), strings.TrimSpace(in.Branch)
	if p.LocalReview != in.LocalReview {
		p.TargetVersion++
	}
	changed := !creating && (p.LocalReview != in.LocalReview || url != p.RemoteURL || branch != p.Branch)
	p = p.WithProfile(profile).WithRemote(url, branch)
	p.LocalReview = in.LocalReview
	p.AllowExternal = !changed && in.AllowExternal && (p.LocalReview || url != "" && branch != "")
	version := history.TaskPolicy{Profile: in.Profile, Policy: mustJSON(p), Paths: slices.Compact(paths)}
	if creating {
		_, err = s.opts.Store.CreateTask(ctx, id, in.Title, version)
	} else {
		_, err = s.opts.Store.ReviseTask(ctx, id, in.Ref.TaskID, version)
	}
	if err == nil {
		s.emit(d, Event{Kind: EventTask})
	}
	return err
}

func (s *Service) SelectTask(ctx context.Context, id string, taskID int64) error {
	d, err := s.lock(ctx, id)
	if err != nil {
		return err
	}
	defer d.mu.Unlock()
	if d.busy() {
		return history.ErrTurnRunning
	}
	if err = s.opts.Store.SelectTask(ctx, id, taskID); err != nil {
		return err
	}
	s.emit(d, Event{Kind: EventTask})
	return nil
}

func (s *Service) CloseTask(ctx context.Context, id string, ref history.TaskRef) error {
	d, err := s.lock(ctx, id)
	if err != nil {
		return err
	}
	defer d.mu.Unlock()
	if d.busy() {
		return history.ErrTurnRunning
	}
	r, err := s.TaskReadiness(ctx, id)
	if err != nil {
		return err
	}
	if ref.TaskID == 0 || ref.TaskID != r.TaskID || ref.Version != r.Version {
		return errors.New("task changed, refresh task settings")
	}
	if err = s.opts.Store.CloseTask(ctx, id, r.TaskID, r.Status); err != nil {
		return err
	}
	s.emit(d, Event{Kind: EventTask})
	return nil
}
