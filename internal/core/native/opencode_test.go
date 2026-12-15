package native_test

import (
	"context"
	"io"
	"net/http"
	"os"
	"path"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/native"
)

// Сценарии opencode-go: номер сессии, имя клиента и проверка ключа
// (design §1–3, §5). Сети в тестах нет: хост opencode.ai подменяет ocTransport.

const ocGoBase = "https://opencode.ai/inference/go/anthropic"

// ocTransport — подменяет хост opencode.ai: записывает запросы и отдаёт ответы по очереди.
type ocTransport struct {
	mu       sync.Mutex
	reqs     []*http.Request
	bodies   []string // тела ответов; "" — ответ по формату запроса
	statuses []int    // коды ответов; 0 — 200
	err      error    // сбой транспорта
	redirect string   // Location ответа 302
	served   int
}

func (tr *ocTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	tr.mu.Lock()
	rec := req.Clone(req.Context())
	rec.Header = req.Header.Clone()
	if req.Body != nil {
		body, _ := io.ReadAll(req.Body)
		rec.Body = io.NopCloser(strings.NewReader(string(body)))
	}
	tr.reqs = append(tr.reqs, rec)
	n := tr.served
	tr.served++
	err := tr.err
	redirect := tr.redirect
	status := 200
	if n < len(tr.statuses) && tr.statuses[n] != 0 {
		status = tr.statuses[n]
	}
	data := advAnthroText("ok")
	if strings.HasSuffix(req.URL.Path, "/chat/completions") {
		data = advOAIText("ok")
	}
	if n < len(tr.bodies) && tr.bodies[n] != "" {
		data = tr.bodies[n]
	}
	tr.mu.Unlock()
	if err != nil {
		return nil, err
	}
	hdr := http.Header{"Content-Type": []string{"text/event-stream"}}
	if status != 200 {
		hdr = http.Header{}
	}
	if redirect != "" {
		status = http.StatusFound
		hdr.Set("Location", redirect)
	}
	return &http.Response{StatusCode: status, Header: hdr,
		Body: io.NopCloser(strings.NewReader(data)), Request: req}, nil
}

func (tr *ocTransport) count() int {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	return len(tr.reqs)
}

func (tr *ocTransport) sessions() []string {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	out := make([]string, len(tr.reqs))
	for i, r := range tr.reqs {
		out[i] = r.Header.Get("x-opencode-session")
	}
	return out
}

func (tr *ocTransport) userAgents() []string {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	out := make([]string, len(tr.reqs))
	for i, r := range tr.reqs {
		out[i] = r.Header.Get("User-Agent")
	}
	return out
}

func ocClient(tr *ocTransport) *http.Client {
	return &http.Client{Transport: tr}
}

// «Повтор после сбоя», оба формата: повтор несёт тот же номер и то же имя клиента.
func TestOCGoRetrySameSession(t *testing.T) {
	for _, format := range []string{config.FormatAnthropic, config.FormatOpenAI} {
		tr := &ocTransport{statuses: []int{http.StatusServiceUnavailable, 0}}
		c := native.NewStreamClient(native.StreamOptions{HTTPClient: ocClient(tr),
			RetryDelays: []time.Duration{time.Millisecond}, Version: "v0.3.0"})
		_, err := c.Send(t.Context(), native.StreamRequest{BaseURL: ocGoBase, Model: "glm-5.3",
			Format: format, Session: "sess-1", MaxTokens: 100}, nil)
		if err != nil {
			t.Fatalf("%s: ошибка Send: %v", format, err)
		}
		if tr.count() != 2 {
			t.Fatalf("%s: запросов %d, ожидалось 2", format, tr.count())
		}
		for i, s := range tr.sessions() {
			if s != "sess-1" {
				t.Errorf("%s: запрос %d: session %q", format, i+1, s)
			}
		}
		for i, ua := range tr.userAgents() {
			if ua != "openfibe/0.3.0" {
				t.Errorf("%s: запрос %d: User-Agent %q", format, i+1, ua)
			}
		}
	}
}

