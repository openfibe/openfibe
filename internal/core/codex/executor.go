package codex

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/gitx"
	"github.com/openfibe/openfibe/internal/core/mcpserve"
	"github.com/openfibe/openfibe/internal/core/native"
	"github.com/openfibe/openfibe/internal/core/native/tools"
	"github.com/openfibe/openfibe/internal/core/proc"
	"github.com/openfibe/openfibe/internal/core/sandbox"
)

// tokenEnv — переменная с токеном инструментов: аргументы процесса видны всем.
const tokenEnv = "FIBE_MCP_TOKEN"

// toolTimeoutSec — срок одного вызова у codex, как у claude: в диалоге вопрос ждёт
// человека внутри вызова, а настоящие сроки держат роль и terminal.
const toolTimeoutSec = 7 * 24 * 60 * 60

const roleInstructions = `You are an OpenFibe agent working in a working copy of a repository.
Work with the project only through the tools of the "fibe" MCP server: your own shell and patch tools are disabled. Paths are relative to the root of the working copy.
Do not run git commit and do not switch branches: the changes stay in the working copy.
Finish with your final answer as the last message.`

// Executor ведёт роли роя на codex exec (design §2).
type Executor struct{}

// New создаёт исполнителя профилей codex_sub.
func New() *Executor { return &Executor{} }

// Run запускает роль. Отказ codex (нет программы, входа, лимит, сбой) — IsError с
// причиной, а не ошибка Go: так же отказывает любой платный агент.
func (e *Executor) Run(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
	started := time.Now()
	timeout := req.Timeout
	if timeout <= 0 && req.Profile.TimeoutMin > 0 {
		timeout = time.Duration(req.Profile.TimeoutMin) * time.Minute
	}
	runCtx := ctx
	if timeout > 0 {
		var cancel context.CancelFunc
		runCtx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}

	where, err := find(req.Profile.Program, appDirs())
	if err == nil {
		err = status(runCtx, where)
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return executor.ExecResult{}, fmt.Errorf("agent codex interrupted: %w", ctxErr)
	}
	if err != nil {
		return executor.ExecResult{ExitCode: -1, IsError: true, AccessDenied: !errors.Is(err, context.DeadlineExceeded), TimedOut: runCtx.Err() != nil || errors.Is(err, context.DeadlineExceeded), ResultText: err.Error(), Duration: time.Since(started)}, nil
	}

	if req.RequireModel {
		return requiredTurn(runCtx, req, started)
	}
	r := &roleRun{req: req, slot: make(chan struct{}, 1), allowed: map[string]bool{}}

	r.ctx, r.stop = context.WithCancelCause(runCtx)
	defer r.stop(nil)
	opts := tools.Options{Root: req.WorkDir, Mode: req.Mode, Sandbox: req.Sandbox, Toolchain: req.Toolchain}
	if req.Queue != nil {
		opts.Queue = r.waitTurn
	}
	if r.set, err = tools.New(opts); err != nil {
		return executor.ExecResult{}, fmt.Errorf("codex executor: tool set: %w", err)
	}
	var list []mcpserve.Tool
	for _, s := range r.set.Specs() {
		if s.Name == "attempt_completion" { // ход кончает сам codex
			continue
		}
		r.allowed[s.Name] = true
		list = append(list, mcpserve.Tool{Name: s.Name, Description: s.Description, InputSchema: s.InputSchema})
	}
	srv, err := mcpserve.Start(list, r.call)
	if err != nil {
		return executor.ExecResult{}, fmt.Errorf("codex executor: %w", err)
	}
	defer func() { _ = srv.Close() }()
	// Снятие процесса сначала обрывает идущие вызовы (design §3).
	defer context.AfterFunc(r.ctx, func() { _ = srv.Close() })()

	args, cleanup, err := execArgs(req, srv.URL)
	if err != nil {
		return executor.ExecResult{}, err
	}
	defer cleanup()
	// codex сам зовёт git: программы из настроек репозитория он запускать не должен.
	env, err := gitx.GuardEnv(r.ctx, req.WorkDir, processEnv(req.WorkDir, srv.Token))
	if err != nil && r.ctx.Err() == nil {
		return executor.ExecResult{}, fmt.Errorf("prepare git settings for codex: %w", err)
	}

	// Граница транспорта попыток: запуск процесса — фактическая отправка.
	r.att = r.planAttempt()
	launched := false
	pr, runErr := proc.RunObserved(r.ctx, req.WorkDir, env, []byte(req.Prompt), 0, &lines{each: r.event}, func() { launched = true; r.confirmSend() }, where.path, args...)
	if !launched && req.UsageSink != nil {
		req.UsageSink.Cancel(r.att)
		r.att = executor.Attempt{}
	}
	_ = srv.Close() // после этого рабочую копию никто не правит
	return r.result(ctx, pr, runErr, srv.Token, time.Since(started))
}

