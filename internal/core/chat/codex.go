package chat

// Ход с ChatGPT (codex-subscription 4.4–4.6, design §6): цикл ведёт codex
// app-server, а инструменты fibe он получает от MCP-сервера хода. Пересказ,
// исполнение вызовов, карточки и запись — общие с ходом Claude (external.go).

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/codex"
	"github.com/openfibe/openfibe/internal/core/config"

	"github.com/openfibe/openfibe/internal/core/mcpserve"
	"github.com/openfibe/openfibe/internal/core/native"
)

// codexCodeCall — приставка номера у вызова из исполнителя кода: он начинается после
// учёта токенов своего ответа, а прямой вызов модели — до него.
const codexCodeCall = "exec-"

// codexMissing — почему codex профиля p не запустить; "" — запускается.
func codexMissing(p config.Profile) string {
	if _, err := codex.Find(p.Program); err != nil {
		return err.Error()
	}
	return ""
}

// codexRun — разбор событий хода; событие приходит из одной горутины.
type codexRun struct {
	r     *turnRun
	tools []string       // объявленные инструменты
	reply int            // номер собираемого ответа модели
	calls bool           // в нём были вызовы
	last  claudeMessage  // учёт предыдущего, законченного ответа
	items map[string]int // элемент потока → номер блока для окна
}

// codexOnce — один запуск codex; fresh — не продолжать прежнюю сессию.
func (r *turnRun) codexOnce(fresh bool) (history.TurnState, string, error) {
	if status, ok := r.diagSink().(interface{ Failed() bool }); ok {
		warn := func() { r.notice("cannot record tool diagnostics: journal unavailable") }
		if status.Failed() {
			warn()
		} else {
			defer func() {
				if status.Failed() {
					warn()
				}
			}()
		}
	}
	all, err := r.s.opts.Store.Messages(context.Background(), r.d.id)
	if err != nil {
		return "", "", err
	}
	msgs := live(all)
	system := systemPrompt(r.model) + `

Codex native sandbox and approval settings govern native actions. OpenFibe exposes separate MCP tools through fibe, subject to OpenFibe permissions and explicit environment and user restrictions. Native read-only alone does not establish that fibe cannot write. Use available fibe write_file, edit_file and terminal for authorized project work, including checks and requested Git operations. Let OpenFibe handle confirmation. Do not delegate available actions to the user. Respect tool errors and denials, report the specific reason and never bypass a restriction through another tool or command.`
	prompt, images, link, resume, err := r.claudePlan(all, msgs, fingerprint(system), fresh)
	if err != nil {
		return "", "", err
	}
	dir, err := os.MkdirTemp("", "fibe-codex-")
	if err != nil {
		return "", "", fmt.Errorf("prepare codex run: %w", err)
	}
	defer os.RemoveAll(dir)
	prompt, paths, err := r.codexInput(dir, prompt, images)
	if err != nil {
		return "", "", err
	}
	tools := r.claudeTools()
	// Диагностика отмен: приёмник подключается конструктором StartDiag и работает
	// только при OPENFIBE_TOOL_DIAGNOSTICS=1; иначе сервер прежний.
	srv, err := mcpserve.StartDiag(context.Background(), tools, r.mcpCall, r.diagID, r.serverSink())
	if err != nil {
		return "", "", err
	}
	defer srv.Close()
	if len(msgs) > 0 {
		link.Synced = msgs[len(msgs)-1].ID // codex узнаёт всё до этого места из сессии или пересказа
	}

	turnCtx := r.ctx
	runCtx, stop := context.WithCancelCause(turnCtx)
	defer stop(nil)
	// Снятый процесс ещё может прислать вызов: сервер закрывается вместе с ходом.
	context.AfterFunc(runCtx, func() { _ = srv.Close() })
	cl := &claudeRun{program: "codex", link: link, stop: stop, recorded: map[string]int64{}, answered: map[string]bool{},
		steps: r.steps(msgs), counted: true}
	cl.att = r.planOrchestratorAttempt()
	cl.cond = sync.NewCond(&cl.mu)
	r.cl, r.ctx = cl, runCtx
	defer func() { r.cl, r.ctx = nil, turnCtx }()

	cx := &codexRun{r: r, items: map[string]int{}}
	for _, t := range tools {
		cx.tools = append(cx.tools, t.Name)
	}
	o := codex.TurnOptions{Program: r.model.profile.Program, Dir: r.model.repo, Model: r.model.profile.Model, System: system,
		Sandbox: r.model.profile.CodexSandbox, ApprovalPolicy: r.model.profile.CodexApprovalPolicy,
		Text: prompt, Images: paths, Tools: srv, OnStart: cx.start, OnEvent: cx.event}
	if resume {
		o.Resume = link.ClaudeID
	}
	r.act("")
	// Граница транспорта попыток: запуск процесса — фактическая отправка.
	o.OnSend = func() { r.confirmOrchestrator(cl) }
	res, runErr := codex.RunTurn(runCtx, o)
	cl.stderr = []byte(res.Stderr)
	if err := r.claudeFlush(); err != nil { // codex вышел посреди ответа
		cl.fail(err)
	}
	lost := errors.Is(runErr, codex.ErrNoSession)
	cl.mu.Lock()
	if runErr != nil && !lost && runCtx.Err() == nil && cl.err == nil {
		cl.err = runErr
	}
	if res.Done {
		cl.result = &claudeResult{isError: res.Fail != "", text: res.Fail}
	}
	cl.mu.Unlock()
	stop(nil)
	_ = srv.Close() // после него вызовов нет: r.abort читается без гонок
	return r.claudeEnd(turnCtx, runCtx, resume, nil)
}

