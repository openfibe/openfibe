package snapshot

import (
	"slices"
	"strings"
)

// Step — действие диалога: пути, которые оно изменило. AfterMissing — снимок после
// действия не снят, и Changes вызывающий взял до следующего снимка.
type Step struct {
	Changes      []Change
	AfterMissing bool
}

// PathState — можно ли вернуть путь без чужих правок.
type PathState string

const (
	// Clean — путь менял только этот диалог.
	Clean PathState = "clean"
	// ChangedAfter — путь изменён кем-то после последнего действия диалога.
	ChangedAfter PathState = "changed_after"
	// ChangedBetween — путь изменён кем-то между действиями диалога.
	ChangedBetween PathState = "changed_between"
	// Unknown — снимок после действия не снят: чьи правки, неизвестно.
	Unknown PathState = "unknown"
)

// PathPlan — путь отката: цель, текущая запись и можно ли вернуть без явного выбора.
type PathPlan struct {
	Path    string
	Target  Entry
	Current Entry
	State   PathState
}

// Plan — план отката шагов steps (по порядку) при текущих записях current
// (design §7, §7.1). Путь, чья цель совпала с текущей записью, в план не входит.
func Plan(steps []Step, current map[string]Entry) []PathPlan {
	type acc struct {
		target, last Entry
		state        PathState
	}
	paths := map[string]*acc{}
	for _, st := range steps {
		for _, c := range st.Changes {
			a := paths[c.Path]
			if a == nil {
				a = &acc{target: c.Old, state: Clean}
				paths[c.Path] = a
			} else if a.state == Clean && a.last != c.Old {
				a.state = ChangedBetween
			}
			if st.AfterMissing {
				a.state = Unknown
			}
			a.last = c.New
		}
	}
	var out []PathPlan
	for p, a := range paths {
		cur := current[p]
		if cur == a.target {
			continue
		}
		if a.state == Clean && cur != a.last {
			a.state = ChangedAfter
		}
		out = append(out, PathPlan{Path: p, Target: a.target, Current: cur, State: a.state})
	}
	slices.SortFunc(out, func(a, b PathPlan) int { return strings.Compare(a.Path, b.Path) })
	return out
}
