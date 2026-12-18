package run

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/stand"
)

// add-gui 3.0: параметры режима в прогонах (spec run-modes).

// mdRec записывает запросы исполнителю и передаёт их дальше.
type mdRec struct {
	inner executor.Executor
	mu    sync.Mutex
	reqs  []executor.ExecRequest
}

func (m *mdRec) Run(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
	m.mu.Lock()
	m.reqs = append(m.reqs, req)
	m.mu.Unlock()
	return m.inner.Run(ctx, req)
}

// paid — имена профилей платных запросов, по порядку.
func (m *mdRec) paid() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []string
	for _, r := range m.reqs {
		if r.Profile.Lane == config.LanePaid {
			out = append(out, r.Profile.Name)
		}
	}
	return out
}

func (m *mdRec) count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.reqs)
}

func mdInt(v int) *int { return &v }

// mdConfig — testConfig с claude-opus и вторым стендом.
func mdConfig(modes config.Modes) *config.Config {
	cfg := testConfig()
	cfg.Profiles["claude-opus"] = config.Profile{Name: "claude-opus", Kind: config.KindClaudeSub, Family: "claude", Lane: config.LanePaid, Model: "opus"}
	cfg.Profiles["basalt2"] = config.Profile{Name: "basalt2", Kind: config.KindLocalStand, Family: "qwen", Lane: config.LaneFree, BaseURL: "http://127.0.0.1:8005"}
	cfg.Modes = modes
	return cfg
}

// Число кандидатов и потолок fibe run — из режима, -n сильнее; параметры в report.json.
func TestModeRunCandidatesAndCeiling(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	cfg := mdConfig(config.Modes{Balanced: &config.ModeSettings{Candidates: mdInt(2), MaxPaidCalls: mdInt(4)}})
	spec := uxSpec(repoDir, "m-n")
	spec.N = 0
	spec.Config = cfg
	rep, err := NewEngine(winnerExec(), uxProber()).RunTask(context.Background(), spec)
	if err != nil {
		t.Fatalf("RunTask: %v", err)
	}
	if len(rep.Candidates) != 2 || rep.MaxPaidCalls != 3 {
		t.Fatalf("кандидатов %d, потолок %d", len(rep.Candidates), rep.MaxPaidCalls)
	}
	m := readReportMap(t, rep.RunDir)
	mode, _ := m["mode"].(map[string]any)
	if mode["name"] != "balanced" || mode["candidates"] != 2.0 || mode["max_paid_calls"] != 4.0 || mode["local"] != "basalt" || mode["paid"] != "claude-sonnet" || mode["probes"] != "auto" {
		t.Fatalf("mode в report.json: %v", m["mode"])
	}

	// Флаги сильнее режима: -n и --probes.
	spec = uxSpec(repoDir, "m-n3")
	spec.N = 3
	spec.ForceProbes = true
	spec.Config = cfg
	rep, err = NewEngine(winnerExec(), uxProber()).RunTask(context.Background(), spec)
	if err != nil {
		t.Fatalf("RunTask -n 3: %v", err)
	}
	if len(rep.Candidates) != 3 || rep.Mode.Candidates != 3 || rep.Mode.Probes != config.ProbesAlways {
		t.Fatalf("-n 3: кандидатов %d, mode %+v", len(rep.Candidates), rep.Mode)
	}
}

// Без раздела modes — прежние числа: 2 / 3 / 3 кандидата, потолки 0 / 4 / 7.
func TestModeRunDefaults(t *testing.T) {
	for _, c := range []struct {
		slider  Slider
		n, ceil int
	}{{SliderCheap, 2, 0}, {SliderBalanced, 3, 4}, {SliderQuality, 3, 7}} {
		spec := RunSpec{Slider: c.slider, Config: testConfig()}
		m, err := spec.Config.Mode(string(c.slider))
		if err != nil || m.Candidates != c.n || m.RunCeiling() != c.ceil {
			t.Errorf("%s: %+v %v", c.slider, m, err)
		}
	}
}

