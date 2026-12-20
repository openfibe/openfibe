package history_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/chat/history"
)

// taskAPIPolicy собирает политику; пустой policy — nil, как у вызывающего кода.
func taskAPIPolicy(profile string, paths []string, policy string) history.TaskPolicy {
	var raw json.RawMessage
	if policy != "" {
		raw = json.RawMessage(policy)
	}
	return history.TaskPolicy{Profile: profile, Paths: paths, Policy: raw}
}

func taskAPICreate(t *testing.T, s *history.Store, sessionID, title string, p history.TaskPolicy) history.Task {
	t.Helper()
	out, err := s.CreateTask(context.Background(), sessionID, title, p)
	if err != nil {
		t.Fatalf("CreateTask(%s, %q): %v", sessionID, title, err)
	}
	return out
}

func taskAPIRevise(t *testing.T, s *history.Store, sessionID string, taskID int64, p history.TaskPolicy) history.Task {
	t.Helper()
	out, err := s.ReviseTask(context.Background(), sessionID, taskID, p)
	if err != nil {
		t.Fatalf("ReviseTask(%s, %d): %v", sessionID, taskID, err)
	}
	return out
}

func taskAPIStartStage(t *testing.T, s *history.Store, a history.StageAttempt) history.StageAttempt {
	t.Helper()
	out, err := s.StartStageAttempt(context.Background(), a)
	if err != nil {
		t.Fatalf("StartStageAttempt(%s, %d, %q): %v", a.SessionID, a.TaskID, a.StageID, err)
	}
	return out
}

func taskAPIMustTasks(t *testing.T, s *history.Store, sessionID string) []history.Task {
	t.Helper()
	tasks, err := s.Tasks(context.Background(), sessionID)
	if err != nil {
		t.Fatalf("Tasks(%s): %v", sessionID, err)
	}
	return tasks
}

func taskAPIMustPolicies(t *testing.T, s *history.Store, sessionID string, taskID int64) []history.TaskPolicy {
	t.Helper()
	policies, err := s.TaskPolicies(context.Background(), sessionID, taskID)
	if err != nil {
		t.Fatalf("TaskPolicies(%s, %d): %v", sessionID, taskID, err)
	}
	return policies
}

func taskAPIMustAttempts(t *testing.T, s *history.Store, sessionID string, taskID int64) []history.StageAttempt {
	t.Helper()
	attempts, err := s.StageAttempts(context.Background(), sessionID, taskID)
	if err != nil {
		t.Fatalf("StageAttempts(%s, %d): %v", sessionID, taskID, err)
	}
	return attempts
}

