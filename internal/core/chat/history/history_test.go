package history_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/chat/history"
	_ "modernc.org/sqlite"
)

// hstClock — часы теста: каждый вызов на секунду позже.
type hstClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *hstClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(time.Second)
	return c.t
}

func hstNewClock() *hstClock {
	return &hstClock{t: time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)}
}

func hstOpen(t *testing.T, path string) *history.Store {
	t.Helper()
	s, err := history.Open(context.Background(), path, hstNewClock().now)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func hstStore(t *testing.T) *history.Store {
	t.Helper()
	return hstOpen(t, filepath.Join(t.TempDir(), "sessions.db"))
}

func hstSession(t *testing.T, s *history.Store, in history.Session) history.Session {
	t.Helper()
	if in.Repo == "" {
		in.Repo = "/repo"
	}
	out, err := s.CreateSession(context.Background(), in)
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	return out
}

func hstTurn(t *testing.T, s *history.Store, id string) int {
	t.Helper()
	turn, err := s.StartTurn(context.Background(), id, "", false)
	if err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	return turn.Number
}

func hstSay(t *testing.T, s *history.Store, id string, turn int, role, content string) history.Message {
	t.Helper()
	m, err := s.AppendMessage(context.Background(), history.Message{
		SessionID: id, Turn: turn, Role: role, Content: json.RawMessage(content)})
	if err != nil {
		t.Fatalf("AppendMessage(%s): %v", content, err)
	}
	return m
}

func hstFinish(t *testing.T, s *history.Store, id string, turn int, st history.TurnState) {
	t.Helper()
	if err := s.FinishTurn(context.Background(), id, turn, st, ""); err != nil {
		t.Fatalf("FinishTurn: %v", err)
	}
}

func hstGet(t *testing.T, s *history.Store, id string) history.Session {
	t.Helper()
	out, err := s.Session(context.Background(), id)
	if err != nil {
		t.Fatalf("Session: %v", err)
	}
	return out
}

func hstIDs(t *testing.T, s *history.Store, repo, query string) string {
	t.Helper()
	list, err := s.Sessions(context.Background(), repo, query)
	if err != nil {
		t.Fatalf("Sessions(%q, %q): %v", repo, query, err)
	}
	var ids []string
	for _, x := range list {
		ids = append(ids, x.ID)
	}
	return strings.Join(ids, " ")
}

func TestHistoryDefaultPath(t *testing.T) {
	t.Setenv("FIBE_SESSIONS", "/x/y.db")
	if p, err := history.DefaultPath(); err != nil || p != "/x/y.db" {
		t.Fatalf("FIBE_SESSIONS: %q, %v", p, err)
	}
	t.Setenv("FIBE_SESSIONS", "")
	t.Setenv("HOME", "/home/u")
	if p, err := history.DefaultPath(); err != nil || p != "/home/u/.local/share/fibe/sessions.db" {
		t.Fatalf("по умолчанию: %q, %v", p, err)
	}
}

func TestHistoryOpenEmptyPath(t *testing.T) {
	if s, err := history.Open(context.Background(), "", nil); err == nil {
		_ = s.Close()
		t.Fatal("пустой путь принят")
	}
}

func TestHistoryPrivateFiles(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "a", "b")
	path := filepath.Join(dir, "sessions.db")
	s := hstOpen(t, path)
	hstSession(t, s, history.Session{})
	for p, want := range map[string]os.FileMode{dir: 0o700, path: 0o600} {
		fi, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode().Perm() != want {
			t.Errorf("%s: права %o, нужно %o", p, fi.Mode().Perm(), want)
		}
	}
}

func TestHistoryPathSpecialChars(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a?b#c%20d.db")
	s := hstOpen(t, path)
	hstSession(t, s, history.Session{})
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 || entries[0].Name() != filepath.Base(path) {
		t.Fatalf("файлы каталога: %v, %v", entries, err)
	}
}