// Другая платная модель для quality: все платные вызовы прогона --quality идут
// на claude-opus, а --balanced — на default_paid.
func TestModeQualityPaidProfile(t *testing.T) {
	cfg := mdConfig(config.Modes{Quality: &config.ModeSettings{Paid: "claude-opus"}})
	for _, c := range []struct {
		slider Slider
		want   string
	}{{SliderQuality, "claude-opus"}, {SliderBalanced, "claude-sonnet"}} {
		repoDir := plRepo(t)
		rec := &mdRec{inner: &plExec{answers: answers(plAnswer(plPlan()))}}
		spec := plDoSpec(repoDir, "m-"+string(c.slider))
		spec.Slider = c.slider
		spec.Config = cfg
		if _, err := NewEngine(rec, uxProber()).DoTask(context.Background(), spec); err != nil {
			t.Fatalf("%s: DoTask: %v", c.slider, err)
		}
		paid := rec.paid()
		if len(paid) < 2 {
			t.Fatalf("%s: платных вызовов %v", c.slider, paid)
		}
		for _, p := range paid {
			if p != c.want {
				t.Fatalf("%s: платные вызовы %v, ожидали только %s", c.slider, paid, c.want)
			}
		}
	}
}

// У cheap платный профиль режима ведёт планировщик.
func TestModeCheapPlannerProfile(t *testing.T) {
	repoDir := plRepo(t)
	rec := &mdRec{inner: &plExec{answers: answers(plAnswer(plPlan()))}}
	spec := plDoSpec(repoDir, "m-cheap")
	spec.Slider = SliderCheap
	spec.Config = mdConfig(config.Modes{Cheap: &config.ModeSettings{Paid: "claude-opus", Local: "basalt2"}})
	rep, err := NewEngine(rec, uxProber()).DoTask(context.Background(), spec)
	if err != nil {
		t.Fatalf("DoTask: %v", err)
	}
	if paid := rec.paid(); len(paid) != 1 || paid[0] != "claude-opus" {
		t.Fatalf("платные вызовы %v", paid)
	}
	for _, r := range rec.reqs {
		if r.Profile.Lane == config.LaneFree && r.Profile.Name != "basalt2" {
			t.Fatalf("кандидат на %s", r.Profile.Name)
		}
	}
	if rep.Mode == nil || rep.Mode.Local != "basalt2" || rep.Mode.MaxPaidCalls != 1 || rep.Mode.Probes != "" {
		t.Fatalf("mode: %+v", rep.Mode)
	}
}

// Потолок, исчерпанный планировщиком, не даёт прогону умолчания: fibe do
// отказывает без единого вызова роя (конфиг в обход Load — пределы не проверены).
func TestDoTaskCeilingExhausted(t *testing.T) {
	repoDir := plRepo(t)
	pe := &plExec{answers: answers(plAnswer(plPlan()))}
	rec := &mdRec{inner: pe}
	spec := plDoSpec(repoDir, "m-exh")
	spec.Config = mdConfig(config.Modes{Balanced: &config.ModeSettings{MaxPaidCalls: mdInt(1)}})
	rep, err := NewEngine(rec, uxProber()).DoTask(context.Background(), spec)
	if err == nil || rep != nil {
		t.Fatalf("DoTask: rep=%v err=%v", rep, err)
	}
	for _, w := range []string{"used up the paid call ceiling of the balanced mode (1 of 1)", "plan saved"} {
		if !strings.Contains(err.Error(), w) {
			t.Errorf("ошибка %q без %q", err, w)
		}
	}
	if rec.count() != 1 || pe.planCalls() != 1 {
		t.Fatalf("вызовов %d, планировщика %d", rec.count(), pe.planCalls())
	}
	if _, sErr := os.Stat(filepath.Join(repoDir, ".fibe", "runs", "m-exh")); sErr == nil {
		t.Fatal("каталог прогона создан")
	}
}

