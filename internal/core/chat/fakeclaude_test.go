package chat_test

// Поддельный claude (add-gui 6.3): тестовый бинарник запускает сам себя с
// FIBE_FAKE_CLAUDE=<каталог сценария>. Он разбирает аргументы как claude, ходит
// в MCP-сервер хода и печатает поток stream-json; что видел — пишет в журнал.

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/codex/codextest"
)

const fakeEnv = "FIBE_FAKE_CLAUDE"

func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "app-server" {
		codextest.Main()
	}
	if dir := os.Getenv(fakeEnv); dir != "" {
		os.Exit(fakeClaude(dir))
	}
	os.Exit(m.Run())
}

// fakeStep — один ответ модели или действие процесса.
type fakeStep struct {
	ParallelAfter string     `json:"parallel_after,omitempty"`
	Text          string     `json:"text,omitempty"`
	Calls         []fakeCall `json:"calls,omitempty"`
	Hang          bool       `json:"hang,omitempty"`  // ждать, пока не снимут
	Exit          int        `json:"exit,omitempty"`  // выйти без итога с этим кодом
	Error         string     `json:"error,omitempty"` // итог с ошибкой
	// Early — вызовы приходят раньше конца ответа, после них — ещё текст Tail
	// того же ответа API (так ответ записывается по частям).
	Early bool   `json:"early,omitempty"`
	Tail  string `json:"tail,omitempty"`
	// Abandon — вызовы уходят, а процесс умирает, не дождавшись их.
	Abandon bool `json:"abandon,omitempty"`
}

type fakeCall struct {
	ID    string          `json:"id"`
	Name  string          `json:"name"`
	Input json.RawMessage `json:"input"`
	// Builtin — встроенный инструмент claude (WebSearch): без MCP, результат — Result.
	Builtin bool   `json:"builtin,omitempty"`
	Result  string `json:"result,omitempty"`
}

// fakeToolName — имя вызова в потоке: инструменты fibe — с приставкой MCP.
func fakeToolName(c fakeCall) string {
	if c.Builtin {
		return c.Name
	}
	return "mcp__fibe__" + c.Name
}

// fakeScript — сценарий: n-й запуск играет Runs[n]; NoResume — запуск с --resume
// не находит сессию.
type fakeScript struct {
	Runs     [][]fakeStep `json:"runs"`
	NoResume bool         `json:"no_resume"`
}

// fakeLog — строка журнала: запуск (Args) или результат вызова (Call).
type fakeLog struct {
	Dir     string   `json:"dir,omitempty"`
	Run     int      `json:"run"`
	Args    []string `json:"args,omitempty"`
	Stdin   string   `json:"stdin,omitempty"`
	Tools   []string `json:"tools,omitempty"`
	Timeout string   `json:"timeout,omitempty"`
	Call    string   `json:"call,omitempty"`
	Result  string   `json:"result,omitempty"`
	IsError bool     `json:"is_error,omitempty"`
}