// Жизненный цикл задач: создание, выбор, отключение, версии и закрытие.
func TestTaskStoreLifecycleAndIsolation(t *testing.T) {
	ctx := context.Background()
	s := hstStore(t)
	a := hstSession(t, s, history.Session{})
	b := hstSession(t, s, history.Session{})

	// Несуществующий диалог: все чтения и мутации — ErrNotFound.
	if _, err := s.Tasks(ctx, "missing"); !errors.Is(err, history.ErrNotFound) {
		t.Errorf("Tasks(missing): %v", err)
	}
	if _, _, err := s.ActiveTask(ctx, "missing"); !errors.Is(err, history.ErrNotFound) {
		t.Errorf("ActiveTask(missing): %v", err)
	}
	if _, err := s.CreateTask(ctx, "missing", "x", taskAPIPolicy("local", nil, `{}`)); !errors.Is(err, history.ErrNotFound) {
		t.Errorf("CreateTask(missing): %v", err)
	}
	if err := s.SelectTask(ctx, "missing", 0); !errors.Is(err, history.ErrNotFound) {
		t.Errorf("SelectTask(missing): %v", err)
	}
	if err := s.CloseTask(ctx, "missing", 1, "done"); !errors.Is(err, history.ErrNotFound) {
		t.Errorf("CloseTask(missing): %v", err)
	}
	if _, err := s.ReviseTask(ctx, "missing", 1, taskAPIPolicy("local", nil, `{}`)); !errors.Is(err, history.ErrNotFound) {
		t.Errorf("ReviseTask(missing): %v", err)
	}
	if _, err := s.TaskPolicies(ctx, "missing", 1); !errors.Is(err, history.ErrNotFound) {
		t.Errorf("TaskPolicies(missing): %v", err)
	}

	// Старый диалог без задач.
	if tasks := taskAPIMustTasks(t, s, a.ID); len(tasks) != 0 {
		t.Errorf("Tasks без задач: %+v", tasks)
	}
	if _, ok, err := s.ActiveTask(ctx, a.ID); err != nil || ok {
		t.Errorf("ActiveTask без задач: %v, %v", ok, err)
	}

	old := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	first, err := s.CreateTask(ctx, a.ID, "первая", history.TaskPolicy{
		Version:   99,
		Profile:   "local",
		Paths:     []string{"docs/a.md", "src/x.go"},
		Policy:    json.RawMessage(`{"stages":[{"id":"test","command":["go","test","./..."]}]}`),
		CreatedAt: old,
	})
	if err != nil {
		t.Fatal(err)
	}
	if first.ID <= 0 || first.SessionID != a.ID || first.Title != "первая" || !first.Active ||
		first.CreatedAt.IsZero() || first.CreatedAt.Equal(old) || !first.ClosedAt.IsZero() || first.FinalStatus != "" {
		t.Errorf("первая задача: %+v", first)
	}
	if first.Policy.Version != 1 || first.Policy.Profile != "local" ||
		!slices.Equal(first.Policy.Paths, []string{"docs/a.md", "src/x.go"}) ||
		string(first.Policy.Policy) != `{"stages":[{"id":"test","command":["go","test","./..."]}]}` ||
		first.Policy.CreatedAt.IsZero() || first.Policy.CreatedAt.Equal(old) {
		t.Errorf("политика первой задачи: %+v", first.Policy)
	}

	second := taskAPICreate(t, s, a.ID, "вторая", taskAPIPolicy("remote", []string{"src/y.go"}, `{"stages":[]}`))
	if second.ID <= first.ID || !second.Active {
		t.Errorf("вторая задача: %+v, первая %+v", second, first)
	}
	tasks := taskAPIMustTasks(t, s, a.ID)
	if len(tasks) != 2 || tasks[0].ID != first.ID || tasks[1].ID != second.ID ||
		tasks[0].Active || tasks[1].Active != true || !tasks[0].ClosedAt.IsZero() {
		t.Errorf("задачи после создания второй: %+v", tasks)
	}
	if active, ok, err := s.ActiveTask(ctx, a.ID); !ok || err != nil || active.ID != second.ID {
		t.Errorf("активная: %+v, %v, %v", active, ok, err)
	}

	if err := s.SelectTask(ctx, a.ID, first.ID); err != nil {
		t.Fatal(err)
	}
	if active, ok, err := s.ActiveTask(ctx, a.ID); !ok || err != nil || active.ID != first.ID {
		t.Errorf("после выбора первой: %+v, %v, %v", active, ok, err)
	}
	// Отключение выбора не закрывает ни одну задачу.
	if err := s.SelectTask(ctx, a.ID, 0); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := s.ActiveTask(ctx, a.ID); err != nil || ok {
		t.Errorf("после снятия выбора: %v, %v", ok, err)
	}
	if tasks := taskAPIMustTasks(t, s, a.ID); tasks[0].Active || tasks[1].Active || !tasks[0].ClosedAt.IsZero() || !tasks[1].ClosedAt.IsZero() {
		t.Errorf("снятие выбора закрыло задачу: %+v", tasks)
	}
	if err := s.SelectTask(ctx, a.ID, second.ID); err != nil {
		t.Fatal(err)
	}

	// Правка неактивной задачи не делает её активной и не трогает соседку.
	revised := taskAPIRevise(t, s, a.ID, first.ID, taskAPIPolicy("local-v2", []string{"docs/b.md"}, `{"stages":[{"id":"lint"}]}`))
	if revised.ID != first.ID || revised.Title != "первая" || revised.Active ||
		!revised.CreatedAt.Equal(first.CreatedAt) || revised.Policy.Version != 2 || revised.Policy.Profile != "local-v2" ||
		!slices.Equal(revised.Policy.Paths, []string{"docs/b.md"}) {
		t.Errorf("правленая первая: %+v", revised)
	}
	if active, ok, err := s.ActiveTask(ctx, a.ID); !ok || err != nil || active.ID != second.ID {
		t.Errorf("правка сменила активную: %+v, %v, %v", active, ok, err)
	}
	tasks = taskAPIMustTasks(t, s, a.ID)
	if tasks[0].Policy.Version != 2 || tasks[1].Policy.Version != 1 || tasks[1].Policy.Profile != "remote" {
		t.Errorf("последние политики: %+v", tasks)
	}
	policies := taskAPIMustPolicies(t, s, a.ID, first.ID)
	if len(policies) != 2 || policies[0].Version != 1 || policies[0].Profile != "local" ||
		policies[1].Version != 2 || policies[1].Profile != "local-v2" || !slices.Equal(policies[0].Paths, []string{"docs/a.md", "src/x.go"}) {
		t.Errorf("история первой: %+v", policies)
	}
	if policies := taskAPIMustPolicies(t, s, a.ID, second.ID); len(policies) != 1 || policies[0].Version != 1 {
		t.Errorf("история второй после правки первой: %+v", policies)
	}

	// Чужой диалог не меняется операциями над первым.
	bTask := taskAPICreate(t, s, b.ID, "чужая", taskAPIPolicy("local", nil, `{}`))

	// Закрытие неактивной задачи сохраняет активную; закрытие активной не выбирает другую.
	if err := s.CloseTask(ctx, a.ID, first.ID, "done"); err != nil {
		t.Fatal(err)
	}
	if active, ok, err := s.ActiveTask(ctx, a.ID); !ok || err != nil || active.ID != second.ID {
		t.Errorf("закрытие неактивной: %+v, %v, %v", active, ok, err)
	}
	if err := s.CloseTask(ctx, a.ID, second.ID, "cancelled"); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := s.ActiveTask(ctx, a.ID); err != nil || ok {
		t.Errorf("закрытие активной выбрало другую: %v, %v", ok, err)
	}
	tasks = taskAPIMustTasks(t, s, a.ID)
	if len(tasks) != 2 || tasks[0].ClosedAt.IsZero() || tasks[0].FinalStatus != "done" ||
		tasks[1].ClosedAt.IsZero() || tasks[1].FinalStatus != "cancelled" || tasks[0].Active || tasks[1].Active {
		t.Errorf("закрытые задачи: %+v", tasks)
	}

	// Закрытая задача не выбирается, не правится и не закрывается повторно.
	if err := s.SelectTask(ctx, a.ID, first.ID); err == nil {
		t.Error("выбор закрытой задачи принят")
	}
	if _, err := s.ReviseTask(ctx, a.ID, first.ID, taskAPIPolicy("local", nil, `{}`)); err == nil {
		t.Error("правка закрытой задачи принята")
	}
	if err := s.CloseTask(ctx, a.ID, first.ID, "again"); err == nil {
		t.Error("повторное закрытие принято")
	}
	if policies := taskAPIMustPolicies(t, s, a.ID, first.ID); len(policies) != 2 {
		t.Errorf("закрытая задача получила версию: %+v", policies)
	}
	if tasks := taskAPIMustTasks(t, s, a.ID); tasks[0].FinalStatus != "done" {
		t.Errorf("повторное закрытие изменило статус: %+v", tasks)
	}

	// Чужой идентификатор в этом диалоге и отсутствующий — ErrNotFound.
	for _, check := range []struct {
		name string
		err  error
	}{
		{"SelectTask", s.SelectTask(ctx, a.ID, bTask.ID)},
		{"CloseTask", s.CloseTask(ctx, a.ID, bTask.ID, "done")},
		{"SelectTask absent", s.SelectTask(ctx, a.ID, 999999)},
		{"CloseTask absent", s.CloseTask(ctx, a.ID, 999999, "done")},
	} {
		if !errors.Is(check.err, history.ErrNotFound) {
			t.Errorf("%s: %v, нужно ErrNotFound", check.name, check.err)
		}
	}
	if _, err := s.ReviseTask(ctx, a.ID, bTask.ID, taskAPIPolicy("local", nil, `{}`)); !errors.Is(err, history.ErrNotFound) {
		t.Errorf("ReviseTask чужой: %v", err)
	}
	if _, err := s.TaskPolicies(ctx, a.ID, bTask.ID); !errors.Is(err, history.ErrNotFound) {
		t.Errorf("TaskPolicies чужой: %v", err)
	}
	if _, err := s.ReviseTask(ctx, a.ID, 999999, taskAPIPolicy("local", nil, `{}`)); !errors.Is(err, history.ErrNotFound) {
		t.Errorf("ReviseTask absent: %v", err)
	}
	if _, err := s.TaskPolicies(ctx, a.ID, 999999); !errors.Is(err, history.ErrNotFound) {
		t.Errorf("TaskPolicies absent: %v", err)
	}
	if active, ok, err := s.ActiveTask(ctx, b.ID); !ok || err != nil || active.ID != bTask.ID {
		t.Errorf("чужая задача после операций: %+v, %v, %v", active, ok, err)
	}
}