// execArgs — аргументы codex exec и уборка файла схемы.
func execArgs(req executor.ExecRequest, url string) ([]string, func(), error) {
	args := []string{"exec", "--json", "--ephemeral", "--ignore-user-config", "--ignore-rules",
		"--skip-git-repo-check", "--sandbox", "read-only", "-C", req.WorkDir}
	if req.Profile.Model != "" {
		args = append(args, "-m", req.Profile.Model)
	}
	if req.Profile.Effort != "" {
		args = append(args, "-c", "model_reasoning_effort="+tomlString(req.Profile.Effort))
	}
	cleanup := func() {}
	if req.JSONSchema != "" {
		schema, err := strictSchema(req.JSONSchema)
		if err != nil {
			return nil, nil, fmt.Errorf("codex executor: %w", err)
		}
		dir, err := os.MkdirTemp("", "fibe-codex-*")
		if err != nil {
			return nil, nil, fmt.Errorf("create schema directory: %w", err)
		}
		cleanup = func() { _ = os.RemoveAll(dir) }
		path := filepath.Join(dir, "schema.json")
		if err := os.WriteFile(path, []byte(schema), 0o600); err != nil {
			cleanup()
			return nil, nil, fmt.Errorf("write schema: %w", err)
		}
		args = append(args, "--output-schema", path)
	}
	system := roleInstructions
	if req.SystemAppend != "" {
		system += "\n\n" + req.SystemAppend
	}
	for _, kv := range append(isolation(), setting{"developer_instructions", tomlString(system)}) {
		args = append(args, "-c", kv.key+"="+kv.value)
	}
	for _, kv := range serverSettings(url) {
		args = append(args, "-c", kv.key+"="+kv.value)
	}
	return append(args, "-"), cleanup, nil
}

type setting struct{ key, value string } // значение — TOML

// isolation — настройки, при которых у codex нет ничего, кроме инструментов fibe
// (design §2). forced_login_method здесь быть не должно: он стирает вход.
func isolation() []setting {
	out := []setting{{"approval_policy", `"never"`}}
	for _, f := range []string{"shell_tool", "view_image", "multi_agent", "hooks", "plugins", "apps", "image_generation",
		"goals", "sleep_tool", "send_message_to_user_async"} {
		out = append(out, setting{"features." + f, "false"})
	}
	return append(out,
		setting{"features.multi_agent_v2.disable_native_tools", "true"},
		setting{"web_search", `"disabled"`},
		setting{"project_doc_max_bytes", "0"},
		setting{"skills.bundled.enabled", "false"},
		setting{"skills.include_instructions", "false"},
	)
}

// serverSettings — сервер инструментов fibe; approve безопасен: о каждом вызове
// решает обработчик fibe.
func serverSettings(url string) []setting {
	const p = "mcp_servers." + mcpserve.Name + "."
	return []setting{
		{p + "url", tomlString(url)},
		{p + "bearer_token_env_var", tomlString(tokenEnv)},
		{p + "required", "true"},
		{p + "default_tools_approval_mode", `"approve"`},
		{p + "tool_timeout_sec", strconv.Itoa(toolTimeoutSec)},
	}
}

