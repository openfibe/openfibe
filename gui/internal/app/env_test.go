package app

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/codex/codextest"
)

// envShell пишет исполняемый скрипт-шелл и возвращает его путь.
func envShell(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "fakesh")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

// Шелл входа печатает приветствие и PATH между метками: берётся PATH, шелл
// вызван как шелл входа и интерактивный.
func TestShellPATHFromLoginShell(t *testing.T) {
	args := filepath.Join(t.TempDir(), "args")
	sh := envShell(t, `echo "$@" > `+args+`
echo "Welcome to the machine"
PATH=/opt/tools/bin:/usr/bin
eval "$4"
echo "bye"
`)
	got := ShellPATH(context.Background(), sh, 5*time.Second, "/usr/bin", "/home/u")
	if !got.FromShell || got.Path != "/opt/tools/bin:/usr/bin" || got.Reason != "" {
		t.Fatalf("ShellPATH = %+v", got)
	}
	raw, err := os.ReadFile(args)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(raw), "-l -i -c ") {
		t.Fatalf("shell args = %q", raw)
	}
}

// Зависший шелл снимается по сроку вместе с потомками, PATH — запасной, с причиной.
func TestShellPATHHungShell(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "pid")
	sh := envShell(t, "sleep 60 &\necho $! > "+pidFile+"\nwait\n")
	start := time.Now()
	// Срок 2 с: первый запуск свежего скрипта на macOS бывает дольше 300 мс,
	// и шелл снимался раньше, чем запускал потомка.
	got := ShellPATH(context.Background(), sh, 2*time.Second, "/usr/bin", "/home/u")
	if time.Since(start) > 5*time.Second {
		t.Fatalf("ShellPATH waited %v", time.Since(start))
	}
	if got.FromShell || !strings.Contains(got.Reason, "did not answer") {
		t.Fatalf("ShellPATH = %+v", got)
	}
	if !strings.HasPrefix(got.Path, "/usr/bin:") || !strings.Contains(got.Path, "/home/u/go/bin") {
		t.Fatalf("fallback PATH = %q", got.Path)
	}
	raw, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(string(raw)))
	deadline := time.Now().Add(5 * time.Second)
	for syscall.Kill(pid, 0) == nil {
		if time.Now().After(deadline) {
			t.Fatalf("child %d of the hung shell is still alive", pid)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestShellPATHFallbacks(t *testing.T) {
	for name, tc := range map[string]struct {
		shell  string
		reason string
	}{
		"no SHELL":     {"", "SHELL is not set"},
		"missing":      {filepath.Join(t.TempDir(), "nosh"), "run login shell"},
		"no markers":   {envShell(t, "echo hello\n"), "did not print PATH"},
		"fails":        {envShell(t, "exit 3\n"), "exit code 3"},
		"empty answer": {envShell(t, `printf '%s%s' "__FIBE_PATH__" "__FIBE_PATH__"`+"\n"), "did not print PATH"},
	} {
		t.Run(name, func(t *testing.T) {
			got := ShellPATH(context.Background(), tc.shell, 5*time.Second, "/a:/opt/homebrew/bin", "/h")
			if got.FromShell || !strings.Contains(got.Reason, tc.reason) {
				t.Fatalf("ShellPATH = %+v, want reason %q", got, tc.reason)
			}
			// Свой PATH первым, обычные каталоги без повторов.
			if !strings.HasPrefix(got.Path, "/a:/opt/homebrew/bin:") || strings.Count(got.Path, "/opt/homebrew/bin") != 1 {
				t.Fatalf("fallback PATH = %q", got.Path)
			}
		})
	}
}

// envStand — стенд, который считает запросы.
type envStand struct {
	mu   sync.Mutex
	reqs []string
}

func (s *envStand) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.reqs = append(s.reqs, r.Method+" "+r.URL.Path)
	s.mu.Unlock()
	if r.Method == http.MethodGet && r.URL.Path == "/v1/models" {
		_, _ = w.Write([]byte(`{"data":[{"id":"m"}]}`))
		return
	}
	w.WriteHeader(http.StatusTeapot)
}

func envItem(t *testing.T, r EnvReport, name string) EnvItem {
	t.Helper()
	for _, it := range r.Items {
		if it.Name == name {
			return it
		}
	}
	t.Fatalf("no %q in %+v", name, r.Items)
	return EnvItem{}
}

func envLook(found map[string]string) func(string) (string, error) {
	return func(name string) (string, error) {
		if p, ok := found[name]; ok {
			return p, nil
		}
		return "", errors.New("executable file not found in $PATH")
	}
}

// Без профилей: путь назван, предложено создать из примера, файлов не появилось.
func TestCheckEnvNoProfiles(t *testing.T) {
	global := filepath.Join(t.TempDir(), "fibe")
	r := CheckEnv(context.Background(), EnvDeps{GlobalDir: global, LookPath: envLook(map[string]string{"git": "/usr/bin/git"})})
	it := envItem(t, r, "profiles")
	if it.OK || !strings.Contains(it.Detail, filepath.Join(global, "profiles.yaml")) || !strings.Contains(it.Fix, "example") {
		t.Fatalf("profiles = %+v", it)
	}
	if lm := envItem(t, r, "local model"); lm.OK {
		t.Fatalf("local model without profiles = %+v", lm)
	}
	if g := envItem(t, r, "git"); !g.OK || g.Detail != "/usr/bin/git" {
		t.Fatalf("git = %+v", g)
	}
	if c := envItem(t, r, "claude"); c.OK || c.Fix == "" {
		t.Fatalf("claude = %+v", c)
	}
	if _, err := os.Stat(global); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("check created %s: %v", global, err)
	}
	if r.Ready() {
		t.Fatal("report without profiles is ready")
	}
}

