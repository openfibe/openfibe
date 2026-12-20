// Package codextest — поддельный codex для тестов: тестовый бинарник запускает сам
// себя, печатает события по сценарию и зовёт MCP-сервер, как настоящий. Нужен
// тестам нескольких пакетов; в программу не входит.
package codextest

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

const scriptEnv = "FIBE_FAKE_CODEX"

// SignedIn — ответ codex login status при входе по подписке.
const SignedIn = "Logged in using ChatGPT\n"

// Script — поведение поддельного codex.
type Script struct {
	Login      string // stderr у login status; "" — SignedIn
	LoginExit  int
	LoginSleep time.Duration
	Steps      []Step // шаги codex exec
	Exit       int
	LeakEnv    string // напечатать эту переменную в stdout и stderr перед шагами
	App        App    // codex app-server
	Dir        string // заполняет Install: сюда пишется Launch
}

// Step — один шаг; выполняется первое заданное поле.
type Step struct {
	Print  string // строка stdout
	Stderr string
	Call   *Call // вызов инструмента OpenFibe; ответ — в Launch.Answers
	Sleep  time.Duration
	Deaf   bool // дальше не слушать SIGTERM
	Stuck  bool // ждать снятия, SIGTERM не слушать
}

// Call — вызов инструмента.
type Call struct {
	Name string
	Args string // JSON
}

// Answer — ответ инструмента.
type Answer struct {
	Text    string
	IsError bool
}

// Launch — с чем запустили codex exec.
type Launch struct {
	Args    []string
	Dir     string // каталог запуска
	Env     []string
	Stdin   string
	Schema  string // содержимое файла --output-schema
	Tools   []string
	Answers []Answer
}

// Config — значение настройки -c key.
func (l Launch) Config(key string) (string, bool) {
	for i, a := range l.Args {
		if v, ok := strings.CutPrefix(a, key+"="); ok && i > 0 && l.Args[i-1] == "-c" {
			return v, true
		}
	}
	return "", false
}

// Main зовётся из TestMain до m.Run: в процессе-подделке играет сценарий и выходит.
func Main() {
	path := os.Getenv(scriptEnv)
	if path == "" {
		return
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		fail(err)
	}
	var s Script
	if err := json.Unmarshal(raw, &s); err != nil {
		fail(err)
	}
	if len(os.Args) > 2 && os.Args[1] == "login" && os.Args[2] == "status" {
		time.Sleep(s.LoginSleep)
		save(filepath.Join(s.Dir, "login.json"), Launch{Args: os.Args[1:], Dir: workDir(), Env: os.Environ()})
		if s.Login == "" {
			s.Login = SignedIn
		}
		fmt.Fprint(os.Stderr, s.Login)
		os.Exit(s.LoginExit)
	}
	if len(os.Args) > 1 && os.Args[1] == "app-server" {
		s.app()
	}
	s.exec()
}

func (s Script) exec() {
	l := Launch{Args: os.Args[1:], Dir: workDir(), Env: os.Environ()}
	in, _ := io.ReadAll(os.Stdin)
	l.Stdin = string(in)
	for i, a := range l.Args {
		if a == "--output-schema" && i+1 < len(l.Args) {
			raw, err := os.ReadFile(l.Args[i+1])
			if err != nil {
				fail(err)
			}
			l.Schema = string(raw)
		}
	}
	m := mcp{}
	if u, ok := l.Config("mcp_servers.fibe.url"); ok {
		_ = json.Unmarshal([]byte(u), &m.url)
	}
	if v, ok := l.Config("mcp_servers.fibe.bearer_token_env_var"); ok {
		var name string
		_ = json.Unmarshal([]byte(v), &name)
		m.token = os.Getenv(name)
	}
	var list struct {
		Tools []struct{ Name string }
	}
	if err := m.post(context.Background(), "tools/list", nil, &list); err != nil {
		fail(err)
	}
	for _, t := range list.Tools {
		l.Tools = append(l.Tools, t.Name)
	}
	out := filepath.Join(s.Dir, "exec.json")
	save(out, l)
	if s.LeakEnv != "" {
		fmt.Println("leak:", os.Getenv(s.LeakEnv))
		fmt.Fprintln(os.Stderr, "leak:", os.Getenv(s.LeakEnv))
	}
	for i, st := range s.Steps {
		switch {
		case st.Print != "":
			fmt.Println(st.Print)
		case st.Stderr != "":
			fmt.Fprint(os.Stderr, st.Stderr)
		case st.Call != nil:
			var res struct {
				Content []struct{ Text string }
				IsError bool
			}
			params := map[string]any{"name": st.Call.Name, "arguments": json.RawMessage(st.Call.Args),
				"_meta": map[string]string{"callId": fmt.Sprintf("exec-%d", i)}}
			if err := m.post(context.Background(), "tools/call", params, &res); err != nil {
				fail(err)
			}
			a := Answer{IsError: res.IsError}
			for _, c := range res.Content {
				a.Text += c.Text
			}
			l.Answers = append(l.Answers, a)
			save(out, l)
		case st.Sleep > 0:
			time.Sleep(st.Sleep)
		case st.Deaf:
			signal.Ignore(syscall.SIGTERM)
		case st.Stuck:
			signal.Ignore(syscall.SIGTERM)
			time.Sleep(time.Minute)
		}
	}
	os.Exit(s.Exit)
}

