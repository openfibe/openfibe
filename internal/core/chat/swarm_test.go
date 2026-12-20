package chat_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/chat"
	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/config"
)

// add-gui 3.2: предложение прогона роя из диалога (design §8.1).

// swmGit делает рабочую копию репозиторием Go с одним коммитом.
func swmGit(e *chtEnv) func(args ...string) string {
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
	e.write("go.mod", "module x\n")
	e.write("a.go", "package x\n")
	git("init", "-q")
	git("add", "-A")
	git("commit", "-qm", "init")
	return git
}

func swmRuns(e *chtEnv, id string) []history.Run {
	e.t.Helper()
	return e.open(id).Swarm.Runs
}

func swmTools(r chtRequest) []string {
	var names []string
	for _, x := range r.Tools {
		names = append(names, x.Name)
	}
	return names
}

const swmCall = `{"task":"добавь лимитер","reason":"много кода"}`

// При предложении нового набора прогон ждёт
// карточки, ход стоит; подтверждение ставит его в очередь и продолжает ход.
func TestChatSwarmConfirmed(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := chtNewStand(t, chtSteps(
		chtCalls(chtCall("s1", "start_swarm", stlCall), chtCall("w1", "write_file", `{"path":"b","content":"2"}`)),
		chtText("жду итога")))
	e, _, _, git := stlNew(t, st, stlMaven, false, nil)
	head := git("rev-parse", "HEAD")
	e.write("a.go", "package x // правка\n")
	e.write("new file.txt", "n")
	id := e.create()
	e.send(id, "сделай лимитер")
	p := e.card(id, 1)
	var c chat.SwarmCard
	if err := json.Unmarshal(p.Payload, &c); err != nil || p.Kind != history.PendingSwarm || c.ToolUseID != "s1" || c.Run == 0 {
		t.Fatalf("карточка: %s %v", p.Payload, err)
	}
	if !slices.Contains(swmTools(st.all()[0]), "start_swarm") {
		t.Errorf("инструмент не объявлен в Build: %v", swmTools(st.all()[0]))
	}
	time.Sleep(100 * time.Millisecond)
	state := e.open(id)
	runs := state.Swarm.Runs
	if len(runs) != 1 || runs[0].ID != c.Run || runs[0].Card != p.ID || runs[0].State != history.RunProposed ||
		runs[0].Task != "добавь лимитер" || runs[0].Reason != "много кода" || runs[0].Slider != config.ModeBalanced ||
		runs[0].Base != head || !slices.Equal(runs[0].Dirty, []string{"a.go", "new file.txt"}) {
		t.Fatalf("прогон: %+v", runs)
	}
	if state.Turns[0].State != history.TurnRunning || len(st.all()) != 1 || state.Swarm.Unavailable == "" {
		t.Fatalf("ход до решения: %+v, запросов %d", state, len(st.all()))
	}
	if _, err := os.Stat(e.path("b")); err == nil {
		t.Error("вызов после start_swarm исполнен до решения")
	}
	e.wait(id, 1, "событие прогона", func(ev chat.Event) bool {
		return ev.Kind == chat.EventRun && ev.Run.ID == c.Run && ev.Run.Card == p.ID
	})

	if err := e.svc.EditSwarm(ctx, id, c.Run, "добавь лимитер и тесты", "power"); err == nil {
		t.Error("неизвестное положение принято")
	}
	if err := e.svc.EditSwarm(ctx, id, c.Run, " ", "cheap"); err == nil {
		t.Error("пустая задача принята")
	}
	e.must(e.svc.EditSwarm(ctx, id, c.Run, "добавь лимитер и тесты", config.ModeQuality))
	// Модель сломалась: продолжить ход нечем, подтверждение ничего не меняет.
	e.must(e.svc.SetModel(ctx, id, "paid"))
	if err := e.svc.ConfirmSwarm(ctx, id, c.Run); err == nil {
		t.Fatal("подтверждено без модели для хода")
	}
	if run := swmRuns(e, id)[0]; run.State != history.RunProposed || len(e.open(id).Pending) != 1 {
		t.Fatalf("после отказа подтверждения: %+v", run)
	}
	e.must(e.svc.SetModel(ctx, id, "local"))
	if err := e.svc.Answer(ctx, id, p.ID, []chat.Answer{{Text: "да"}}); !errors.Is(err, history.ErrNotFound) {
		t.Errorf("ответ на карточку роя как на вопрос: %v", err)
	}

	e.must(e.svc.ConfirmSwarm(ctx, id, c.Run))
	if got := e.ended(id, 1); got.State != history.TurnDone || e.read("b") != "2" {
		t.Fatalf("ход после подтверждения: %+v", got)
	}
	chtContains(t, "результат инструмента", st.all()[1].last(), "s1", "confirmed swarm run", "quality", head[:12])
	run := swmRuns(e, id)[0]
	if !swmGone(run.State) || run.QueuedAt.IsZero() || run.Task != "добавь лимитер и тесты" || run.Slider != config.ModeQuality {
		t.Errorf("подтверждённый прогон: %+v", run)
	}
	if err := e.svc.ConfirmSwarm(ctx, id, c.Run); err == nil {
		t.Error("прогон подтверждён дважды")
	}
	if err := e.svc.EditSwarm(ctx, id, c.Run, "иначе", config.ModeCheap); err == nil {
		t.Error("подтверждённый прогон изменён")
	}
	if len(e.open(id).Pending) != 0 {
		t.Error("карточка не закрыта")
	}
}