// Проверка входных данных и откат зависимых изменений.
func TestTaskStoreValidationAndRollback(t *testing.T) {
	ctx := context.Background()
	s := hstStore(t)
	a := hstSession(t, s, history.Session{})
	b := hstSession(t, s, history.Session{})
	old := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)

	for _, title := range []string{"", "   ", "\t\n "} {
		if _, err := s.CreateTask(ctx, a.ID, title, taskAPIPolicy("local", nil, `{}`)); err == nil {
			t.Errorf("пустое название %q принято", title)
		}
	}
	if _, err := s.CreateTask(ctx, a.ID, "битая", history.TaskPolicy{Profile: "local", Policy: json.RawMessage(`{"stages":`)}); err == nil {
		t.Error("битый JSON политики принят")
	}
	if tasks := taskAPIMustTasks(t, s, a.ID); len(tasks) != 0 {
		t.Errorf("отказы создали задачи: %+v", tasks)
	}

	// Nil JSON — {}, пустой профиль — отключённая политика, версия и время от хранилища.
	first, err := s.CreateTask(ctx, a.ID, "первая", history.TaskPolicy{
		Version: 42, Profile: "", Policy: nil, CreatedAt: old,
	})
	if err != nil {
		t.Fatal(err)
	}
	if first.Policy.Version != 1 || string(first.Policy.Policy) != "{}" || first.Policy.Profile != "" ||
		len(first.Policy.Paths) != 0 || first.Policy.CreatedAt.IsZero() || first.Policy.CreatedAt.Equal(old) {
		t.Errorf("первая задача: %+v", first)
	}
	second := taskAPICreate(t, s, a.ID, "вторая", taskAPIPolicy("local", []string{"src/a.go"}, `{"stages":[{"id":"test"}]}`))

	// Отказ при создании не должен снимать активность с прежней задачи.
	if _, err := s.CreateTask(ctx, a.ID, "битая", history.TaskPolicy{Profile: "local", Policy: json.RawMessage(`{`)}); err == nil {
		t.Error("битый JSON при втором создании принят")
	}
	if _, err := s.CreateTask(ctx, a.ID, "  ", taskAPIPolicy("local", nil, `{}`)); err == nil {
		t.Error("пустое название при втором создании принято")
	}
	tasks := taskAPIMustTasks(t, s, a.ID)
	if len(tasks) != 2 {
		t.Fatalf("отказы изменили список: %+v", tasks)
	}
	if active, ok, err := s.ActiveTask(ctx, a.ID); !ok || err != nil || active.ID != second.ID {
		t.Errorf("отказ при создании снял активность: %+v, %v, %v", active, ok, err)
	}

	// Отказ при правке не добавляет версию.
	if _, err := s.ReviseTask(ctx, a.ID, second.ID, history.TaskPolicy{Profile: "local", Policy: json.RawMessage(`[]x`)}); err == nil {
		t.Error("битый JSON правки принят")
	}
	if policies := taskAPIMustPolicies(t, s, a.ID, second.ID); len(policies) != 1 || policies[0].Version != 1 {
		t.Errorf("отказ при правке изменил историю: %+v", policies)
	}
	revised := taskAPIRevise(t, s, a.ID, second.ID, history.TaskPolicy{
		Version: 99, Profile: "remote", Paths: []string{"src/b.go"},
		Policy: json.RawMessage(`{"v":2}`), CreatedAt: old,
	})
	if revised.Policy.Version != 2 || revised.Policy.CreatedAt.IsZero() || revised.Policy.CreatedAt.Equal(old) ||
		!slices.Equal(revised.Policy.Paths, []string{"src/b.go"}) {
		t.Errorf("правка: %+v", revised)
	}
	// Nil JSON при правке тоже становится {}.
	revised = taskAPIRevise(t, s, a.ID, second.ID, history.TaskPolicy{Profile: "remote", Policy: nil})
	if revised.Policy.Version != 3 || string(revised.Policy.Policy) != "{}" {
		t.Errorf("правка с nil JSON: %+v", revised)
	}

	// Отказ при выборе закрытой задачи не трогает активную.
	if err := s.CloseTask(ctx, a.ID, first.ID, "done"); err != nil {
		t.Fatal(err)
	}
	if err := s.SelectTask(ctx, a.ID, first.ID); err == nil {
		t.Error("выбор закрытой задачи принят")
	}
	if active, ok, err := s.ActiveTask(ctx, a.ID); !ok || err != nil || active.ID != second.ID {
		t.Errorf("отказ при выборе изменил активность: %+v, %v, %v", active, ok, err)
	}
	if err := s.CloseTask(ctx, a.ID, first.ID, "changed"); err == nil {
		t.Error("повторное закрытие принято")
	}
	if tasks := taskAPIMustTasks(t, s, a.ID); tasks[0].FinalStatus != "done" {
		t.Errorf("повторное закрытие изменило статус: %+v", tasks)
	}

	// Чужой диалог не имеет доступа к задачам первого.
	if _, err := s.ReviseTask(ctx, b.ID, second.ID, taskAPIPolicy("local", nil, `{}`)); !errors.Is(err, history.ErrNotFound) {
		t.Errorf("ReviseTask в чужом диалоге: %v", err)
	}
	if err := s.SelectTask(ctx, b.ID, second.ID); !errors.Is(err, history.ErrNotFound) {
		t.Errorf("SelectTask в чужом диалоге: %v", err)
	}
	if err := s.CloseTask(ctx, b.ID, second.ID, "done"); !errors.Is(err, history.ErrNotFound) {
		t.Errorf("CloseTask в чужом диалоге: %v", err)
	}
	if _, err := s.TaskPolicies(ctx, b.ID, second.ID); !errors.Is(err, history.ErrNotFound) {
		t.Errorf("TaskPolicies в чужом диалоге: %v", err)
	}
	if active, ok, err := s.ActiveTask(ctx, a.ID); !ok || err != nil || active.ID != second.ID {
		t.Errorf("чужие отказы изменили активность: %+v, %v, %v", active, ok, err)
	}
}

// Идущий ход, в том числе ждущий ответа, запрещает все четыре мутации задач.
func TestTaskStoreRunningTurnBlocksMutations(t *testing.T) {
	ctx := context.Background()
	s := hstStore(t)
	a := hstSession(t, s, history.Session{})
	b := hstSession(t, s, history.Session{})

	first := taskAPICreate(t, s, a.ID, "первая", taskAPIPolicy("local", nil, `{}`))
	second := taskAPICreate(t, s, a.ID, "вторая", taskAPIPolicy("local", nil, `{}`))
	turn := hstTurn(t, s, a.ID)
	if _, err := s.AddPending(ctx, history.Pending{SessionID: a.ID, Turn: turn, Kind: history.PendingQuestion, Payload: json.RawMessage(`{}`)}); err != nil {
		t.Fatal(err)
	}

	if _, err := s.CreateTask(ctx, a.ID, "третья", taskAPIPolicy("local", nil, `{}`)); !errors.Is(err, history.ErrTurnRunning) {
		t.Errorf("CreateTask во время хода с вопросом: %v", err)
	}
	if err := s.SelectTask(ctx, a.ID, first.ID); !errors.Is(err, history.ErrTurnRunning) {
		t.Errorf("SelectTask во время хода с вопросом: %v", err)
	}
	if err := s.CloseTask(ctx, a.ID, first.ID, "done"); !errors.Is(err, history.ErrTurnRunning) {
		t.Errorf("CloseTask во время хода с вопросом: %v", err)
	}
	if _, err := s.ReviseTask(ctx, a.ID, first.ID, taskAPIPolicy("local", nil, `{}`)); !errors.Is(err, history.ErrTurnRunning) {
		t.Errorf("ReviseTask во время хода с вопросом: %v", err)
	}
	tasks := taskAPIMustTasks(t, s, a.ID)
	if len(tasks) != 2 || tasks[0].ID != first.ID || tasks[1].ID != second.ID || tasks[0].Active || !tasks[1].Active || !tasks[0].ClosedAt.IsZero() ||
		len(taskAPIMustPolicies(t, s, a.ID, first.ID)) != 1 {
		t.Errorf("отказы во время хода изменили задачи: %+v", tasks)
	}
	// Идущий ход одного диалога не блокирует другой.
	if _, err := s.CreateTask(ctx, b.ID, "в другом", taskAPIPolicy("local", nil, `{}`)); err != nil {
		t.Errorf("CreateTask в другом диалоге: %v", err)
	}
	// Обычный идущий ход без карточки тоже блокирует.
	c := hstSession(t, s, history.Session{})
	hstTurn(t, s, c.ID)
	if _, err := s.CreateTask(ctx, c.ID, "нет", taskAPIPolicy("local", nil, `{}`)); !errors.Is(err, history.ErrTurnRunning) {
		t.Errorf("CreateTask во время обычного хода: %v", err)
	}

	hstFinish(t, s, a.ID, turn, history.TurnDone)
	if err := s.SelectTask(ctx, a.ID, first.ID); err != nil {
		t.Errorf("SelectTask после окончания хода: %v", err)
	}
	if active, ok, err := s.ActiveTask(ctx, a.ID); !ok || err != nil || active.ID != first.ID {
		t.Errorf("активная после окончания хода: %+v, %v, %v", active, ok, err)
	}
}