// Попыток планировщика не больше потолка режима.
func TestDoTaskPlannerAttemptsWithinCeiling(t *testing.T) {
	repoDir := plRepo(t)
	pe := &plExec{answers: answers(plInvalid(), plInvalid(), plInvalid())}
	spec := plDoSpec(repoDir, "m-att")
	spec.Config = mdConfig(config.Modes{Balanced: &config.ModeSettings{MaxPaidCalls: mdInt(2)}})
	if _, err := NewEngine(pe, uxProber()).DoTask(context.Background(), spec); err == nil {
		t.Fatal("DoTask без плана")
	}
	if pe.planCalls() != 2 {
		t.Fatalf("попыток планировщика %d", pe.planCalls())
	}
}

// Повторный выбор: судья — платный профиль режима прогона.
func TestModeSelectJudgeProfile(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		slider Slider
		want   string
	}{{SliderQuality, "claude-opus"}, {SliderBalanced, "claude-sonnet"}} {
		repoDir := initDemoRepo(t)
		id := "m-sel-" + string(c.slider)
		spec := uxSpec(repoDir, id)
		prev, err := NewEngine(judgeUnavailableExec(), uxProber()).RunTask(context.Background(), spec)
		if err != nil || prev.Status != StatusJudgeUnavailable {
			t.Fatalf("подготовка: %v %v", prev, err)
		}
		// Отчёт того же прогона, но в режиме c.slider.
		path := filepath.Join(prev.RunDir, "report.json")
		var m map[string]any
		if err := json.Unmarshal([]byte(readFile(t, path)), &m); err != nil {
			t.Fatal(err)
		}
		m["slider"] = string(c.slider)
		raw, _ := json.Marshal(m)
		if err := os.WriteFile(path, raw, 0o644); err != nil {
			t.Fatal(err)
		}
		rec := &mdRec{inner: &selectExec{answer: winnerB}}
		sspec := selectSpec(repoDir, id)
		sspec.Config = mdConfig(config.Modes{Quality: &config.ModeSettings{Paid: "claude-opus"}})
		if _, err := NewEngine(rec, uxProber()).SelectTask(context.Background(), sspec); err != nil {
			t.Fatalf("%s: SelectTask: %v", c.slider, err)
		}
		if paid := rec.paid(); len(paid) != 1 || paid[0] != c.want {
			t.Fatalf("%s: судья %v", c.slider, paid)
		}
	}
}

// mdProber запоминает опрошенные профили.
type mdProber struct{ names []string }

func (p *mdProber) Probe(_ context.Context, prof config.Profile) (*stand.ProbeResult, error) {
	p.names = append(p.names, prof.Name)
	return &stand.ProbeResult{ModelID: "m", Family: "qwen", OptimalJobs: 1, Known: true}, nil
}

// Диагностика cheap: проверяется профиль кандидатов режима.
func TestModeDoctorCheapProfile(t *testing.T) {
	cfg := mdConfig(config.Modes{Cheap: &config.ModeSettings{Local: "basalt2"}})
	for _, c := range []struct {
		cheap bool
		want  string
	}{{true, "basalt2"}, {false, "basalt"}} {
		p := &mdProber{}
		NewEngine(nil, p).DoctorWith(context.Background(), DoctorOptions{Config: cfg, Cheap: c.cheap})
		if len(p.names) != 1 || p.names[0] != c.want {
			t.Errorf("cheap=%v: опрошены %v", c.cheap, p.names)
		}
	}
}

// probes: always у balanced включает зонды, как флаг --probes.
func TestModeProbesAlways(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		probes string
		want   bool
	}{{config.ProbesAlways, true}, {config.ProbesAuto, false}} {
		repoDir := initDemoRepo(t)
		spec := uxSpec(repoDir, "m-pr-"+c.probes)
		spec.Config = mdConfig(config.Modes{Balanced: &config.ModeSettings{Probes: c.probes}})
		rec := &eventRecorder{}
		spec.OnEvent = rec.handle
		rep, err := NewEngine(winnerExec(), uxProber()).RunTask(context.Background(), spec)
		if err != nil {
			t.Fatalf("%s: %v", c.probes, err)
		}
		got := false
		for _, st := range rec.stages() {
			got = got || st == StageProbes
		}
		if got != c.want || rep.Mode.Probes != c.probes {
			t.Fatalf("%s: шаг probes %v, mode %+v", c.probes, got, rep.Mode)
		}
	}
}