// Сценарий «Отказ от прогона»: оркестратор получает отказ с пояснением и продолжает.
func TestChatSwarmRejected(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := chtNewStand(t, chtSteps(chtCalls(chtCall("s1", "start_swarm", stlCall)), chtCalls(chtCall("w1", "write_file", `{"path":"own.txt","content":"сам"}`)), chtText("сделаю сам")))
	e, _, _, _ := stlNew(t, st, stlMaven, false, nil)
	id := e.create()
	e.send(id, "сделай лимитер")
	p := e.card(id, 1)
	var c chat.SwarmCard
	e.must(json.Unmarshal(p.Payload, &c))
	e.must(e.svc.RejectSwarm(ctx, id, c.Run, " мелочь, сделай сам "))
	if got := e.ended(id, 1); got.State != history.TurnDone {
		t.Fatalf("ход после отказа: %+v", got)
	}
	chtContains(t, "отказ", st.all()[1].last(), "s1", "declined the swarm run: мелочь, сделай сам", `"is_error":true`)
	if e.read("own.txt") != "сам" {
		t.Error("после отказа оркестратор не смог сделать сам")
	}
	if run := swmRuns(e, id)[0]; run.State != history.RunRejected || run.Error != "мелочь, сделай сам" {
		t.Errorf("отклонённый прогон: %+v", run)
	}
	if err := e.svc.ConfirmSwarm(ctx, id, c.Run); err == nil {
		t.Error("отклонённый прогон подтверждён")
	}
}

// Сценарий «Режим Plan»: инструмента нет, вызов отклоняется с причиной.
func TestChatSwarmPlanMode(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := chtNewStand(t, chtSteps(chtCalls(chtCall("s1", "start_swarm", swmCall)), chtText("понял")))
	e, _ := swmNew(t, st, false)
	swmGit(e)
	id := e.create()
	e.must(e.svc.SetMode(ctx, id, chat.ModePlan))
	e.send(id, "сделай лимитер")
	if got := e.ended(id, 1); got.State != history.TurnDone {
		t.Fatalf("ход: %+v", got)
	}
	if slices.Contains(swmTools(st.all()[0]), "start_swarm") {
		t.Error("start_swarm объявлен в Plan")
	}
	chtContains(t, "отказ", st.all()[1].last(), "not available in Plan mode", `"is_error":true`)
	if runs := swmRuns(e, id); len(runs) != 0 {
		t.Errorf("прогон записан в Plan: %+v", runs)
	}
}