// tomlString — строка TOML: экранирование JSON ей подходит, кроме DEL.
func tomlString(s string) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s) // строка кодируется всегда
	return strings.ReplaceAll(strings.TrimSuffix(b.String(), "\n"), "\x7f", `\u007f`)
}

// processEnv — окружение codex: без ключей API, с токеном инструментов; запросы
// к инструментам не идут через прокси пользователя.
func processEnv(dir, token string) []string {
	return appEnv(token, sandbox.HostEnv(dir)...)
}

// appEnv — то же без привязки к рабочей копии: диалог идёт в самом проекте.
func appEnv(token string, more ...string) []string {
	env := append(Env(os.Environ()), more...)
	noProxy := os.Getenv("NO_PROXY")
	if noProxy == "" {
		noProxy = os.Getenv("no_proxy")
	}
	if noProxy != "" {
		noProxy += ","
	}
	noProxy += "127.0.0.1"
	return append(env, "NO_PROXY="+noProxy, "no_proxy="+noProxy, tokenEnv+"="+token)
}

func hideToken(s, token string) string {
	if token == "" {
		return s
	}
	return strings.ReplaceAll(s, token, "***")
}

// roleRun — один запуск роли.
type roleRun struct {
	req     executor.ExecRequest
	ctx     context.Context
	stop    context.CancelCauseFunc
	set     *tools.Set
	allowed map[string]bool
	slot    chan struct{} // вызовы идут по одному
	current executor.AgentProgress
	calls   int
	tainted error
	att     executor.Attempt // намерение попытки для приёмника расхода
	obsSeq  int              // версия снимков итога расхода

	// Поток codex; читается одной горутиной.
	raw       bytes.Buffer
	text      string
	lastError string
	failed    *string
	completed bool
	in, out   int
}

// planAttempt фиксирует намерение отправки в приёмник расхода запроса
// (complete-token-accounting); nil-приёмник даёт пустое намерение.
func (r *roleRun) planAttempt() executor.Attempt {
	if r.req.UsageSink == nil {
		return executor.Attempt{}
	}
	band := executor.BandFree
	if r.req.Profile.Lane == config.LanePaid {
		band = executor.BandPaid
	}
	owner := cmp.Or(r.req.UsageOwner, "codex")
	role := cmp.Or(r.req.UsageRole, "candidate")
	return r.req.UsageSink.Plan(owner, role, executor.AttemptModel(r.req.Profile), band)
}

// confirmSend подтверждает отправку на границе транспорта: запуск процесса
// codex — фактическая отправка запроса модели.
func (r *roleRun) confirmSend() {
	if r.req.UsageSink != nil && r.att.ID != "" {
		r.req.UsageSink.ConfirmSent(r.att)
	}
}

// recordUsage закрывает попытку роли: подтверждённый итог учтён однократно,
// пробелы — причинами исхода и непрозрачности границ CLI.
func (r *roleRun) recordUsage(ctx context.Context) {
	if r.req.UsageSink == nil || r.att.ID == "" {
		return
	}
	sink := r.req.UsageSink
	defer sink.Finish(r.att)
	sink.Observe(r.att, executor.Observation{Inexact: true, EventID: "cli"})
	if r.failed != nil {
		sink.NoteGap(r.att, executor.GapAPIError)
	}
	if ctx.Err() != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			sink.NoteGap(r.att, executor.GapTimedOut)
		} else {
			sink.NoteGap(r.att, executor.GapCancelled)
		}
	}
	if !r.completed {
		// нет итогового события: границы запросов CLI непрозрачны
		sink.NoteGap(r.att, executor.GapStreamBroken)
	}
	if r.obsSeq == 0 {
		// итога не было вовсе: границы запросов CLI непрозрачны
		sink.NoteGap(r.att, executor.GapOpaqueCLI)
	}
}

// errOwnTool — codex работает своим инструментом в обход fibe.
type errOwnTool struct{ kind string }

func (e errOwnTool) Error() string {
	return fmt.Sprintf("codex used its own tool (%s) instead of the OpenFibe tools and was stopped", e.kind)
}

