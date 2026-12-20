package chat

// paid-reading-delegation 1.1–3.1: новый текст paidReadingPrompt, описание explore,
// единая классификация чтения и итог диалога (usageOf). Спека chat-sessions
// «Платный оркестратор отдаёт чтение субагентам», «Описание поиска называет цену»,
// «Доля поиска в итоге диалога», design §1 и §4.

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/config"
)

// Сценарий «Платный оркестратор отдаёт чтение субагентам» (1.1): указание говорит,
// что чтение платное, а субагенты бесплатны; изучение проекта по умолчанию идёт
// через субагентов; сам оркестратор читает только правимый файл или точный текст;
// порога в числе файлов или команд промпт не называет.
func TestPaidReadingPromptText(t *testing.T) {
	t.Parallel()
	for _, want := range []string{
		"your own reading is paid", // фраза сохраняется
		"free local model",
		"explore",
		"by default",
		"getting to know",
		"finding where",
		"several files",
		"hypothes", // проверка гипотез
		"only",     // сам — только правимый файл или точный текст
		"edit",
		"exact text",
	} {
		if !strings.Contains(paidReadingPrompt, want) {
			t.Errorf("в указании нет %q:\n%s", want, paidReadingPrompt)
		}
	}
	// «Порога в числе файлов или команд промпт MUST NOT называть».
	if m := regexp.MustCompile(`[0-9]`).FindString(paidReadingPrompt); m != "" {
		t.Errorf("числовой порог %q в указании:\n%s", m, paidReadingPrompt)
	}
	for _, bad := range []string{"a couple", "more than"} {
		if strings.Contains(paidReadingPrompt, bad) {
			t.Errorf("порог %q в указании:\n%s", bad, paidReadingPrompt)
		}
	}
}

// Условие указания сохраняется: платный оркестратор с доступным explore; у
// бесплатного и без субагентов указания нет.
func TestPaidReadingPromptGating(t *testing.T) {
	t.Parallel()
	sc := scout{name: "stand"}
	paid := config.Profile{Kind: config.KindClaudeSub, Lane: config.LanePaid}
	free := config.Profile{Kind: config.KindLocalStand, Lane: config.LaneFree}
	for name, tc := range map[string]struct {
		m    turnModel
		want bool
	}{
		"платный с субагентами":    {turnModel{mode: ModeBuild, profile: paid, scout: sc}, true},
		"платный в Plan":           {turnModel{mode: ModePlan, profile: paid, scout: sc}, true},
		"платный без субагентов":   {turnModel{mode: ModeBuild, profile: paid}, false},
		"бесплатный с субагентами": {turnModel{mode: ModeBuild, profile: free, scout: sc}, false},
	} {
		got := systemPrompt(tc.m)
		has := strings.Contains(got, "your own reading is paid")
		if has != tc.want {
			t.Errorf("%s: указание %v, ждали %v:\n%s", name, has, tc.want, got)
		}
	}
}

// Сценарий «Описание у всех оркестраторов» (1.2): описание explore называет
// бесплатную локальную модель; описание одно для всех видов оркестратора
// (exploreSpec — единая переменная ядра).
func TestExploreSpecNamesFreeLocalModel(t *testing.T) {
	t.Parallel()
	desc := exploreSpec.Description
	for _, want := range []string{"free local model", "subagent"} {
		if !strings.Contains(desc, want) {
			t.Errorf("в описании explore нет %q:\n%s", want, desc)
		}
	}
}

// prdBlock — блок tool_use вызова инструмента для истории сообщений.
func prdBlock(name string, input map[string]string) json.RawMessage {
	in, _ := json.Marshal(input)
	return mustJSON(map[string]any{"type": "tool_use", "id": name, "name": name, "input": json.RawMessage(in)})
}

// prdMsgs — сообщение ответа модели с вызовами.
func prdMsgs(blocks ...json.RawMessage) []history.Message {
	raw := make([]json.RawMessage, len(blocks))
	copy(raw, blocks)
	return []history.Message{{Turn: 1, Role: "assistant", Model: "paid", Content: mustJSON(raw)}}
}