// Идущий этап запрещает мутации задач только в своём диалоге.
func TestTaskStoreRunningStageBlocksMutations(t *testing.T) {
	ctx := context.Background()
	s := hstStore(t)
	a := hstSession(t, s, history.Session{})
	b := hstSession(t, s, history.Session{})

	first := taskAPICreate(t, s, a.ID, "первая", taskAPIPolicy("local", nil, `{}`))
	second := taskAPICreate(t, s, a.ID, "вторая", taskAPIPolicy("local", nil, `{}`))
	attempt := taskAPIStartStage(t, s, history.StageAttempt{
		SessionID: a.ID, TaskID: second.ID, Version: 1, StageID: "test", Request: json.RawMessage(`{"input":1}`),
	})

	if _, err := s.CreateTask(ctx, a.ID, "третья", taskAPIPolicy("local", nil, `{}`)); err == nil {
		t.Error("CreateTask при идущем этапе принят")
	}
	if err := s.SelectTask(ctx, a.ID, first.ID); err == nil {
		t.Error("SelectTask при идущем этапе принят")
	}
	if err := s.CloseTask(ctx, a.ID, second.ID, "done"); err == nil {
		t.Error("CloseTask при идущем этапе принят")
	}
	if _, err := s.ReviseTask(ctx, a.ID, second.ID, taskAPIPolicy("local", nil, `{}`)); err == nil {
		t.Error("ReviseTask при идущем этапе принят")
	}
	tasks := taskAPIMustTasks(t, s, a.ID)
	if len(tasks) != 2 || !tasks[1].Active || !tasks[1].ClosedAt.IsZero() ||
		len(taskAPIMustPolicies(t, s, a.ID, second.ID)) != 1 {
		t.Errorf("отказы при идущем этапе изменили задачи: %+v", tasks)
	}
	if _, err := s.CreateTask(ctx, b.ID, "в другом", taskAPIPolicy("local", nil, `{}`)); err != nil {
		t.Errorf("CreateTask в диалоге без этапа: %v", err)
	}

	if err := s.FinishStageAttempt(ctx, a.ID, attempt.ID, "passed", json.RawMessage(`{"ok":true}`)); err != nil {
		t.Fatal(err)
	}
	if err := s.SelectTask(ctx, a.ID, first.ID); err != nil {
		t.Errorf("SelectTask после окончания этапа: %v", err)
	}
	if _, err := s.CreateTask(ctx, a.ID, "третья", taskAPIPolicy("local", nil, `{}`)); err != nil {
		t.Errorf("CreateTask после окончания этапа: %v", err)
	}
}

// Привязка хода к задаче и версии не меняется при поздних правках.
func TestTaskStoreTurnBindingsAreImmutable(t *testing.T) {
	ctx := context.Background()
	s := hstStore(t)
	a := hstSession(t, s, history.Session{})
	b := hstSession(t, s, history.Session{})

	unbound := hstTurn(t, s, a.ID)
	if ref, ok, err := s.TurnTask(ctx, a.ID, unbound); err != nil || ok || ref != (history.TaskRef{}) {
		t.Errorf("ход без задачи: %+v, %v, %v", ref, ok, err)
	}
	hstFinish(t, s, a.ID, unbound, history.TurnDone)

	// Даже отключённая политика активной задачи связывается с ходом.
	disabled := taskAPICreate(t, s, a.ID, "отключённая", taskAPIPolicy("", nil, ""))
	turn1 := hstTurn(t, s, a.ID)
	// Сообщение делает ход копируемым при ответвлении ниже.
	hstSay(t, s, a.ID, turn1, "user", `"привет"`)
	if ref, ok, err := s.TurnTask(ctx, a.ID, turn1); !ok || err != nil || ref != (history.TaskRef{TaskID: disabled.ID, Version: 1}) {
		t.Errorf("привязка отключённой задачи: %+v, %v, %v", ref, ok, err)
	}
	hstFinish(t, s, a.ID, turn1, history.TurnDone)
	taskAPIRevise(t, s, a.ID, disabled.ID, taskAPIPolicy("local", nil, `{}`))
	turn2 := hstTurn(t, s, a.ID)
	if ref, ok, err := s.TurnTask(ctx, a.ID, turn2); !ok || err != nil || ref != (history.TaskRef{TaskID: disabled.ID, Version: 2}) {
		t.Errorf("привязка новой версии: %+v, %v, %v", ref, ok, err)
	}
	hstFinish(t, s, a.ID, turn2, history.TurnDone)
	if ref, ok, err := s.TurnTask(ctx, a.ID, turn1); !ok || err != nil || ref.Version != 1 {
		t.Errorf("старая привязка изменилась: %+v, %v, %v", ref, ok, err)
	}

	second := taskAPICreate(t, s, a.ID, "вторая", taskAPIPolicy("local", nil, `{}`))
	turn3 := hstTurn(t, s, a.ID)
	if ref, ok, err := s.TurnTask(ctx, a.ID, turn3); !ok || err != nil || ref != (history.TaskRef{TaskID: second.ID, Version: 1}) {
		t.Errorf("привязка новой задачи: %+v, %v, %v", ref, ok, err)
	}
	hstFinish(t, s, a.ID, turn3, history.TurnDone)
	if err := s.CloseTask(ctx, a.ID, second.ID, "done"); err != nil {
		t.Fatal(err)
	}
	if ref, ok, err := s.TurnTask(ctx, a.ID, turn3); !ok || err != nil || ref != (history.TaskRef{TaskID: second.ID, Version: 1}) {
		t.Errorf("закрытие задачи изменило привязку: %+v, %v, %v", ref, ok, err)
	}
	turn4 := hstTurn(t, s, a.ID)
	if _, ok, err := s.TurnTask(ctx, a.ID, turn4); err != nil || ok {
		t.Errorf("ход после закрытия активной: %v, %v", ok, err)
	}
	hstFinish(t, s, a.ID, turn4, history.TurnDone)

	if _, _, err := s.TurnTask(ctx, a.ID, 999); !errors.Is(err, history.ErrNotFound) {
		t.Errorf("TurnTask отсутствующего хода: %v", err)
	}
	if _, _, err := s.TurnTask(ctx, "missing", 1); !errors.Is(err, history.ErrNotFound) {
		t.Errorf("TurnTask отсутствующего диалога: %v", err)
	}
	if _, _, err := s.TurnTask(ctx, b.ID, 1); !errors.Is(err, history.ErrNotFound) {
		t.Errorf("TurnTask хода чужого диалога: %v", err)
	}
	bTurn := hstTurn(t, s, b.ID)
	if _, ok, err := s.TurnTask(ctx, b.ID, bTurn); err != nil || ok {
		t.Errorf("ход чужого диалога без задачи: %v, %v", ok, err)
	}

	// Ответвление копирует ходы, но не задачи и не их привязки.
	fork, err := s.ForkSession(ctx, a.ID, 1<<40, history.Session{Repo: "/repo"})
	if err != nil {
		t.Fatal(err)
	}
	if tasks := taskAPIMustTasks(t, s, fork.ID); len(tasks) != 0 {
		t.Errorf("ответвление получило задачи: %+v", tasks)
	}
	if _, ok, err := s.ActiveTask(ctx, fork.ID); err != nil || ok {
		t.Errorf("активная задача ответвления: %v, %v", ok, err)
	}
	if _, ok, err := s.TurnTask(ctx, fork.ID, turn1); err != nil || ok {
		t.Errorf("скопированный ход получил привязку: %v, %v", ok, err)
	}
	if ref, ok, err := s.TurnTask(ctx, a.ID, turn1); !ok || err != nil || ref.Version != 1 {
		t.Errorf("ответвление изменило исходник: %+v, %v, %v", ref, ok, err)
	}
}