func (r *roleRun) call(ctx context.Context, c mcpserve.Call) mcpserve.Result {
	select {
	case r.slot <- struct{}{}:
		defer func() { <-r.slot }()
	case <-ctx.Done():
	}
	if ctx.Err() != nil || r.ctx.Err() != nil {
		return mcpserve.Result{Content: "the agent is stopped", IsError: true}
	}
	if !r.allowed[c.Name] {
		return mcpserve.Result{Content: "unknown tool: " + c.Name, IsError: true}
	}
	r.calls++
	r.current = executor.AgentProgress{Tool: c.Name, Target: native.ToolTarget(c.Input)}
	r.progress(r.current)
	executor.RecordTool(r.req.UsageSink, r.att.Owner, r.att.Role, r.att.Model, r.att.Band)
	res := r.set.Exec(ctx, c.Name, c.Input)
	if err := r.set.Tainted(); err != nil {
		r.tainted = err
		r.stop(err)
	}
	out := mcpserve.Result{Content: res.Content, IsError: res.IsError}
	if res.Image != nil {
		out.Image = &mcpserve.Image{MediaType: res.Image.MediaType, Data: res.Image.Data}
	}
	return out
}

func (r *roleRun) progress(p executor.AgentProgress) {
	if r.req.OnProgress != nil {
		r.req.OnProgress(p)
	}
}

// waitTurn ждёт очереди команд проекта; в срок роли ожидание входит (design §3).
func (r *roleRun) waitTurn(ctx context.Context) (func(), error) {
	waited := false
	release, err := r.req.Queue.Acquire(ctx, func() {
		waited = true
		p := r.current
		p.Waiting = true
		r.progress(p)
	})
	if waited && err == nil {
		r.progress(r.current)
	}
	return release, err
}

// event разбирает строку потока; незнакомое пропускается.
func (r *roleRun) event(line []byte) {
	r.raw.Write(line)
	r.raw.WriteByte('\n')
	var ev struct {
		Type    string
		Message string
		Error   struct{ Message string }
		Item    struct{ Type, Text string }
		Usage   struct {
			Input  *int `json:"input_tokens"`
			Output *int `json:"output_tokens"`
			Read   *int `json:"cached_input_tokens"`
		}
	}
	if json.Unmarshal(line, &ev) != nil {
		return
	}
	switch ev.Type {
	case "item.started", "item.updated", "item.completed":
		switch ev.Item.Type {
		case "agent_message":
			if ev.Type == "item.completed" {
				r.text = ev.Item.Text
			}
		case "command_execution", "file_change":
			r.stop(errOwnTool{ev.Item.Type})
		}
	case "error": // приходит и перед автоматическим повтором
		r.lastError = ev.Message
	case "turn.failed", "turn.completed":
		if ev.Type == "turn.failed" {
			r.failed = &ev.Error.Message
		} else {
			r.completed = true
		}
		u := ev.Usage
		if u.Input != nil {
			r.in = *u.Input
		}
		if u.Output != nil {
			r.out = *u.Output
		}
		if r.req.UsageSink != nil {
			r.obsSeq++
			r.req.UsageSink.Observe(r.att, executor.Observation{EventID: "turn", Version: r.obsSeq, Semantics: executor.UsageSnapshot, Inexact: true, Usage: executor.UsageFields{InputTokens: u.Input, CacheReadInputTokens: u.Read, OutputTokens: u.Output}})
		}
	}
}