func envProfiles(t *testing.T, url string) string {
	t.Helper()
	global := t.TempDir()
	cfg := "default_local: stand\nprofiles:\n  stand:\n    kind: local_stand\n    family: qwen\n    lane: free\n    base_url: " + url + "\n    model: m\n"
	if err := os.WriteFile(filepath.Join(global, "profiles.yaml"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	return global
}

// Модель отвечает: проверка спросила только список моделей — ни гейта, ни ходов.
func TestCheckEnvAsksOnlyModelList(t *testing.T) {
	st := &envStand{}
	srv := httptest.NewServer(st)
	defer srv.Close()
	r := CheckEnv(context.Background(), EnvDeps{GlobalDir: envProfiles(t, srv.URL),
		LookPath: envLook(map[string]string{"git": "/g", "go": "/go", "claude": "/c"})})
	if it := envItem(t, r, "local model"); !it.OK || !strings.Contains(it.Detail, srv.URL) {
		t.Fatalf("local model = %+v", it)
	}
	if !r.Ready() {
		t.Fatalf("report = %+v", r)
	}
	if strings.Join(st.reqs, ",") != "GET /v1/models" {
		t.Fatalf("requests = %v", st.reqs)
	}
}

// Модель не отвечает: адрес и причина названы.
func TestCheckEnvModelDown(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close()
	r := CheckEnv(context.Background(), EnvDeps{GlobalDir: envProfiles(t, url), LookPath: envLook(nil)})
	it := envItem(t, r, "local model")
	if it.OK || !strings.Contains(it.Detail, url) || !strings.Contains(it.Detail, "refused") {
		t.Fatalf("local model = %+v", it)
	}
}

// Пример профилей создаётся, существующий файл не перезаписывается.
func TestCreateProfilesKeepsExisting(t *testing.T) {
	global := filepath.Join(t.TempDir(), "fibe")
	p, err := CreateProfiles(global)
	if err != nil || p != filepath.Join(global, "profiles.yaml") {
		t.Fatalf("CreateProfiles = %q, %v", p, err)
	}
	if fi, err := os.Stat(p); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("file mode: %v %v", fi, err)
	}
	if fi, err := os.Stat(global); err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("dir mode: %v %v", fi, err)
	}
	if r := CheckEnv(context.Background(), EnvDeps{GlobalDir: global, LookPath: envLook(nil)}); !envItem(t, r, "profiles").OK {
		t.Fatalf("example does not load: %+v", envItem(t, r, "profiles"))
	}
	if err := os.WriteFile(p, []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := CreateProfiles(global); !errors.Is(err, os.ErrExist) {
		t.Fatalf("second CreateProfiles: %v", err)
	}
	if raw, _ := os.ReadFile(p); string(raw) != "mine" {
		t.Fatalf("existing file overwritten: %q", raw)
	}
}

// Адрес отвечает, но списка моделей там нет: модель не готова, код ответа назван.
func TestCheckEnvModelNotFound(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	r := CheckEnv(context.Background(), EnvDeps{GlobalDir: envProfiles(t, srv.URL), LookPath: envLook(nil)})
	if it := envItem(t, r, "local model"); it.OK || !strings.Contains(it.Detail, "404") {
		t.Fatalf("local model = %+v", it)
	}
}

// Адрес модели из закоммиченного чужого конфига не спрашивается (design: доверие до сети).
func TestCheckEnvUntrustedRepoAddress(t *testing.T) {
	st := &envStand{}
	srv := httptest.NewServer(st)
	defer srv.Close()
	global := envProfiles(t, "http://127.0.0.1:1")
	repo := envTracked(t, "profiles:\n  stand:\n    kind: local_stand\n    family: qwen\n    lane: free\n    base_url: "+srv.URL+"\n")
	r := CheckEnv(context.Background(), EnvDeps{GlobalDir: global, Repo: repo, LookPath: envLook(nil)})
	if it := envItem(t, r, "local model"); it.OK || !strings.Contains(it.Detail, "tracked by git") {
		t.Fatalf("local model = %+v", it)
	}
	if len(st.reqs) != 0 {
		t.Fatalf("requests to the repository's address: %v", st.reqs)
	}
}

// envTracked — репозиторий с закоммиченным .fibe/profiles.yaml.
func envTracked(t *testing.T, cfg string) string {
	t.Helper()
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, ".fibe"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".fibe", "profiles.yaml"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "-q"}, {"add", "-f", ".fibe/profiles.yaml"}, {"-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qm", "x"}} {
		if out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	return repo
}

