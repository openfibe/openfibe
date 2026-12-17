package codex_test

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/codex"
	"github.com/openfibe/openfibe/internal/core/codex/codextest"
	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/proc"
	"github.com/openfibe/openfibe/internal/core/sandbox"
)

// Роли роя на codex exec (change codex-subscription, группа 2).

const (
	okTurn  = `{"type":"turn.completed","usage":{"input_tokens":120,"cached_input_tokens":100,"output_tokens":7}}`
	message = `{"type":"item.completed","item":{"id":"i","type":"agent_message","text":"готово"}}`
)

func print(lines ...string) []codextest.Step {
	var out []codextest.Step
	for _, l := range lines {
		out = append(out, codextest.Step{Print: l})
	}
	return out
}

func workDir(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	if out, err := exec.Command("git", "-C", dir, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func request(dir, program string, mode executor.Mode) executor.ExecRequest {
	return executor.ExecRequest{WorkDir: dir, Prompt: "сделай", Mode: mode, Timeout: 30 * time.Second,
		Profile: config.Profile{Kind: config.KindCodexSub, Family: "gpt", Program: program}}
}

func mustRun(t *testing.T, req executor.ExecRequest) executor.ExecResult {
	t.Helper()
	res, err := codex.New().Run(t.Context(), req)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	return res
}

func launched(t *testing.T) codextest.Launch {
	t.Helper()
	l, ok := codextest.Exec(t)
	if !ok {
		t.Fatal("codex exec не запускался")
	}
	return l
}

func TestExecutorLaunch(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "sk-one")
	t.Setenv("CODEX_API_KEY", "sk-two")
	t.Setenv("NO_PROXY", "corp.example")
	bin := codextest.Install(t, codextest.Script{Steps: print(message, okTurn)})
	req := request(workDir(t, nil), bin, executor.ModeReadOnly)
	req.Profile.Model = "gpt-6"
	// Передаём профиль напрямую в обход загрузчика: даже ошибочное значение
	// не должно попасть в аргументы процесса вместо read-only и never.
	req.Profile.CodexSandbox = "workspace-write"
	req.Profile.CodexApprovalPolicy = "on-request"
	req.SystemAppend = "правило \"репозитория\"\nвторая строка"
	req.JSONSchema = `{"type":"object","properties":{"a":{"type":"string"}},"required":[]}`
	res := mustRun(t, req)
	if res.IsError || res.ResultText != "готово" || res.InputTokens != 120 || res.OutputTokens != 7 {
		t.Fatalf("%+v", res)
	}
	l := launched(t)
	if l.Stdin != "сделай" {
		t.Errorf("stdin = %q", l.Stdin)
	}
	for _, want := range []string{"exec", "--json", "--ephemeral", "--ignore-user-config", "--ignore-rules", "--skip-git-repo-check"} {
		if !slices.Contains(l.Args, want) {
			t.Errorf("нет аргумента %s: %q", want, l.Args)
		}
	}
	for flag, want := range map[string]string{"--sandbox": "read-only", "-C": req.WorkDir, "-m": "gpt-6"} {
		if i := slices.Index(l.Args, flag); i < 0 || l.Args[i+1] != want {
			t.Errorf("%s: %q", flag, l.Args)
		}
	}
	// Список точный: пропавшая настройка вернула бы codex его собственные инструменты.
	want := map[string]string{"approval_policy": `"never"`, "web_search": `"disabled"`, "project_doc_max_bytes": "0",
		"skills.bundled.enabled": "false", "skills.include_instructions": "false",
		"features.multi_agent_v2.disable_native_tools": "true",
		"mcp_servers.fibe.required":                    "true", "mcp_servers.fibe.default_tools_approval_mode": `"approve"`,
		"mcp_servers.fibe.tool_timeout_sec": "604800"}
	for _, f := range []string{"shell_tool", "view_image", "multi_agent", "hooks", "plugins", "apps", "image_generation",
		"goals", "sleep_tool", "send_message_to_user_async"} {
		want["features."+f] = "false"
	}
	got := map[string]string{}
	for i, a := range l.Args {
		if key, v, _ := strings.Cut(a, "="); i > 0 && l.Args[i-1] == "-c" {
			got[key] = v
		}
	}
	for _, key := range []string{"developer_instructions", "mcp_servers.fibe.url", "mcp_servers.fibe.bearer_token_env_var"} { // проверены отдельно
		if got[key] == "" {
			t.Errorf("нет настройки %s", key)
		}
		delete(got, key)
	}
	if !maps.Equal(got, want) {
		t.Errorf("настройки:\n got %v\nwant %v", got, want)
	}
	var system string
	raw, _ := l.Config("developer_instructions")
	if err := json.Unmarshal([]byte(raw), &system); err != nil || !strings.HasSuffix(system, req.SystemAppend) {
		t.Errorf("developer_instructions = %q, %v", raw, err)
	}
	if !strings.Contains(l.Schema, `"additionalProperties":false`) || !strings.Contains(l.Schema, `"null"`) {
		t.Errorf("схема не строгая: %s", l.Schema)
	}

	// Ключей API в процессе нет, токен — только в окружении.
	env := strings.Join(l.Env, "\n")
	for _, leak := range []string{"OPENAI_API_KEY", "CODEX_API_KEY"} {
		if strings.Contains(env, leak) {
			t.Errorf("в окружении %s", leak)
		}
	}
	var name string
	raw, _ = l.Config("mcp_servers.fibe.bearer_token_env_var")
	_ = json.Unmarshal([]byte(raw), &name)
	token := ""
	for _, kv := range l.Env {
		if v, ok := strings.CutPrefix(kv, name+"="); ok {
			token = v
		}
	}
	args := strings.Join(l.Args, "\n")
	if token == "" || strings.Contains(args, token) {
		t.Errorf("токен %q, аргументы %q", token, args)
	}
	if strings.Contains(args, "forced_login_method") {
		t.Error("forced_login_method стирает вход пользователя")
	}
	// Программы из настроек git репозитория codex не запустит (gitx.GuardEnv).
	if !strings.Contains(env, "core.fsmonitor") || !strings.Contains(env, "GIT_CONFIG_COUNT=") {
		t.Error("git внутри codex не защищён от настроек репозитория")
	}
	// Запросы к инструментам не уходят через прокси пользователя.
	if !slices.Contains(l.Env, "NO_PROXY=corp.example,127.0.0.1") || !slices.Contains(l.Env, "no_proxy=corp.example,127.0.0.1") {
		t.Errorf("NO_PROXY: %q", l.Env)
	}
}

func TestExecutorNotSignedIn(t *testing.T) {
	bin := codextest.Install(t, codextest.Script{Login: "Not logged in\n", LoginExit: 1, Steps: print(message, okTurn)})
	res := mustRun(t, request(workDir(t, nil), bin, executor.ModeReadOnly))
	if !res.IsError || !strings.Contains(res.ResultText, "codex login") {
		t.Fatalf("%+v", res)
	}
	if _, ok := codextest.Exec(t); ok {
		t.Error("модель вызвана без входа")
	}
}

func TestExecutorMissingProgram(t *testing.T) {
	res := mustRun(t, request(workDir(t, nil), "/no/such/codex", executor.ModeReadOnly))
	if !res.IsError || !strings.Contains(res.ResultText, "/no/such/codex is not installed") {
		t.Fatalf("%+v", res)
	}
}

// Сценарии «Файл секретов», «Роль только чтения», «Имя инструмента вне списка».
func TestExecutorReadOnlyTools(t *testing.T) {
	bin := codextest.Install(t, codextest.Script{Steps: append([]codextest.Step{
		{Call: &codextest.Call{Name: "read_file", Args: `{"path":".env"}`}},
		{Call: &codextest.Call{Name: "write_file", Args: `{"path":"new.txt","content":"x"}`}},
		{Call: &codextest.Call{Name: "attempt_completion", Args: `{"result":"x"}`}},
		{Call: &codextest.Call{Name: "read_file", Args: `{"path":"note.txt"}`}},
	}, print(message, okTurn)...)})
	dir := workDir(t, map[string]string{".env": "TOKEN=zebra", "note.txt": "сорок два"})
	if res := mustRun(t, request(dir, bin, executor.ModeReadOnly)); res.IsError {
		t.Fatalf("%+v", res)
	}
	l := launched(t)
	if want := []string{"read_file", "grep", "glob", "terminal"}; !slices.Equal(l.Tools, want) {
		t.Errorf("инструменты %q, ожидали %q", l.Tools, want)
	}
	for i, a := range l.Answers[:3] {
		if !a.IsError || strings.Contains(a.Text, "zebra") {
			t.Errorf("вызов %d: %+v", i, a)
		}
	}
	if a := l.Answers[3]; a.IsError || !strings.Contains(a.Text, "сорок два") {
		t.Errorf("после отказов работа должна продолжаться: %+v", a)
	}
	if _, err := os.Stat(filepath.Join(dir, "new.txt")); !os.IsNotExist(err) {
		t.Errorf("роль чтения записала файл: %v", err)
	}
}

func TestExecutorWrites(t *testing.T) {
	bin := codextest.Install(t, codextest.Script{Steps: append([]codextest.Step{
		{Call: &codextest.Call{Name: "write_file", Args: `{"path":"new.txt","content":"x\n"}`}},
	}, print(message, okTurn)...)})
	dir := workDir(t, nil)
	var seen []string
	req := request(dir, bin, executor.ModeImplement)
	req.OnProgress = func(p executor.AgentProgress) { seen = append(seen, p.Tool+" "+p.Target) }
	mustRun(t, req)
	if got, err := os.ReadFile(filepath.Join(dir, "new.txt")); err != nil || string(got) != "x\n" {
		t.Fatalf("%q, %v", got, err)
	}
	if !slices.Contains(seen, "write_file new.txt") {
		t.Errorf("ход: %q", seen)
	}
	if i := slices.Index(launched(t).Args, "--sandbox"); launched(t).Args[i+1] != "read-only" {
		t.Error("пишущая роль тоже работает в read-only: правит fibe, а не codex")
	}
}

// fakeEnv — среда прогона, которая запоминает команды.
type fakeEnv struct {
	mu   sync.Mutex
	runs []string
	err  error
}

func (f *fakeEnv) Run(_ context.Context, _, name string, args ...string) (proc.Result, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.runs = append(f.runs, name+" "+strings.Join(args, " "))
	return proc.Result{}, f.err
}
func (f *fakeEnv) Check(context.Context) error { return nil }
func (f *fakeEnv) Info() sandbox.Info          { return sandbox.Info{} }

func goTest() []codextest.Step {
	return []codextest.Step{{Call: &codextest.Call{Name: "terminal", Args: `{"command":"go test ./..."}`}}}
}

// Сценарий «Песочница прогона».
func TestExecutorSandbox(t *testing.T) {
	bin := codextest.Install(t, codextest.Script{Steps: append(goTest(), print(message, okTurn)...)})
	req := request(workDir(t, nil), bin, executor.ModeImplement)
	env := &fakeEnv{}
	req.Sandbox = env
	mustRun(t, req)
	if want := []string{"go test ./..."}; !slices.Equal(env.runs, want) {
		t.Errorf("в среде исполнено %q, ожидали %q", env.runs, want)
	}
}

// Заражённая копия: работа прекращается, ошибка видна вызывающему.
func TestExecutorTainted(t *testing.T) {
	bin := codextest.Install(t, codextest.Script{Steps: append(goTest(), codextest.Step{Stuck: true})})
	req := request(workDir(t, nil), bin, executor.ModeImplement)
	req.Sandbox = &fakeEnv{err: sandbox.ErrTainted}
	start := time.Now()
	if _, err := codex.New().Run(t.Context(), req); !errors.Is(err, sandbox.ErrTainted) {
		t.Fatalf("err = %v", err)
	}
	if time.Since(start) > 20*time.Second {
		t.Error("codex не снят")
	}
}

// Команда проекта ждёт своей очереди.
func TestExecutorQueue(t *testing.T) {
	bin := codextest.Install(t, codextest.Script{Steps: append(goTest(), print(message, okTurn)...)})
	req := request(workDir(t, nil), bin, executor.ModeImplement)
	env := &fakeEnv{}
	req.Sandbox, req.Queue = env, &executor.Queue{}
	release, err := req.Queue.Acquire(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	waiting := false
	req.OnProgress = func(p executor.AgentProgress) {
		if p.Waiting {
			env.mu.Lock()
			waiting = len(env.runs) == 0
			env.mu.Unlock()
			release()
		}
	}
	mustRun(t, req)
	if !waiting || len(env.runs) != 1 {
		t.Errorf("ожидание %v, команды %q", waiting, env.runs)
	}
}

// Итоги хода: успех — только turn.completed.
func TestExecutorOutcome(t *testing.T) {
	const lost = `{"type":"error","message":"stream disconnected, retrying"}`
	for _, tc := range []struct {
		name   string
		script codextest.Script
		ok     bool
		want   []string
	}{
		{"лимит подписки", codextest.Script{Steps: print(lost, `{"type":"turn.failed","error":{"message":"You've hit your usage limit."}}`), Exit: 1}, false, []string{"You've hit your usage limit."}},
		{"повтор после обрыва", codextest.Script{Steps: print(lost, message, okTurn)}, true, []string{"готово"}},
		{"процесс упал", codextest.Script{Steps: []codextest.Step{{Stderr: strings.Repeat("я", 400) + "конец"}}, Exit: 3}, false, []string{"code 3", strings.Repeat("я", 295) + "конец"}},
		{"старая версия", codextest.Script{Steps: []codextest.Step{{Stderr: "error: unexpected argument '--ephemeral' found"}}, Exit: 2}, false, []string{"code 2", "unexpected argument '--ephemeral'"}},
		{"нет итога при коде 0", codextest.Script{Steps: print(lost, message)}, false, []string{"code 0", "stream disconnected"}},
		{"мусор в потоке", codextest.Script{Steps: print("не json", `{"type":"new.event"}`, message, okTurn)}, true, []string{"готово"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := mustRun(t, request(workDir(t, nil), codextest.Install(t, tc.script), executor.ModeReadOnly))
			if res.IsError == tc.ok {
				t.Fatalf("%+v", res)
			}
			for _, w := range tc.want {
				if !strings.Contains(res.ResultText, w) {
					t.Errorf("в %q нет %q", res.ResultText, w)
				}
			}
			if strings.Contains(res.ResultText, strings.Repeat("я", 296)) {
				t.Error("вывод ошибок длиннее 300 рун")
			}
		})
	}
}

func TestExecutorStructuredOutput(t *testing.T) {
	for text, want := range map[string]string{`{"a":null}`: `{"a":null}`, "не JSON": ""} {
		raw, _ := json.Marshal(text)
		bin := codextest.Install(t, codextest.Script{Steps: print(`{"type":"item.completed","item":{"type":"agent_message","text":`+string(raw)+`}}`, okTurn)})
		req := request(workDir(t, nil), bin, executor.ModeReadOnly)
		req.JSONSchema = `{"type":"object","properties":{"a":{"type":"string"}}}`
		res := mustRun(t, req)
		if string(res.StructuredOutput) != want || res.ResultText != text || res.IsError {
			t.Errorf("%q: %+v", text, res)
		}
	}
}

// Терминал и правка файлов у codex выключены; если он всё же ими работает,
// процесс снимается.
func TestExecutorStopsOwnTools(t *testing.T) {
	for _, kind := range []string{"command_execution", "file_change"} {
		t.Run(kind, func(t *testing.T) {
			steps := append(print(`{"type":"item.started","item":{"id":"i","type":"`+kind+`"}}`), codextest.Step{Sleep: 25 * time.Second})
			start := time.Now()
			res := mustRun(t, request(workDir(t, nil), codextest.Install(t, codextest.Script{Steps: append(steps, print(message, okTurn)...)}), executor.ModeReadOnly))
			if !res.IsError || res.TimedOut || !strings.Contains(res.ResultText, kind) {
				t.Fatalf("%+v", res)
			}
			if time.Since(start) > 20*time.Second {
				t.Error("процесс не снят")
			}
		})
	}
}

// Сценарий «Срок роли истёк»: снят и процесс, который не слушает SIGTERM.
func TestExecutorTimeout(t *testing.T) {
	bin := codextest.Install(t, codextest.Script{Steps: []codextest.Step{{Stuck: true}}})
	req := request(workDir(t, nil), bin, executor.ModeReadOnly)
	req.Timeout = 5 * time.Second
	if res := mustRun(t, req); !res.TimedOut {
		t.Fatalf("%+v", res)
	}
}

// Сценарий «Прогон отменён»: это прерывание, а не отказ агента.
func TestExecutorCancel(t *testing.T) {
	bin := codextest.Install(t, codextest.Script{Steps: []codextest.Step{
		{Call: &codextest.Call{Name: "glob", Args: `{"pattern":"*"}`}}, {Stuck: true}}})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	req := request(workDir(t, nil), bin, executor.ModeReadOnly)
	req.OnProgress = func(executor.AgentProgress) { cancel() }
	if res, err := codex.New().Run(ctx, req); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, %+v", err, res)
	}
}

// Запоздалый вызов после снятия файлов не меняет.
func TestExecutorLateCall(t *testing.T) {
	bin := codextest.Install(t, codextest.Script{Steps: []codextest.Step{{Deaf: true},
		{Call: &codextest.Call{Name: "glob", Args: `{"pattern":"*"}`}}, {Sleep: 300 * time.Millisecond},
		{Call: &codextest.Call{Name: "write_file", Args: `{"path":"late.txt","content":"x"}`}}}})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	req := request(workDir(t, nil), bin, executor.ModeImplement)
	req.OnProgress = func(executor.AgentProgress) { cancel() }
	if _, err := codex.New().Run(ctx, req); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(req.WorkDir, "late.txt")); !os.IsNotExist(err) {
		t.Errorf("запоздалый вызов записал файл: %v", err)
	}
}

// Отменённый до запуска прогон не превращается в «нет входа».
func TestExecutorCancelledBefore(t *testing.T) {
	bin := codextest.Install(t, codextest.Script{Steps: print(message, okTurn)})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if res, err := codex.New().Run(ctx, request(workDir(t, nil), bin, executor.ModeReadOnly)); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, %+v", err, res)
	}
}

// Токен инструментов не попадает в итог, даже если codex его напечатал.
func TestExecutorHidesToken(t *testing.T) {
	bin := codextest.Install(t, codextest.Script{LeakEnv: "FIBE_MCP_TOKEN", Exit: 1})
	res := mustRun(t, request(workDir(t, nil), bin, executor.ModeReadOnly))
	token := ""
	for _, kv := range launched(t).Env {
		if v, ok := strings.CutPrefix(kv, "FIBE_MCP_TOKEN="); ok {
			token = v
		}
	}
	if token == "" || !strings.Contains(res.ResultText, "leak:") {
		t.Fatalf("токен %q, %+v", token, res)
	}
	if strings.Contains(res.ResultText+string(res.RawOutput), token) {
		t.Error("токен в итоге")
	}
}
