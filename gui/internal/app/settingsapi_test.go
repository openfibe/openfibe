package app

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/openfibe/openfibe/internal/core/config"
)

const setGlobal = `# мои профили
default_local: stand
default_paid: opus
profiles:
  stand:
    kind: local_stand
    family: qwen
    lane: free
    base_url: http://127.0.0.1:1
    model: m
  gemma:
    kind: local_stand
    family: gemma
    lane: free
    base_url: http://127.0.0.1:1
    model: g
  opus:
    kind: claude_sub
    family: claude
    lane: paid
  sonnet:
    kind: claude_sub
    family: claude
    lane: paid
    extra_field: keep   # незнакомое поле
modes:
  balanced:
    candidates: 2
  quality:
    paid: opus
`

// setEnv — общий конфиг и репозиторий со своим default_local.
func setEnv(t *testing.T) (api *SettingsAPI, global, repo string) {
	t.Helper()
	dir := t.TempDir()
	global = filepath.Join(dir, "global")
	repo = filepath.Join(dir, "repo")
	for _, d := range []string{global, filepath.Join(repo, ".fibe")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(config.GlobalPath(global), []byte(setGlobal), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config.RepoPath(repo), []byte("default_local: gemma\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	api, attach := NewSettingsAPI()
	attach(global, nil)
	return api, global, repo
}

// edits — правки в том виде, в каком их присылает окно (числа JSON — float64).
func edits(t *testing.T, s string) []config.Edit {
	t.Helper()
	var e []config.Edit
	if err := json.Unmarshal([]byte(s), &e); err != nil {
		t.Fatal(err)
	}
	return e
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// add-gui 5.8, спека app-settings «Где живут настройки» и «Запись конфига не портит
// его»: экран видит действующее значение и файл-источник; запись в общий конфиг
// меняет только значение, файл репозитория не трогает.
func TestSettingsLoadAndSave(t *testing.T) {
	api, global, repo := setEnv(t)
	s := api.Load(repo)
	if s.Config.Error != "" || s.Config.Effective.DefaultLocal != "gemma" {
		t.Fatalf("загрузка: %+v", s.Config)
	}
	if s.Config.Source["default_local"] != config.RepoPath(repo) || s.Config.Source["default_paid"] != config.GlobalPath(global) {
		t.Fatalf("источники: %v", s.Config.Source)
	}
	if got := s.Uses["opus"]; strings.Join(got, ",") != "default_paid,modes.quality.paid" {
		t.Fatalf("где занят opus: %v", s.Uses)
	}
	if len(s.Uses["sonnet"]) != 0 {
		t.Fatalf("sonnet не занят: %v", s.Uses["sonnet"])
	}
	repoBefore := read(t, config.RepoPath(repo))

	if err := api.Save(repo, false, s.Config.Global.File.Version,
		edits(t, `[{"Key":["modes","quality","paid"],"Value":"sonnet"},{"Key":["modes","quality","candidates"],"Value":2}]`)); err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(setGlobal, "  quality:\n    paid: opus\n", "  quality:\n    paid: sonnet\n    candidates: 2\n", 1)
	if got := read(t, config.GlobalPath(global)); got != want {
		t.Fatalf("общий конфиг:\n%s\nждали:\n%s", got, want)
	}
	if read(t, config.RepoPath(repo)) != repoBefore {
		t.Fatal("файл репозитория изменился")
	}
	s = api.Load(repo)
	if m := s.Config.Modes[2]; m.Name != config.ModeQuality || m.Paid != "sonnet" || m.Candidates != 2 {
		t.Fatalf("режим после записи: %+v", s.Config.Modes)
	}
}

// Спека app-settings «Режимы»: сочетание одного семейства не сохраняется,
// сброс режима убирает только его раздел.
func TestSettingsModes(t *testing.T) {
	api, global, repo := setEnv(t)
	base := api.Load(repo).Config.Global.File.Version
	err := api.Save(repo, false, base, edits(t, `[{"Key":["modes","quality","local"],"Value":"stand"},{"Key":["modes","quality","paid"],"Value":"stand"}]`))
	if err == nil {
		t.Fatal("кандидаты и платный профиль одного семейства сохранились")
	}
	if read(t, config.GlobalPath(global)) != setGlobal {
		t.Fatal("неверная настройка записалась")
	}
	if err := api.Save(repo, false, base, edits(t, `[{"Key":["modes","quality"],"Delete":true}]`)); err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(setGlobal, "  quality:\n    paid: opus\n", "", 1)
	if got := read(t, config.GlobalPath(global)); got != want {
		t.Fatalf("сброс quality:\n%s", got)
	}
}

// Спека app-settings «Файл изменили снаружи»: устаревшая версия — отказ с
// ErrChanged, файл остаётся чужим, Load показывает новое содержимое.
func TestSettingsExternalChange(t *testing.T) {
	api, global, repo := setEnv(t)
	base := api.Load(repo).Config.Global.File.Version
	changed := strings.Replace(setGlobal, "default_paid: opus", "default_paid: sonnet", 1)
	if err := os.WriteFile(config.GlobalPath(global), []byte(changed), 0o600); err != nil {
		t.Fatal(err)
	}
	err := api.Save(repo, false, base, edits(t, `[{"Key":["default_local"],"Value":"gemma"}]`))
	if !errors.Is(err, config.ErrChanged) {
		t.Fatalf("ждали ErrChanged: %v", err)
	}
	if read(t, config.GlobalPath(global)) != changed {
		t.Fatal("чужое изменение затёрто")
	}
	if s := api.Load(repo); s.Config.Effective.DefaultPaid != "sonnet" {
		t.Fatalf("новое содержимое не видно: %+v", s.Config.Effective)
	}
}

// Спека app-settings «Удаление занятого профиля»: отказ называет, где он занят;
// свободный профиль удаляется.
func TestSettingsDeleteProfile(t *testing.T) {
	api, global, repo := setEnv(t)
	base := api.Load(repo).Config.Global.File.Version
	err := api.DeleteProfile(repo, false, base, "opus")
	if err == nil || !strings.Contains(err.Error(), "default_paid, modes.quality.paid") {
		t.Fatalf("занятый профиль: %v", err)
	}
	// Ревью этапа 5: default_local общего файла перекрыт проектом (gemma), но stand
	// остаётся занятым — без него общий файл сломался бы для других проектов.
	if u := api.Load(repo).Uses["stand"]; strings.Join(u, ",") != "default_local" {
		t.Errorf("занятость stand на экране: %v", u)
	}
	if err := api.DeleteProfile(repo, false, base, "stand"); err == nil {
		t.Error("удалён профиль, занятый общим файлом")
	}
	if err := api.DeleteProfile(repo, false, base, "sonnet"); err != nil {
		t.Fatal(err)
	}
	if got := read(t, config.GlobalPath(global)); strings.Contains(got, "sonnet") || !strings.Contains(got, "# мои профили") {
		t.Fatalf("после удаления:\n%s", got)
	}
}

// Битый файл: экран открывается, называет файл и строку, запись отказывает.
func TestSettingsBrokenLayer(t *testing.T) {
	api, _, repo := setEnv(t)
	if err := os.WriteFile(config.RepoPath(repo), []byte("default_local: [\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := api.Load(repo)
	if !strings.Contains(s.Config.Repo.Error, config.RepoPath(repo)) || !strings.Contains(s.Config.Repo.Error, "line") {
		t.Fatalf("ошибка слоя: %q", s.Config.Repo.Error)
	}
	if err := api.Save(repo, true, s.Config.Repo.File.Version, edits(t, `[{"Key":["default_local"],"Value":"stand"}]`)); err == nil {
		t.Fatal("битый файл перезаписан")
	}
	app := config.AppPath(api.globalDir)
	if err := os.WriteFile(app, []byte("orchestrator: [\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if s := api.Load(repo); !strings.Contains(s.AppError, app) {
		t.Fatalf("битый app.yaml: %q", s.AppError)
	}
}

// Спека app-settings «Модели с сервера» и «Проверка платного профиля».
func TestSettingsCheck(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":[{"id":"m"},{"id":"x"}]}`))
	}))
	t.Cleanup(srv.Close)
	api, global, repo := setEnv(t)
	ctx := context.Background()
	models, err := api.ServerModels(ctx, srv.URL)
	if err != nil || len(models) != 2 || models[0].ID != "m" || models[1].ID != "x" {
		t.Fatalf("модели сервера: %v %v", models, err)
	}
	cfg := strings.ReplaceAll(read(t, config.GlobalPath(global)), "http://127.0.0.1:1", srv.URL)
	if err := os.WriteFile(config.GlobalPath(global), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	if c, err := api.Check(ctx, repo, "stand"); err != nil || !c.OK || c.Active != "m" {
		t.Fatalf("локальный: %+v %v", c, err)
	}
	if c, err := api.Check(ctx, repo, "gemma"); err != nil || c.OK {
		t.Fatalf("модели g на сервере нет: %+v %v", c, err)
	}
	t.Setenv("PATH", t.TempDir())
	if c, err := api.Check(ctx, repo, "opus"); err != nil || c.OK || !c.Paid {
		t.Fatalf("платный без claude: %+v %v", c, err)
	}
	if _, err := api.Check(ctx, repo, "nope"); err == nil {
		t.Fatal("неизвестный профиль")
	}
	if err := os.WriteFile(config.RepoPath(repo), []byte("default_local: [\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := api.Check(ctx, repo, "stand"); err == nil || !strings.Contains(err.Error(), config.RepoPath(repo)) {
		t.Fatalf("битый конфиг: %v", err)
	}
}

// Ревью этапа 5: наложившиеся сохранения с одной версией — проходит одно,
// второе получает «изменили снаружи», а не затирает первое.
func TestSettingsConcurrentSaves(t *testing.T) {
	api, global, repo := setEnv(t)
	for round := range 30 {
		base := api.Load(repo).Config.Global.File.Version
		var wg sync.WaitGroup
		var ok atomic.Int32
		for i := range 8 {
			wg.Go(func() {
				e := []config.Edit{{Key: []string{"profiles", "stand", "optimal_jobs"}, Value: round*8 + i + 1}}
				if api.Save(repo, false, base, e) == nil {
					ok.Add(1)
				}
			})
		}
		wg.Wait()
		if ok.Load() != 1 {
			t.Fatalf("круг %d: прошло %d сохранений из 8\n%s", round, ok.Load(), read(t, config.GlobalPath(global)))
		}
	}
}

// Ревью этапа 5: адрес профиля из закоммиченного конфига проекта не спрашивается
// (решение 68: доверие до сети), как на экране окружения.
func TestSettingsCheckUntrustedRepo(t *testing.T) {
	var reqs atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqs.Add(1)
		_, _ = w.Write([]byte(`{"data":[{"id":"m"}]}`))
	}))
	t.Cleanup(srv.Close)
	api, _, repo := setEnv(t)
	cfg := "profiles:\n  mine:\n    kind: local_stand\n    family: qwen\n    lane: free\n    model: m\n    base_url: " + srv.URL + "\n"
	if err := os.WriteFile(config.RepoPath(repo), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) {
		if out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q")
	if c, err := api.Check(context.Background(), repo, "mine"); err != nil || !c.OK {
		t.Fatalf("незакоммиченный конфиг проекта: %+v %v", c, err)
	}
	for _, args := range [][]string{{"add", "-f", ".fibe/profiles.yaml"}, {"-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qm", "x"}} {
		git(args...)
	}
	before := reqs.Load()
	if _, err := api.Check(context.Background(), repo, "mine"); err == nil || !strings.Contains(err.Error(), "tracked by git") {
		t.Fatalf("закоммиченный: %v", err)
	}
	if reqs.Load() != before {
		t.Error("запрос по адресу из чужого конфига")
	}
}

// Спека app-settings «Где живут настройки» и chat-sessions «Модель диалога»:
// оркестратор новых диалогов пишется в app.yaml и действует со следующего диалога.
func TestSettingsAppOrchestrator(t *testing.T) {
	dir := t.TempDir()
	global := filepath.Join(dir, "global")
	if err := os.MkdirAll(global, 0o700); err != nil {
		t.Fatal(err)
	}
	stand := "default_local: stand\nprofiles:\n  stand:\n    kind: local_stand\n    family: qwen\n    lane: free\n    base_url: http://127.0.0.1:1\n    model: m\n"
	if err := os.WriteFile(config.GlobalPath(global), []byte(stand), 0o600); err != nil {
		t.Fatal(err)
	}
	core, err := Open(context.Background(), Paths{Sessions: filepath.Join(dir, "sessions.db"), Journal: filepath.Join(dir, "journal.db"),
		GlobalDir: global, Home: filepath.Join(dir, "home"), Snapshots: filepath.Join(dir, "snapshots")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = core.Close() })
	api, attach := NewSettingsAPI()
	attach(global, nil)
	ctx := context.Background()
	repo := relGitRepo(t)
	if x, err := core.Chat.Create(ctx, repo); err != nil || x.Model != "stand" {
		t.Fatalf("без настройки: %+v %v", x, err)
	}
	cfg := read(t, config.GlobalPath(global)) + "  other:\n    kind: local_stand\n    family: gemma\n    lane: free\n    base_url: http://127.0.0.1:1\n    model: o\n"
	if err := os.WriteFile(config.GlobalPath(global), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	s := api.Load(repo)
	if s.AppError != "" || s.AppFile.Version != "" {
		t.Fatalf("нет app.yaml: %+v", s)
	}
	if err := api.SaveApp(s.AppFile.Version, edits(t, `[{"Key":["orchestrator"],"Value":"other"}]`)); err != nil {
		t.Fatal(err)
	}
	if s := api.Load(repo); s.App.Orchestrator != "other" {
		t.Fatalf("после записи: %+v", s.App)
	}
	if x, err := core.Chat.Create(ctx, repo); err != nil || x.Model != "other" {
		t.Fatalf("новый диалог: %+v %v", x, err)
	}
}

// add-gui 5.8, спека app-settings «Общая настройка»: платная модель Power,
// выбранная в приложении, — та, что берёт следующий fibe do --quality в терминале.
// Программы профилей — поддельные claude: пишут своё имя и падают, платного вызова нет.
func TestSettingsReachFibeDo(t *testing.T) {
	if testing.Short() {
		t.Skip("собирает fibe")
	}
	tmp := t.TempDir()
	bin := filepath.Join(tmp, "fibe")
	build := exec.Command("go", "build", "-o", bin, "github.com/openfibe/openfibe/cmd/fibe")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build fibe: %v\n%s", err, out)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/models" {
			_, _ = w.Write([]byte(`{"data":[{"id":"m"}]}`))
			return
		}
		http.Error(w, "no", http.StatusServiceUnavailable)
	}))
	t.Cleanup(srv.Close)
	calls := filepath.Join(tmp, "calls.log")
	prog := func(name string) string {
		dir := filepath.Join(tmp, name)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(dir, "claude")
		script := "#!/bin/sh\necho " + name + " >> '" + calls + "'\nexit 1\n"
		if err := os.WriteFile(p, []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
		return p
	}
	home := filepath.Join(tmp, "home")
	global := filepath.Join(home, ".config", "fibe")
	if err := os.MkdirAll(global, 0o700); err != nil {
		t.Fatal(err)
	}
	cfg := "default_local: stand\ndefault_paid: pa\nprofiles:\n" +
		"  stand:\n    kind: local_stand\n    family: qwen\n    lane: free\n    base_url: " + srv.URL + "\n    model: m\n" +
		"  pa:\n    kind: cli_template\n    family: claude\n    lane: paid\n    program: " + prog("pa") + "\n" +
		"  pb:\n    kind: cli_template\n    family: claude\n    lane: paid\n    program: " + prog("pb") + "\n"
	if err := os.WriteFile(config.GlobalPath(global), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	repo := relGitRepo(t)
	// Без манифеста fibe do остановится до планировщика (swarm-any-language).
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", "go.mod"}, {"-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "-m", "go.mod"}} {
		if out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	fibeDo := func() string {
		t.Helper()
		_ = os.Remove(calls)
		cmd := exec.Command(bin, "do", "--quality", "add a function Sum")
		cmd.Dir = repo
		cmd.Env = append(os.Environ(), "HOME="+home, "FIBE_JOURNAL="+filepath.Join(tmp, "journal.db"))
		out, _ := cmd.CombinedOutput()
		b, err := os.ReadFile(calls)
		if err != nil {
			t.Fatalf("платная программа не запускалась: %v\n%s", err, out)
		}
		return strings.Join(strings.Fields(string(b)), ",")
	}
	if got := fibeDo(); strings.Trim(strings.ReplaceAll(got, "pa", ""), ",") != "" {
		t.Fatalf("до настройки ждали только pa: %s", got)
	}
	api, attach := NewSettingsAPI()
	attach(global, nil)
	s := api.Load(repo)
	if err := api.Save(repo, false, s.Config.Global.File.Version, edits(t, `[{"Key":["modes","quality","paid"],"Value":"pb"}]`)); err != nil {
		t.Fatal(err)
	}
	if got := fibeDo(); strings.Trim(strings.ReplaceAll(got, "pb", ""), ",") != "" {
		t.Fatalf("после настройки ждали только pb: %s", got)
	}
}

// setCore — ядро окна на временных путях с профилем stand.
func setCore(t *testing.T) (*Core, Paths) {
	t.Helper()
	dir := t.TempDir()
	p := Paths{Sessions: filepath.Join(dir, "sessions.db"), Journal: filepath.Join(dir, "journal.db"),
		GlobalDir: filepath.Join(dir, "global"), Home: filepath.Join(dir, "home"), Snapshots: filepath.Join(dir, "snapshots")}
	if err := os.MkdirAll(p.GlobalDir, 0o700); err != nil {
		t.Fatal(err)
	}
	stand := "default_local: stand\nprofiles:\n  stand:\n    kind: local_stand\n    family: qwen\n    lane: free\n    base_url: http://127.0.0.1:1\n    model: m\n"
	if err := os.WriteFile(config.GlobalPath(p.GlobalDir), []byte(stand), 0o600); err != nil {
		t.Fatal(err)
	}
	core, err := Open(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = core.Close() })
	return core, p
}

// add-gui 5.9, спека app-settings «Поведение, вид и данные»: где лежат данные и
// сколько занимают; удаление данных проекта оставляет журнал и .fibe/runs.
func TestSettingsData(t *testing.T) {
	core, p := setCore(t)
	api, attach := NewSettingsAPI()
	attach(p.GlobalDir, core)
	ctx := context.Background()
	repo := relGitRepo(t)
	if _, err := core.Chat.Create(ctx, repo); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p.Journal, []byte("journal"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p.Journal+"-wal", []byte("wal"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Каталог снимков: считаются только файлы.
	if err := os.MkdirAll(filepath.Join(p.Snapshots, "x.git", "objects"), 0o700); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string]string{"x.git/HEAD": "abc", "x.git/objects/o": "defg"} {
		if err := os.WriteFile(filepath.Join(p.Snapshots, name), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	d, err := api.Data(ctx, repo)
	if err != nil {
		t.Fatal(err)
	}
	if d.Sessions.Path != p.Sessions || d.Sessions.Bytes <= 0 || d.Journal.Path != p.Journal || d.Journal.Bytes != 10 || d.Snapshots.Path != p.Snapshots || d.Snapshots.Bytes != 7 || d.Project.Chats != 1 {
		t.Fatalf("данные: %+v", d)
	}
	if err := api.DeleteProjectData(ctx, repo); err != nil {
		t.Fatal(err)
	}
	if d, err := api.Data(ctx, repo); err != nil || d.Project.Chats != 0 || d.Journal.Bytes != 10 {
		t.Fatalf("после удаления: %+v %v", d, err)
	}
	// Без проекта данных проекта нет, даже если текущий каталог — проект с диалогами.
	if _, err := core.Chat.Create(ctx, repo); err != nil {
		t.Fatal(err)
	}
	t.Chdir(repo)
	if d, err := api.Data(ctx, ""); err != nil || d.Project.Chats != 0 {
		t.Errorf("без проекта: %+v %v", d, err)
	}
}

// Спека app-settings «Скилл репозитория»: шелл-вставки разрешаются только
// глобальному скиллу; экран видит команды вставок.
func TestSettingsSkills(t *testing.T) {
	core, p := setCore(t)
	api, attach := NewSettingsAPI()
	attach(p.GlobalDir, core)
	repo := relGitRepo(t)
	skill := func(dir, name string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Join(dir, name), 0o700); err != nil {
			t.Fatal(err)
		}
		body := "---\nname: " + name + "\ndescription: d\n---\nВетка: !`git branch --show-current`\n"
		if err := os.WriteFile(filepath.Join(dir, name, "SKILL.md"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	skill(filepath.Join(p.Home, ".claude", "skills"), "glob")
	skill(filepath.Join(repo, ".claude", "skills"), "local")
	cfg := read(t, config.GlobalPath(p.GlobalDir)) + "skills:\n  allow_shell: [glob, local]\n"
	if err := os.WriteFile(config.GlobalPath(p.GlobalDir), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := api.Skills(repo)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, s := range c.Skills {
		got[s.Name+"/"+s.Root] = s.ShellAllowed
		if len(s.ShellCommands) != 1 || s.ShellCommands[0] != "git branch --show-current" {
			t.Errorf("команды %s: %q", s.Name, s.ShellCommands)
		}
	}
	if len(got) != 2 || !got["glob/global"] || got["local/claude"] {
		t.Errorf("скиллы: %v", got)
	}
}

// Сценарий «Внешний редактор не найден».
func TestSettingsCheckEditor(t *testing.T) {
	api, _ := NewSettingsAPI()
	if err := api.CheckEditor("sh"); err != nil {
		t.Errorf("sh: %v", err)
	}
	if err := api.CheckEditor("no-such-editor-xyz"); err == nil || !strings.Contains(err.Error(), `"no-such-editor-xyz" not found`) {
		t.Errorf("нет редактора: %v", err)
	}
}