// Старт и завершение попыток этапов: проверки, терминальные состояния, изоляция.
func TestTaskStoreStageAttemptsLifecycle(t *testing.T) {
	ctx := context.Background()
	s := hstStore(t)
	a := hstSession(t, s, history.Session{})
	b := hstSession(t, s, history.Session{})

	if _, err := s.StartStageAttempt(ctx, history.StageAttempt{SessionID: "missing", TaskID: 1, Version: 1, StageID: "test"}); !errors.Is(err, history.ErrNotFound) {
		t.Errorf("StartStageAttempt отсутствующего диалога: %v", err)
	}
	if _, err := s.StartStageAttempt(ctx, history.StageAttempt{SessionID: a.ID, TaskID: 1, Version: 1, StageID: "test"}); !errors.Is(err, history.ErrNotFound) {
		t.Errorf("StartStageAttempt отсутствующей задачи: %v", err)
	}

	disabled := taskAPICreate(t, s, a.ID, "отключённая", taskAPIPolicy("", nil, `{"stages":[{"id":"other"}]}`))
	if _, err := s.StartStageAttempt(ctx, history.StageAttempt{SessionID: a.ID, TaskID: disabled.ID, Version: 1, StageID: "test"}); err == nil {
		t.Error("старт при отключённом профиле принят")
	}
	taskAPIRevise(t, s, a.ID, disabled.ID, taskAPIPolicy("local", nil, `{"stages":[{"id":"other"}]}`))
	for _, version := range []int{1, 3} {
		if _, err := s.StartStageAttempt(ctx, history.StageAttempt{SessionID: a.ID, TaskID: disabled.ID, Version: version, StageID: "test"}); err == nil {
			t.Errorf("старт с устаревшей версией %d принят", version)
		}
	}
	for _, stage := range []string{"", "   "} {
		if _, err := s.StartStageAttempt(ctx, history.StageAttempt{SessionID: a.ID, TaskID: disabled.ID, Version: 2, StageID: stage}); err == nil {
			t.Errorf("старт с пустым этапом %q принят", stage)
		}
	}
	if _, err := s.StartStageAttempt(ctx, history.StageAttempt{SessionID: a.ID, TaskID: disabled.ID, Version: 2, StageID: "test", Request: json.RawMessage(`{`)}); err == nil {
		t.Error("старт с битым JSON принят")
	}
	if attempts := taskAPIMustAttempts(t, s, a.ID, disabled.ID); len(attempts) != 0 {
		t.Errorf("отказы создали попытки: %+v", attempts)
	}
	// Идентификатор этапа не проверяется по содержимому политики.
	unlisted := taskAPIStartStage(t, s, history.StageAttempt{SessionID: a.ID, TaskID: disabled.ID, Version: 2, StageID: "unlisted", Request: json.RawMessage(`{"x":1}`)})
	if err := s.FinishStageAttempt(ctx, a.ID, unlisted.ID, "passed", json.RawMessage(`{"ok":true}`)); err != nil {
		t.Fatal(err)
	}

	second := taskAPICreate(t, s, a.ID, "вторая", taskAPIPolicy("local", nil, `{}`))
	if _, err := s.StartStageAttempt(ctx, history.StageAttempt{SessionID: a.ID, TaskID: disabled.ID, Version: 2, StageID: "test"}); err == nil {
		t.Error("старт для неактивной задачи принят")
	}
	old := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	started := taskAPIStartStage(t, s, history.StageAttempt{
		ID: 4242, SessionID: a.ID, TaskID: second.ID, Version: 1, StageID: "test",
		State: "passed", StartedAt: old, EndedAt: old,
		Request: json.RawMessage(`{"a":1}`), Result: json.RawMessage(`{"ignored":true}`),
	})
	if started.ID <= 0 || started.ID == 4242 || started.State != "running" || !started.EndedAt.IsZero() ||
		started.StartedAt.IsZero() || started.StartedAt.Equal(old) || string(started.Result) != "{}" ||
		string(started.Request) != `{"a":1}` || started.SessionID != a.ID || started.TaskID != second.ID || started.Version != 1 {
		t.Errorf("начатая попытка: %+v", started)
	}
	for _, state := range []string{"", "running", "done", "passed "} {
		if err := s.FinishStageAttempt(ctx, a.ID, started.ID, state, json.RawMessage(`{}`)); err == nil {
			t.Errorf("завершение состоянием %q принято", state)
		}
	}
	if err := s.FinishStageAttempt(ctx, a.ID, started.ID, "passed", json.RawMessage(`{`)); err == nil {
		t.Error("завершение с битым JSON принято")
	}
	attempts := taskAPIMustAttempts(t, s, a.ID, second.ID)
	if len(attempts) != 1 || attempts[0].State != "running" || !attempts[0].EndedAt.IsZero() ||
		string(attempts[0].Result) != "{}" || string(attempts[0].Request) != `{"a":1}` {
		t.Errorf("отказы при завершении изменили попытку: %+v", attempts)
	}
	if err := s.FinishStageAttempt(ctx, a.ID, started.ID, "passed", json.RawMessage(`{"ok":true}`)); err != nil {
		t.Fatal(err)
	}
	finished := taskAPIMustAttempts(t, s, a.ID, second.ID)[0]
	if finished.State != "passed" || finished.EndedAt.IsZero() || string(finished.Result) != `{"ok":true}` || string(finished.Request) != `{"a":1}` {
		t.Errorf("завершённая попытка: %+v", finished)
	}
	if err := s.FinishStageAttempt(ctx, a.ID, started.ID, "failed", json.RawMessage(`{"ok":false}`)); err == nil {
		t.Error("повторное завершение принято")
	}
	if again := taskAPIMustAttempts(t, s, a.ID, second.ID)[0]; again.State != "passed" || string(again.Result) != `{"ok":true}` || !again.EndedAt.Equal(finished.EndedAt) {
		t.Errorf("повторное завершение изменило попытку: %+v", again)
	}

	// Завершение из чужого диалога и неизвестного идентификатора — ErrNotFound.
	other := taskAPIStartStage(t, s, history.StageAttempt{SessionID: a.ID, TaskID: second.ID, Version: 1, StageID: "test", Request: json.RawMessage(`{}`)})
	if err := s.FinishStageAttempt(ctx, b.ID, other.ID, "passed", json.RawMessage(`{}`)); !errors.Is(err, history.ErrNotFound) {
		t.Errorf("FinishStageAttempt в чужом диалоге: %v", err)
	}
	if err := s.FinishStageAttempt(ctx, "missing", other.ID, "passed", json.RawMessage(`{}`)); !errors.Is(err, history.ErrNotFound) {
		t.Errorf("FinishStageAttempt отсутствующего диалога: %v", err)
	}
	if err := s.FinishStageAttempt(ctx, a.ID, 999999, "passed", json.RawMessage(`{}`)); !errors.Is(err, history.ErrNotFound) {
		t.Errorf("FinishStageAttempt отсутствующей попытки: %v", err)
	}
	if attempts := taskAPIMustAttempts(t, s, a.ID, second.ID); len(attempts) != 2 || attempts[1].State != "running" {
		t.Errorf("чужие отказы завершили попытку: %+v", attempts)
	}
	if err := s.FinishStageAttempt(ctx, a.ID, other.ID, "passed", json.RawMessage(`{}`)); err != nil {
		t.Fatal(err)
	}

	// Закрытая задача не запускает этапы.
	if err := s.CloseTask(ctx, a.ID, second.ID, "done"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.StartStageAttempt(ctx, history.StageAttempt{SessionID: a.ID, TaskID: second.ID, Version: 1, StageID: "test"}); err == nil {
		t.Error("старт для закрытой задачи принят")
	}
	if err := s.SelectTask(ctx, a.ID, disabled.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.StartStageAttempt(ctx, history.StageAttempt{SessionID: a.ID, TaskID: second.ID, Version: 1, StageID: "test"}); err == nil {
		t.Error("старт для неактивной задачи принят")
	}

	// Список: все версии по ID, без соседей; nil JSON становится {}.
	taskAPIRevise(t, s, a.ID, disabled.ID, taskAPIPolicy("local", nil, `{}`))
	nilAttempt := taskAPIStartStage(t, s, history.StageAttempt{SessionID: a.ID, TaskID: disabled.ID, Version: 3, StageID: "check"})
	if string(nilAttempt.Request) != "{}" || string(nilAttempt.Result) != "{}" {
		t.Errorf("nil JSON при старте: %+v", nilAttempt)
	}
	if err := s.FinishStageAttempt(ctx, a.ID, nilAttempt.ID, "failed", nil); err != nil {
		t.Fatal(err)
	}
	attempts = taskAPIMustAttempts(t, s, a.ID, disabled.ID)
	if len(attempts) != 2 || attempts[0].ID >= attempts[1].ID || attempts[0].Version != 2 || attempts[1].Version != 3 ||
		attempts[0].State != "passed" || attempts[1].State != "failed" || string(attempts[1].Result) != "{}" {
		t.Errorf("попытки первой задачи: %+v", attempts)
	}
	if attempts := taskAPIMustAttempts(t, s, a.ID, second.ID); len(attempts) != 2 {
		t.Errorf("попытки второй задачи: %+v", attempts)
	}
	if _, err := s.StageAttempts(ctx, b.ID, disabled.ID); !errors.Is(err, history.ErrNotFound) {
		t.Errorf("StageAttempts чужой задачи: %v", err)
	}
	if _, err := s.StageAttempts(ctx, a.ID, 999999); !errors.Is(err, history.ErrNotFound) {
		t.Errorf("StageAttempts отсутствующей задачи: %v", err)
	}
	if _, err := s.StageAttempts(ctx, "missing", disabled.ID); !errors.Is(err, history.ErrNotFound) {
		t.Errorf("StageAttempts отсутствующего диалога: %v", err)
	}
	if _, err := s.StartStageAttempt(ctx, history.StageAttempt{SessionID: b.ID, TaskID: disabled.ID, Version: 3, StageID: "test"}); !errors.Is(err, history.ErrNotFound) {
		t.Errorf("StartStageAttempt чужой задачи: %v", err)
	}

	// Все терминальные состояния принимаются ровно один раз.
	c := hstSession(t, s, history.Session{})
	task := taskAPICreate(t, s, c.ID, "этапы", taskAPIPolicy("local", nil, `{}`))
	states := []string{"passed", "failed", "cancelled", "timeout", "denied", "blocked", "interrupted"}
	for _, state := range states {
		attempt := taskAPIStartStage(t, s, history.StageAttempt{SessionID: c.ID, TaskID: task.ID, Version: 1, StageID: "check", Request: json.RawMessage(`{"n":1}`)})
		if err := s.FinishStageAttempt(ctx, c.ID, attempt.ID, state, json.RawMessage(`{"done":true}`)); err != nil {
			t.Fatalf("завершение %q: %v", state, err)
		}
	}
	attempts = taskAPIMustAttempts(t, s, c.ID, task.ID)
	if len(attempts) != len(states) {
		t.Fatalf("попытки терминальных состояний: %+v", attempts)
	}
	for i, state := range states {
		if attempts[i].State != state || attempts[i].EndedAt.IsZero() || string(attempts[i].Request) != `{"n":1}` || string(attempts[i].Result) != `{"done":true}` {
			t.Errorf("попытка %d: %+v, нужно %q", i, attempts[i], state)
		}
		if i > 0 && attempts[i].ID <= attempts[i-1].ID {
			t.Errorf("попытки не по ID: %+v", attempts)
		}
	}
}

// Recover прерывает идущие этапы, не трогая завершённые и выбор задач.
func TestTaskStoreRecoverInterruptsRunningStages(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "sessions.db")
	s := hstOpen(t, path)
	a := hstSession(t, s, history.Session{})
	b := hstSession(t, s, history.Session{})

	taskA := taskAPICreate(t, s, a.ID, "первая", taskAPIPolicy("local", nil, `{}`))
	done := taskAPIStartStage(t, s, history.StageAttempt{SessionID: a.ID, TaskID: taskA.ID, Version: 1, StageID: "test", Request: json.RawMessage(`{"a":1}`)})
	if err := s.FinishStageAttempt(ctx, a.ID, done.ID, "passed", json.RawMessage(`{"ok":true}`)); err != nil {
		t.Fatal(err)
	}
	running := taskAPIStartStage(t, s, history.StageAttempt{SessionID: a.ID, TaskID: taskA.ID, Version: 1, StageID: "test", Request: json.RawMessage(`{"a":2}`)})
	turnA := hstTurn(t, s, a.ID)

	taskB := taskAPICreate(t, s, b.ID, "вторая", taskAPIPolicy("local", nil, `{}`))
	runningB := taskAPIStartStage(t, s, history.StageAttempt{SessionID: b.ID, TaskID: taskB.ID, Version: 1, StageID: "test", Request: json.RawMessage(`{"b":1}`)})
	turnB := hstTurn(t, s, b.ID)
	if _, err := s.AddPending(ctx, history.Pending{SessionID: b.ID, Turn: turnB, Kind: history.PendingQuestion, Payload: json.RawMessage(`{}`)}); err != nil {
		t.Fatal(err)
	}
	doneA := taskAPIMustAttempts(t, s, a.ID, taskA.ID)[0]
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = hstOpen(t, path)

	// Только оборванный ход без вопроса считается; оба этапа прерываются.
	if n, err := s.Recover(ctx); err != nil || n != 1 {
		t.Fatalf("Recover: %d, %v", n, err)
	}
	attempts := taskAPIMustAttempts(t, s, a.ID, taskA.ID)
	if len(attempts) != 2 || attempts[0].State != "passed" || !attempts[0].EndedAt.Equal(doneA.EndedAt) ||
		string(attempts[0].Result) != `{"ok":true}` || string(attempts[0].Request) != `{"a":1}` {
		t.Errorf("завершённая попытка после Recover: %+v", attempts)
	}
	if attempts[1].ID != running.ID || attempts[1].State != "interrupted" || attempts[1].EndedAt.IsZero() ||
		string(attempts[1].Request) != `{"a":2}` || string(attempts[1].Result) != "{}" {
		t.Errorf("идущая попытка после Recover: %+v", attempts)
	}
	if active, ok, err := s.ActiveTask(ctx, a.ID); !ok || err != nil || active.ID != taskA.ID {
		t.Errorf("Recover изменил выбор: %+v, %v, %v", active, ok, err)
	}
	if turns, err := s.Turns(ctx, a.ID); err != nil || len(turns) != 1 || turns[0].Number != turnA || turns[0].State != history.TurnInterrupted || turns[0].EndedAt.IsZero() {
		t.Errorf("ход после Recover: %+v, %v", turns, err)
	}
	// Ход с открытым вопросом остаётся идущим, а его этап всё равно прерывается.
	if attempts := taskAPIMustAttempts(t, s, b.ID, taskB.ID); len(attempts) != 1 || attempts[0].ID != runningB.ID ||
		attempts[0].State != "interrupted" || attempts[0].EndedAt.IsZero() {
		t.Errorf("этап диалога с вопросом: %+v", attempts)
	}
	if turns, err := s.Turns(ctx, b.ID); err != nil || len(turns) != 1 || turns[0].State != history.TurnRunning || !turns[0].EndedAt.IsZero() {
		t.Errorf("ход с вопросом после Recover: %+v, %v", turns, err)
	}

	interruptedA := taskAPIMustAttempts(t, s, a.ID, taskA.ID)[1]
	interruptedB := taskAPIMustAttempts(t, s, b.ID, taskB.ID)[0]
	if n, err := s.Recover(ctx); err != nil || n != 0 {
		t.Errorf("второй Recover: %d, %v", n, err)
	}
	if got := taskAPIMustAttempts(t, s, a.ID, taskA.ID)[1]; got.State != "interrupted" || !got.EndedAt.Equal(interruptedA.EndedAt) {
		t.Errorf("второй Recover изменил попытку: %+v", got)
	}
	if got := taskAPIMustAttempts(t, s, b.ID, taskB.ID)[0]; got.State != "interrupted" || !got.EndedAt.Equal(interruptedB.EndedAt) {
		t.Errorf("второй Recover изменил чужую попытку: %+v", got)
	}
}

// Повторное открытие сохраняет идентификаторы, версии, привязки и результаты.
func TestTaskStoreReopenPreservesTasks(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "sessions.db")
	s := hstOpen(t, path)
	a := hstSession(t, s, history.Session{})
	b := hstSession(t, s, history.Session{})
	bTask := taskAPICreate(t, s, b.ID, "чужая", taskAPIPolicy("local", nil, `{}`))

	first := taskAPICreate(t, s, a.ID, "первая", taskAPIPolicy("local", []string{"src/a.go"}, `{"stages":[{"id":"test"}]}`))
	one := taskAPIStartStage(t, s, history.StageAttempt{SessionID: a.ID, TaskID: first.ID, Version: 1, StageID: "test", Request: json.RawMessage(`{"v":1}`)})
	if err := s.FinishStageAttempt(ctx, a.ID, one.ID, "passed", json.RawMessage(`{"ok":true}`)); err != nil {
		t.Fatal(err)
	}
	turn1 := hstTurn(t, s, a.ID)
	hstFinish(t, s, a.ID, turn1, history.TurnDone)
	taskAPIRevise(t, s, a.ID, first.ID, taskAPIPolicy("remote", []string{"src/b.go"}, `{"stages":[{"id":"lint"}]}`))
	two := taskAPIStartStage(t, s, history.StageAttempt{SessionID: a.ID, TaskID: first.ID, Version: 2, StageID: "lint", Request: json.RawMessage(`{"v":2}`)})
	if err := s.FinishStageAttempt(ctx, a.ID, two.ID, "failed", json.RawMessage(`{"ok":false}`)); err != nil {
		t.Fatal(err)
	}
	turn2 := hstTurn(t, s, a.ID)
	hstFinish(t, s, a.ID, turn2, history.TurnDone)
	second := taskAPICreate(t, s, a.ID, "вторая", taskAPIPolicy("local", nil, `{}`))
	running := taskAPIStartStage(t, s, history.StageAttempt{SessionID: a.ID, TaskID: second.ID, Version: 1, StageID: "test", Request: json.RawMessage(`{"v":3}`)})
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = hstOpen(t, path)

	tasks := taskAPIMustTasks(t, s, a.ID)
	if len(tasks) != 2 || tasks[0].ID != first.ID || tasks[1].ID != second.ID || tasks[0].Active || !tasks[1].Active ||
		tasks[0].Policy.Version != 2 || tasks[0].Policy.Profile != "remote" || !slices.Equal(tasks[0].Policy.Paths, []string{"src/b.go"}) {
		t.Errorf("задачи после открытия: %+v", tasks)
	}
	policies := taskAPIMustPolicies(t, s, a.ID, first.ID)
	if len(policies) != 2 || policies[0].Version != 1 || policies[0].Profile != "local" || policies[1].Version != 2 {
		t.Errorf("история после открытия: %+v", policies)
	}
	if ref, ok, err := s.TurnTask(ctx, a.ID, turn1); !ok || err != nil || ref != (history.TaskRef{TaskID: first.ID, Version: 1}) {
		t.Errorf("привязка первого хода: %+v, %v, %v", ref, ok, err)
	}
	if ref, ok, err := s.TurnTask(ctx, a.ID, turn2); !ok || err != nil || ref != (history.TaskRef{TaskID: first.ID, Version: 2}) {
		t.Errorf("привязка второго хода: %+v, %v, %v", ref, ok, err)
	}
	attempts := taskAPIMustAttempts(t, s, a.ID, first.ID)
	if len(attempts) != 2 || attempts[0].ID != one.ID || attempts[0].State != "passed" || string(attempts[0].Result) != `{"ok":true}` ||
		attempts[1].ID != two.ID || attempts[1].State != "failed" || string(attempts[1].Result) != `{"ok":false}` ||
		string(attempts[0].Request) != `{"v":1}` || string(attempts[1].Request) != `{"v":2}` {
		t.Errorf("попытки после открытия: %+v", attempts)
	}
	if attempts := taskAPIMustAttempts(t, s, a.ID, second.ID); len(attempts) != 1 || attempts[0].ID != running.ID ||
		attempts[0].State != "running" || !attempts[0].EndedAt.IsZero() {
		t.Errorf("идущая попытка после открытия: %+v", attempts)
	}
	if tasks := taskAPIMustTasks(t, s, b.ID); len(tasks) != 1 || tasks[0].ID != bTask.ID || !tasks[0].Active {
		t.Errorf("чужие задачи после открытия: %+v", tasks)
	}
	// Открытие само не прерывает этап; это делает Recover.
	if n, err := s.Recover(ctx); err != nil || n != 0 {
		t.Errorf("Recover после открытия: %d, %v", n, err)
	}
	if attempts := taskAPIMustAttempts(t, s, a.ID, second.ID); len(attempts) != 1 || attempts[0].State != "interrupted" || attempts[0].EndedAt.IsZero() {
		t.Errorf("этап после Recover: %+v", attempts)
	}
}