// start запоминает начатую сессию.
func (cx *codexRun) start(session string) {
	cl := cx.r.cl
	cl.mu.Lock()
	cl.started = true
	cl.link.ClaudeID = session
	link := cl.link
	cl.mu.Unlock()
	if err := cx.r.s.opts.Store.SetClaudeLink(context.Background(), link); err != nil {
		cl.fail(err)
	}
}

func (cx *codexRun) event(ev codex.Event) {
	r := cx.r
	var err error
	switch ev.Kind {
	case codex.EventText:
		r.delta(native.StreamEvent{Kind: native.StreamText, Index: cx.index(ev.Item), Text: ev.Text})
	case codex.EventThinking:
		r.delta(native.StreamEvent{Kind: native.StreamThinking, Index: cx.index(ev.Item), Text: ev.Text})
	case codex.EventReply:
		if strings.TrimSpace(ev.Text) != "" {
			cx.add(textContentBlock(ev.Text))
		}
	case codex.EventCall:
		err = cx.call(ev)
	case codex.EventCallDone:
		err = cx.callDone(ev)
	case codex.EventUsage:
		err = cx.usage(ev)
	}
	if err != nil {
		r.cl.fail(err)
	}
}

func (cx *codexRun) index(item string) int {
	i, ok := cx.items[item]
	if !ok {
		i = len(cx.items)
		cx.items[item] = i
	}
	return i
}

// add добавляет блок собираемому ответу.
func (cx *codexRun) add(b json.RawMessage) {
	cl := cx.r.cl
	cl.mu.Lock()
	defer cl.mu.Unlock()
	if cl.pending == nil {
		cl.pending = &claudeMessage{id: replyID(cx.reply)}
	}
	cl.pending.blocks = append(cl.pending.blocks, b)
}

func replyID(n int) string { return fmt.Sprintf("reply-%d", n) }

func (cx *codexRun) call(ev codex.Event) error {
	if !slices.Contains(cx.tools, ev.Name) {
		return nil // такого инструмента fibe не давал: вызов отклонит сам сервер
	}
	b := mustJSON(map[string]any{"type": "tool_use", "id": ev.Item, "name": ev.Name, "input": ev.Input})
	if strings.HasPrefix(ev.Item, codexCodeCall) && cx.last.id != "" {
		part := cx.last
		part.blocks = []json.RawMessage{b}
		return cx.r.claudeRecord(&part)
	}
	cx.calls = true
	cx.add(b)
	return nil
}

// callDone записывает результат вызова, на который ответил не fibe: иначе он остался
// бы в истории незаконченным.
func (cx *codexRun) callDone(ev codex.Event) error {
	r, cl := cx.r, cx.r.cl
	recorded := func() bool {
		cl.mu.Lock()
		defer cl.mu.Unlock()
		_, ok := cl.recorded[ev.Item]
		return ok
	}
	if !recorded() {
		if err := r.claudeFlush(); err != nil {
			return err
		}
		if !recorded() {
			return nil
		}
	}
	if !cl.claim(ev.Item) {
		return nil
	}
	saved, err := r.append(history.Message{Role: "user", Content: resultContent(ev.Item, ev.Text, ev.IsError)})
	if err != nil {
		return err
	}
	return r.claudeSynced(saved.ID)
}

