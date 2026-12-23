package config

// Настройки приложения (спека app-settings «Где живут настройки»): отдельно от
// конфига fibe, в app.yaml рядом с общим конфигом. fibe их не читает.

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// AppSettings — настройки самого приложения.
type AppSettings struct {
	// Orchestrator — профиль оркестратора новых диалогов; "" — default_local.
	// Оркестратор режима (modes.<режим>.orchestrator) важнее.
	Orchestrator string `yaml:"orchestrator,omitempty"`
	// AllowedCommands — команды, которые оркестратор выполняет без вопроса; сравнение
	// по точному тексту команды.
	AllowedCommands []string `yaml:"allowed_commands,omitempty"`
	// SnapshotDays — сколько дней хранятся снимки диалога; 0 — MinSnapshotDays.
	SnapshotDays int `yaml:"snapshot_days,omitempty"`
	// NewChatMode — режим новых диалогов: build (по умолчанию) или plan.
	NewChatMode string `yaml:"new_chat_mode,omitempty"`
	// NewChatPermissions — режим разрешений новых диалогов: ask (по умолчанию),
	// allow, deny, sandbox (chat-permissions).
	NewChatPermissions string `yaml:"new_chat_permissions,omitempty"`
	// SwarmSandbox — прогоны роя из диалога идут в песочнице из раздела sandbox общего конфига.
	SwarmSandbox bool `yaml:"swarm_sandbox,omitempty"`
	// Instructions — инструкции пользователя для агента; пустая — без них.
	Instructions string       `yaml:"instructions,omitempty"`
	SpecReview   *ReviewStage `yaml:"spec_review,omitempty"`

	// StageProfiles — профили стадий по именам; nil — не заданы.
	StageProfiles map[string]StageProfile `yaml:"stage_profiles,omitempty"`
}

// StageProfile — последовательность стадий прогона по имени профиля.
type StageProfile struct {
	// RequireFullRules — прогону нужны полные правила проекта.
	RequireFullRules bool    `yaml:"require_full_rules,omitempty"`
	Stages           []Stage `yaml:"stages"`
}

// Stage — одна стадия: либо команда, либо ревью.
type Stage struct {
	ID         string       `yaml:"id"`
	Command    []string     `yaml:"command,omitempty"` // argv без оболочки
	Dir        string       `yaml:"dir,omitempty"`     // относительно корня проекта
	TimeoutMin int          `yaml:"timeout_min,omitempty"`
	Review     *ReviewStage `yaml:"review,omitempty"`
}

// ReviewStage — ревью стадии: два разных профиля-ревьювера.
type ReviewStage struct {
	MaxCalls  ReviewLimit `yaml:"max_calls,omitempty" json:",omitempty"`
	Reviewers []string    `yaml:"reviewers"` // имена профилей из profiles.yaml
}

// MaxInstructionsBytes — наибольший размер Instructions в байтах.
const MaxInstructionsBytes = 64 << 10

// StageProfile возвращает глубокую копию профиля name, чтобы изменения
// результата не трогали настройки; нет профиля — (StageProfile{}, false).
func (s AppSettings) StageProfile(name string) (StageProfile, bool) {
	prof, ok := s.StageProfiles[name]
	if !ok {
		return StageProfile{}, false
	}
	out := prof
	if prof.Stages != nil {
		out.Stages = make([]Stage, len(prof.Stages))
		for i, st := range prof.Stages {
			out.Stages[i] = st
			if st.Command != nil {
				out.Stages[i].Command = make([]string, len(st.Command))
				copy(out.Stages[i].Command, st.Command)
			}
			if st.Review != nil {
				rev := *st.Review
				if st.Review.Reviewers != nil {
					rev.Reviewers = make([]string, len(st.Review.Reviewers))
					copy(rev.Reviewers, st.Review.Reviewers)
				}
				out.Stages[i].Review = &rev
			}
		}
	}
	return out, true
}

// MinSnapshotDays — наименьший срок хранения снимков (спека app-settings).
const MinSnapshotDays = 30

// MaxSnapshotDays — наибольший срок (сто лет): дальше time.Duration переполняется,
// срок становится отрицательным и уборка стёрла бы все снимки.
const MaxSnapshotDays = 36500