func (r *roleRun) result(ctx context.Context, pr proc.Result, runErr error, token string, took time.Duration) (executor.ExecResult, error) {
	r.recordUsage(ctx)
	hide := func(s string) string { return hideToken(s, token) }
	res := executor.ExecResult{ExitCode: pr.ExitCode, Duration: took, RawOutput: []byte(hide(r.raw.String())),
		Turns: r.calls + 1, InputTokens: r.in, OutputTokens: r.out}
	fail := func(text string) (executor.ExecResult, error) {
		res.IsError, res.ResultText = true, hide(text)
		return res, nil
	}
	var own errOwnTool
	switch {
	case r.tainted != nil:
		_, _ = fail(fmt.Sprintf("working copy is tainted: %v", r.tainted))
		return res, fmt.Errorf("codex executor: %w", r.tainted)
	case errors.As(context.Cause(r.ctx), &own):
		return fail(own.Error())
	case ctx.Err() != nil && runErr != nil:
		return res, fmt.Errorf("agent codex interrupted: %w", ctx.Err())
	case r.failed != nil:
		return fail(firstNonEmpty(*r.failed, r.lastError, "codex reported a failed turn"))
	case r.completed:
		res.ResultText = hide(r.text)
		if raw := []byte(strings.TrimSpace(res.ResultText)); r.req.JSONSchema != "" && json.Valid(raw) {
			res.StructuredOutput = raw
		}
		return res, nil
	case pr.TimedOut:
		res.TimedOut = true
		return res, nil
	}
	text := fmt.Sprintf("codex exited with code %d without a result", pr.ExitCode)
	if r.lastError != "" {
		text += ": " + r.lastError
	}
	if tail := lastRunes(strings.TrimSpace(hide(string(pr.Stderr))), 300); tail != "" {
		text += ": " + tail
	} else if runErr != nil && pr.ExitCode <= 0 {
		text += ": " + runErr.Error()
	}
	return fail(text)
}

func firstNonEmpty(list ...string) string {
	for _, s := range list {
		if strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
}

func lastRunes(s string, n int) string {
	if rs := []rune(s); len(rs) > n {
		return string(rs[len(rs)-n:])
	}
	return s
}

// lines режет поток на строки.
type lines struct {
	mu   sync.Mutex
	rest []byte
	each func([]byte)
}

func (l *lines) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.rest = append(l.rest, p...)
	for {
		i := bytes.IndexByte(l.rest, '\n')
		if i < 0 {
			return len(p), nil
		}
		l.each(l.rest[:i])
		l.rest = l.rest[i+1:]
	}
}

// В отличие от codex exec, app-server сообщает выбранную модель до отправки.
// Для обязательного ревью достаточно разницы из запроса. Сессия одноразовая.
func requiredTurn(ctx context.Context, req executor.ExecRequest, start time.Time) (executor.ExecResult, error) {
	schema, err := strictSchema(req.JSONSchema)
	if err != nil {
		return executor.ExecResult{}, fmt.Errorf("prepare review schema: %w", err)
	}
	r := roleRun{req: req}
	var text string
	o := TurnOptions{Effort: req.Profile.Effort, Dir: req.WorkDir, Program: req.Profile.Program, Model: req.Profile.Model,
		System: "Review the supplied diff only. Do not call tools. Return only the requested JSON.", Text: req.Prompt, OutputSchema: json.RawMessage(schema),
		OnSend: func() { r.att = r.planAttempt(); r.confirmSend() },
		OnEvent: func(e Event) {
			switch e.Kind {
			case EventReply:
				text = e.Text
			case EventUsage:
				r.in += e.InputTokens + e.CachedTokens
				r.out += e.OutputTokens
				if req.UsageSink != nil && r.att.ID != "" {
					r.obsSeq++
					req.UsageSink.Observe(r.att, executor.Observation{EventID: fmt.Sprintf("reply-%d", r.obsSeq), Version: 1, Semantics: executor.UsageSnapshot, Usage: e.UsageFields})
				}
			}
		}}
	turn, err := RunTurn(ctx, o)
	r.completed = turn.Done
	if turn.Fail != "" {
		r.failed = &turn.Fail
	}
	r.recordUsage(ctx)
	res := executor.ExecResult{ResponseModel: turn.Model, InputTokens: r.in, OutputTokens: r.out, Duration: time.Since(start), ResultText: text}
	if err != nil {
		res.IsError = true
		res.AccessDenied = turn.Model != req.Profile.Model && ctx.Err() == nil
		return res, fmt.Errorf("run codex review: %w", err)
	}
	if !turn.Done || turn.Fail != "" {
		res.IsError = true
		res.ResultText = firstNonEmpty(turn.Fail, "codex exited before the review finished")
	} else if json.Valid([]byte(text)) {
		res.StructuredOutput = json.RawMessage(text)
	}
	return res, nil
}