// Удаление диалога каскадно удаляет его задачи, политики, привязки и попытки.
func TestTaskStoreDeleteSessionCascadesTasks(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "sessions.db")
	s := hstOpen(t, path)
	a := hstSession(t, s, history.Session{})
	b := hstSession(t, s, history.Session{})

	taskA := taskAPICreate(t, s, a.ID, "первая", taskAPIPolicy("local", nil, `{}`))
	taskAPIRevise(t, s, a.ID, taskA.ID, taskAPIPolicy("local", nil, `{}`))
	attempt := taskAPIStartStage(t, s, history.StageAttempt{SessionID: a.ID, TaskID: taskA.ID, Version: 2, StageID: "test", Request: json.RawMessage(`{}`)})
	if err := s.FinishStageAttempt(ctx, a.ID, attempt.ID, "passed", json.RawMessage(`{}`)); err != nil {
		t.Fatal(err)
	}
	turn := hstTurn(t, s, a.ID)
	hstFinish(t, s, a.ID, turn, history.TurnDone)
	taskB := taskAPICreate(t, s, b.ID, "вторая", taskAPIPolicy("local", nil, `{}`))

	if err := s.DeleteSession(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Tasks(ctx, a.ID); !errors.Is(err, history.ErrNotFound) {
		t.Errorf("Tasks удалённого: %v", err)
	}
	if _, _, err := s.ActiveTask(ctx, a.ID); !errors.Is(err, history.ErrNotFound) {
		t.Errorf("ActiveTask удалённого: %v", err)
	}
	if _, err := s.TaskPolicies(ctx, a.ID, taskA.ID); !errors.Is(err, history.ErrNotFound) {
		t.Errorf("TaskPolicies удалённого: %v", err)
	}
	if _, err := s.StageAttempts(ctx, a.ID, taskA.ID); !errors.Is(err, history.ErrNotFound) {
		t.Errorf("StageAttempts удалённого: %v", err)
	}
	if _, _, err := s.TurnTask(ctx, a.ID, turn); !errors.Is(err, history.ErrNotFound) {
		t.Errorf("TurnTask удалённого: %v", err)
	}
	if err := s.DeleteSession(ctx, a.ID); !errors.Is(err, history.ErrNotFound) {
		t.Errorf("повторное удаление: %v", err)
	}

	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	var aRows, bRows int
	const count = `SELECT (SELECT count(*) FROM chat_tasks WHERE session_id = ?) +
		(SELECT count(*) FROM task_policies WHERE session_id = ?) +
		(SELECT count(*) FROM task_turns WHERE session_id = ?) +
		(SELECT count(*) FROM stage_attempts WHERE session_id = ?)`
	if err := db.QueryRow(count, a.ID, a.ID, a.ID, a.ID).Scan(&aRows); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(count, b.ID, b.ID, b.ID, b.ID).Scan(&bRows); err != nil {
		t.Fatal(err)
	}
	if aRows != 0 {
		t.Errorf("строки удалённого диалога: %d", aRows)
	}
	if bRows == 0 {
		t.Error("строки второго диалога удалены вместе с первым")
	}
	if tasks := taskAPIMustTasks(t, s, b.ID); len(tasks) != 1 || tasks[0].ID != taskB.ID || !tasks[0].Active {
		t.Errorf("задачи второго после удаления: %+v", tasks)
	}
}

