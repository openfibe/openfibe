package chat_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/chat"
	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/run"
	"github.com/openfibe/openfibe/internal/core/sandbox"
)

// swarm-unknown-toolchain, группа 3: рой в проекте без набора — предложение
// набора оркестратором, карточка, проба, сохранение (спека chat-swarm).

// stlMaven — проект на Maven: набора нет, тесты в src/test, ещё один каталог e2e.
var stlMaven = map[string]string{
	"pom.xml":                        "<project/>\n",
	"src/test/java/ATest.java":       "class ATest {}\n",
	"e2e/src/test/java/PayTest.java": "class PayTest {}\n",
	"src/main/java/A.java":           "class A {}\n",
	"docs/README.md":                 "doc\n",
}

const stlCall = `{"task":"добавь лимитер","reason":"много кода","toolchain":{"check":"make check","tests":["src/test/**"]}}`

// stlStore — «файл конфига» проекта: запись набора и то, что из него читает конфиг.
type stlStore struct {
	mu      sync.Mutex
	saved   *config.ToolchainConfig
	gateMin int
	gateCmd string // gate_cmd, лежащий в конфиге
	err     error  // сбой записи
	saves   int
	log     []string
}

func (s *stlStore) note(what string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.log = append(s.log, what)
}

func (s *stlStore) journal() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return strings.Join(s.log, ",")
}

func (s *stlStore) save(_ string, tc config.ToolchainConfig, gateMin int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.log = append(s.log, "save")
	if s.err != nil {
		return s.err
	}
	s.saves++
	s.saved, s.gateMin = &tc, gateMin
	return nil
}

func (s *stlStore) set(tc *config.ToolchainConfig) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.saved = tc
}

func (s *stlStore) snapshot() (*config.ToolchainConfig, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saved, s.gateMin
}

func (s *stlStore) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saves
}

func (s *stlStore) apply(cfg *config.Config) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.saved != nil {
		tc := *s.saved
		cfg.Toolchain, cfg.GateTimeoutMin = &tc, s.gateMin
	}
	cfg.GateCmd = s.gateCmd
}