// Программу codex из чужого закоммиченного конфига не запускают ни экран окружения,
// ни список моделей.
func TestUntrustedRepoCodexProgram(t *testing.T) {
	bin := codextest.Install(t, codextest.Script{App: codextest.App{Models: `{"data":[]}`}})
	repo := envTracked(t, "profiles:\n  gpt:\n    kind: codex_sub\n    family: gpt\n    lane: paid\n    program: "+bin+"\n")
	global := envProfiles(t, "http://127.0.0.1:1")
	r := CheckEnv(context.Background(), EnvDeps{GlobalDir: global, Repo: repo, LookPath: envLook(nil)})
	if it := envItem(t, r, "codex"); it.OK || !strings.Contains(it.Detail, "tracked by git") || it.Fix == "" {
		t.Errorf("codex = %+v", it)
	}
	api, setup := NewSettingsAPI()
	setup(global, nil)
	if _, err := api.CodexModels(context.Background(), repo, "gpt"); err == nil || !strings.Contains(err.Error(), "tracked by git") {
		t.Errorf("CodexModels: %v", err)
	}
	if _, ok := codextest.Login(t); ok {
		t.Error("программа репозитория запущена")
	}
	if _, ok := codextest.AppLaunch(t); ok {
		t.Error("программа репозитория запущена списком моделей")
	}
}

func envHas(t *testing.T, r EnvReport, name string) bool {
	t.Helper()
	for _, it := range r.Items {
		if it.Name == name {
			return true
		}
	}
	return false
}