// Сценарий «Проект без набора инструментов» (swarm-any-language): рой недоступен
// ни кнопкой, ни инструментом, причина называет ключ toolchain.
func TestChatSwarmNoGoMod(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := chtNewStand(t, chtSteps(chtCalls(chtCall("s1", "start_swarm", swmCall)), chtText("понял")))
	e, _ := swmNew(t, st, false)
	git := swmGit(e)
	git("rm", "-q", "--cached", "go.mod") // файл есть, но git его не знает
	git("commit", "-qm", "без go.mod")
	id := e.create()
	if why := e.open(id).Swarm.Unavailable; !strings.Contains(why, "no toolchain") || !strings.Contains(why, "toolchain key") {
		t.Errorf("причина: %q", why)
	}
	if _, err := e.svc.ProposeSwarm(ctx, id, "задача"); err == nil || !strings.Contains(err.Error(), "go.mod") {
		t.Errorf("кнопка: %v", err)
	}
	e.send(id, "сделай лимитер")
	e.ended(id, 1)
	if slices.Contains(swmTools(st.all()[0]), "start_swarm") {
		t.Error("start_swarm объявлен без go.mod")
	}
	chtContains(t, "отказ", st.all()[1].last(), "no toolchain", `"is_error":true`)
	if runs := swmRuns(e, id); len(runs) != 0 {
		t.Errorf("прогон записан: %+v", runs)
	}
}