// Сценарий «Возврат к старому диалогу»: всё читается после повторного открытия.
func TestHistorySurvivesReopen(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "sessions.db")
	s := hstOpen(t, path)
	made := hstSession(t, s, history.Session{Repo: "/r", Model: "qwen", Mode: "build", Slider: "cheap", Draft: "черновик", ParentID: "p1"})
	if made.ID == "" || made.CreatedAt.IsZero() || !made.CreatedAt.Equal(made.UpdatedAt) {
		t.Fatalf("CreateSession вернул %+v", made)
	}
	n := hstTurn(t, s, made.ID)
	if n != 1 {
		t.Fatalf("первый ход имеет номер %d", n)
	}
	user := hstSay(t, s, made.ID, n, "user", `"почини"`)
	// Байты содержимого не переписываются: модель получает ровно свой ответ.
	raw := `[{"type":"thinking","thinking":"хм","signature":"s"},  {"type":"tool_use","id":"t1","name":"grep","input":{"b":1,"a":"<&>"}}]`
	in := history.Message{SessionID: made.ID, Turn: n, Role: "assistant", Content: json.RawMessage(raw),
		Model: "qwen", InputTokens: 10, CachedTokens: 20, OutputTokens: 30}
	reply, err := s.AppendMessage(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	if reply.ID <= user.ID || reply.CreatedAt.IsZero() {
		t.Fatalf("AppendMessage вернул %+v после %+v", reply, user)
	}
	if err := s.FinishTurn(ctx, made.ID, n, history.TurnFailed, "stand is down"); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	s = hstOpen(t, path)
	got := hstGet(t, s, made.ID)
	if got.Repo != "/r" || got.Model != "qwen" || got.Mode != "build" || got.Slider != "cheap" || got.Draft != "черновик" ||
		got.ParentID != "p1" || got.Title != "почини" || !got.CreatedAt.Equal(made.CreatedAt) || !got.UpdatedAt.After(made.UpdatedAt) {
		t.Errorf("сессия после открытия: %+v", got)
	}
	msgs, err := s.Messages(ctx, made.ID)
	if err != nil || len(msgs) != 2 {
		t.Fatalf("Messages: %v, %v", msgs, err)
	}
	if string(msgs[0].Content) != `"почини"` || msgs[0].Role != "user" || msgs[0].ID != user.ID {
		t.Errorf("первое сообщение: %+v", msgs[0])
	}
	m := msgs[1]
	if string(m.Content) != raw || m.Role != "assistant" || m.Turn != n || m.SessionID != made.ID || m.Model != "qwen" ||
		m.InputTokens != 10 || m.CachedTokens != 20 || m.OutputTokens != 30 || !m.CreatedAt.Equal(reply.CreatedAt) {
		t.Errorf("ответ модели: %+v", m)
	}
	turns, err := s.Turns(ctx, made.ID)
	if err != nil || len(turns) != 1 {
		t.Fatalf("Turns: %v, %v", turns, err)
	}
	tr := turns[0]
	if tr.SessionID != made.ID || tr.Number != 1 || tr.State != history.TurnFailed || tr.Reason != "stand is down" ||
		tr.StartedAt.IsZero() || !tr.EndedAt.After(tr.StartedAt) {
		t.Errorf("ход: %+v", tr)
	}
	if hstTurn(t, s, made.ID) != 2 {
		t.Error("следующий ход не второй")
	}
}

