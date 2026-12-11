package snapshot_test

import (
	"slices"
	"testing"

	"github.com/openfibe/openfibe/internal/core/snapshot"
)

func TestPlan(t *testing.T) {
	e := func(b string) snapshot.Entry { return snapshot.Entry{Mode: "100644", Blob: b} }
	x := func(b string) snapshot.Entry { return snapshot.Entry{Mode: "100755", Blob: b} }
	none := snapshot.Entry{}
	ch := func(p string, o, n snapshot.Entry) snapshot.Change { return snapshot.Change{Path: p, Old: o, New: n} }
	step := func(c ...snapshot.Change) snapshot.Step { return snapshot.Step{Changes: c} }
	cases := []struct {
		name    string
		steps   []snapshot.Step
		current map[string]snapshot.Entry
		want    []snapshot.PathPlan
	}{
		{
			name:    "команда: создала, изменила, удалила",
			steps:   []snapshot.Step{step(ch("gen.go", none, e("g")), ch("a.go", e("a0"), e("a1")), ch("b.go", e("b0"), none))},
			current: map[string]snapshot.Entry{"gen.go": e("g"), "a.go": e("a1"), "b.go": none},
			want: []snapshot.PathPlan{
				{Path: "a.go", Target: e("a0"), Current: e("a1"), State: snapshot.Clean},
				{Path: "b.go", Target: e("b0"), Current: none, State: snapshot.Clean},
				{Path: "gen.go", Target: none, Current: e("g"), State: snapshot.Clean},
			},
		},
		{
			name:    "пользователь правил тот же файл после диалога",
			steps:   []snapshot.Step{step(ch("a.go", e("a0"), e("a1")), ch("b.go", e("b0"), e("b1")))},
			current: map[string]snapshot.Entry{"a.go": e("a1"), "b.go": e("bu")},
			want: []snapshot.PathPlan{
				{Path: "a.go", Target: e("a0"), Current: e("a1"), State: snapshot.Clean},
				{Path: "b.go", Target: e("b0"), Current: e("bu"), State: snapshot.ChangedAfter},
			},
		},
		{
			name:    "правка между двумя действиями диалога",
			steps:   []snapshot.Step{step(ch("a.go", e("a0"), e("a1"))), step(ch("a.go", e("au"), e("a2")))},
			current: map[string]snapshot.Entry{"a.go": e("a2")},
			want:    []snapshot.PathPlan{{Path: "a.go", Target: e("a0"), Current: e("a2"), State: snapshot.ChangedBetween}},
		},
		{
			name:    "два действия подряд без чужих правок",
			steps:   []snapshot.Step{step(ch("a.go", e("a0"), e("a1"))), step(ch("b.go", e("b0"), e("b1"))), step(ch("a.go", e("a1"), e("a2")))},
			current: map[string]snapshot.Entry{"a.go": e("a2"), "b.go": e("b1")},
			want: []snapshot.PathPlan{
				{Path: "a.go", Target: e("a0"), Current: e("a2"), State: snapshot.Clean},
				{Path: "b.go", Target: e("b0"), Current: e("b1"), State: snapshot.Clean},
			},
		},
		{
			name:    "другой диалог: его файла нет в шагах",
			steps:   []snapshot.Step{step(ch("a.go", e("a0"), e("a1")))},
			current: map[string]snapshot.Entry{"a.go": e("a1"), "c.go": e("c9")},
			want:    []snapshot.PathPlan{{Path: "a.go", Target: e("a0"), Current: e("a1"), State: snapshot.Clean}},
		},
		{
			name:    "другой диалог правил файл между шагами этого",
			steps:   []snapshot.Step{step(ch("a.go", e("a0"), e("a1"))), step(ch("a.go", e("other"), e("a2")))},
			current: map[string]snapshot.Entry{"a.go": e("a2")},
			want:    []snapshot.PathPlan{{Path: "a.go", Target: e("a0"), Current: e("a2"), State: snapshot.ChangedBetween}},
		},
		{
			name:    "сменился только режим",
			steps:   []snapshot.Step{step(ch("run.sh", e("s"), x("s")))},
			current: map[string]snapshot.Entry{"run.sh": e("s")},
			want:    nil,
		},
		{
			name:    "режим сменил кто-то после диалога",
			steps:   []snapshot.Step{step(ch("run.sh", e("s0"), e("s1")))},
			current: map[string]snapshot.Entry{"run.sh": x("s1")},
			want:    []snapshot.PathPlan{{Path: "run.sh", Target: e("s0"), Current: x("s1"), State: snapshot.ChangedAfter}},
		},
		{
			name:    "диалог вернул файл сам",
			steps:   []snapshot.Step{step(ch("a.go", e("a0"), e("a1"))), step(ch("a.go", e("a1"), e("a0")))},
			current: map[string]snapshot.Entry{"a.go": e("a0")},
			want:    nil,
		},
		{
			name:    "файл удалён кем-то после диалога",
			steps:   []snapshot.Step{step(ch("a.go", e("a0"), e("a1")))},
			current: map[string]snapshot.Entry{},
			want:    []snapshot.PathPlan{{Path: "a.go", Target: e("a0"), Current: none, State: snapshot.ChangedAfter}},
		},
		{
			name: "снимок после действия не снят",
			steps: []snapshot.Step{
				step(ch("a.go", e("a0"), e("a1"))),
				{Changes: []snapshot.Change{ch("a.go", e("a1"), e("a2")), ch("b.go", e("b0"), e("b1"))}, AfterMissing: true},
				step(ch("c.go", e("c0"), e("c1"))),
			},
			current: map[string]snapshot.Entry{"a.go": e("a2"), "b.go": e("b1"), "c.go": e("c1")},
			want: []snapshot.PathPlan{
				{Path: "a.go", Target: e("a0"), Current: e("a2"), State: snapshot.Unknown},
				{Path: "b.go", Target: e("b0"), Current: e("b1"), State: snapshot.Unknown},
				{Path: "c.go", Target: e("c0"), Current: e("c1"), State: snapshot.Clean},
			},
		},
		{
			name:    "неизвестный шаг сильнее чужой правки",
			steps:   []snapshot.Step{step(ch("a.go", e("a0"), e("a1"))), {Changes: []snapshot.Change{ch("a.go", e("u"), e("a2"))}, AfterMissing: true}},
			current: map[string]snapshot.Entry{"a.go": e("a2")},
			want:    []snapshot.PathPlan{{Path: "a.go", Target: e("a0"), Current: e("a2"), State: snapshot.Unknown}},
		},
		{
			name:    "неизвестный шаг, затем расхождение",
			steps:   []snapshot.Step{{Changes: []snapshot.Change{ch("a.go", e("a0"), e("a1"))}, AfterMissing: true}, step(ch("a.go", e("u"), e("a2")))},
			current: map[string]snapshot.Entry{"a.go": e("a2")},
			want:    []snapshot.PathPlan{{Path: "a.go", Target: e("a0"), Current: e("a2"), State: snapshot.Unknown}},
		},
		{
			name:    "чужая правка между шагами и после",
			steps:   []snapshot.Step{step(ch("a.go", e("a0"), e("a1"))), step(ch("a.go", e("u"), e("a2")))},
			current: map[string]snapshot.Entry{"a.go": e("v")},
			want:    []snapshot.PathPlan{{Path: "a.go", Target: e("a0"), Current: e("v"), State: snapshot.ChangedBetween}},
		},
		{
			name:  "нет шагов",
			steps: nil,
			want:  nil,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := snapshot.Plan(c.steps, c.current)
			if !slices.Equal(got, c.want) {
				t.Errorf("план:\n%+v\nждали\n%+v", got, c.want)
			}
		})
	}
}
