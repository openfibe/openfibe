package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/native/tools"
)

// Виды вопроса.
const (
	QuestionSingle = "single"
	QuestionMulti  = "multi"
	QuestionText   = "text"
)

const maxQuestions = 4

// declinedText — результат ask_user и причина конца хода при отказе отвечать.
const declinedText = "the user declined to answer"

// Option — вариант ответа.
type Option struct {
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
	Recommended bool   `json:"recommended,omitempty"`
}

// Question — вопрос оркестратора.
type Question struct {
	Question string   `json:"question"`
	Kind     string   `json:"kind"`
	Options  []Option `json:"options,omitempty"`
}

// QuestionCard — содержимое карточки history.PendingQuestion.
type QuestionCard struct {
	Recovery  *recoveryGuard `json:"recovery,omitempty"`
	StopRun   int64          `json:"stop_run,omitempty"`
	ToolUseID string         `json:"tool_use_id"`
	Questions []Question     `json:"questions"`
}

// Answer — ответ на один вопрос: номера вариантов и свой текст.
type Answer struct {
	Selected []int
	Text     string
}

// askUserSpec — инструмент вопросов.
var askUserSpec = tools.Spec{
	Name: "ask_user",
	Description: "Ask the user from one to four questions when the task is unclear and the answer changes what you do. " +
		"The turn waits for the answer. The user can always answer a question with their own text instead of an option, so do not add an option like \"Other\".",
	InputSchema: json.RawMessage(`{"type":"object","properties":{"questions":{"type":"array","minItems":1,"maxItems":4,"items":{"type":"object","properties":{` +
		`"question":{"type":"string"},` +
		`"kind":{"type":"string","enum":["single","multi","text"],"description":"single: one option; multi: any number of options; text: free text without options"},` +
		`"options":{"type":"array","description":"two or more options for single and multi","items":{"type":"object","properties":{` +
		`"label":{"type":"string"},"description":{"type":"string"},"recommended":{"type":"boolean","description":"mark at most one option"}},"required":["label"]}}},` +
		`"required":["question","kind"]}}},"required":["questions"]}`),
}