// Сценарий «Название».
func TestHistoryTitle(t *testing.T) {
	ctx := context.Background()
	s := hstStore(t)
	a := hstSession(t, s, history.Session{})
	n := hstTurn(t, s, a.ID)
	hstSay(t, s, a.ID, n, "user", `"почини лимитер"`)
	if got := hstGet(t, s, a.ID).Title; got != "почини лимитер" {
		t.Fatalf("название из сообщения: %q", got)
	}
	hstSay(t, s, a.ID, n, "user", `"и ещё тест"`)
	if got := hstGet(t, s, a.ID).Title; got != "почини лимитер" {
		t.Fatalf("второе сообщение сменило название: %q", got)
	}
	x := hstGet(t, s, a.ID)
	x.Title = "лимитер"
	if err := s.UpdateSession(ctx, x); err != nil {
		t.Fatal(err)
	}
	hstSay(t, s, a.ID, n, "user", `"дальше"`)
	if got := hstGet(t, s, a.ID).Title; got != "лимитер" {
		t.Fatalf("название после переименования: %q", got)
	}
	x.Title = "  "
	x.Draft = "d"
	if err := s.UpdateSession(ctx, x); err != nil {
		t.Fatal(err)
	}
	if got := hstGet(t, s, a.ID); got.Title != "лимитер" || got.Draft != "d" {
		t.Fatalf("пустое название стёрло прежнее: %+v", got)
	}

	b := hstSession(t, s, history.Session{})
	n = hstTurn(t, s, b.ID)
	hstSay(t, s, b.ID, n, "assistant", `[{"type":"text","text":"привет"}]`)
	hstSay(t, s, b.ID, n, "user", `[{"type":"tool_result","tool_use_id":"t","content":"вывод"}]`)
	hstSay(t, s, b.ID, n, "user", `"  \n "`)
	if got := hstGet(t, s, b.ID).Title; got != "" {
		t.Fatalf("название без текста пользователя: %q", got)
	}
	hstSay(t, s, b.ID, n, "user", `[{"type":"image"},{"type":"text","text":" "},{"type":"text","text":" почини\n\n  это\tвсё "},{"type":"text","text":"вложение"}]`)
	if got := hstGet(t, s, b.ID).Title; got != "почини это всё" {
		t.Fatalf("пробелы названия: %q", got)
	}

	for _, tc := range []struct{ text, want string }{
		{strings.Repeat("я", 80), strings.Repeat("я", 80)},
		{strings.Repeat("я", 81), strings.Repeat("я", 80) + "…"},
	} {
		c := hstSession(t, s, history.Session{})
		hstSay(t, s, c.ID, hstTurn(t, s, c.ID), "user", `"`+tc.text+`"`)
		if got := hstGet(t, s, c.ID).Title; got != tc.want {
			t.Errorf("длинное название: %d знаков, %q", len([]rune(got)), got)
		}
	}

	d := hstSession(t, s, history.Session{Title: "своё"})
	hstSay(t, s, d.ID, hstTurn(t, s, d.ID), "user", `"другое"`)
	if got := hstGet(t, s, d.ID).Title; got != "своё" {
		t.Errorf("название из CreateSession заменено: %q", got)
	}
}

func TestHistoryUpdateSessionKeepsTheRest(t *testing.T) {
	ctx := context.Background()
	s := hstStore(t)
	a := hstSession(t, s, history.Session{Repo: "/r", ParentID: "p"})
	if err := s.UpdateSession(ctx, history.Session{ID: a.ID, Repo: "/other", ParentID: "q", Model: "m", Mode: "plan", Slider: "power", Draft: "d"}); err != nil {
		t.Fatal(err)
	}
	got := hstGet(t, s, a.ID)
	if got.Model != "m" || got.Mode != "plan" || got.Slider != "power" || got.Draft != "d" {
		t.Errorf("не обновлено: %+v", got)
	}
	if got.Repo != "/r" || got.ParentID != "p" || !got.CreatedAt.Equal(a.CreatedAt) || !got.UpdatedAt.Equal(a.UpdatedAt) {
		t.Errorf("изменено лишнее: %+v", got)
	}
	// Название ещё не задано, поэтому первое сообщение его даёт.
	hstSay(t, s, a.ID, hstTurn(t, s, a.ID), "user", `"имя"`)
	if got := hstGet(t, s, a.ID).Title; got != "имя" {
		t.Errorf("название: %q", got)
	}
}

func TestHistoryListOrder(t *testing.T) {
	ctx := context.Background()
	s := hstStore(t)
	a := hstSession(t, s, history.Session{Repo: "/r"})
	b := hstSession(t, s, history.Session{Repo: "/r"})
	c := hstSession(t, s, history.Session{Repo: "/other"})
	if got, want := hstIDs(t, s, "", ""), c.ID+" "+b.ID+" "+a.ID; got != want {
		t.Fatalf("порядок создания: %s, нужно %s", got, want)
	}
	// Черновик и модель список не переставляют.
	if err := s.UpdateSession(ctx, history.Session{ID: a.ID, Draft: "x", Title: "y"}); err != nil {
		t.Fatal(err)
	}
	if got, want := hstIDs(t, s, "/r", ""), b.ID+" "+a.ID; got != want {
		t.Fatalf("после черновика: %s, нужно %s", got, want)
	}
	n := hstTurn(t, s, a.ID)
	if got, want := hstIDs(t, s, "/r", ""), a.ID+" "+b.ID; got != want {
		t.Fatalf("после начала хода: %s, нужно %s", got, want)
	}
	nb := hstTurn(t, s, b.ID)
	hstSay(t, s, a.ID, n, "assistant", `"ok"`)
	if got, want := hstIDs(t, s, "/r", ""), a.ID+" "+b.ID; got != want {
		t.Fatalf("после сообщения: %s, нужно %s", got, want)
	}
	_ = nb
}