// stlGit создаёт репозиторий с файлами files одним коммитом в e.root.
func stlGit(e *chtEnv, files map[string]string) func(args ...string) string {
	e.t.Helper()
	git := func(args ...string) string {
		e.t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = e.root
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		out, err := cmd.CombinedOutput()
		if err != nil {
			e.t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	for name, text := range files {
		if err := os.MkdirAll(filepath.Dir(e.path(name)), 0o755); err != nil {
			e.t.Fatal(err)
		}
		e.write(name, text)
	}
	git("init", "-q")
	git("add", "-A")
	git("commit", "-qm", "init")
	return git
}

// stlNew — сервис над проектом files с роем-стабом и записью набора в stlStore;
// paid — модель диалога платная (итог роя сам ход не начинает).
func stlNew(t *testing.T, st *chtStand, files map[string]string, paid bool, extra func(*chat.Options)) (*chtEnv, *swmEngine, *stlStore, func(args ...string) string) {
	t.Helper()
	g, store := &swmEngine{}, &stlStore{}
	e := chtNew(t, st, func(o *chat.Options) {
		o.Swarm, o.SaveToolchain = g, store.save
		if extra != nil {
			extra(o)
		}
	})
	e.load = func(repo string) (*config.Config, error) {
		cfg, err := e.config(repo)
		if paid {
			p := cfg.Profiles["local"]
			p.Lane = config.LanePaid
			cfg.Profiles["local"] = p
		}
		store.apply(cfg)
		return cfg, err
	}
	e.restart()
	git := stlGit(e, files)
	return e, g, store, git
}

// stlCardRun — оркестратор предложил рой: возвращает прогон с карточкой n.
func stlCardRun(e *chtEnv, id string, n int) history.Run {
	e.t.Helper()
	e.send(id, "сделай лимитер")
	e.card(id, n)
	rs := swmRuns(e, id)
	return rs[len(rs)-1]
}

// stlSettle ждёт, пока прогон не станет таким, как нужно (по состоянию, не по событиям).
func stlSettle(e *chtEnv, id string, runID int64, what string, ok func(history.Run) bool) history.Run {
	e.t.Helper()
	deadline := time.Now().Add(chtWait)
	for {
		for _, r := range swmRuns(e, id) {
			if r.ID == runID && ok(r) {
				return r
			}
		}
		if time.Now().After(deadline) {
			e.t.Fatalf("не дождались: %s: %+v", what, swmRuns(e, id))
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func stlToolchainOf(t *testing.T, r history.Run) chat.SwarmToolchain {
	t.Helper()
	var tc chat.SwarmToolchain
	if err := json.Unmarshal(r.Toolchain, &tc); err != nil {
		t.Fatalf("набор прогона %q: %v", r.Toolchain, err)
	}
	return tc
}

func stlTrialOf(t *testing.T, r history.Run) chat.SwarmTrial {
	t.Helper()
	var tr chat.SwarmTrial
	if err := json.Unmarshal(r.Trial, &tr); err != nil {
		t.Fatalf("проба прогона %q: %v", r.Trial, err)
	}
	return tr
}

func stlStartSwarm(t *testing.T, r chtRequest) (desc string, props map[string]json.RawMessage, required []string) {
	t.Helper()
	for _, x := range r.Tools {
		if x.Name != "start_swarm" {
			continue
		}
		var schema struct {
			Properties map[string]json.RawMessage `json:"properties"`
			Required   []string                   `json:"required"`
		}
		if err := json.Unmarshal(x.InputSchema, &schema); err != nil {
			t.Fatalf("схема start_swarm: %v", err)
		}
		return x.Description, schema.Properties, schema.Required
	}
	t.Fatalf("start_swarm не объявлен: %v", swmTools(r))
	return "", nil, nil
}

// Требование «Предложение набора», сценарий «Проект на Maven»: карточка с набором,
// ни одна команда набора до подтверждения не запускается; кнопка пользователя недоступна.
func TestSwarmToolchainProposalMaven(t *testing.T) {
	t.Parallel()
	st := chtNewStand(t, chtSteps(chtCalls(chtCall("s1", "start_swarm", stlCall)), chtText("жду")))
	e, g, _, git := stlNew(t, st, stlMaven, true, nil)
	head := git("rev-parse", "HEAD")
	id := e.create()
	r := stlCardRun(e, id, 1)
	time.Sleep(100 * time.Millisecond)
	if len(g.tried()) != 0 || len(g.calls()) != 0 {
		t.Fatalf("команды набора запущены до подтверждения: пробы %d, прогоны %d", len(g.tried()), len(g.calls()))
	}
	if r.State != history.RunProposed || r.Task != "добавь лимитер" || r.Base != head {
		t.Fatalf("прогон: %+v", r)
	}
	if tc := stlToolchainOf(t, r); tc.Name != config.ToolchainCustom || tc.Check != "make check" || !slices.Equal(tc.Tests, []string{"src/test/**"}) {
		t.Errorf("набор прогона: %+v", tc)
	}
	state := e.open(id).Swarm
	p, ok := state.Proposals[r.ID]
	if !ok || p.Gate != "make check" || p.GateFromConfig || p.TestFiles != 1 || len(p.Tests) != 1 || p.Tests[0].Pattern != "src/test/**" || p.Tests[0].Files != 1 || p.Error != "" {
		t.Errorf("данные карточки: %+v", p)
	}
	if !strings.Contains(state.Unavailable, "no toolchain") {
		t.Errorf("кнопка пользователя доступна: %q", state.Unavailable)
	}
	if _, err := e.svc.ProposeSwarm(context.Background(), id, "по кнопке"); err == nil {
		t.Error("кнопка предложила рой без набора")
	}
	// Описание для модели: где искать команды и что значит каждое поле.
	desc, props, required := stlStartSwarm(t, st.all()[0])
	if _, ok := props["toolchain"]; !ok || !slices.Contains(required, "toolchain") || !slices.Contains(required, "task") {
		t.Errorf("схема start_swarm: %v %v", props, required)
	}
	chtContains(t, "описание start_swarm", desc, "CI", "Makefile", "README", "manifest", "clean commit", "every test file", "serial", "Docker", "commands", "env", "offline", "check does not get env", "without a shell", "repeat it in env", "project commands (the check and commands) run one at a time")
	if schema := string(props["toolchain"]); !strings.Contains(schema, "project commands run one at a time") || strings.Contains(schema+desc, "candidates run one at a time") {
		t.Errorf("описание serial обещает кандидатов по одному: %s", schema)
	}
}

// Сценарий «Проект с набором»: набор, переданный в проекте с go.mod, — ошибка с названием
// действующего; карточки нет. Схема start_swarm — прежняя, без параметра toolchain.
func TestSwarmToolchainRefusedWhenProjectHasToolchain(t *testing.T) {
	t.Parallel()
	st := chtNewStand(t, chtSteps(chtCalls(chtCall("s1", "start_swarm", stlCall)), chtText("понял")))
	e, g, _, _ := stlNew(t, st, map[string]string{"go.mod": "module x\n", "a.go": "package x\n"}, true, nil)
	id := e.create()
	e.send(id, "сделай лимитер")
	e.ended(id, 1)
	_, props, required := stlStartSwarm(t, st.all()[0])
	if _, ok := props["toolchain"]; ok || slices.Contains(required, "toolchain") {
		t.Errorf("схема в проекте с набором: %v %v", props, required)
	}
	chtContains(t, "ошибка", st.all()[1].last(), `"is_error":true`, "toolchain go (manifest go.mod)")
	if runs := swmRuns(e, id); len(runs) != 0 || len(g.tried()) != 0 {
		t.Errorf("прогон записан: %+v", runs)
	}
}

// Сценарий «Монорепозиторий»: подпроекты — автозапуск без предложения набора.
func TestSwarmToolchainMonorepoProposalWithoutToolchain(t *testing.T) {
	t.Parallel()
	st := chtNewStand(t, chtSteps(chtCalls(chtCall("s1", "start_swarm", swmCall)), chtText("жду")))
	e, _, _, _ := stlNew(t, st, map[string]string{"web/package.json": "{}\n", "api/go.mod": "module api\n"}, true, nil)
	id := e.create()
	if why := e.open(id).Swarm.Unavailable; why != "" {
		t.Errorf("рой в монорепозитории недоступен: %q", why)
	}
	r := swmAutoRun(e, id, 1)
	_, props, required := stlStartSwarm(t, st.all()[0])
	if _, ok := props["toolchain"]; ok || slices.Contains(required, "toolchain") {
		t.Errorf("схема в монорепозитории: %v %v", props, required)
	}
	if len(r.Toolchain) != 0 {
		t.Errorf("набор у прогона монорепозитория: %q", r.Toolchain)
	}
}

// Сценарий «Конфиг под git»: .fibe/profiles.yaml отслеживается — рой недоступен, причина
// называет файл и ключ toolchain, start_swarm не объявлен.
func TestSwarmToolchainTrackedConfig(t *testing.T) {
	t.Parallel()
	st := chtNewStand(t, chtSteps(chtText("понял")))
	files := map[string]string{"pom.xml": "<project/>\n", ".fibe/profiles.yaml": "gate_timeout_min: 7\n"}
	e, _, _, _ := stlNew(t, st, files, true, nil)
	id := e.create()
	why := e.open(id).Swarm.Unavailable
	chtContains(t, "причина", why, ".fibe/profiles.yaml", "toolchain")
	if _, err := e.svc.ProposeSwarm(context.Background(), id, "по кнопке"); err == nil || !strings.Contains(err.Error(), ".fibe/profiles.yaml") {
		t.Errorf("кнопка: %v", err)
	}
	e.send(id, "привет")
	e.ended(id, 1)
	if slices.Contains(swmTools(st.all()[0]), "start_swarm") {
		t.Error("start_swarm объявлен при конфиге под git")
	}
}

// Options.SaveToolchain == nil — набор сохранить нечем, рой без набора недоступен, как раньше.
func TestSwarmToolchainNoSaver(t *testing.T) {
	t.Parallel()
	st := chtNewStand(t, chtSteps(chtText("понял")))
	e, _, _, _ := stlNew(t, st, stlMaven, true, func(o *chat.Options) { o.SaveToolchain = nil })
	id := e.create()
	chtContains(t, "причина", e.open(id).Swarm.Unavailable, "no toolchain", "toolchain key")
	e.send(id, "привет")
	e.ended(id, 1)
	if slices.Contains(swmTools(st.all()[0]), "start_swarm") {
		t.Error("start_swarm объявлен без записи набора")
	}
}

// Требование «Отказ в предложении набора»: сценарии «Предложение без набора»,
// «Шаблон мимо тестов», «Скрытая вторая строка» — карточки нет, ошибка называет причину.
func TestSwarmToolchainProposalRefused(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, input string
		want        []string
	}{
		{"Предложение без набора", `{"task":"t"}`, []string{"check", "tests"}},
		{"Шаблон мимо тестов", `{"task":"t","toolchain":{"check":"make check","tests":["test/**"]}}`, []string{"test/**"}},
		{"Скрытая вторая строка", `{"task":"t","toolchain":{"check":"make check\nrm -rf x","tests":["src/test/**"]}}`, []string{"toolchain.check"}},
		{"Невидимый символ", "{\"task\":\"t\",\"toolchain\":{\"check\":\"make\\u200b check\",\"tests\":[\"src/test/**\"]}}", []string{"toolchain.check"}},
		{"Нет проверки", `{"task":"t","toolchain":{"tests":["src/test/**"]}}`, []string{"check"}},
		{"Отрицательный срок", `{"task":"t","toolchain":{"check":"make check","tests":["src/test/**"],"gate_timeout_min":-1}}`, []string{"gate_timeout_min"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			st := chtNewStand(t, chtSteps(chtCalls(chtCall("s1", "start_swarm", c.input)), chtText("понял")))
			e, g, _, _ := stlNew(t, st, stlMaven, true, nil)
			id := e.create()
			e.send(id, "сделай")
			e.ended(id, 1)
			chtContains(t, "ошибка", st.all()[1].last(), append([]string{`"is_error":true`}, c.want...)...)
			if runs := swmRuns(e, id); len(runs) != 0 || len(g.tried()) != 0 || len(e.open(id).Pending) != 0 {
				t.Errorf("карточка или прогон записаны: %+v", runs)
			}
		})
	}
}

// Требование «Набор на карточке», сценарий «Правка шаблона»: шаблон без файлов
// сохраняется на карточке, но не даёт подтвердить: прогон не встаёт в очередь.
func TestSwarmToolchainEditPatternRefused(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := chtNewStand(t, chtSteps(chtCalls(chtCall("s1", "start_swarm", stlCall)), chtText("жду")))
	e, g, _, _ := stlNew(t, st, stlMaven, true, nil)
	id := e.create()
	r := stlCardRun(e, id, 1)
	bad := chat.SwarmToolchain{ToolchainConfig: config.ToolchainConfig{Check: "make check", Tests: []string{"nothing/**"}}}
	e.must(e.svc.EditSwarmToolchain(ctx, id, r.ID, bad))
	state := e.open(id).Swarm
	if got := stlToolchainOf(t, state.Runs[0]); got.Tests[0] != "nothing/**" || got.Name != config.ToolchainCustom {
		t.Errorf("правка не сохранена: %+v", got)
	}
	chtContains(t, "причина на карточке", state.Proposals[r.ID].Error, "nothing/**")
	err := e.svc.ConfirmSwarm(ctx, id, r.ID)
	if err == nil || !strings.Contains(err.Error(), "nothing/**") {
		t.Fatalf("подтверждение с пустым шаблоном: %v", err)
	}
	time.Sleep(100 * time.Millisecond)
	if got := swmRuns(e, id)[0]; got.State != history.RunProposed || len(g.tried()) != 0 || len(e.open(id).Pending) != 1 {
		t.Errorf("после отказа: %+v", got)
	}
	// Правка вернула рабочий шаблон — подтверждение проходит.
	good := chat.SwarmToolchain{ToolchainConfig: config.ToolchainConfig{Check: "make check", Tests: []string{"src/test/**", "e2e/**"}}}
	e.must(e.svc.EditSwarmToolchain(ctx, id, r.ID, good))
	if p := e.open(id).Swarm.Proposals[r.ID]; p.Error != "" || p.TestFiles != 2 || p.Unprotected != 0 {
		t.Errorf("карточка после правки: %+v", p)
	}
	e.must(e.svc.ConfirmSwarm(ctx, id, r.ID))
	// Правка недоступна для прогона без набора и после подтверждения.
	if err := e.svc.EditSwarmToolchain(ctx, id, r.ID, good); err == nil {
		t.Error("набор подтверждённого прогона изменён")
	}
}

// Сценарий «Все разрешения»: в режиме Allow all карточка с набором всё равно ждёт пользователя.
func TestSwarmToolchainAllowAllStillAsks(t *testing.T) {
	t.Parallel()
	st := chtNewStand(t, chtSteps(chtCalls(chtCall("s1", "start_swarm", stlCall)), chtText("жду")))
	e, g, _, _ := stlNew(t, st, stlMaven, true, nil)
	id := e.create()
	e.must(e.svc.SetPermissions(context.Background(), id, chat.PermAllow))
	r := stlCardRun(e, id, 1)
	time.Sleep(100 * time.Millisecond)
	if got := swmRuns(e, id)[0]; got.ID != r.ID || !got.FromModel || got.Card <= 0 || got.State != history.RunProposed || len(g.tried()) != 0 || len(g.calls()) != 0 {
		t.Errorf("прогон ушёл без подтверждения: %+v", got)
	}
	if e.open(id).Turns[0].State != history.TurnRunning {
		t.Error("ход не ждёт карточку")
	}
}

// Сценарий «Гейт задан конфигом»: gate_cmd важнее предложенной проверки и на карточке, и в пробе.
func TestSwarmToolchainGateFromConfig(t *testing.T) {
	t.Parallel()
	st := chtNewStand(t, chtSteps(chtCalls(chtCall("s1", "start_swarm", stlCall)), chtText("жду")))
	e, g, store, _ := stlNew(t, st, stlMaven, true, nil)
	store.gateCmd = "make ci"
	id := e.create()
	r := stlCardRun(e, id, 1)
	p := e.open(id).Swarm.Proposals[r.ID]
	if p.Gate != "make ci" || !p.GateFromConfig || p.Toolchain.Check != "make check" {
		t.Errorf("карточка: %+v", p)
	}
	e.must(e.svc.ConfirmSwarm(context.Background(), id, r.ID))
	stlSettle(e, id, r.ID, "проба прошла", func(r history.Run) bool { return r.State == history.RunRunning })
	if tries := g.tried(); len(tries) != 1 || tries[0].Config == nil || tries[0].Config.GateCmd != "make ci" {
		t.Errorf("проба без gate_cmd конфига: %+v", tries)
	}
}

// Требование «Предупреждения о наборе», сценарии «Незащищённые тесты» и «Сеть без песочницы».
func TestSwarmToolchainWarnings(t *testing.T) {
	t.Parallel()
	for _, sandboxOn := range []bool{false, true} {
		t.Run(fmt.Sprintf("песочница %v", sandboxOn), func(t *testing.T) {
			st := chtNewStand(t, chtSteps(chtCalls(chtCall("s1", "start_swarm", stlCall)), chtText("жду")))
			e, _, _, _ := stlNew(t, st, stlMaven, true, func(o *chat.Options) {
				o.App = func() (config.AppSettings, error) { return config.AppSettings{SwarmSandbox: sandboxOn}, nil }
				o.Sandbox = func(context.Context, *config.Config) (sandbox.Env, error) { return swmSandbox{}, nil }
			})
			id := e.create()
			r := stlCardRun(e, id, 1)
			p := e.open(id).Swarm.Proposals[r.ID]
			if p.Unprotected != 1 || !slices.Equal(p.UnprotectedSample, []string{"e2e/src/test/java/PayTest.java"}) {
				t.Errorf("незащищённые тесты: %+v", p)
			}
			if p.OpenNetwork == sandboxOn {
				t.Errorf("открытая сеть при песочнице %v: %v", sandboxOn, p.OpenNetwork)
			}
		})
	}
}

// Требование «Пробная проверка набора», сценарий «Зелёная проба»: проба, запись набора,
// затем обычный прогон с заново прочитанным конфигом; во время пробы ни DoTask, ни платных вызовов.
func TestSwarmToolchainTrialGreen(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := chtNewStand(t, chtSteps(chtCalls(chtCall("s1", "start_swarm", stlCall)), chtText("жду")))
	e, g, store, git := stlNew(t, st, stlMaven, true, nil)
	head := git("rev-parse", "HEAD")
	gate := make(chan struct{})
	g.try = func(_ context.Context, spec run.TrySpec) (run.TryResult, error) {
		store.note("try")
		<-gate
		return run.TryResult{Passed: true, Step: run.TryStepCheck, Command: spec.Toolchain.Check}, nil
	}
	g.set(func(ctx context.Context, spec run.DoSpec) (*run.RunReport, error) {
		store.note("do")
		return swmReady(ctx, spec)
	})
	id := e.create()
	r := stlCardRun(e, id, 1)
	e.must(e.svc.ConfirmSwarm(ctx, id, r.ID))
	trying := stlSettle(e, id, r.ID, "идёт проба", func(r history.Run) bool { return r.State == history.RunTrying })
	time.Sleep(100 * time.Millisecond)
	if len(g.calls()) != 0 || store.count() != 0 || trying.PaidCalls != 0 || !e.svc.SwarmRunning() {
		t.Errorf("во время пробы: прогонов %d, записей %d, платных %d", len(g.calls()), store.count(), trying.PaidCalls)
	}
	if p := e.open(id).Swarm.Proposals[r.ID]; p.Toolchain.Check != "make check" {
		t.Errorf("набор пропал с карточки во время пробы: %+v", p)
	}
	close(gate)
	done := stlSettle(e, id, r.ID, "прогон завершён", func(r history.Run) bool { return r.State == history.RunFinished })
	if got := store.journal(); got != "try,save,do" {
		t.Errorf("порядок: %s", got)
	}
	if len(done.Toolchain) != 0 || len(done.Trial) != 0 {
		t.Errorf("предложение не стёрто: %+v", done)
	}
	tries, calls := g.tried(), g.calls()
	if len(tries) != 1 || tries[0].TaskID == "" || tries[0].RepoRoot != e.root || tries[0].BaseRef != head ||
		tries[0].Toolchain.Name != config.ToolchainCustom || tries[0].Toolchain.Check != "make check" || tries[0].Config == nil {
		t.Errorf("проба: %+v", tries)
	}
	if len(calls) != 1 || calls[0].Config == nil || calls[0].Config.Toolchain == nil || calls[0].Config.Toolchain.Check != "make check" || calls[0].BaseRef != head {
		t.Errorf("прогон идёт не с сохранённым набором: %+v", calls)
	}
	if saved, gateMin := store.snapshot(); saved == nil || saved.Name != config.ToolchainCustom || !slices.Equal(saved.Tests, []string{"src/test/**"}) || gateMin != 0 {
		t.Errorf("сохранено: %+v %d", saved, gateMin)
	}
}

// Срок проверки из предложения уходит в пробу и записывается ключом gate_timeout_min.
func TestSwarmToolchainGateTimeoutSaved(t *testing.T) {
	t.Parallel()
	input := `{"task":"t","toolchain":{"check":"make check","tests":["src/test/**"],"gate_timeout_min":15,"serial":true,"env":["A=1"]}}`
	st := chtNewStand(t, chtSteps(chtCalls(chtCall("s1", "start_swarm", input)), chtText("жду")))
	e, g, store, _ := stlNew(t, st, stlMaven, true, nil)
	id := e.create()
	r := stlCardRun(e, id, 1)
	e.must(e.svc.ConfirmSwarm(context.Background(), id, r.ID))
	stlSettle(e, id, r.ID, "прогон идёт", func(r history.Run) bool { return r.State == history.RunRunning || r.State == history.RunFinished })
	if tries := g.tried(); len(tries) != 1 || tries[0].GateTimeout != 15*time.Minute || !tries[0].Toolchain.Serial {
		t.Errorf("проба: %+v", tries)
	}
	if saved, gateMin := store.snapshot(); gateMin != 15 || saved == nil || !saved.Serial || !slices.Equal(saved.Env, []string{"A=1"}) {
		t.Errorf("сохранено: %+v %d", saved, gateMin)
	}
}

// Проба идёт в той же среде, что прогон: песочница из настроек приложения.
func TestSwarmToolchainTrialSandbox(t *testing.T) {
	t.Parallel()
	for _, on := range []bool{false, true} {
		st := chtNewStand(t, chtSteps(chtCalls(chtCall("s1", "start_swarm", stlCall)), chtText("жду")))
		e, g, _, _ := stlNew(t, st, stlMaven, true, func(o *chat.Options) {
			o.App = func() (config.AppSettings, error) { return config.AppSettings{SwarmSandbox: on}, nil }
			o.Sandbox = func(context.Context, *config.Config) (sandbox.Env, error) { return swmSandbox{}, nil }
		})
		id := e.create()
		r := stlCardRun(e, id, 1)
		e.must(e.svc.ConfirmSwarm(context.Background(), id, r.ID))
		stlSettle(e, id, r.ID, "проба прошла", func(r history.Run) bool { return r.State == history.RunRunning })
		if tries := g.tried(); len(tries) != 1 || (tries[0].Sandbox != nil) != on {
			t.Errorf("песочница %v: %+v", on, tries)
		}
	}
}

// Сценарий «Остановка пробы»: процессы сняты (контекст отменён), карточка снова ждёт;
// отчёта и статуса INTERRUPTED нет, набор не сохранён, оркестратору ничего не сообщено.
func TestSwarmToolchainTrialStopped(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := chtNewStand(t, chtSteps(chtCalls(chtCall("s1", "start_swarm", stlCall)), chtText("жду")))
	e, g, store, _ := stlNew(t, st, stlMaven, false, nil)
	started, cancelled := make(chan struct{}), make(chan struct{})
	g.try = func(ctx context.Context, _ run.TrySpec) (run.TryResult, error) {
		close(started)
		<-ctx.Done()
		close(cancelled)
		return run.TryResult{}, ctx.Err()
	}
	id := e.create()
	r := stlCardRun(e, id, 1)
	e.must(e.svc.ConfirmSwarm(ctx, id, r.ID))
	e.ended(id, 1)
	<-started
	stlSettle(e, id, r.ID, "идёт проба", func(r history.Run) bool { return r.State == history.RunTrying })
	e.must(e.svc.StopSwarm(ctx, id, r.ID))
	<-cancelled
	got := stlSettle(e, id, r.ID, "карточка снова ждёт", func(r history.Run) bool { return r.State == history.RunProposed })
	time.Sleep(100 * time.Millisecond)
	if got.Status != "" || !got.EndedAt.IsZero() || len(got.Trial) != 0 || got.TaskID != "" || got.Noted || len(got.Toolchain) == 0 {
		t.Errorf("прогон после остановки: %+v", got)
	}
	if store.count() != 0 || len(g.calls()) != 0 || e.svc.SwarmRunning() || len(st.all()) != 2 {
		t.Errorf("после остановки: записей %d, прогонов %d, запросов %d", store.count(), len(g.calls()), len(st.all()))
	}
	if e.open(id).Swarm.Proposals[r.ID].CanAccept {
		t.Error("принять набор после остановки нельзя")
	}
}

// Сценарий «Закрытие во время пробы»: после запуска карточка снова ждёт, набор не сохранён.
func TestSwarmToolchainTrialClosed(t *testing.T) {
	t.Parallel()
	st := chtNewStand(t, chtSteps(chtCalls(chtCall("s1", "start_swarm", stlCall)), chtText("жду")))
	e, g, store, _ := stlNew(t, st, stlMaven, true, nil)
	started := make(chan struct{})
	g.try = func(ctx context.Context, _ run.TrySpec) (run.TryResult, error) {
		close(started)
		<-ctx.Done()
		return run.TryResult{}, ctx.Err()
	}
	id := e.create()
	r := stlCardRun(e, id, 1)
	e.must(e.svc.ConfirmSwarm(context.Background(), id, r.ID))
	<-started
	e.restart()
	got := swmRuns(e, id)[0]
	if got.State != history.RunProposed || got.Status != "" || len(got.Toolchain) == 0 || !got.QueuedAt.IsZero() {
		t.Errorf("после запуска: %+v", got)
	}
	time.Sleep(100 * time.Millisecond)
	if store.count() != 0 || len(g.calls()) != 0 || e.svc.SwarmRunning() {
		t.Errorf("после запуска: записей %d, прогонов %d", store.count(), len(g.calls()))
	}
}

// Требование «Неудачная проба»: карточка снова ждёт и показывает шаг, код и конец вывода;
// «Use anyway» — только если проверка завершилась сама с кодом не 0, 126, 127.
// Сценарии «Команды нет», «На базе уже падает тест», «Подготовка упала», «Зависимости не скрыты».
func TestSwarmToolchainTrialFailed(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		res    run.TryResult
		accept bool
	}{
		{"Команды нет", run.TryResult{Step: run.TryStepCheck, Command: "make check", ExitCode: 127, Output: "make: command not found"}, false},
		{"Команда не запускается", run.TryResult{Step: run.TryStepCheck, Command: "make check", ExitCode: 126, Output: "permission denied"}, false},
		{"Срок истёк", run.TryResult{Step: run.TryStepCheck, Command: "make check", ExitCode: -1, TimedOut: true, Output: "still running"}, false},
		{"Подготовка упала", run.TryResult{Step: run.TryStepSetup, Command: "mvn dependency:go-offline", ExitCode: 1, Output: "no network"}, false},
		{"Зависимости не скрыты", run.TryResult{Step: run.TryStepDeps, Output: "dependency directory lib is not in .gitignore"}, false},
		{"На базе уже падает тест", run.TryResult{Step: run.TryStepCheck, Command: "make check", ExitCode: 1, Output: "1 test failed"}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			st := chtNewStand(t, chtSteps(chtCalls(chtCall("s1", "start_swarm", stlCall)), chtText("жду"), chtText("понял")))
			e, g, store, _ := stlNew(t, st, stlMaven, false, nil)
			g.try = func(context.Context, run.TrySpec) (run.TryResult, error) { return c.res, nil }
			id := e.create()
			r := stlCardRun(e, id, 1)
			e.must(e.svc.ConfirmSwarm(context.Background(), id, r.ID))
			got := stlSettle(e, id, r.ID, "красная проба", func(r history.Run) bool { return r.State == history.RunProposed && len(r.Trial) > 0 })
			tr := stlTrialOf(t, got)
			if tr.Step != c.res.Step || tr.Command != c.res.Command || tr.ExitCode != c.res.ExitCode || tr.TimedOut != c.res.TimedOut || tr.Output != c.res.Output || tr.Error != "" {
				t.Errorf("проба: %+v", tr)
			}
			p := e.open(id).Swarm.Proposals[r.ID]
			if p.CanAccept != c.accept || p.Trial == nil || p.Trial.Step != c.res.Step {
				t.Errorf("карточка: %+v", p)
			}
			if len(got.Toolchain) == 0 || got.PaidCalls != 0 || len(g.calls()) != 0 || store.count() != 0 || !got.QueuedAt.IsZero() {
				t.Errorf("прогон после красной пробы: %+v, прогонов %d, записей %d", got, len(g.calls()), store.count())
			}
			// Оркестратор узнаёт причину по правилам итога прогона: сообщением «Swarm run N».
			e.ended(id, 2)
			chtContains(t, "сообщение оркестратору", st.all()[2].last(), fmt.Sprintf("Swarm run %d", r.ID), c.res.Output)
			if msg := st.all()[2].last(); c.res.Step == run.TryStepDeps && strings.Contains(msg, "exited with code") {
				t.Errorf("у шага deps нет команды и кода: %s", msg)
			}
			if !stlSettle(e, id, r.ID, "итог передан", func(r history.Run) bool { return r.Noted }).Noted {
				t.Error("итог не отмечен переданным")
			}
			err := e.svc.AcceptSwarmToolchain(context.Background(), id, r.ID)
			if !c.accept {
				if err == nil {
					t.Fatal("набор принят, хотя принять его нельзя")
				}
				if store.count() != 0 || swmRuns(e, id)[0].State != history.RunProposed {
					t.Errorf("отказ принять изменил прогон: %+v", swmRuns(e, id)[0])
				}
				return
			}
			// «Use anyway»: набор сохранён, прогон идёт без повторной пробы.
			e.must(err)
			now := stlSettle(e, id, r.ID, "прогон идёт", func(r history.Run) bool { return r.State == history.RunRunning })
			if store.count() != 1 || len(g.tried()) != 1 || len(now.Toolchain) != 0 || len(now.Trial) != 0 {
				t.Errorf("после «Use anyway»: записей %d, проб %d, прогон %+v", store.count(), len(g.tried()), now)
			}
		})
	}
}

// Проба не состоялась (сбой среды): карточка ждёт, причина — в Trial.Error, принять нельзя.
func TestSwarmToolchainTrialError(t *testing.T) {
	t.Parallel()
	st := chtNewStand(t, chtSteps(chtCalls(chtCall("s1", "start_swarm", stlCall)), chtText("жду")))
	e, g, _, _ := stlNew(t, st, stlMaven, true, nil)
	g.try = func(context.Context, run.TrySpec) (run.TryResult, error) {
		return run.TryResult{}, errors.New("create try worktree: boom")
	}
	id := e.create()
	r := stlCardRun(e, id, 1)
	e.must(e.svc.ConfirmSwarm(context.Background(), id, r.ID))
	got := stlSettle(e, id, r.ID, "проба не состоялась", func(r history.Run) bool { return r.State == history.RunProposed && len(r.Trial) > 0 })
	if tr := stlTrialOf(t, got); !strings.Contains(tr.Error, "boom") || tr.Step != "" {
		t.Errorf("проба: %+v", tr)
	}
	if p := e.open(id).Swarm.Proposals[r.ID]; p.CanAccept || p.Trial == nil {
		t.Errorf("карточка: %+v", p)
	}
}

// Правка набора стирает итог пробы; подтверждение после правки пробует заново.
func TestSwarmToolchainEditErasesTrial(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := chtNewStand(t, chtSteps(chtCalls(chtCall("s1", "start_swarm", stlCall)), chtText("жду")))
	e, g, _, _ := stlNew(t, st, stlMaven, true, nil)
	g.try = func(context.Context, run.TrySpec) (run.TryResult, error) {
		return run.TryResult{Step: run.TryStepCheck, Command: "make check", ExitCode: 1, Output: "red"}, nil
	}
	id := e.create()
	r := stlCardRun(e, id, 1)
	e.must(e.svc.ConfirmSwarm(ctx, id, r.ID))
	stlSettle(e, id, r.ID, "красная проба", func(r history.Run) bool { return r.State == history.RunProposed && len(r.Trial) > 0 })
	if !e.open(id).Swarm.Proposals[r.ID].CanAccept {
		t.Fatal("красную базу принять можно")
	}
	e.must(e.svc.EditSwarmToolchain(ctx, id, r.ID, chat.SwarmToolchain{ToolchainConfig: config.ToolchainConfig{Check: "make verify", Tests: []string{"src/test/**"}}}))
	got := swmRuns(e, id)[0]
	if len(got.Trial) != 0 || stlToolchainOf(t, got).Check != "make verify" {
		t.Errorf("после правки: %+v", got)
	}
	if p := e.open(id).Swarm.Proposals[r.ID]; p.CanAccept || p.Trial != nil {
		t.Errorf("карточка после правки: %+v", p)
	}
	if err := e.svc.AcceptSwarmToolchain(ctx, id, r.ID); err == nil {
		t.Error("принят набор без пробы")
	}
	e.must(e.svc.ConfirmSwarm(ctx, id, r.ID))
	stlSettle(e, id, r.ID, "вторая проба", func(r history.Run) bool {
		return len(g.tried()) == 2 && r.State == history.RunProposed && len(r.Trial) > 0
	})
	if tries := g.tried(); tries[1].Toolchain.Check != "make verify" {
		t.Errorf("вторая проба: %+v", tries[1])
	}
}

// Смена HEAD тоже стирает итог пробы: подтверждение возвращает ErrBaseMoved, база новая.
func TestSwarmToolchainBaseMovedErasesTrial(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := chtNewStand(t, chtSteps(chtCalls(chtCall("s1", "start_swarm", stlCall)), chtText("жду")))
	e, g, _, git := stlNew(t, st, stlMaven, true, nil)
	g.try = func(context.Context, run.TrySpec) (run.TryResult, error) {
		return run.TryResult{Step: run.TryStepCheck, Command: "make check", ExitCode: 1, Output: "red"}, nil
	}
	id := e.create()
	r := stlCardRun(e, id, 1)
	e.must(e.svc.ConfirmSwarm(ctx, id, r.ID))
	stlSettle(e, id, r.ID, "красная проба", func(r history.Run) bool { return r.State == history.RunProposed && len(r.Trial) > 0 })
	e.write("src/main/java/A.java", "class A { int x; }\n")
	git("commit", "-qam", "сдвиг")
	head := git("rev-parse", "HEAD")
	if err := e.svc.ConfirmSwarm(ctx, id, r.ID); !errors.Is(err, chat.ErrBaseMoved) {
		t.Fatalf("HEAD сдвинулся: %v", err)
	}
	got := swmRuns(e, id)[0]
	if got.Base != head || len(got.Trial) != 0 || len(got.Toolchain) == 0 {
		t.Errorf("после сдвига: %+v", got)
	}
	if err := e.svc.AcceptSwarmToolchain(ctx, id, r.ID); err == nil {
		t.Error("принят набор без пробы на новой базе")
	}
}

// Требование «Сохранение набора», сценарий «Сбой записи»: файл прежний, прогон не начался,
// карточка показывает причину и ждёт; оркестратор получает её сообщением «Swarm run N».
func TestSwarmToolchainSaveFailed(t *testing.T) {
	t.Parallel()
	st := chtNewStand(t, chtSteps(chtCalls(chtCall("s1", "start_swarm", stlCall)), chtText("жду"), chtText("понял")))
	e, g, store, _ := stlNew(t, st, stlMaven, false, nil)
	store.err = errors.New("write .fibe/profiles.yaml: disk full")
	id := e.create()
	r := stlCardRun(e, id, 1)
	e.must(e.svc.ConfirmSwarm(context.Background(), id, r.ID))
	got := stlSettle(e, id, r.ID, "сбой записи", func(r history.Run) bool { return r.State == history.RunProposed && len(r.Trial) > 0 })
	if tr := stlTrialOf(t, got); !strings.Contains(tr.Error, "disk full") {
		t.Errorf("причина: %+v", tr)
	}
	if p := e.open(id).Swarm.Proposals[r.ID]; p.CanAccept || p.Trial == nil || !strings.Contains(p.Trial.Error, "disk full") {
		t.Errorf("карточка: %+v", p)
	}
	if saved, _ := store.snapshot(); saved != nil || len(g.calls()) != 0 || len(got.Toolchain) == 0 {
		t.Errorf("прогон начался или набор записан: %+v", got)
	}
	e.ended(id, 2)
	chtContains(t, "сообщение оркестратору", st.all()[2].last(), fmt.Sprintf("Swarm run %d", r.ID), "disk full")
}

// Второй прогон с сохранённым набором запускается без подтверждения и пробы.
func TestSwarmToolchainSecondRun(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := chtNewStand(t, chtSteps(
		chtCalls(chtCall("s1", "start_swarm", stlCall)), chtText("жду"), chtText("итог получен"),
		chtCalls(chtCall("s2", "start_swarm", swmCall)), chtText("жду ещё"), chtText("второй итог")))
	e, g, store, _ := stlNew(t, st, stlMaven, true, nil)
	g.set(swmReady)
	id := e.create()
	r1 := stlCardRun(e, id, 1)
	e.must(e.svc.ConfirmSwarm(ctx, id, r1.ID))
	e.ended(id, 1)
	stlSettle(e, id, r1.ID, "первый прогон", func(r history.Run) bool { return r.State == history.RunFinished })
	if saved, _ := store.snapshot(); saved == nil || e.open(id).Swarm.Unavailable != "" {
		t.Fatalf("набор не сохранён: %+v, %q", saved, e.open(id).Swarm.Unavailable)
	}

	e.ended(id, 2)
	r2 := swmAutoRun(e, id, 3)
	if len(r2.Toolchain) != 0 {
		t.Errorf("у второго прогона есть набор: %q", r2.Toolchain)
	}
	if _, ok := e.open(id).Swarm.Proposals[r2.ID]; ok {
		t.Error("для второго прогона повторно предложен набор")
	}
	_, props, _ := stlStartSwarm(t, st.all()[3])
	if _, ok := props["toolchain"]; ok {
		t.Error("start_swarm с набором объявлен в проекте с сохранённым набором")
	}
	stlSettle(e, id, r2.ID, "второй прогон", func(r history.Run) bool { return r.State == history.RunFinished })
	if len(g.tried()) != 1 || store.count() != 1 || len(g.calls()) != 2 {
		t.Errorf("пробы %d, записи %d, прогоны %d", len(g.tried()), store.count(), len(g.calls()))
	}
}

// Сценарий «Набор появился, пока карточка ждала»: подтверждение стирает предложение и
// называет действующий набор; прогон снова ждёт, проба не идёт.
func TestSwarmToolchainAppearedBeforeConfirm(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := chtNewStand(t, chtSteps(chtCalls(chtCall("s1", "start_swarm", stlCall)), chtText("жду")))
	e, g, store, _ := stlNew(t, st, stlMaven, true, nil)
	id := e.create()
	r := stlCardRun(e, id, 1)
	store.set(&config.ToolchainConfig{Name: "go"})
	err := e.svc.ConfirmSwarm(ctx, id, r.ID)
	if !errors.Is(err, chat.ErrToolchainAppeared) || !strings.Contains(err.Error(), "go") {
		t.Fatalf("подтверждение: %v", err)
	}
	got := swmRuns(e, id)[0]
	if got.State != history.RunProposed || len(got.Toolchain) != 0 || !strings.Contains(got.Error, "go") {
		t.Errorf("прогон: %+v", got)
	}
	if _, ok := e.open(id).Swarm.Proposals[r.ID]; ok {
		t.Error("карточка показывает стёртый набор")
	}
	if len(g.tried()) != 0 || len(g.calls()) != 0 {
		t.Error("прогон начался с предложенным набором")
	}
	// Дальше — обычный прогон с действующим набором.
	e.must(e.svc.ConfirmSwarm(ctx, id, r.ID))
	if len(g.tried()) != 0 {
		t.Error("проба для прогона без предложения")
	}
}

// Тот же сценарий, но набор появился, пока прогон стоял в очереди.
func TestSwarmToolchainAppearedInQueue(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := chtNewStand(t, chtSteps(chtCalls(chtCall("s1", "start_swarm", stlCall)), chtText("жду")))
	e, g, store, _ := stlNew(t, st, stlMaven, true, nil)
	release := make(chan struct{})
	g.set(swmGate(release, swmReady))
	id := e.create()
	// Очередь занимает прогон, предложенный кнопкой в проекте с набором в конфиге.
	store.set(&config.ToolchainConfig{Name: "go"})
	busy := swmPropose(e, id, "занимает очередь")
	e.must(e.svc.ConfirmSwarm(ctx, id, busy.ID))
	swmWaitRun(e, id, busy.ID, history.RunRunning)
	store.set(nil)
	r := stlCardRun(e, id, 1)
	e.must(e.svc.ConfirmSwarm(ctx, id, r.ID))
	store.set(&config.ToolchainConfig{Name: "go"})
	close(release)
	got := stlSettle(e, id, r.ID, "набор стёрт", func(r history.Run) bool { return r.State == history.RunProposed && len(r.Toolchain) == 0 })
	if !strings.Contains(got.Error, "go") || !got.QueuedAt.IsZero() {
		t.Errorf("прогон: %+v", got)
	}
	time.Sleep(100 * time.Millisecond)
	if len(g.tried()) != 0 || len(g.calls()) != 1 {
		t.Errorf("пробы %d, прогоны %d", len(g.tried()), len(g.calls()))
	}
}

// Запись набора в настоящий .fibe/profiles.yaml через config.Save: чужие ключи и комментарии
// сохраняются, срок — только если был в предложении; следующая загрузка конфига видит набор.
func TestSwarmToolchainSavedToFile(t *testing.T) {
	t.Parallel()
	st := chtNewStand(t, chtSteps(chtCalls(chtCall("s1", "start_swarm", stlCall)), chtText("жду")))
	g := &swmEngine{}
	var e *chtEnv
	save := func(repo string, tc config.ToolchainConfig, gateMin int) error {
		base, err := config.ReadFile(config.RepoPath(repo))
		if err != nil {
			return err
		}
		value := map[string]any{"name": tc.Name, "check": tc.Check, "tests": tc.Tests}
		edits := []config.Edit{{Key: []string{"toolchain"}, Value: value}}
		if gateMin > 0 {
			edits = append(edits, config.Edit{Key: []string{"gate_timeout_min"}, Value: gateMin})
		}
		_, err = config.Save("", repo, true, base.Version, edits)
		return err
	}
	e = chtNew(t, st, func(o *chat.Options) { o.Swarm, o.SaveToolchain = g, save })
	e.load = func(repo string) (*config.Config, error) {
		cfg, err := e.config(repo)
		file, lerr := config.Load("", repo)
		if lerr != nil {
			return cfg, lerr
		}
		cfg.Toolchain, cfg.GateTimeoutMin = file.Toolchain, file.GateTimeoutMin
		return cfg, err
	}
	e.restart()
	stlGit(e, stlMaven)
	const before = "# настройки проекта\ngate_cmd: make ci # общая проверка\n"
	if err := os.MkdirAll(e.path(".fibe"), 0o755); err != nil {
		t.Fatal(err)
	}
	e.write(".fibe/profiles.yaml", before)
	id := e.create()
	r := stlCardRun(e, id, 1)
	e.must(e.svc.ConfirmSwarm(context.Background(), id, r.ID))
	stlSettle(e, id, r.ID, "прогон идёт", func(r history.Run) bool { return r.State == history.RunRunning })
	data := e.read(".fibe/profiles.yaml")
	chtContains(t, "файл конфига", data, "# настройки проекта", "gate_cmd: make ci # общая проверка", "toolchain:", "check: make check", "src/test/**")
	if strings.Contains(data, "gate_timeout_min") {
		t.Errorf("срок записан без предложения:\n%s", data)
	}
	cfg, err := config.Load("", e.root)
	if err != nil || cfg.Toolchain == nil || cfg.Toolchain.Check != "make check" || cfg.Toolchain.Name != config.ToolchainCustom {
		t.Fatalf("загрузка: %+v %v", cfg, err)
	}
	if calls := g.calls(); len(calls) != 1 || calls[0].Config == nil || calls[0].Config.Toolchain == nil || calls[0].Config.Toolchain.Check != "make check" {
		t.Errorf("прогон не увидел записанный набор: %+v", calls)
	}
}
