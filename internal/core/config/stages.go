package config

import (
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// stageNamePattern — допустимое имя профиля стадий и id этапа.
var stageNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

// checkStageProfiles проверяет Instructions и StageProfiles: это часть
// AppSettings.check, поэтому проверяется и при LoadApp, и при SaveApp.
func (s AppSettings) checkStageProfiles() error {
	if len(s.Instructions) > MaxInstructionsBytes {
		return fmt.Errorf("instructions: %d bytes, must be at most %d bytes", len(s.Instructions), MaxInstructionsBytes)
	}
	names := make([]string, 0, len(s.StageProfiles))
	for name := range s.StageProfiles {
		names = append(names, name)
	}
	// Профили проверяются в отсортированном порядке, чтобы ошибка была
	// детерминированной при нескольких неверных профилях.
	slices.Sort(names)
	for _, name := range names {
		if err := s.StageProfiles[name].Validate(name); err != nil {
			return err
		}
	}
	return nil
}

// Validate проверяет профиль из настроек или сохранённой версии политики задачи.
func (prof StageProfile) Validate(name string) error {
	if !stageNamePattern.MatchString(name) {
		return fmt.Errorf("stage_profiles: invalid profile name %q", name)
	}
	if len(prof.Stages) == 0 {
		return fmt.Errorf("stage_profiles.%s: no stages", name)
	}
	seen := make(map[string]bool, len(prof.Stages))
	for _, st := range prof.Stages {
		if !stageNamePattern.MatchString(st.ID) {
			return fmt.Errorf("stage_profiles.%s: invalid stage id", name)
		}
		if seen[st.ID] {
			return fmt.Errorf("stage_profiles.%s: duplicate stage id %s", name, st.ID)
		}
		seen[st.ID] = true
		if err := checkStage(name, st); err != nil {
			return err
		}
	}
	return nil
}

func checkStage(name string, st Stage) error {
	prefix := fmt.Sprintf("stage_profiles.%s.%s: ", name, st.ID)
	hasCommand := len(st.Command) > 0
	hasReview := st.Review != nil
	if hasCommand == hasReview {
		return fmt.Errorf("%sset exactly one of command or review", prefix)
	}
	if hasCommand {
		if strings.TrimSpace(st.Command[0]) == "" {
			return fmt.Errorf("%sempty command", prefix)
		}
		if !validStageDir(st.Dir) {
			return fmt.Errorf("%sdir must be a relative path inside the project", prefix)
		}
		if int64(st.TimeoutMin) > int64((1<<63-1)/time.Minute) {
			return fmt.Errorf("%stimeout_min exceeds the supported duration", prefix)
		}
		if st.TimeoutMin < 0 {
			return fmt.Errorf("%stimeout_min must not be negative", prefix)
		}
		return nil
	}
	// Этап ревью: dir и timeout_min ему не положены, и это раньше проверки ревьюверов.
	if st.Dir != "" || st.TimeoutMin != 0 {
		return fmt.Errorf("%sdir and timeout_min apply only to command", prefix)
	}
	if st.Review.MaxCalls != 0 && st.Review.MaxCalls < 2 {
		return fmt.Errorf("%smax_calls must be at least 2", prefix)
	}
	if !validReviewers(st.Review.Reviewers) {
		return fmt.Errorf("%sreview needs two different reviewers", prefix)
	}
	return nil
}

// validStageDir — dir пустой, точка или относительный путь без «..»
// после filepath.Clean и без обратного слеша.
func validStageDir(dir string) bool {
	if dir == "" {
		return true
	}
	if strings.Contains(dir, `\`) || filepath.IsAbs(dir) {
		return false
	}
	for _, elem := range strings.Split(filepath.Clean(dir), string(filepath.Separator)) {
		if elem == ".." {
			return false
		}
	}
	return true
}

func validReviewers(reviewers []string) bool {
	if len(reviewers) != 2 {
		return false
	}
	if strings.TrimSpace(reviewers[0]) == "" || strings.TrimSpace(reviewers[1]) == "" {
		return false
	}
	return reviewers[0] != reviewers[1]
}

// CallLimit задаёт две пары по умолчанию.
func (r ReviewStage) CallLimit() int {
	if r.MaxCalls == 0 {
		return 4
	}
	return int(r.MaxCalls)
}

// ReviewLimit отличает пропущенный предел от явного нуля.
type ReviewLimit int

func (l *ReviewLimit) UnmarshalYAML(n *yaml.Node) error {
	var x int
	if n.Tag != "!!int" || n.Decode(&x) != nil || x < 2 {
		return fmt.Errorf("max_calls must be an integer of at least 2")
	}
	*l = ReviewLimit(x)
	return nil
}