func TestHistorySearch(t *testing.T) {
	s := hstStore(t)
	a := hstSession(t, s, history.Session{Repo: "/r"})
	n := hstTurn(t, s, a.ID)
	hstSay(t, s, a.ID, n, "user", `"Почини ЛИМИТЕР"`)
	hstSay(t, s, a.ID, n, "assistant", `[{"type":"thinking","thinking":"тайная мысль"},{"type":"text","text":"готово на 100% \"a_b\""},{"type":"text","text":"Второй блок"},{"type":"document","text":"чужоевложение"},{"type":"tool_use","id":"1","name":"grep","input":{"q":"входинструмента"}}]`)
	hstSay(t, s, a.ID, n, "user", `[{"type":"tool_result","tool_use_id":"1","content":"выводинструмента"}]`)
	b := hstSession(t, s, history.Session{Repo: "/other", Title: "Парсер Ёлка"})
	for _, tc := range []struct{ repo, query, want string }{
		{"", "лимитер", a.ID},
		{"", "ПОЧИНИ лим", a.ID},
		{"/other", "лимитер", ""},
		{"", "готово", a.ID},
		{"", "второй БЛОК", a.ID},
		{"", `"a_b"`, a.ID},
		{"", "100%", a.ID},
		{"", "a%b", ""},
		{"", "_", a.ID},
		{"", "axb", ""},
		{"", "ёлка", b.ID},
		{"", "тайная", ""},
		{"", "входинструмента", ""},
		{"", "выводинструмента", ""},
		{"", "thinking", ""},
		{"", "чужоевложение", ""},
		{"", `"a_b"второй`, ""},
		{"", "р", b.ID + " " + a.ID},
		{"", "", b.ID + " " + a.ID},
		{"", "  ", b.ID + " " + a.ID},
	} {
		if got := hstIDs(t, s, tc.repo, tc.query); got != tc.want {
			t.Errorf("поиск %q в %q: %q, нужно %q", tc.query, tc.repo, got, tc.want)
		}
	}
	// Переименование обновляет и поиск по названию.
	if err := s.UpdateSession(context.Background(), history.Session{ID: b.ID, Title: "Лексер"}); err != nil {
		t.Fatal(err)
	}
	if got := hstIDs(t, s, "", "парсер"); got != "" {
		t.Errorf("старое название находится: %q", got)
	}
	if got := hstIDs(t, s, "", "лексер"); got != b.ID {
		t.Errorf("новое название не находится: %q", got)
	}
}