func fakeClaude(dir string) int {
	var script fakeScript
	data, err := os.ReadFile(filepath.Join(dir, "script.json"))
	if err == nil {
		err = json.Unmarshal(data, &script)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "fake claude:", err)
		return 2
	}
	logPath := filepath.Join(dir, "log.jsonl")
	run := 0
	for _, l := range fakeReadLog(logPath) {
		if l.Args != nil {
			run++
		}
	}
	write := func(l fakeLog) {
		l.Run = run
		f, err := os.OpenFile(logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			return
		}
		defer f.Close()
		l.Dir, _ = os.Getwd()
		_ = json.NewEncoder(f).Encode(l)
	}
	args := os.Args[1:]
	flag := func(name string) string {
		for i, a := range args {
			if a == name && i+1 < len(args) {
				return args[i+1]
			}
		}
		return ""
	}
	stdin, _ := io.ReadAll(os.Stdin)
	session := flag("--session-id")
	if r := flag("--resume"); r != "" {
		session = r
		if script.NoResume {
			write(fakeLog{Args: args, Stdin: string(stdin)})
			fmt.Fprintln(os.Stderr, "No conversation found with session ID: "+r)
			return 1
		}
	}
	if flag("--output-format") == "json" {
		// Сводка для сжатия: без MCP, один итог JSON; текст — первый шаг запуска.
		write(fakeLog{Args: args, Stdin: string(stdin)})
		text := ""
		if run < len(script.Runs) && len(script.Runs[run]) > 0 {
			text = script.Runs[run][0].Text
		}
		fmt.Printf(`{"type":"result","subtype":"success","is_error":false,"result":%q,"usage":{"input_tokens":40,"cache_read_input_tokens":8,"cache_creation_input_tokens":2,"output_tokens":6}}`+"\n", text)
		return 0
	}
	mcp, err := fakeConnect(flag("--mcp-config"))
	if err != nil {
		write(fakeLog{Args: args, Stdin: string(stdin)})
		fmt.Fprintln(os.Stderr, "fake claude:", err)
		return 2
	}
	write(fakeLog{Args: args, Stdin: string(stdin), Tools: mcp.tools, Timeout: os.Getenv("MCP_TOOL_TIMEOUT") + "/" + mcp.timeout})
	if run >= len(script.Runs) {
		fmt.Fprintln(os.Stderr, "fake claude: no script for run", run)
		return 3
	}
	out := bufio.NewWriter(os.Stdout)
	emit := func(format string, a ...any) {
		fmt.Fprintf(out, format+"\n", a...)
		out.Flush()
	}
	emit(`{"type":"system","subtype":"init","session_id":%q,"tools":[]}`, session)
	last := ""
	for n, st := range script.Runs[run] {
		switch {
		case st.Exit != 0:
			fmt.Fprintln(os.Stderr, "fake claude exits")
			return st.Exit
		case st.Error != "":
			emit(`{"type":"result","subtype":"error_during_execution","is_error":true,"result":%q}`, st.Error)
			return 1
		}
		id := fmt.Sprintf("msg_%d_%d", run, n)
		emit(`{"type":"stream_event","event":{"type":"message_start","message":{"id":%q,"model":"claude-fake","usage":{"input_tokens":3,"cache_read_input_tokens":100,"cache_creation_input_tokens":20,"output_tokens":1}}}}`, id)
		var blocks []string
		i := 0
		if st.Text != "" {
			emit(`{"type":"stream_event","event":{"type":"content_block_start","index":%d,"content_block":{"type":"text","text":""}}}`, i)
			half := len(st.Text) / 2
			emit(`{"type":"stream_event","event":{"type":"content_block_delta","index":%d,"delta":{"type":"text_delta","text":%q}}}`, i, st.Text[:half])
			emit(`{"type":"stream_event","event":{"type":"content_block_delta","index":%d,"delta":{"type":"text_delta","text":%q}}}`, i, st.Text[half:])
			blocks = append(blocks, fmt.Sprintf(`{"type":"text","text":%q}`, st.Text))
			last = st.Text
			i++
		}
		if st.Hang {
			select {} // снимет сервис
		}
		for _, c := range st.Calls {
			emit(`{"type":"stream_event","event":{"type":"content_block_start","index":%d,"content_block":{"type":"tool_use","id":%q,"name":%q,"input":{}}}}`, i, c.ID, fakeToolName(c))
			blocks = append(blocks, fmt.Sprintf(`{"type":"tool_use","id":%q,"name":%q,"input":%s,"caller":{"type":"direct"}}`, c.ID, fakeToolName(c), c.Input))
			i++
		}
		// Как у claude: ответ целиком — до конца потока и до вызовов.
		assistant := func(blocks []string) {
			emit(`{"type":"assistant","message":{"id":%q,"model":"claude-fake","role":"assistant","content":[%s],"usage":{"input_tokens":3,"cache_read_input_tokens":100,"cache_creation_input_tokens":20,"output_tokens":1}},"session_id":%q}`, id, strings.Join(blocks, ","), session)
		}
		assistant(blocks)
		end := func() {
			emit(`{"type":"stream_event","event":{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":9}}}`)
			emit(`{"type":"stream_event","event":{"type":"message_stop"}}`)
		}
		if !st.Early {
			end()
		}
		if st.Abandon {
			for _, c := range st.Calls {
				go mcp.call(c)
			}
			time.Sleep(500 * time.Millisecond)
			fmt.Fprintln(os.Stderr, "fake claude died")
			return 1
		}
		var results []string
		var first chan string
		for i, c := range st.Calls {
			if i == 0 && st.ParallelAfter != "" {
				first = make(chan string, 1)
				client := *mcp
				client.id += 1000
				go func() {
					text, bad, err := client.call(c)
					if err != nil {
						text, bad = err.Error(), true
					}
					write(fakeLog{Call: c.ID, Result: text, IsError: bad})
					first <- fmt.Sprintf(`{"type":"tool_result","tool_use_id":%q,"content":[{"type":"text","text":%q}],"is_error":%t}`, c.ID, text, bad)
				}()
				for {
					if _, err := os.Stat(st.ParallelAfter); err == nil {
						break
					}
					time.Sleep(10 * time.Millisecond)
				}
				continue
			}
			if c.Builtin {
				results = append(results, fmt.Sprintf(`{"type":"tool_result","tool_use_id":%q,"content":%q}`, c.ID, c.Result))
				continue
			}
			text, isErr, err := mcp.call(c)
			if err != nil {
				text, isErr = err.Error(), true
			}
			write(fakeLog{Call: c.ID, Result: text, IsError: isErr})
			results = append(results, fmt.Sprintf(`{"type":"tool_result","tool_use_id":%q,"content":[{"type":"text","text":%q}],"is_error":%t}`, c.ID, text, isErr))
		}
		if first != nil {
			results = append(results, <-first)
		}
		if st.Early {
			assistant([]string{fmt.Sprintf(`{"type":"text","text":%q}`, st.Tail)})
			end()
		}
		if len(results) > 0 {
			emit(`{"type":"user","message":{"role":"user","content":[%s]},"session_id":%q}`, strings.Join(results, ","), session)
		}
	}
	emit(`{"type":"result","subtype":"success","is_error":false,"result":%q,"session_id":%q,"modelUsage":{"claude-fake":{"contextWindow":200000}}}`, last, session)
	return 0
}