// usage заканчивает ответ модели: учёт у codex приходит на каждый запрос к ней.
func (cx *codexRun) usage(ev codex.Event) error {
	r, cl := cx.r, cx.r.cl
	r.claudeLearnWindow(ev.Window)
	id := ev.Item
	if id == "" {
		id = replyID(cx.reply)
	}
	r.cliPart(id, ev.UsageFields, false)
	cx.last = claudeMessage{id: replyID(cx.reply), usage: native.StreamUsage{InputTokens: ev.InputTokens,
		CacheReadInputTokens: ev.CachedTokens, OutputTokens: ev.OutputTokens}}
	calls, limit := cx.calls, r.s.opts.MaxSteps
	cx.reply, cx.calls = cx.reply+1, false
	cl.mu.Lock()
	if cl.pending != nil {
		cl.pending.usage = cx.last.usage
	}
	cl.steps++
	over := limit > 0 && (cl.steps > limit || calls && cl.steps == limit)
	cl.mu.Unlock()
	if err := r.claudeFlush(); err != nil {
		return err
	}
	return r.claudeLimit(over)
}

// codexInput пишет картинки сообщения файлами в dir: codex берёт их с диска. Отметки
// о непоказанных картинках идут в текст.
func (r *turnRun) codexInput(dir, prompt string, images []json.RawMessage) (string, []string, error) {
	if len(images) == 0 {
		return prompt, nil, nil
	}
	msgs, err := r.withImages([]native.Message{{Role: "user", Content: mustJSON(images)}})
	if err != nil {
		return "", nil, err
	}
	blocks, err := blocksOf(msgs[0].Content)
	if err != nil {
		return "", nil, err
	}
	texts, paths := []string{}, []string(nil)
	if strings.TrimSpace(prompt) != "" {
		texts = append(texts, prompt)
	}
	for i, b := range blocks {
		var x struct {
			Type, Text string
			Source     struct {
				MediaType string `json:"media_type"`
				Data      string
			}
		}
		if err := json.Unmarshal(b, &x); err != nil {
			return "", nil, fmt.Errorf("read message image: %w", err)
		}
		if x.Type != "image" {
			texts = append(texts, x.Text)
			continue
		}
		data, err := base64.StdEncoding.DecodeString(x.Source.Data)
		if err != nil {
			return "", nil, fmt.Errorf("read message image: %w", err)
		}
		path := filepath.Join(dir, fmt.Sprintf("image-%d.%s", i+1, strings.TrimPrefix(x.Source.MediaType, "image/")))
		if err := os.WriteFile(path, data, 0o600); err != nil {
			return "", nil, fmt.Errorf("save message image: %w", err)
		}
		paths = append(paths, path)
	}
	return strings.Join(texts, "\n\n"), paths, nil
}

// codexSummary — сводка диалога моделью codex без инструментов (сжатие).
func (r *turnRun) codexSummary(text string) (_ string, _ native.StreamUsage, resultErr error) {
	begin, part, end := r.summaryUsage()
	defer func() { end(resultErr) }()
	var spent native.StreamUsage
	var summary string
	res, err := codex.RunTurn(r.ctx, codex.TurnOptions{Program: r.model.profile.Program, Dir: r.model.repo,
		Model: r.model.profile.Model, System: summaryPrompt, Text: text, OnSend: begin, OnEvent: func(ev codex.Event) {
			switch ev.Kind {
			case codex.EventReply:
				summary = ev.Text
			case codex.EventUsage:
				part(ev.Item, ev.UsageFields)
				spent.InputTokens += ev.InputTokens
				spent.CacheReadInputTokens += ev.CachedTokens
				spent.OutputTokens += ev.OutputTokens
			}
		}})
	switch {
	case err != nil:
		return "", spent, err
	case !res.Done:
		return "", spent, fmt.Errorf("codex returned no result: %s", res.Stderr)
	case res.Fail != "":
		return "", spent, fmt.Errorf("codex: %s", res.Fail)
	}
	return summary, spent, nil
}