// envConfig — общий конфиг со стендом и заданными дополнительными профилями.
func envConfig(t *testing.T, url, extra string) string {
	t.Helper()
	global := t.TempDir()
	cfg := "default_local: stand\nprofiles:\n  stand:\n    kind: local_stand\n    family: qwen\n    lane: free\n    base_url: " + url + "\n    model: m\n" + extra
	if err := os.WriteFile(filepath.Join(global, "profiles.yaml"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	return global
}

// desktop-app «Профилей ChatGPT нет»: профилей codex_sub нет — строки codex нет,
// строка claude как раньше.
func TestCheckEnvNoChatGPTProfiles(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	r := CheckEnv(context.Background(), EnvDeps{GlobalDir: envConfig(t, srv.URL, ""),
		LookPath: envLook(map[string]string{"git": "/g", "go": "/go", "claude": "/c"})})
	if envHas(t, r, "codex") {
		t.Fatalf("report without codex_sub profiles mentions codex: %+v", r.Items)
	}
	if !envHas(t, r, "claude") {
		t.Fatal("claude row disappeared without codex_sub profiles")
	}
}

// desktop-app «Вход в codex не выполнен»: строка есть, codex не готов, команда
// входа названа; почта из вывода не проходит.
func TestCheckEnvCodexNotLoggedIn(t *testing.T) {
	fake := codextest.Install(t, codextest.Script{Login: "Not logged in\n"})
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	r := CheckEnv(context.Background(), EnvDeps{GlobalDir: envConfig(t, srv.URL,
		"  gpt:\n    kind: codex_sub\n    program: "+fake+"\n"),
		LookPath: envLook(map[string]string{"git": "/g", "go": "/go", "claude": "/c"})})
	it := envItem(t, r, "codex")
	if it.OK || !strings.Contains(it.Detail, "codex login") {
		t.Fatalf("codex = %+v", it)
	}
}

// Вход выполнен: строка готова с путём; проверка codex к модели не обращается.
func TestCheckEnvCodexSignedIn(t *testing.T) {
	fake := codextest.Install(t, codextest.Script{})
	st := &envStand{}
	srv := httptest.NewServer(st)
	defer srv.Close()
	r := CheckEnv(context.Background(), EnvDeps{GlobalDir: envConfig(t, srv.URL,
		"  gpt:\n    kind: codex_sub\n    program: "+fake+"\n"),
		LookPath: envLook(map[string]string{"git": "/g", "go": "/go", "claude": "/c"})})
	if it := envItem(t, r, "codex"); !it.OK || it.Detail != fake {
		t.Fatalf("codex = %+v, want path %s", it, fake)
	}
	if strings.Join(st.reqs, ",") != "GET /v1/models" {
		t.Fatalf("requests = %v", st.reqs)
	}
}

// desktop-app «Только ChatGPT»: платный профиль — codex_sub, claude не установлен
// и ни один профиль его не запускает — строку claude экран не предлагает.
func TestCheckEnvOnlyChatGPT(t *testing.T) {
	fake := codextest.Install(t, codextest.Script{})
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	r := CheckEnv(context.Background(), EnvDeps{GlobalDir: envConfig(t, srv.URL,
		"  gpt:\n    kind: codex_sub\n    program: "+fake+"\n"),
		LookPath: envLook(map[string]string{"git": "/g", "go": "/go"})})
	if envHas(t, r, "claude") {
		t.Fatalf("claude row suggested without any claude profile: %+v", r.Items)
	}
	if it := envItem(t, r, "codex"); !it.OK {
		t.Fatalf("codex = %+v", it)
	}
}

// Локальный профиль на исполнителе cli — claude нужен; codex не найден — причина названа.
func TestCheckEnvCodexMissingLocalOnClaude(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	r := CheckEnv(context.Background(), EnvDeps{GlobalDir: envConfig(t, srv.URL,
		"    executor: cli\n  gpt:\n    kind: codex_sub\n    program: "+filepath.Join(t.TempDir(), "codex")+"\n"),
		LookPath: envLook(map[string]string{"git": "/g", "go": "/go"})})
	if it := envItem(t, r, "claude"); it.OK || it.Fix == "" {
		t.Fatalf("claude = %+v", it)
	}
	if it := envItem(t, r, "codex"); it.OK || !strings.Contains(it.Detail, "not installed") {
		t.Fatalf("codex = %+v", it)
	}
}

// Профиль claude в конфиге есть — строка claude показывается и с подсказкой.
func TestCheckEnvCodexWithClaudeProfile(t *testing.T) {
	fake := codextest.Install(t, codextest.Script{})
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	r := CheckEnv(context.Background(), EnvDeps{GlobalDir: envConfig(t, srv.URL,
		"  gpt:\n    kind: codex_sub\n    program: "+fake+"\n"+
			"  sonnet:\n    kind: claude_sub\n    family: claude\n    lane: paid\n    model: sonnet\n"),
		LookPath: envLook(map[string]string{"git": "/g", "go": "/go"})})
	c := envItem(t, r, "claude")
	if c.OK || c.Fix == "" {
		t.Fatalf("claude = %+v", c)
	}
}

// desktop-app «Заглушка git на macOS»: git в PATH есть, но поставить его ещё нужно.
func TestCheckEnvStubGit(t *testing.T) {
	r := CheckEnv(context.Background(), EnvDeps{GlobalDir: t.TempDir(), LookPath: envLook(map[string]string{"git": "/usr/bin/git"}),
		Installed: func() error { return errors.New("stub") }})
	if g := envItem(t, r, "git"); g.OK || !strings.Contains(g.Fix, "xcode-select --install") {
		t.Fatalf("git = %+v", g)
	}
}