// Диалог без задач работает как прежде.
func TestTaskStoreLegacySessionUnaffected(t *testing.T) {
	ctx := context.Background()
	s := hstStore(t)
	a := hstSession(t, s, history.Session{})

	turn := hstTurn(t, s, a.ID)
	hstSay(t, s, a.ID, turn, "user", `"почини"`)
	hstFinish(t, s, a.ID, turn, history.TurnDone)

	if tasks := taskAPIMustTasks(t, s, a.ID); len(tasks) != 0 {
		t.Errorf("Tasks legacy: %+v", tasks)
	}
	if _, ok, err := s.ActiveTask(ctx, a.ID); err != nil || ok {
		t.Errorf("ActiveTask legacy: %v, %v", ok, err)
	}
	if _, ok, err := s.TurnTask(ctx, a.ID, turn); err != nil || ok {
		t.Errorf("TurnTask legacy: %v, %v", ok, err)
	}
	if _, _, err := s.TurnTask(ctx, a.ID, 999); !errors.Is(err, history.ErrNotFound) {
		t.Errorf("TurnTask legacy отсутствующего хода: %v", err)
	}
	if _, err := s.TaskPolicies(ctx, a.ID, 1); !errors.Is(err, history.ErrNotFound) {
		t.Errorf("TaskPolicies legacy: %v", err)
	}
	if _, err := s.StageAttempts(ctx, a.ID, 1); !errors.Is(err, history.ErrNotFound) {
		t.Errorf("StageAttempts legacy: %v", err)
	}
	if _, err := s.StartStageAttempt(ctx, history.StageAttempt{SessionID: a.ID, TaskID: 1, Version: 1, StageID: "test"}); !errors.Is(err, history.ErrNotFound) {
		t.Errorf("StartStageAttempt legacy: %v", err)
	}
	if n, err := s.Recover(ctx); err != nil || n != 0 {
		t.Errorf("Recover legacy: %d, %v", n, err)
	}
	if turns, err := s.Turns(ctx, a.ID); err != nil || len(turns) != 1 || turns[0].State != history.TurnDone {
		t.Errorf("ходы legacy после Recover: %+v, %v", turns, err)
	}
}