func TestHistoryDelete(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "sessions.db")
	s := hstOpen(t, path)
	secret := "СЕКРЕТНЫЙ-ТЕКСТ-ДИАЛОГА"
	a := hstSession(t, s, history.Session{Title: "первый"})
	b := hstSession(t, s, history.Session{Title: "второй"})
	for _, id := range []string{a.ID, b.ID} {
		text := secret
		if id == b.ID {
			text = "остаётся"
		}
		n := hstTurn(t, s, id)
		m := hstSay(t, s, id, n, "user", `"`+strings.Repeat(text+" ", 500)+`"`)
		if _, err := s.AddPending(ctx, history.Pending{SessionID: id, Turn: n, Kind: history.PendingQuestion, Payload: json.RawMessage(`"` + text + `"`)}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.AddCompaction(ctx, history.Compaction{SessionID: id, UpTo: m.ID, Content: json.RawMessage(`"` + text + `"`)}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.DeleteSession(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Session(ctx, a.ID); !errors.Is(err, history.ErrNotFound) {
		t.Errorf("Session удалённого: %v", err)
	}
	if err := s.DeleteSession(ctx, a.ID); !errors.Is(err, history.ErrNotFound) {
		t.Errorf("повторное удаление: %v", err)
	}
	if got := hstIDs(t, s, "", ""); got != b.ID {
		t.Errorf("список после удаления: %q", got)
	}
	if msgs, err := s.Messages(ctx, b.ID); err != nil || len(msgs) != 1 {
		t.Errorf("сообщения второго: %d, %v", len(msgs), err)
	}
	if p, err := s.OpenPending(ctx, b.ID); err != nil || len(p) != 1 {
		t.Errorf("карточки второго: %d, %v", len(p), err)
	}
	if _, ok, err := s.LastCompaction(ctx, b.ID); err != nil || !ok {
		t.Errorf("сжатие второго: %v, %v", ok, err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, rest := range []string{secret, strings.ToLower(secret), a.ID} {
		if bytes.Contains(data, []byte(rest)) {
			t.Errorf("в файле остался %q", rest)
		}
	}
	if !bytes.Contains(data, []byte("остаётся")) {
		t.Error("в файле нет текста второго диалога")
	}
}

func TestHistoryNotFound(t *testing.T) {
	ctx := context.Background()
	s := hstStore(t)
	a := hstSession(t, s, history.Session{})
	text := json.RawMessage(`"x"`)
	_, errGet := s.Session(ctx, "no")
	_, errTurn := s.StartTurn(ctx, "no", "", false)
	_, errMsg := s.AppendMessage(ctx, history.Message{SessionID: "no", Turn: 1, Role: "user", Content: text})
	_, errMsgTurn := s.AppendMessage(ctx, history.Message{SessionID: a.ID, Turn: 7, Role: "user", Content: text})
	_, errPend := s.AddPending(ctx, history.Pending{SessionID: a.ID, Turn: 7, Kind: history.PendingQuestion, Payload: text})
	_, errMsgs := s.Messages(ctx, "no")
	_, errTurns := s.Turns(ctx, "no")
	for name, err := range map[string]error{
		"Session": errGet, "StartTurn": errTurn, "AppendMessage": errMsg, "AppendMessage, ход": errMsgTurn,
		"AddPending, ход": errPend, "Messages": errMsgs, "Turns": errTurns,
		"UpdateSession":  s.UpdateSession(ctx, history.Session{ID: "no"}),
		"DeleteSession":  s.DeleteSession(ctx, "no"),
		"ResolvePending": s.ResolvePending(ctx, 99, text),
	} {
		if !errors.Is(err, history.ErrNotFound) {
			t.Errorf("%s: %v, нужно ErrNotFound", name, err)
		}
	}
	if got := hstGet(t, s, a.ID); !got.UpdatedAt.Equal(a.UpdatedAt) || got.Title != "" {
		t.Errorf("отказ изменил сессию: %+v", got)
	}
}

func TestHistoryBadInput(t *testing.T) {
	ctx := context.Background()
	s := hstStore(t)
	a := hstSession(t, s, history.Session{})
	n := hstTurn(t, s, a.ID)
	before := hstGet(t, s, a.ID)
	for _, c := range []string{``, `null`, `{}`, `1`, `[{]`, `"a" "b"`, `["x"]`} {
		if _, err := s.AppendMessage(ctx, history.Message{SessionID: a.ID, Turn: n, Role: "user", Content: json.RawMessage(c)}); err == nil {
			t.Errorf("содержимое %q принято", c)
		}
	}
	if _, err := s.AppendMessage(ctx, history.Message{SessionID: a.ID, Turn: n, Role: "system", Content: json.RawMessage(`"x"`)}); err == nil {
		t.Error("роль system принята")
	}
	if _, err := s.AddPending(ctx, history.Pending{SessionID: a.ID, Turn: n, Kind: "other", Payload: json.RawMessage(`{}`)}); err == nil {
		t.Error("неизвестный вид карточки принят")
	}
	if _, err := s.AddPending(ctx, history.Pending{SessionID: a.ID, Turn: n, Kind: history.PendingQuestion, Payload: json.RawMessage(`{`)}); err == nil {
		t.Error("битая карточка принята")
	}
	if _, err := s.CreateSession(ctx, history.Session{}); err == nil {
		t.Error("сессия без репозитория принята")
	}
	if msgs, err := s.Messages(ctx, a.ID); err != nil || len(msgs) != 0 {
		t.Errorf("после отказов: %v, %v", msgs, err)
	}
	if got := hstGet(t, s, a.ID); !got.UpdatedAt.Equal(before.UpdatedAt) {
		t.Error("отказ изменил время сессии")
	}
}

func TestHistoryTurnRules(t *testing.T) {
	ctx := context.Background()
	s := hstStore(t)
	a := hstSession(t, s, history.Session{})
	b := hstSession(t, s, history.Session{})
	n := hstTurn(t, s, a.ID)
	if _, err := s.StartTurn(ctx, a.ID, "", false); !errors.Is(err, history.ErrTurnRunning) {
		t.Fatalf("второй ход: %v", err)
	}
	if hstTurn(t, s, b.ID) != 1 {
		t.Error("номера ходов общие на все диалоги")
	}
	for _, st := range []history.TurnState{history.TurnRunning, "", "other"} {
		if err := s.FinishTurn(ctx, a.ID, n, st, ""); err == nil {
			t.Errorf("FinishTurn(%q) принят", st)
		}
	}
	add := func(id string, turn int) {
		if _, err := s.AddPending(ctx, history.Pending{SessionID: id, Turn: turn, Kind: history.PendingCommand, Payload: json.RawMessage(`{}`)}); err != nil {
			t.Fatal(err)
		}
	}
	add(a.ID, n)
	add(b.ID, 1)
	hstFinish(t, s, a.ID, n, history.TurnStopped)
	if p, err := s.OpenPending(ctx, a.ID); err != nil || len(p) != 0 {
		t.Errorf("карточки остановленного хода: %v, %v", p, err)
	}
	if p, err := s.OpenPending(ctx, b.ID); err != nil || len(p) != 1 {
		t.Errorf("карточки другого диалога: %v, %v", p, err)
	}
	for _, num := range []int{n, 5} {
		if err := s.FinishTurn(ctx, a.ID, num, history.TurnDone, ""); !errors.Is(err, history.ErrTurnNotRunning) {
			t.Errorf("FinishTurn(%d) не идущего хода: %v", num, err)
		}
	}
	for i, st := range []history.TurnState{history.TurnDone, history.TurnLimit, history.TurnFailed, history.TurnInterrupted} {
		num := hstTurn(t, s, a.ID)
		if num != i+2 {
			t.Errorf("номер хода %d, нужно %d", num, i+2)
		}
		hstFinish(t, s, a.ID, num, st)
	}
	turns, err := s.Turns(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, x := range turns {
		got = append(got, fmt.Sprintf("%d:%s", x.Number, x.State))
	}
	if want := "1:stopped 2:done 3:limit 4:failed 5:interrupted"; strings.Join(got, " ") != want {
		t.Errorf("ходы: %v, нужно %s", got, want)
	}
	if x, err := s.Turns(ctx, b.ID); err != nil || len(x) != 1 || x[0].State != history.TurnRunning || !x[0].EndedAt.IsZero() {
		t.Errorf("идущий ход: %+v, %v", x, err)
	}
}

func TestHistoryPending(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "sessions.db")
	s := hstOpen(t, path)
	a := hstSession(t, s, history.Session{})
	n := hstTurn(t, s, a.ID)
	var ids []int64
	for _, k := range []history.PendingKind{history.PendingQuestion, history.PendingSwarm} {
		p, err := s.AddPending(ctx, history.Pending{SessionID: a.ID, Turn: n, Kind: k, Payload: json.RawMessage(`{"k": "` + string(k) + `"}`)})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, p.ID)
	}
	_ = s.Close()
	s = hstOpen(t, path)
	open, err := s.OpenPending(ctx, a.ID)
	if err != nil || len(open) != 2 {
		t.Fatalf("OpenPending: %v, %v", open, err)
	}
	p := open[0]
	if p.ID != ids[0] || p.SessionID != a.ID || p.Turn != n || p.Kind != history.PendingQuestion ||
		string(p.Payload) != `{"k": "question"}` || p.CreatedAt.IsZero() {
		t.Errorf("карточка: %+v", p)
	}
	if err := s.ResolvePending(ctx, ids[0], json.RawMessage(`{`)); err == nil || errors.Is(err, history.ErrNotFound) {
		t.Errorf("битый ответ: %v", err)
	}
	if err := s.ResolvePending(ctx, ids[0], json.RawMessage(`{"a":1}`)); err != nil {
		t.Fatal(err)
	}
	if err := s.ResolvePending(ctx, ids[0], json.RawMessage(`{"a":2}`)); !errors.Is(err, history.ErrNotFound) {
		t.Errorf("повторный ответ: %v", err)
	}
	if open, err := s.OpenPending(ctx, a.ID); err != nil || len(open) != 1 || open[0].ID != ids[1] {
		t.Errorf("после ответа: %v, %v", open, err)
	}
}

// Сценарий «Аварийное завершение»: база брошена без Close посреди ходов.
func TestHistoryRecover(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "sessions.db")
	s := hstOpen(t, path)
	type row struct {
		pending  []history.PendingKind
		resolved bool
		state    history.TurnState
		open     int
	}
	rows := []row{
		{nil, false, history.TurnInterrupted, 0},
		{[]history.PendingKind{history.PendingCommand}, false, history.TurnInterrupted, 0},
		{[]history.PendingKind{history.PendingQuestion}, false, history.TurnRunning, 1},
		{[]history.PendingKind{history.PendingSwarm}, false, history.TurnRunning, 1},
		{[]history.PendingKind{history.PendingQuestion}, true, history.TurnInterrupted, 0},
	}
	var ids []string
	for _, r := range rows {
		a := hstSession(t, s, history.Session{})
		ids = append(ids, a.ID)
		old := hstTurn(t, s, a.ID)
		hstFinish(t, s, a.ID, old, history.TurnDone)
		n := hstTurn(t, s, a.ID)
		hstSay(t, s, a.ID, n, "user", `"почини"`)
		for _, k := range r.pending {
			p, err := s.AddPending(ctx, history.Pending{SessionID: a.ID, Turn: n, Kind: k, Payload: json.RawMessage(`{}`)})
			if err != nil {
				t.Fatal(err)
			}
			if r.resolved {
				if err := s.ResolvePending(ctx, p.ID, json.RawMessage(`{}`)); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	next := hstOpen(t, path)
	if n, err := next.Recover(ctx); err != nil || n != 3 {
		t.Fatalf("Recover: %d, %v", n, err)
	}
	for i, r := range rows {
		turns, err := next.Turns(ctx, ids[i])
		if err != nil || len(turns) != 2 {
			t.Fatalf("строка %d: %v, %v", i, turns, err)
		}
		if turns[0].State != history.TurnDone || turns[1].State != r.state {
			t.Errorf("строка %d: состояния %s, %s, нужно done, %s", i, turns[0].State, turns[1].State, r.state)
		}
		if turns[1].EndedAt.IsZero() != (r.state == history.TurnRunning) {
			t.Errorf("строка %d: окончание %v", i, turns[1].EndedAt)
		}
		if p, err := next.OpenPending(ctx, ids[i]); err != nil || len(p) != r.open {
			t.Errorf("строка %d: карточек %d, нужно %d (%v)", i, len(p), r.open, err)
		}
		if m, err := next.Messages(ctx, ids[i]); err != nil || len(m) != 1 {
			t.Errorf("строка %d: сообщения %v, %v", i, m, err)
		}
	}
	if n, err := next.Recover(ctx); err != nil || n != 0 {
		t.Errorf("второй Recover: %d, %v", n, err)
	}
}

func TestHistoryCompactions(t *testing.T) {
	ctx := context.Background()
	s := hstStore(t)
	a := hstSession(t, s, history.Session{})
	b := hstSession(t, s, history.Session{})
	n := hstTurn(t, s, a.ID)
	m1 := hstSay(t, s, a.ID, n, "user", `"1"`)
	m2 := hstSay(t, s, a.ID, n, "assistant", `"2"`)
	if _, ok, err := s.LastCompaction(ctx, a.ID); ok || err != nil {
		t.Fatalf("сжатие без записей: %v, %v", ok, err)
	}
	for i, up := range []int64{m1.ID, m2.ID} {
		c, err := s.AddCompaction(ctx, history.Compaction{SessionID: a.ID, UpTo: up, Content: json.RawMessage(fmt.Sprintf(`[{"n": %d}]`, i))})
		if err != nil || c.ID == 0 {
			t.Fatalf("AddCompaction: %+v, %v", c, err)
		}
	}
	c, ok, err := s.LastCompaction(ctx, a.ID)
	if err != nil || !ok || c.UpTo != m2.ID || string(c.Content) != `[{"n": 1}]` || c.SessionID != a.ID || c.CreatedAt.IsZero() {
		t.Errorf("LastCompaction: %+v, %v, %v", c, ok, err)
	}
	if _, ok, err := s.LastCompaction(ctx, b.ID); ok || err != nil {
		t.Errorf("чужое сжатие: %v, %v", ok, err)
	}
	if _, err := s.AddCompaction(ctx, history.Compaction{SessionID: b.ID, UpTo: m1.ID, Content: json.RawMessage(`[]`)}); !errors.Is(err, history.ErrNotFound) {
		t.Errorf("сжатие до чужого сообщения: %v", err)
	}
}

// Сценарий «Данные более новой версии».
func TestHistoryNewerVersionUntouched(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, "sessions.db")
	s := hstOpen(t, path)
	hstSession(t, s, history.Session{})
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	var v int
	if err := db.QueryRow("PRAGMA user_version").Scan(&v); err != nil || v != history.SchemaVersion {
		t.Fatalf("версия схемы %d, %v", v, err)
	}
	if _, err := db.Exec(fmt.Sprintf("PRAGMA user_version = %d", history.SchemaVersion+1)); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := history.Open(ctx, path, nil); !errors.Is(err, history.ErrSchemaTooNew) {
		if got != nil {
			_ = got.Close()
		}
		t.Fatalf("Open более новой базы: %v", err)
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) {
		t.Errorf("файл изменён (%v)", err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Errorf("рядом появились файлы: %v", entries)
	}
}

func TestHistoryConcurrentWrites(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "sessions.db")
	// Два хранилища одного файла, открытые одновременно: и миграция, и записи не теряются.
	stores := make([]*history.Store, 2)
	var wg sync.WaitGroup
	for i := range stores {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s, err := history.Open(ctx, path, nil)
			if err != nil {
				t.Errorf("Open: %v", err)
				return
			}
			stores[i] = s
		}()
	}
	wg.Wait()
	if t.Failed() {
		return
	}
	for _, s := range stores {
		defer s.Close()
	}
	a := hstSession(t, stores[0], history.Session{})
	n := hstTurn(t, stores[0], a.ID)
	for g := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 10 {
				if _, err := stores[g%2].AppendMessage(ctx, history.Message{SessionID: a.ID, Turn: n, Role: "user", Content: json.RawMessage(`"x"`)}); err != nil {
					t.Errorf("AppendMessage: %v", err)
				}
			}
		}()
	}
	wg.Wait()
	msgs, err := stores[0].Messages(ctx, a.ID)
	if err != nil || len(msgs) != 80 {
		t.Fatalf("сообщений %d, %v", len(msgs), err)
	}
	for i := 1; i < len(msgs); i++ {
		if msgs[i].ID <= msgs[i-1].ID {
			t.Fatal("порядок сообщений нарушен")
		}
	}
}

func TestPersistentRecoveryClosesRemoteCards(t *testing.T) {
	ctx := context.Background()
	st := hstOpen(t, filepath.Join(t.TempDir(), "sessions.db"))
	for _, kind := range []history.PendingKind{history.PendingQuestion, history.PendingSwarm} {
		x := hstSession(t, st, history.Session{})
		turn := hstTurn(t, st, x.ID)
		_, e := st.AddPending(ctx, history.Pending{SessionID: x.ID, Turn: turn, Kind: kind, Payload: json.RawMessage(`{"openfibe_remote":true}`)})
		if e != nil {
			t.Fatal(e)
		}
		if count, e := st.Recover(ctx); e != nil || count != 1 {
			t.Fatal(count, e)
		}
		if open, e := st.OpenPending(ctx, x.ID); e != nil || len(open) > 0 {
			t.Fatal(open, e)
		}
	}
}