// Install готовит подделку и возвращает путь к ней для поля program профиля.
func Install(t testing.TB, s Script) string {
	t.Helper()
	s.Dir = t.TempDir()
	path := filepath.Join(s.Dir, "script.json")
	save(path, s)
	setenv(t, scriptEnv, path)
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return bin
}

// InstallLocal — Install, который не меняет окружение тестов и потому годится для
// t.Parallel: вместе с путём к подделке возвращает каталог её журналов. Exec, Login,
// AppLaunch и Dir эту установку не видят.
func InstallLocal(t testing.TB, s Script) (bin, dir string) {
	t.Helper()
	s.Dir = t.TempDir()
	path := filepath.Join(s.Dir, "script.json")
	save(path, s)
	return Launcher(t, scriptEnv, path), s.Dir
}

// Launcher возвращает программу, которая запускает этот тестовый бинарник с key=val
// в окружении: переменная видна только подделке.
func Launcher(t testing.TB, key, val string) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
	path := filepath.Join(t.TempDir(), "launch")
	// Пока файл открыт на запись, новых процессов нет: унаследованный дескриптор
	// дал бы в Linux «text file busy» при запуске.
	syscall.ForkLock.RLock()
	err = os.WriteFile(path, []byte("#!/bin/sh\n"+key+"="+quote(val)+" exec "+quote(exe)+" \"$@\"\n"), 0o700)
	syscall.ForkLock.RUnlock()
	if err != nil {
		t.Fatal(err)
	}
	return path
}

// Exec — запуск codex exec; false — его не было.
func Exec(t testing.TB) (Launch, bool) { return launch(t, "exec.json") }

// Login — запуск codex login status.
func Login(t testing.TB) (Launch, bool) { return launch(t, "login.json") }

// AppLaunch — запуск codex app-server.
func AppLaunch(t testing.TB) (Launch, bool) { return launch(t, "app-launch.json") }

// Dir — каталог журналов установленной подделки.
func Dir() string { return filepath.Dir(os.Getenv(scriptEnv)) }

func launch(t testing.TB, name string) (Launch, bool) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(filepath.Dir(os.Getenv(scriptEnv)), name))
	if os.IsNotExist(err) {
		return Launch{}, false
	}
	var l Launch
	if err == nil {
		err = json.Unmarshal(raw, &l)
	}
	if err != nil {
		t.Fatal(err)
	}
	return l, true
}

func setenv(t testing.TB, key, val string) {
	type envSetter interface{ Setenv(key, value string) }
	t.(envSetter).Setenv(key, val)
}

func save(path string, v any) {
	raw, err := json.Marshal(v)
	if err == nil {
		err = os.WriteFile(path+".tmp", raw, 0o600)
	}
	if err == nil {
		err = os.Rename(path+".tmp", path)
	}
	if err != nil {
		fail(err)
	}
}

func workDir() string {
	dir, err := os.Getwd()
	if err != nil {
		fail(err)
	}
	return dir
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "fake codex:", err)
	os.Exit(99)
}

type mcp struct{ url, token string }

func (m mcp) post(ctx context.Context, method string, params, out any) error {
	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, m.url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+m.token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	var msg struct {
		Result json.RawMessage
		Error  *struct{ Message string }
	}
	if err := json.NewDecoder(resp.Body).Decode(&msg); err != nil {
		return err
	}
	if msg.Error != nil {
		return fmt.Errorf("%s", msg.Error.Message)
	}
	return json.Unmarshal(msg.Result, out)
}