// «Другой сервис»: чужим адресам номер сессии и имя клиента не уходят, даже если Session задан.
func TestOCGoOtherService(t *testing.T) {
	cases := []struct {
		base   string
		wantOC bool
	}{
		{ocGoBase, true},
		{"https://opencode.ai:443/inference/go/anthropic", true},
		{"https://OPENCODE.ai/inference/go/anthropic", true},
		{"http://opencode.ai/inference/go/anthropic", false},
		{"https://opencode.ai.example.com/inference/go/anthropic", false},
		{"https://api.opencode.ai/v1", false},
		{"https://opencode.ai:8443/inference/go/anthropic", false},
		{"https://api.z.ai/api/anthropic", false},
	}
	for _, c := range cases {
		tr := &ocTransport{}
		sess, ua := "sess-1", "v0.3.0"
		req := native.StreamRequest{BaseURL: c.base, Model: "m", Format: config.FormatAnthropic,
			Session: sess, MaxTokens: 100}
		cl := native.NewStreamClient(native.StreamOptions{HTTPClient: ocClient(tr),
			RetryDelays: []time.Duration{time.Millisecond}, Version: ua})
		if _, err := cl.Send(t.Context(), req, nil); err != nil {
			t.Fatalf("%s: ошибка Send: %v", c.base, err)
		}
		got := tr.sessions()[0]
		if c.wantOC && got != sess {
			t.Errorf("%s: session %q, ожидался %q", c.base, got, sess)
		}
		if !c.wantOC && got != "" {
			t.Errorf("%s: session %q не нужен", c.base, got)
		}
		if !c.wantOC && strings.HasPrefix(tr.userAgents()[0], "openfibe/") {
			t.Errorf("%s: User-Agent %q не нужен", c.base, tr.userAgents()[0])
		}
	}
}

// Пустой номер у адреса OpenCode — ошибка до отправки и без повторов, оба формата.
func TestOCGoEmptySessionRefused(t *testing.T) {
	for _, format := range []string{config.FormatAnthropic, config.FormatOpenAI} {
		tr := &ocTransport{}
		cl := native.NewStreamClient(native.StreamOptions{HTTPClient: ocClient(tr),
			RetryDelays: []time.Duration{time.Millisecond}})
		_, err := cl.Send(t.Context(), native.StreamRequest{BaseURL: ocGoBase, Model: "m",
			Format: format, MaxTokens: 100}, nil)
		if err == nil || err.Error() != "model request: session id is not set" {
			t.Fatalf("%s: ошибка %v", format, err)
		}
		if tr.count() != 0 {
			t.Fatalf("%s: запросов %d", format, tr.count())
		}
	}
}