// parseQuestions разбирает и проверяет вход ask_user; ошибка уходит модели.
func parseQuestions(input json.RawMessage) ([]Question, error) {
	var in struct {
		Questions []Question `json:"questions"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return nil, fmt.Errorf("invalid ask_user input: %w", err)
	}
	if n := len(in.Questions); n < 1 || n > maxQuestions {
		return nil, fmt.Errorf("invalid ask_user input: from 1 to %d questions are allowed, got %d", maxQuestions, n)
	}
	for i, q := range in.Questions {
		if err := checkQuestion(q); err != nil {
			return nil, fmt.Errorf("invalid ask_user input: question %d: %w", i+1, err)
		}
	}
	return in.Questions, nil
}

func checkQuestion(q Question) error {
	if strings.TrimSpace(q.Question) == "" {
		return errors.New("text is empty")
	}
	switch q.Kind {
	case QuestionText:
		if len(q.Options) > 0 {
			return errors.New("a text question has no options")
		}
		return nil
	case QuestionSingle, QuestionMulti:
	default:
		return fmt.Errorf("unknown kind %q", q.Kind)
	}
	if len(q.Options) < 2 {
		return errors.New("at least two options are required")
	}
	seen := map[string]bool{}
	recommended := 0
	for _, o := range q.Options {
		label := strings.TrimSpace(o.Label)
		if label == "" || seen[label] {
			return errors.New("option labels must be different and not empty")
		}
		seen[label] = true
		if o.Recommended {
			recommended++
		}
	}
	if recommended > 1 {
		return errors.New("only one option can be recommended")
	}
	return nil
}

// question показывает карточку вопроса; ошибка — результат инструмента для модели.
func (r *turnRun) question(c toolCall) error {
	qs, err := parseQuestions(c.Input)
	if err != nil {
		return err
	}
	r.d.mu.Lock()
	defer r.d.mu.Unlock()
	_, err = r.card(history.PendingQuestion, QuestionCard{ToolUseID: c.ID, Questions: qs})
	return err
}

// given — ответ на вопрос в том виде, в каком его получает модель.
type given struct {
	Question string   `json:"question"`
	Selected []string `json:"selected,omitempty"`
	Text     string   `json:"text,omitempty"`
}

// checkAnswers сверяет ответы с вопросами.
func checkAnswers(qs []Question, answers []Answer) ([]given, error) {
	if len(answers) != len(qs) {
		return nil, fmt.Errorf("every question needs an answer: %d questions, %d answers", len(qs), len(answers))
	}
	out := make([]given, len(qs))
	for i, q := range qs {
		a := answers[i]
		g := given{Question: q.Question, Text: strings.TrimSpace(a.Text)}
		seen := map[int]bool{}
		for _, n := range a.Selected {
			if n < 0 || n >= len(q.Options) || seen[n] {
				return nil, fmt.Errorf("question %d: wrong option %d", i+1, n)
			}
			seen[n] = true
			g.Selected = append(g.Selected, q.Options[n].Label)
		}
		if len(g.Selected) == 0 && g.Text == "" {
			return nil, fmt.Errorf("question %d is not answered", i+1)
		}
		if q.Kind == QuestionSingle && (len(g.Selected) > 1 || len(g.Selected) == 1 && g.Text != "") {
			return nil, fmt.Errorf("question %d: choose one option or write your own answer", i+1)
		}
		out[i] = g
	}
	return out, nil
}

// lockQuestion возвращает диалог со взятым d.mu и его открытую карточку вопроса;
// цикл, показавший её, к этому времени вышел.
func (s *Service) lockQuestion(ctx context.Context, id string, card int64) (*dialog, QuestionCard, error) {
	d, err := s.lock(ctx, id)
	if err != nil {
		return nil, QuestionCard{}, err
	}
	var c QuestionCard
	read := func() error {
		p, err := s.openCard(ctx, d, card, history.PendingQuestion)
		if err == nil {
			err = json.Unmarshal(p.Payload, &c)
		}
		return err
	}
	// Карточка видна раньше, чем вышел цикл; перепроверка — после ожидания.
	// Вызов claude, ждущий ответа, — не цикл, который надо дождаться (§6).
	err = read()
	if err == nil && d.cancel != nil && !d.waitsFor(c.ToolUseID) {
		if err = d.waitLoop(ctx, nil); err == nil {
			err = read()
		}
	}
	if err != nil {
		d.mu.Unlock()
		return nil, QuestionCard{}, err
	}
	return d, c, nil
}

// Answer отвечает на карточку вопроса и продолжает ход.
func (s *Service) Answer(ctx context.Context, id string, card int64, answers []Answer) error {
	d, c, err := s.lockQuestion(ctx, id, card)
	if err != nil {
		return err
	}
	var model turnModel
	// Загрузка профиля может ждать сеть. После неё повторно проверяем,
	// что пользователь не остановил ход и карточка всё ещё открыта.
	guard := c.Recovery
	if !d.waitsFor(c.ToolUseID) {
		turn := d.turn
		d.mu.Unlock()
		if guard != nil && guard.Profile != "" {
			model, err = s.recoveryModel(ctx, id, history.Follow{Profile: guard.Profile, ProfileKey: guard.ProfileKey})
			model.automatic, model.recovering, model.recoveryGuard = true, true, guard
		} else {
			model, err = s.model(ctx, id)
			model.recoveryGuard = guard
		}
		current, cardNow, lockErr := s.lockQuestion(ctx, id, card)
		if lockErr != nil {
			return lockErr
		}
		if current != d || turn != current.turn || cardNow.ToolUseID != c.ToolUseID {
			current.mu.Unlock()
			return errors.New("question changed while preparing the answer")
		}
		c = cardNow
	}
	defer d.mu.Unlock()
	code := "turn_failed"
	if guard != nil {
		if guard.Profile != "" || err == nil {
			code = "recovery_blocked"
		}
		if err == nil {
			err = s.verifyRecovery(ctx, id, guard)
		}
	} else if rec := d.follow.Recovery; rec != nil && rec.Delivered && (rec.Turn == d.turn || rec.Turn == 0) {
		code = "recovery_blocked"
		err = errors.Join(err, errors.New("stop the recovery turn without a saved checkpoint before resuming"))
	}
	if err != nil {
		return fmt.Errorf("answer question: %w", errors.Join(err, s.pauseFollow(d, code, err.Error())))
	}
	out, err := checkAnswers(c.Questions, answers)
	if err != nil {
		return err
	}
	result := map[string][]given{"answers": out}
	if err := s.resolve(d, card, result); err != nil {
		return err
	}
	raw, err := json.Marshal(result)
	if err != nil {
		return fmt.Errorf("build answer: %w", err)
	}
	if c.StopRun > 0 {
		if len(out) == 1 && len(out[0].Selected) == 1 && out[0].Selected[0] == fmt.Sprintf("Stop run %d", c.StopRun) {
			if err := s.stopRunLocked(ctx, d, c.StopRun); err != nil {
				raw = []byte(err.Error())
			} else {
				raw = []byte("stopped")
			}
		} else if len(out) == 1 && len(out[0].Selected) == 1 && out[0].Selected[0] == fmt.Sprintf("Decline run %d", c.StopRun) {
			// Отказ от предложенного прогона: блокировка диалога уже взята.
			if err := s.rejectRunLocked(ctx, d, c.StopRun, "", true); err != nil {
				raw = []byte(err.Error())
			} else {
				raw = []byte("declined")
			}
		} else {
			raw = append([]byte("the user declined: "), raw...)
		}
	}
	saved, err := s.append(d, history.Message{Role: "user", Content: resultContent(c.ToolUseID, string(raw), false)})
	if err != nil {
		return errors.Join(err, s.failCard(d, c.ToolUseID, err))
	}
	return s.proceed(d, c.ToolUseID, claudeAnswer{content: string(raw), msg: saved.ID}, model)
}

// Reject отклоняет вопросы и заканчивает ход.
func (s *Service) Reject(ctx context.Context, id string, card int64) error {
	d, c, err := s.lockQuestion(ctx, id, card)
	if err != nil {
		return err
	}
	defer d.mu.Unlock()
	if err := s.resolve(d, card, nil); err != nil {
		return err
	}
	saved, err := s.append(d, history.Message{Role: "user", Content: resultContent(c.ToolUseID, declinedText, true)})
	if err == nil && d.waitsFor(c.ToolUseID) {
		// Ход кончит цикл claude, сняв процесс.
		return s.proceed(d, c.ToolUseID, claudeAnswer{content: declinedText, isError: true, msg: saved.ID, stop: true}, turnModel{})
	}
	if err != nil {
		return errors.Join(err, s.failCard(d, c.ToolUseID, err))
	}
	return s.finish(d, history.TurnStopped, declinedText)
}