// Ошибка привязки должна откатить и вставку самого хода.
func TestTaskStoreBindingRollback(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "sessions.db")
	s := hstOpen(t, path)
	x := hstSession(t, s, history.Session{})
	taskAPICreate(t, s, x.ID, "задача", history.TaskPolicy{Profile: "local"})
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TRIGGER reject_binding BEFORE INSERT ON task_turns
		BEGIN SELECT RAISE(ABORT, 'reject binding'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.StartTurn(ctx, x.ID, "", false); err == nil {
		t.Fatal("ход создан без обязательной привязки")
	}
	if turns, err := s.Turns(ctx, x.ID); err != nil || len(turns) != 0 {
		t.Fatalf("после отката: %+v, %v", turns, err)
	}
}

// Два соединения не должны потерять версию или перезаписать готовый результат.
func TestTaskStoreConcurrentWriters(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "sessions.db")
	s := hstOpen(t, path)
	other := hstOpen(t, path)
	x := hstSession(t, s, history.Session{})
	task := taskAPICreate(t, s, x.ID, "задача", history.TaskPolicy{Profile: "local"})
	start := make(chan struct{})
	revised := make(chan error, 2)
	for label, writer := range map[string]*history.Store{"a": s, "b": other} {
		go func() {
			<-start
			_, err := writer.ReviseTask(ctx, x.ID, task.ID, history.TaskPolicy{Profile: label})
			revised <- err
		}()
	}
	close(start)
	for range 2 {
		if err := <-revised; err != nil {
			t.Error(err)
		}
	}
	versions := taskAPIMustPolicies(t, s, x.ID, task.ID)
	if len(versions) != 3 || versions[1].Version != 2 || versions[2].Version != 3 || versions[1].Profile == versions[2].Profile {
		t.Fatalf("история версий: %+v", versions)
	}

	a := taskAPIStartStage(t, s, history.StageAttempt{SessionID: x.ID, TaskID: task.ID, Version: 3, StageID: "test"})
	type completion struct {
		state string
		err   error
	}
	results := make(chan completion, 2)
	finish := make(chan struct{})
	for state, writer := range map[string]*history.Store{"passed": s, "timeout": other} {
		go func() {
			<-finish
			results <- completion{state, writer.FinishStageAttempt(ctx, x.ID, a.ID, state, nil)}
		}()
	}
	close(finish)
	one, two := <-results, <-results
	if (one.err == nil) == (two.err == nil) {
		t.Fatalf("ожидалось одно завершение: %v, %v", one.err, two.err)
	}
	if one.err != nil {
		one, two = two, one
	}
	if !errors.Is(two.err, history.ErrNotFound) {
		t.Fatal(two.err)
	}
	if got := taskAPIMustAttempts(t, s, x.ID, task.ID); len(got) != 1 || got[0].State != one.state {
		t.Fatalf("результат этапа: %+v, ожидался %s", got, one.state)
	}
}
