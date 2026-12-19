package workspace

import (
	"strings"
	"time"

	"github.com/openfibe/openfibe/internal/core/gitx"
)

// Availability — доступность проекта для обзорных действий.
type Availability string

const (
	Available       Availability = "available"
	OutsideGit      Availability = "outside_git"
	UnsupportedBare Availability = "unsupported_bare"
	Unborn          Availability = "unborn"
)

// RefusalKind — причина отказа от действия.
type RefusalKind string

const (
	RefusalTrackedChanges      RefusalKind = "tracked_changes"
	RefusalUncommittedChanges  RefusalKind = "uncommitted_changes"
	RefusalBusy                RefusalKind = "busy"
	RefusalBranchInOtherWorktr RefusalKind = "branch_in_other_worktree"
	RefusalInvalidBranchName   RefusalKind = "invalid_branch_name"
	RefusalBranchExists        RefusalKind = "branch_exists"
	RefusalBranchMissing       RefusalKind = "branch_missing"
	RefusalDirExists           RefusalKind = "dir_exists"
	RefusalMainWorktree        RefusalKind = "main_worktree"
	RefusalCurrentWorktree     RefusalKind = "current_worktree"
	RefusalLocked              RefusalKind = "locked"
	RefusalNestedWorktree      RefusalKind = "nested_worktree"
	RefusalSwarmLinkUnknown    RefusalKind = "swarm_link_unknown"
	RefusalSwarmRunProtected   RefusalKind = "swarm_run_protected"
	RefusalStateChanged        RefusalKind = "state_changed"
	RefusalPruneBlocked        RefusalKind = "prune_blocked"
	RefusalGitFailed           RefusalKind = "git_failed"
)

// Refusal — типизированный отказ от действия: Kind всегда задан, прочие поля
// заполняются по ситуации; Err — внутренняя причина (например, сбой git).
type Refusal struct {
	Kind      RefusalKind
	Count     int
	Path      string
	Missing   bool
	By        string // "turn" | "run"
	RunID     int64
	State     string
	Reason    string
	GitStderr string
	Err       error
}

// Error — короткий текст на английском с kind и причиной, если она есть.
func (r *Refusal) Error() string {
	s := "refused: " + string(r.Kind)
	if r.Err != nil {
		s += ": " + r.Err.Error()
	}
	if se := strings.TrimSpace(r.GitStderr); se != "" {
		s += ": " + se
	}
	return s
}

// Unwrap — внутренняя причина для errors.Is/errors.As.
func (r *Refusal) Unwrap() error { return r.Err }

// WarningKind — причина предупреждения об удалении или слиянии.
type WarningKind string

const (
	WarningUnmergedCommits     WarningKind = "unmerged_commits"
	WarningNoBase              WarningKind = "no_base"
	WarningDetachedUnreachable WarningKind = "detached_unreachable"
	WarningLosesChanges        WarningKind = "loses_changes"
	WarningLosesIgnored        WarningKind = "loses_ignored"
	WarningConfigCopySkipped   WarningKind = "config_copy_skipped"
	WarningNotPruned           WarningKind = "not_pruned"
)

// Warning — предупреждение: Kind, Count, Base, Path и Reason заполняются
// позднейшими изменениями.
type Warning struct {
	Kind   WarningKind
	Count  int
	Base   string
	Path   string
	Reason string
}

// StaleKind — признак устаревшей рабочей копии.
type StaleKind string

const (
	StaleMissing           StaleKind = "missing"
	StaleSwarmRunNotActive StaleKind = "swarm_run_not_active"
	StaleMerged            StaleKind = "merged"
	StaleNoActivity        StaleKind = "no_activity"
)

// Stale — причина устаревания рабочей копии; заполняется обзором.
type Stale struct {
	Kind  StaleKind
	RunID int64
	Base  string
	Days  int
}

// BusyKind — занятость рабочей копии.
type BusyKind string

const (
	BusyWorking BusyKind = "working"
	BusyOpen    BusyKind = "open"
	BusyFree    BusyKind = "free"
)

// Busy — занятость рабочей копии: Kind и, при working, By ("turn" | "run")
// и RunID прогона.
type Busy struct {
	Kind  BusyKind
	By    string
	RunID int64
}

// Branch — локальная ветка: имя и SHA; Current — ветка текущей рабочей
// копии; WorktreePath — другая рабочая копия, где ветка занята.
type Branch struct {
	Name, SHA       string
	Current         bool
	WorktreePath    string
	WorktreeMissing bool
}

// SwarmLink — связь роевой рабочей копии с прогоном роя: Linked с RunID и
// State — прогон найден; !Linked с Reason ("no_record" | "ambiguous") —
// прогон не найден или их несколько; Try — совпадение по шаблону пробы
// инструментов; Protected — удаление запрещено: true, кроме случая
// Linked && !Try && State в {finished, failed, interrupted}.
type SwarmLink struct {
	Linked    bool
	RunID     int64
	State     string
	Reason    string
	Try       bool
	Protected bool
}

// Worktree — одна рабочая копия проекта: сессии, активность, занятость и
// причина устаревания (Stale == nil — копия не устарела; заполняется обзором,
// для основной копии и занятости working всегда nil); ID — идентификатор
// регистрации копии (""); Swarm заполнен только у роевых копий.
type Worktree struct {
	Path          string
	Main, Current bool
	Branch        string
	Detached      bool
	HEAD          string
	Missing       bool
	Broken        bool
	Locked        bool
	ChangesKnown  bool
	Changes       int
	Tracked       int
	ID            string
	Sessions      []string
	Activity      time.Time
	Busy          Busy
	Stale         *Stale
	Swarm         *SwarmLink
}

// Overview — типизированная сводка проекта: доступность, корень, HEAD,
// ветки, рабочие копии, отдельная группа роевых копий и отображаемое имя
// базовой ветки ("" — базы нет).
type Overview struct {
	Availability Availability
	Root         string
	Head         gitx.HeadState
	Branches     []Branch
	Worktrees    []Worktree
	Swarm        []Worktree
	Base         string
}