// project-toolchain «Рой в проекте на Node»: в проекте с одним package.json
// рой доступен.
func TestChatSwarmNodeProject(t *testing.T) {
	t.Parallel()
	st := chtNewStand(t, chtSteps())
	e, _ := swmNew(t, st, false)
	git := swmGit(e)
	git("rm", "-q", "--cached", "go.mod")
	if err := os.WriteFile(filepath.Join(e.root, "package.json"), []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", "package.json")
	git("commit", "-qm", "node")
	id := e.create()
	if why := e.open(id).Swarm.Unavailable; why != "" {
		t.Errorf("причина: %q", why)
	}
}

// Сценарии «Кнопка роя» и «HEAD сдвинулся»: прогон без хода модели; при новом
// HEAD подтверждение не проходит, база обновлена, прогон ждёт снова.
func TestChatSwarmButtonAndBaseMoved(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := chtNewStand(t, chtSteps())
	e, _ := swmNew(t, st, false)
	git := swmGit(e)
	id := e.create()
	e.must(e.svc.SetSlider(ctx, id, config.ModeCheap))
	if _, err := e.svc.ProposeSwarm(ctx, id, "  "); err == nil {
		t.Error("пустая задача принята")
	}
	run, err := e.svc.ProposeSwarm(ctx, id, "почини тест")
	if err != nil || run.Card != 0 || run.Slider != config.ModeCheap || run.State != history.RunProposed || run.Base != git("rev-parse", "HEAD") {
		t.Fatalf("кнопка: %+v %v", run, err)
	}
	e.wait(id, 1, "событие кнопки", func(ev chat.Event) bool { return ev.Kind == chat.EventRun && ev.Run.ID == run.ID })
	e.write("a.go", "package x // ещё\n")
	git("commit", "-qam", "дальше")
	head := git("rev-parse", "HEAD")
	e.write("c.go", "package x\n")
	git("mv", "a.go", "b.go") // у переименования git называет и прежнее имя
	if err := e.svc.ConfirmSwarm(ctx, id, run.ID); !errors.Is(err, chat.ErrBaseMoved) {
		t.Fatalf("HEAD сдвинулся: %v", err)
	}
	got := swmRuns(e, id)[0]
	if got.State != history.RunProposed || got.Base != head || !slices.Equal(got.Dirty, []string{"b.go", "c.go"}) {
		t.Fatalf("после сдвига: %+v", got)
	}
	e.must(e.svc.ConfirmSwarm(ctx, id, run.ID))
	if got := swmRuns(e, id)[0]; !swmGone(got.State) {
		t.Errorf("второе подтверждение: %+v", got)
	}
	run2, err := e.svc.ProposeSwarm(ctx, id, "второй")
	e.must(err)
	e.must(e.svc.RejectSwarm(ctx, id, run2.ID, ""))
	if len(st.all()) != 0 || len(e.open(id).Turns) != 0 {
		t.Errorf("кнопка запустила модель: запросов %d", len(st.all()))
	}
	if err := e.svc.ConfirmSwarm(ctx, id, 999); !errors.Is(err, history.ErrNotFound) {
		t.Errorf("нет прогона: %v", err)
	}
	other := e.create()
	if err := e.svc.ConfirmSwarm(ctx, other, run2.ID); !errors.Is(err, history.ErrNotFound) {
		t.Errorf("прогон чужого диалога: %v", err)
	}
	if runs := swmRuns(e, id); runs[1].State != history.RunRejected {
		t.Errorf("отказ кнопкой: %+v", runs)
	}
}

// Сценарий «Перезапуск при карточке роя»: карточка и ход ждут решения.
func TestChatSwarmCardSurvivesRestart(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := chtNewStand(t, chtSteps(chtCalls(chtCall("s1", "start_swarm", stlCall)), chtText("жду")))
	e, _, _, _ := stlNew(t, st, stlMaven, false, nil)
	id := e.create()
	e.send(id, "сделай лимитер")
	e.card(id, 1)
	e.restart()
	state := e.open(id)
	if len(state.Pending) != 1 || state.Turns[0].State != history.TurnRunning || len(state.Swarm.Runs) != 1 {
		t.Fatalf("после запуска: %+v", state)
	}
	e.must(e.svc.ConfirmSwarm(ctx, id, state.Swarm.Runs[0].ID))
	if got := e.ended(id, 1); got.State != history.TurnDone {
		t.Errorf("ход: %+v", got)
	}
}

// Сценарий «Переключатель роя»: положения, потолки, оркестратор режима и
// положение нового диалога.
func TestChatSwarmSlider(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, _ := swmNew(t, chtNewStand(t, chtSteps()), false)
	id := e.create()
	if s := e.open(id).Swarm; s.Slider != config.ModeBalanced || s.Ceilings[config.ModeCheap] != 1 ||
		s.Ceilings[config.ModeBalanced] != 5 || s.Ceilings[config.ModeQuality] != 8 {
		t.Errorf("умолчания: %+v", s)
	}
	if err := e.svc.SetSlider(ctx, id, "power"); err == nil {
		t.Error("неизвестное положение принято")
	}
	e.cfgErr = errors.New("сломан")
	if err := e.svc.SetSlider(ctx, id, config.ModeCheap); err == nil {
		t.Error("положение записано при сломанном конфиге")
	}
	e.cfgErr = nil
	if x := e.open(id).Session; x.Slider != config.ModeBalanced {
		t.Errorf("положение после сбоя: %q", x.Slider)
	}

	six := 6
	e.load = func(repo string) (*config.Config, error) {
		cfg, err := e.config(repo)
		cfg.Modes = config.Modes{Balanced: &config.ModeSettings{MaxPaidCalls: &six}, Quality: &config.ModeSettings{Orchestrator: "other"}}
		return cfg, err
	}
	e.restart()
	if s := e.open(id).Swarm; s.Ceilings[config.ModeBalanced] != 6 {
		t.Errorf("потолок из конфига: %+v", s.Ceilings)
	}
	e.must(e.svc.SetSlider(ctx, id, config.ModeQuality))
	if x := e.open(id).Session; x.Slider != config.ModeQuality || x.Model != "other" {
		t.Errorf("качество: %+v", x)
	}
	e.wait(id, 1, "окно новой модели", func(ev chat.Event) bool { return ev.Kind == chat.EventContext })
	// Новый диалог — с положением последнего изменённого и его оркестратором.
	if x, err := e.svc.Create(ctx, e.root); err != nil || x.Slider != config.ModeQuality || x.Model != "other" {
		t.Errorf("новый диалог: %+v %v", x, err)
	}
	e.must(e.svc.SetSlider(ctx, id, config.ModeCheap))
	if x := e.open(id).Session; x.Slider != config.ModeCheap || x.Model != "other" {
		t.Errorf("без оркестратора модель остаётся: %+v", x)
	}
	// Диалог прежней версии: положение не записано.
	old, err := e.store.CreateSession(ctx, history.Session{Repo: e.root, Model: "local", Mode: chat.ModeBuild})
	e.must(err)
	if s := e.open(old.ID).Swarm; s.Slider != config.ModeBalanced {
		t.Errorf("положение прежнего диалога: %q", s.Slider)
	}
}