// Таблица классификации чтения (2.1): read_file, grep, glob и terminal по белому
// списку readonly; cat и git status — чтение, go test и git commit — нет.
func TestPaidReadsClassification(t *testing.T) {
	t.Parallel()
	turns := []history.Turn{{Number: 1, Model: "paid", Paid: true}}
	for _, tc := range []struct {
		name string
		call json.RawMessage
		want int
	}{
		{"read_file", prdBlock("read_file", map[string]string{"path": "a.go"}), 1},
		{"grep", prdBlock("grep", map[string]string{"pattern": "func"}), 1},
		{"glob", prdBlock("glob", map[string]string{"pattern": "*.go"}), 1},
		{"terminal cat", prdBlock("terminal", map[string]string{"command": "cat a.go"}), 1},
		{"terminal git status", prdBlock("terminal", map[string]string{"command": "git status"}), 1},
		{"terminal ls", prdBlock("terminal", map[string]string{"command": "ls"}), 1},
		{"terminal git diff", prdBlock("terminal", map[string]string{"command": "git diff"}), 1},
		{"terminal git status --short", prdBlock("terminal", map[string]string{"command": "git status --short"}), 1},
		{"terminal go test", prdBlock("terminal", map[string]string{"command": "go test ./..."}), 0},
		{"terminal git commit", prdBlock("terminal", map[string]string{"command": "git commit -m x"}), 0},
		{"terminal git add", prdBlock("terminal", map[string]string{"command": "git add ."}), 0},
		{"terminal составная", prdBlock("terminal", map[string]string{"command": "cat a.go && git status"}), 0},
		{"write_file", prdBlock("write_file", map[string]string{"path": "a.go", "content": "x"}), 0},
		{"edit_file", prdBlock("edit_file", map[string]string{"path": "a.go", "old_string": "a", "new_string": "b"}), 0},
		{"explore", prdBlock("explore", map[string]string{"title": "t", "prompt": "p"}), 0},
		{"ask_user", prdBlock("ask_user", map[string]string{"question": "?"}), 0},
		{"web_fetch", prdBlock("web_fetch", map[string]string{"url": "https://x"}), 0},
	} {
		u := usageOf(turns, prdMsgs(tc.call), nil, nil, nil)
		if u.PaidReads != tc.want {
			t.Errorf("%s: чтений %d, нужно %d", tc.name, u.PaidReads, tc.want)
		}
	}
}

// Сценарии «Итог чтения», «Сорванное поручение» и «Только бесплатные ходы» (3.1):
// поручения — строки agents с ролью explore платных ходов, чем бы задача ни
// закончилась; без платных ходов оба числа — ноль.
func TestPaidExploreTasksCount(t *testing.T) {
	t.Parallel()
	turns := []history.Turn{
		{Number: 1, Model: "paid", Paid: true},
		{Number: 2, Model: "local", Paid: false},
	}
	agents := []history.Agent{
		{SessionID: "s", Turn: 1, Role: RoleExplore, Model: "local", State: history.TurnDone},
		{SessionID: "s", Turn: 1, Role: RoleExplore, Model: "local", State: history.TurnFailed}, // сбой — в счёт
		{SessionID: "s", Turn: 1, Role: RoleExplore, Model: "local", State: history.TurnStopped},
		{SessionID: "s", Turn: 1, Role: RoleOrchestrator, Model: "paid"},                      // оркестратор — не поручение
		{SessionID: "s", Turn: 2, Role: RoleExplore, Model: "local", State: history.TurnDone}, // бесплатный ход — не в счёт
	}
	if u := usageOf(turns, nil, nil, agents, nil); u.PaidExploreTasks != 3 || u.PaidReads != 0 {
		t.Errorf("поручения платного хода: %+v", u)
	}
	free := []history.Turn{{Number: 2, Model: "local", Paid: false}}
	if u := usageOf(free, nil, nil, agents[4:], nil); u.PaidExploreTasks != 0 {
		t.Errorf("только бесплатные ходы: %+v", u)
	}
}

// Сценарий «Откат» (3.1): откат итог не уменьшает — убранное сообщение входит.
func TestPaidReadsKeepReverted(t *testing.T) {
	t.Parallel()
	turns := []history.Turn{{Number: 1, Model: "paid", Paid: true}}
	msgs := prdMsgs(prdBlock("read_file", map[string]string{"path": "a.go"}), prdBlock("grep", map[string]string{"pattern": "x"}))
	msgs[0].RevertedBy = 2
	if u := usageOf(turns, msgs, nil, nil, nil); u.PaidReads != 2 {
		t.Errorf("итог после отката: %+v", u)
	}
}