// Retention — срок хранения снимков диалога.
func (s AppSettings) Retention() time.Duration {
	days := s.SnapshotDays
	if days == 0 {
		days = MinSnapshotDays
	}
	return time.Duration(days) * 24 * time.Hour
}

// AppPath — файл настроек приложения в globalDir.
func AppPath(globalDir string) string { return filepath.Join(globalDir, "app.yaml") }

func parseApp(path string, data []byte) (AppSettings, error) {
	var s AppSettings
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true) // опечатка в ключе не должна молча стать умолчанием
	if err := dec.Decode(&s); err != nil && !errors.Is(err, io.EOF) {
		return AppSettings{}, fmt.Errorf("load app settings %s: %w", path, err)
	}
	if err := s.check(); err != nil {
		return AppSettings{}, fmt.Errorf("load app settings %s: %w", path, err)
	}
	return s, nil
}

func (s AppSettings) check() error {
	if s.SnapshotDays != 0 && s.SnapshotDays < MinSnapshotDays {
		return fmt.Errorf("snapshot_days: %d days, must be at least %d", s.SnapshotDays, MinSnapshotDays)
	}
	if s.SnapshotDays > MaxSnapshotDays {
		return fmt.Errorf("snapshot_days: %d days, must be at most %d", s.SnapshotDays, MaxSnapshotDays)
	}
	if s.NewChatMode != "" && s.NewChatMode != "build" && s.NewChatMode != "plan" {
		return fmt.Errorf("new_chat_mode: unknown mode %q (allowed: build, plan)", s.NewChatMode)
	}
	switch s.NewChatPermissions {
	case "", "ask", "allow", "deny", "sandbox":
	default:
		return fmt.Errorf("new_chat_permissions: unknown permission mode %q (allowed: ask, allow, deny, sandbox)", s.NewChatPermissions)
	}
	for _, c := range s.AllowedCommands {
		if strings.TrimSpace(c) == "" {
			return errors.New("allowed_commands: empty command")
		}
	}
	if r := s.SpecReview; r != nil {
		if !validReviewers(r.Reviewers) || strings.TrimSpace(r.Reviewers[0]) == strings.TrimSpace(r.Reviewers[1]) || r.CallLimit() < 2 {
			return fmt.Errorf("spec_review: configure two distinct reviewers and a limit of at least 2")
		}
	}
	return s.checkStageProfiles()
}

// LoadApp читает настройки приложения; нет файла — пустые настройки.
func LoadApp(globalDir string) (AppSettings, File, error) {
	f, err := ReadFile(AppPath(globalDir))
	if err != nil {
		return AppSettings{}, f, err
	}
	s, err := parseApp(f.Path, f.Data)
	return s, f, err
}

// SaveApp правит настройки приложения, если версия файла — base.
func SaveApp(globalDir, base string, edits []Edit) (File, error) {
	path := AppPath(globalDir)
	return SaveYAML(path, base, edits, func(data []byte) error {
		_, err := parseApp(path, data)
		return err
	})
}

// DeleteProfile удаляет профиль name из слоя (repo — слой репозитория), если его
// прямо не называют (Config.Uses) ни собранный конфиг, ни сам слой: имя, перекрытое
// репозиторием, в общем файле осталось бы без профиля для других проектов.
func DeleteProfile(globalDir, repoDir string, repo bool, base, name string) (File, error) {
	cfg, err := Load(globalDir, repoDir)
	if err != nil {
		return File{}, err
	}
	path := GlobalPath(globalDir)
	if repo {
		path = RepoPath(repoDir)
	}
	if uses := usedBy(cfg, describeLayer(path, repo).Values, name); len(uses) > 0 {
		return File{}, fmt.Errorf("delete profile %s: it is used by %s; choose another profile there first", name, strings.Join(uses, ", "))
	}
	f, err := ReadFile(path)
	if err != nil {
		return File{}, err
	}
	var doc struct {
		Profiles map[string]any `yaml:"profiles"`
	}
	if yaml.Unmarshal(f.Data, &doc) != nil {
		return File{}, fmt.Errorf("delete profile %s: %s cannot be read", name, path)
	}
	if _, ok := doc.Profiles[name]; !ok {
		return File{}, errors.New("delete profile " + name + ": it is not in " + path)
	}
	return Save(globalDir, repoDir, repo, base, []Edit{{Key: []string{"profiles", name}, Delete: true}})
}