// «Выпущенная версия»: версия v0.3.0 даёт User-Agent openfibe/0.3.0.
func TestOCGoReleasedVersion(t *testing.T) {
	if got := native.UserAgent("v0.3.0"); got != "openfibe/0.3.0" {
		t.Fatalf("UserAgent(v0.3.0) = %q", got)
	}
	tr := &ocTransport{}
	cl := native.NewStreamClient(native.StreamOptions{HTTPClient: ocClient(tr),
		RetryDelays: []time.Duration{time.Millisecond}, Version: "v0.3.0"})
	_, err := cl.Send(t.Context(), native.StreamRequest{BaseURL: ocGoBase, Model: "m",
		Session: "s", MaxTokens: 100}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if ua := tr.userAgents()[0]; ua != "openfibe/0.3.0" {
		t.Fatalf("User-Agent %q", ua)
	}
}

// «Сборка без версии»: пустая, (devel) и недопустимые знаки дают openfibe/dev.
func TestOCGoBuildWithoutVersion(t *testing.T) {
	for _, v := range []string{"", "(devel)", "0.3.0 (bad)", "0.3\n0", "v", "1.0+x y"} {
		if got := native.UserAgent(v); got != "openfibe/dev" {
			t.Errorf("UserAgent(%q) = %q", v, got)
		}
	}
	tr := &ocTransport{}
	cl := native.NewStreamClient(native.StreamOptions{HTTPClient: ocClient(tr),
		RetryDelays: []time.Duration{time.Millisecond}})
	_, err := cl.Send(t.Context(), native.StreamRequest{BaseURL: ocGoBase, Model: "m",
		Session: "s", MaxTokens: 100}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if ua := tr.userAgents()[0]; ua != "openfibe/dev" {
		t.Fatalf("User-Agent %q", ua)
	}
}

// ocRunReq — запрос исполнителя на адрес OpenCode Go.
func ocRunReq(t *testing.T) executor.ExecRequest {
	t.Helper()
	req := executor.ExecRequest{WorkDir: t.TempDir(), Prompt: "review the patch",
		Mode: executor.ModeReadOnly, Timeout: 30 * time.Second,
		Profile: config.Profile{Name: "glm", Kind: config.KindAPI, BaseURL: ocGoBase,
			Model: "glm-5.3", Lane: config.LaneFree, Format: config.FormatAnthropic}}
	if err := os.WriteFile(path.Join(req.WorkDir, "note.txt"), []byte("oc-marker\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	req.JSONSchema = advSchema
	return req
}

func ocEx(tr *ocTransport) *native.Executor {
	return native.New(native.Options{HTTPClient: ocClient(tr), RetryDelays: []time.Duration{time.Millisecond}})
}

// «Запуск ревьюера»: напоминание о схеме и все запросы запуска несут один номер,
// другой запуск — другой.
func TestOCGoReviewerRun(t *testing.T) {
	tr := &ocTransport{bodies: []string{
		advAnthroToolCall("tu_1", "read_file", `{"path":"note.txt"}`),
		advAnthroText("looked at it"),
		advAnthroText("still text"),
	}}
	res, err := ocEx(tr).Run(t.Context(), ocRunReq(t))
	if err != nil {
		t.Fatalf("ошибка Run: %v", err)
	}
	if !res.IsError {
		t.Fatalf("итог не сбой: %+v", res)
	}
	if tr.count() != 3 {
		t.Fatalf("запросов %d, ожидалось 3", tr.count())
	}
	first := tr.sessions()[0]
	if first == "" {
		t.Fatal("номер сессии пуст")
	}
	for i, s := range tr.sessions() {
		if s != first {
			t.Fatalf("запрос %d: номер %q, ожидался %q", i+1, s, first)
		}
	}
	tr2 := &ocTransport{bodies: []string{advAnthroToolCall("tu_9", "structured_output", `{"verdict":"approve","summary":"ok"}`)}}
	if res, err := ocEx(tr2).Run(t.Context(), ocRunReq(t)); err != nil || res.IsError {
		t.Fatalf("второй запуск: %v %+v", err, res)
	}
	if s2 := tr2.sessions()[0]; s2 == first || s2 == "" {
		t.Fatalf("номер другого запуска %q совпал с первым", s2)
	}
}

// «Содержание номера»: номер запуска агента — 32 шестнадцатеричных знака.
func TestOCGoRunSessionContent(t *testing.T) {
	tr := &ocTransport{bodies: []string{advAnthroToolCall("tu_9", "structured_output", `{"verdict":"approve","summary":"ok"}`)}}
	if res, err := ocEx(tr).Run(t.Context(), ocRunReq(t)); err != nil || res.IsError {
		t.Fatalf("%v %+v", err, res)
	}
	s := tr.sessions()[0]
	if !regexp.MustCompile(`^[0-9a-f]{32}$`).MatchString(s) {
		t.Fatalf("номер %q не из 32 шестнадцатеричных знаков", s)
	}
}

// «Неверный ключ»: 401 — отказ по адресу сервиса; ключ в тексте не появляется,
// запрос расхода идёт без номера сессии.
func TestOCGoCheckKeyRejected(t *testing.T) {
	const key = "sk-secret-oc"
	tr := &ocTransport{statuses: []int{http.StatusUnauthorized},
		bodies: []string{`{"error":{"message":"bad token ` + key + `"}}`}}
	err := native.CheckKey(t.Context(), ocClient(tr), ocGoBase, key, "")
	if err == nil || !strings.Contains(err.Error(), "the service https://opencode.ai rejected the API key") {
		t.Fatalf("ошибка %v", err)
	}
	if strings.Contains(err.Error(), key) {
		t.Fatalf("ошибка содержит ключ: %v", err)
	}
	if tr.count() != 1 {
		t.Fatalf("запросов %d", tr.count())
	}
	r := tr.reqs[0]
	if r.Method != http.MethodGet || r.URL.Path != "/inference/go/v1/usage" {
		t.Fatalf("%s %s", r.Method, r.URL.Path)
	}
	if r.Header.Get("Authorization") != "Bearer "+key {
		t.Fatalf("Authorization %q", r.Header.Get("Authorization"))
	}
	if r.Header.Get("x-opencode-session") != "" {
		t.Fatal("запрос расхода нёс номер сессии")
	}
	if r.Header.Get("User-Agent") != "openfibe/dev" {
		t.Fatalf("User-Agent %q", r.Header.Get("User-Agent"))
	}
}

// «Нет подписки»: 403 — текст сервиса, ключа в нём нет.
func TestOCGoCheckKeyNoSubscription(t *testing.T) {
	const key = "sk-secret-oc"
	tr := &ocTransport{statuses: []int{http.StatusForbidden},
		bodies: []string{`{"error":{"message":"no Go subscription for ` + key + `"}}`}}
	err := native.CheckKey(t.Context(), ocClient(tr), ocGoBase, key, "")
	if err == nil || !strings.Contains(err.Error(), "no Go subscription") {
		t.Fatalf("ошибка %v", err)
	}
	if strings.Contains(err.Error(), key) {
		t.Fatalf("ошибка содержит ключ: %v", err)
	}
}

// «Рабочий ключ»: 200 — ключ принят, тело не разбирается; пустой ключ — nil без запроса.
func TestOCGoCheckKeyWorks(t *testing.T) {
	tr := &ocTransport{bodies: []string{"not json at all"}}
	if err := native.CheckKey(t.Context(), ocClient(tr), ocGoBase, "sk-ok", ""); err != nil {
		t.Fatalf("ошибка %v", err)
	}
	if tr.count() != 1 {
		t.Fatalf("запросов %d", tr.count())
	}
	tr2 := &ocTransport{}
	if err := native.CheckKey(t.Context(), ocClient(tr2), ocGoBase, "", ""); err != nil {
		t.Fatalf("пустой ключ: %v", err)
	}
	if tr2.count() != 0 {
		t.Fatalf("запросов %d", tr2.count())
	}
}

// «Сервис недоступен»: 500 и сбой сети — недоступность без утверждения о ключе;
// ключа в тексте нет. Перенаправление на чужой адрес отвергается.
func TestOCGoCheckKeyServiceUnavailable(t *testing.T) {
	const key = "sk-secret-oc"
	tr := &ocTransport{statuses: []int{http.StatusInternalServerError},
		bodies: []string{"boom " + key}}
	err := native.CheckKey(t.Context(), ocClient(tr), ocGoBase, key, "")
	if err == nil || !strings.Contains(err.Error(), "unavailable") {
		t.Fatalf("ошибка %v", err)
	}
	if strings.Contains(err.Error(), "rejected the API key") || strings.Contains(err.Error(), key) {
		t.Fatalf("ошибка утверждает ключ: %v", err)
	}
	tr2 := &ocTransport{err: context.DeadlineExceeded}
	if err := native.CheckKey(t.Context(), ocClient(tr2), ocGoBase, key, ""); err == nil ||
		!strings.Contains(err.Error(), "unavailable") {
		t.Fatalf("сбой сети: %v", err)
	}
	tr3 := &ocTransport{redirect: "https://evil.example.com/steal"}
	if err := native.CheckKey(t.Context(), ocClient(tr3), ocGoBase, key, ""); err == nil {
		t.Fatal("перенаправление принято")
	}
	if tr3.count() != 1 {
		t.Fatalf("запросов %d: ключ ушёл по перенаправлению", tr3.count())
	}
}

// «Другой адрес OpenCode»: оплата с баланса (/inference/anthropic) проверку не проходит.
func TestOCGoCheckKeyOtherOpenCodeAddress(t *testing.T) {
	tr := &ocTransport{}
	if err := native.CheckKey(t.Context(), ocClient(tr), "https://opencode.ai/inference/anthropic", "sk-x", ""); err != nil {
		t.Fatalf("ошибка %v", err)
	}
	if tr.count() != 0 {
		t.Fatalf("запросов %d", tr.count())
	}
}

// Ключ, повторённый сервисом, не попадает в текст ошибки ни на одном пути: в теле
// отказа, на границе обрезки длинного тела, в адресе перенаправления, в событии потока.
func TestOCGoKeyNotInErrors(t *testing.T) {
	const key = "placeholder-for-the-service-key"
	long := strings.Repeat("x", 490) + key
	streamErr := "data: {\"type\":\"error\",\"error\":{\"type\":\"e\",\"message\":\"bad " + key + "\"}}\n\n"
	oaiErr := "data: {\"error\":{\"type\":\"e\",\"message\":\"bad " + key + "\"}}\n\n"
	send := func(format string) func(*ocTransport) error {
		return func(tr *ocTransport) error {
			c := native.NewStreamClient(native.StreamOptions{HTTPClient: ocClient(tr), RetryDelays: []time.Duration{}})
			_, err := c.Send(t.Context(), native.StreamRequest{BaseURL: ocGoBase, Model: "m", MaxTokens: 10, Session: "s",
				Format: format, APIKey: key, Messages: []native.Message{{Role: "user", Content: []byte(`"hi"`)}}}, nil)
			return err
		}
	}
	list := func(tr *ocTransport) error {
		_, err := native.ListModels(t.Context(), ocClient(tr), ocGoBase, "anthropic", key)
		return err
	}
	check := func(tr *ocTransport) error {
		return native.CheckKey(t.Context(), ocClient(tr), ocGoBase, key, "")
	}
	for name, call := range map[string]func(*ocTransport) error{"ход": send("anthropic"), "ход openai": send("openai"), "список": list, "проверка": check} {
		for kind, tr := range map[string]*ocTransport{
			"тело json":       {statuses: []int{403}, bodies: []string{`{"error":{"message":"bad ` + key + `"}}`}},
			"длинное тело":    {statuses: []int{403}, bodies: []string{long}},
			"перенаправление": {redirect: "https://evil.example.com/?k=" + key},
		} {
			err := call(tr)
			// Часть ключа на границе обрезки — тоже утечка.
			if err == nil || strings.Contains(err.Error(), key[:8]) {
				t.Errorf("%s, %s: %v", name, kind, err)
			}
		}
	}
	for format, body := range map[string]string{"anthropic": streamErr, "openai": oaiErr} {
		if err := send(format)(&ocTransport{bodies: []string{body}}); err == nil || strings.Contains(err.Error(), key[:8]) {
			t.Errorf("событие потока %s: %v", format, err)
		}
	}
}