type fakeMCP struct {
	url, token, timeout string
	tools               []string
	id                  int
}

func fakeConnect(path string) (*fakeMCP, error) {
	var cfg struct {
		MCPServers map[string]struct {
			Type    string            `json:"type"`
			URL     string            `json:"url"`
			Headers map[string]string `json:"headers"`
			Timeout int64             `json:"timeout"`
		} `json:"mcpServers"`
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, err
	}
	srv, ok := cfg.MCPServers["fibe"]
	if !ok {
		return nil, fmt.Errorf("no fibe server in %s", data)
	}
	m := &fakeMCP{url: srv.URL, token: srv.Headers["Authorization"], timeout: fmt.Sprint(srv.Timeout)}
	if _, err := m.rpc("initialize", `{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"fake","version":"1"}}`); err != nil {
		return nil, err
	}
	res, err := m.rpc("tools/list", `{}`)
	if err != nil {
		return nil, err
	}
	var list struct {
		Tools []struct {
			Name string `json:"name"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(res, &list); err != nil {
		return nil, err
	}
	for _, t := range list.Tools {
		m.tools = append(m.tools, t.Name)
	}
	return m, nil
}

func (m *fakeMCP) call(c fakeCall) (string, bool, error) {
	params := fmt.Sprintf(`{"name":%q,"arguments":%s,"_meta":{"claudecode/toolUseId":%q,"progressToken":1}}`, c.Name, c.Input, c.ID)
	res, err := m.rpc("tools/call", params)
	if err != nil {
		return "", false, err
	}
	var out struct {
		Content []struct {
			Type     string `json:"type"`
			Text     string `json:"text"`
			MimeType string `json:"mimeType"`
			Data     string `json:"data"`
		} `json:"content"`
		IsError bool `json:"isError"`
	}
	if err := json.Unmarshal(res, &out); err != nil {
		return "", false, err
	}
	var texts []string
	for _, c := range out.Content {
		if c.Type == "image" { // chat-images: картинка — отметкой с типом и данными
			texts = append(texts, fmt.Sprintf("[image %s %s]", c.MimeType, c.Data))
			continue
		}
		texts = append(texts, c.Text)
	}
	return strings.Join(texts, "\n"), out.IsError, nil
}

func (m *fakeMCP) rpc(method, params string) (json.RawMessage, error) {
	m.id++
	body := fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":%q,"params":%s}`, m.id, method, params)
	req, err := http.NewRequest(http.MethodPost, m.url, bytes.NewBufferString(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", m.token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	resp, err := (&http.Client{Timeout: time.Hour}).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: %d %s", method, resp.StatusCode, data)
	}
	var out struct {
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, err
	}
	if out.Error != nil {
		return nil, fmt.Errorf("%s: %s", method, out.Error.Message)
	}
	return out.Result, nil
}

func fakeReadLog(path string) []fakeLog {
	data, _ := os.ReadFile(path)
	var out []fakeLog
	for _, line := range bytes.Split(data, []byte("\n")) {
		var l fakeLog
		if json.Unmarshal(line, &l) == nil {
			out = append(out, l)
		}
	}
	return out
}
