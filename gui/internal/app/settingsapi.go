package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/openfibe/openfibe/internal/core/chat"
	"github.com/openfibe/openfibe/internal/core/codex"
	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/native"
	"github.com/openfibe/openfibe/internal/core/persistent"
	"github.com/openfibe/openfibe/internal/core/run"
	"github.com/openfibe/openfibe/internal/core/sandbox"
	"github.com/openfibe/openfibe/internal/core/secrets"
	"github.com/openfibe/openfibe/internal/core/skills"
	"github.com/openfibe/openfibe/internal/core/stand"
	"github.com/openfibe/openfibe/internal/core/toolchain"
)

// SettingsAPI — экран настроек (привязка Wails): общий конфиг fibe, конфиг
// репозитория и настройки приложения (add-gui 5.8, спека app-settings).
type SettingsAPI struct {
	// mu — записи по очереди: сверка версии и rename двух вызовов окна не
	// перемешиваются, второй получает config.ErrChanged. С ядром замок общий:
	// набор роя пишется в тот же файл (Core.SaveToolchain).
	mu         sync.Mutex
	globalDir  string
	core       *Core // nil — без данных приложения (тесты конфига)
	stand      *stand.Client
	httpClient *http.Client
}

// Settings — всё, что показывает экран настроек.
type Settings struct {
	Remote   *persistent.Status
	Config   config.Description
	App      config.AppSettings
	AppFile  config.File
	AppError string // app.yaml не разбирается
	// Uses — профиль → где его называют собранный конфиг и его слой (пусто — нигде).
	Uses map[string][]string
	// Toolchain — набор инструментов проекта («node (manifest package.json)»);
	// ToolchainError — почему набора нет. Оба пусты без проекта (swarm-any-language).
	Toolchain      string
	ToolchainError string
	// GateCheck — команда проверки набора: она гейт, если gate_cmd не задан; ""
	// — набора нет. GateTimeoutMin — срок гейта без gate_timeout_min.
	GateCheck      string
	GateTimeoutMin int
}

// SandboxOptions — что нашлось на машине для песочницы (settings-autofill, design §4).
type SandboxOptions struct {
	Runtimes []string // установленные программы контейнеров
	Runtime  string   // программа из конфига, без неё — первая установленная
	Images   []string // скачанные образы Runtime
	Image    string   // образ под язык проекта; "" — подходящего нет
	Pull     string   // команда, которой скачать такой образ; "" — предложить нечего
	Problem  string   // почему образы неизвестны
}

// sandboxTimeout — срок ответа программы контейнеров экрану настроек.
const sandboxTimeout = 5 * time.Second

// NewSettingsAPI — привязка для окна и функция, задающая каталог конфига fibe и ядро.
func NewSettingsAPI() (*SettingsAPI, func(globalDir string, core *Core)) {
	hc := &http.Client{Timeout: 10 * time.Second}
	a := &SettingsAPI{stand: stand.NewClient(hc), httpClient: hc}
	return a, func(globalDir string, core *Core) { a.globalDir, a.core = globalDir, core }
}

// writeMu — замок записей конфига: ядра, если оно есть, иначе свой.
func (a *SettingsAPI) writeMu() *sync.Mutex {
	if a.core != nil {
		return &a.core.configMu
	}
	return &a.mu
}

// Load описывает конфиг для repo ("" — без проекта). Ошибки — в полях, не отказом:
// экран открывается и с битым файлом.
func (a *SettingsAPI) Load(repo string) Settings {
	s := Settings{Config: config.Describe(a.globalDir, repo), Uses: map[string][]string{}, GateTimeoutMin: int(run.DefaultGateTimeout / time.Minute)}
	if a.core != nil && a.core.remote != nil {
		v := a.core.remote.Status()
		s.Remote = &v
	}
	var err error
	if s.App, s.AppFile, err = config.LoadApp(a.globalDir); err != nil {
		s.AppError = err.Error()
	}
	if cfg := s.Config.Effective; cfg != nil {
		for name := range cfg.Profiles {
			s.Uses[name] = s.Config.Uses(name)
		}
	}
	if repo != "" {
		// Несколько подпроектов — их список (swarm-subprojects).
		var pe *toolchain.ProjectsError
		if tc, err := toolchain.Resolve(context.Background(), repo, s.Config.Effective); errors.As(err, &pe) {
			s.Toolchain = toolchain.Summary(pe.Projects)
		} else if err != nil {
			s.ToolchainError = err.Error()
		} else {
			s.Toolchain, s.GateCheck = tc.Describe(), tc.Check
		}
	}
	return s
}

// Save правит слой конфига (repoLayer — .fibe/profiles.yaml проекта), если его
// версия — base. Устаревшая версия — ошибка config.ErrChanged.
func (a *SettingsAPI) Save(repo string, repoLayer bool, base string, edits []config.Edit) error {
	mu := a.writeMu()
	mu.Lock()
	defer mu.Unlock()
	_, err := config.Save(a.globalDir, repo, repoLayer, base, edits)
	return err
}

// DeleteProfile удаляет незанятый профиль из слоя.
func (a *SettingsAPI) DeleteProfile(repo string, repoLayer bool, base, name string) error {
	mu := a.writeMu()
	mu.Lock()
	defer mu.Unlock()
	_, err := config.DeleteProfile(a.globalDir, repo, repoLayer, base, name)
	return err
}

// SaveApp правит настройки приложения (app.yaml).
func (a *SettingsAPI) SaveApp(base string, edits []config.Edit) error {
	mu := a.writeMu()
	mu.Lock()
	defer mu.Unlock()
	_, err := config.SaveApp(a.globalDir, base, edits)
	return err
}

// APIServices — готовые сервисы формы профиля API.
func (a *SettingsAPI) APIServices() []config.APIService { return config.APIServices() }

// keys — хранилище ключей ядра.
func (a *SettingsAPI) keys() (secrets.Store, error) {
	if a.core == nil || a.core.Keys == nil {
		return nil, errors.New("the API key store is not open")
	}
	return a.core.Keys, nil
}

// keyFor — ключ адреса сервиса; ok = false — ключа нет. Наружу ключ не отдаётся.
func (a *SettingsAPI) keyFor(ctx context.Context, baseURL string) (origin, key string, ok bool, err error) {
	keys, err := a.keys()
	if err != nil {
		return "", "", false, err
	}
	if origin, err = config.Origin(baseURL); err != nil {
		return "", "", false, err
	}
	key, ok, err = keys.Get(ctx, origin)
	return origin, key, ok, err
}

// HasAPIKey — сохранён ли ключ для адреса сервиса baseURL.
func (a *SettingsAPI) HasAPIKey(baseURL string) (bool, error) {
	_, _, ok, err := a.keyFor(context.Background(), baseURL)
	if err != nil {
		return false, fmt.Errorf("check API key: %w", err)
	}
	return ok, nil
}

// SetAPIKey сохраняет ключ для адреса сервиса baseURL.
func (a *SettingsAPI) SetAPIKey(baseURL, key string) error {
	keys, err := a.keys()
	if err != nil {
		return fmt.Errorf("save API key: %w", err)
	}
	origin, err := config.Origin(baseURL)
	if err != nil {
		return fmt.Errorf("save API key: %w", err)
	}
	if err := keys.Set(context.Background(), origin, strings.TrimSpace(key)); err != nil {
		return fmt.Errorf("save API key: %w", err)
	}
	return nil
}

// DeleteAPIKey удаляет ключ адреса сервиса baseURL.
func (a *SettingsAPI) DeleteAPIKey(baseURL string) error {
	keys, err := a.keys()
	if err != nil {
		return fmt.Errorf("delete API key: %w", err)
	}
	origin, err := config.Origin(baseURL)
	if err != nil {
		return fmt.Errorf("delete API key: %w", err)
	}
	if err := keys.Delete(context.Background(), origin); err != nil {
		return fmt.Errorf("delete API key: %w", err)
	}
	return nil
}

// ServiceModels — модели сервиса по API с сохранённым ключом, без платного вызова;
// у OpenCode Go сначала проверяется ключ: список там открыт всем (opencode-go, design §5).
func (a *SettingsAPI) ServiceModels(ctx context.Context, baseURL, format string) ([]native.ServiceModel, error) {
	_, key, _, err := a.keyFor(ctx, baseURL)
	if err != nil {
		return nil, fmt.Errorf("list models: %w", err)
	}
	if err := native.CheckKey(ctx, a.httpClient, baseURL, key, a.core.Paths.Version); err != nil {
		return nil, fmt.Errorf("list models: %w", err)
	}
	return native.ListModels(ctx, a.httpClient, baseURL, format, key)
}

// ModelFamily — семейство модели, которую пользователь вписал сам.
func (a *SettingsAPI) ModelFamily(model string) string { return config.FamilyOf(model) }

// checkAPI проверяет профиль API списком моделей сервиса; без ключа у платного
// профиля к сервису не обращается.
func (a *SettingsAPI) checkAPI(ctx context.Context, p config.Profile) stand.Check {
	r := stand.Check{Paid: p.Lane == config.LanePaid}
	origin, key, ok, err := a.keyFor(ctx, p.BaseURL)
	if err != nil {
		r.Detail = err.Error()
		return r
	}
	if !ok && r.Paid {
		r.Detail = "no API key is saved for " + origin
		return r
	}
	if err := native.CheckKey(ctx, a.httpClient, p.BaseURL, key, a.core.Paths.Version); err != nil {
		r.Detail = err.Error()
		return r
	}
	models, err := native.ListModels(ctx, a.httpClient, p.BaseURL, p.FormatOf(), key)
	if err != nil {
		r.Detail = err.Error()
		return r
	}
	for _, m := range models {
		r.Models = append(r.Models, m.ID)
	}
	if slices.Contains(r.Models, p.Model) {
		r.OK = true
		r.Detail = "the service answers and offers model " + p.Model + "; no paid call was made"
	} else {
		r.Detail = fmt.Sprintf("the service does not offer model %s", p.Model)
	}
	return r
}

// ServerModels — модели, которые называет локальный сервер по адресу baseURL, с
// семейством и окном. Ключ локальному серверу не отправляется.
func (a *SettingsAPI) ServerModels(ctx context.Context, baseURL string) ([]native.ServiceModel, error) {
	return native.ListModels(ctx, a.httpClient, baseURL, config.FormatAnthropic, "")
}

// CodexModels — видимые модели codex без обращения к модели (codex-subscription 5.1).
// name — профиль проекта repo, чью программу спросить; "" — найти codex самим.
func (a *SettingsAPI) CodexModels(ctx context.Context, repo, name string) ([]codex.Model, error) {
	if name == "" {
		return codex.Models(ctx, "")
	}
	cfg, err := config.Load(a.globalDir, repo)
	if err != nil {
		return nil, err
	}
	// Чужой конфиг не решает, что запустится: доверие — до программы.
	if err := run.CheckRepoTrust(ctx, cfg); err != nil {
		return nil, err
	}
	p, ok := cfg.Profiles[name]
	if !ok || p.Kind != config.KindCodexSub {
		return nil, fmt.Errorf("profile %q is not a ChatGPT model", name)
	}
	return codex.Models(ctx, p.Program)
}

// SandboxOptions подбирает песочницу для проекта repo ("" — без проекта). Отдельно
// от Load: программа контейнеров может отвечать долго.
func (a *SettingsAPI) SandboxOptions(ctx context.Context, repo string) SandboxOptions {
	var o SandboxOptions
	for _, name := range []string{"docker", "podman"} {
		if _, err := exec.LookPath(name); err == nil {
			o.Runtimes = append(o.Runtimes, name)
		}
	}
	cfg, err := config.Load(a.globalDir, repo)
	if err != nil {
		o.Problem = err.Error()
		return o
	}
	switch {
	case cfg.Sandbox.Runtime != "":
		o.Runtime = cfg.Sandbox.Runtime
	case len(o.Runtimes) > 0:
		o.Runtime = o.Runtimes[0]
	default:
		o.Problem = "Docker or Podman is not installed."
		return o
	}
	ctx, cancel := context.WithTimeout(ctx, sandboxTimeout)
	defer cancel()
	language := projectLanguage(ctx, repo, cfg)
	o.Pull = sandbox.PullCommand(o.Runtime, language)
	if o.Images, err = sandbox.Images(ctx, o.Runtime, nil); err != nil {
		o.Problem = err.Error()
		return o
	}
	o.Image = sandbox.Suggest(language, o.Images)
	return o
}

// projectLanguage — набор инструментов проекта, общий для всех его подпроектов; ""
// — набора нет или языков несколько.
func projectLanguage(ctx context.Context, repo string, cfg *config.Config) string {
	if repo == "" {
		return ""
	}
	tc, err := toolchain.Resolve(ctx, repo, cfg)
	if err == nil {
		return tc.Name
	}
	var pe *toolchain.ProjectsError
	if !errors.As(err, &pe) || len(pe.Projects) == 0 {
		return ""
	}
	name := pe.Projects[0].Name
	for _, p := range pe.Projects {
		if p.Name != name {
			return ""
		}
	}
	return name
}

// Check проверяет профиль name собранного конфига без платного вызова.
func (a *SettingsAPI) Check(ctx context.Context, repo, name string) (stand.Check, error) {
	cfg, err := config.Load(a.globalDir, repo)
	if err != nil {
		return stand.Check{}, fmt.Errorf("check profile %s: %w", name, err)
	}
	p, ok := cfg.Profiles[name]
	if !ok {
		return stand.Check{}, fmt.Errorf("check profile %s: no such profile", name)
	}
	// Чужой закоммиченный конфиг не решает, куда идёт запрос (решение 68).
	if err := run.CheckRepoTrust(ctx, cfg); err != nil {
		return stand.Check{}, fmt.Errorf("check profile %s: %w", name, err)
	}
	if p.Kind == config.KindAPI {
		return a.checkAPI(ctx, p), nil
	}
	return a.stand.Check(ctx, p), nil
}

// Skills — скиллы проекта repo с источником, предупреждениями и командами
// шелл-вставок; разрешение вставок действует только у глобальных (skills.Discover).
func (a *SettingsAPI) Skills(repo string) (*skills.Catalog, error) {
	cfg, err := config.Load(a.globalDir, repo)
	if err != nil {
		return nil, fmt.Errorf("list skills: %w", err)
	}
	home := ""
	if a.core != nil {
		home = a.core.Paths.Home
	}
	c, err := skills.Discover(skills.DefaultRoots(home, repo), cfg.Skills.AllowShell)
	if err != nil {
		return nil, fmt.Errorf("list skills: %w", err)
	}
	return c, nil
}

// DataPath — файл или каталог данных и его размер.
type DataPath struct {
	Path  string
	Bytes int64
}

// DataInfo — где лежат данные приложения и сколько занимают.
type DataInfo struct {
	Sessions  DataPath // история диалогов
	Snapshots DataPath // снимки всех проектов
	Journal   DataPath // журнал fibe: удаление данных проекта его не трогает
	Project   chat.ProjectData
}

// Data описывает данные приложения; repo "" — без проекта.
func (a *SettingsAPI) Data(ctx context.Context, repo string) (DataInfo, error) {
	if a.core == nil {
		return DataInfo{}, errors.New("app data: the core is not open")
	}
	p := a.core.Paths
	d := DataInfo{Sessions: measure(p.Sessions), Snapshots: measure(p.Snapshots), Journal: measure(p.Journal)}
	if repo != "" {
		var err error
		if d.Project, err = a.core.Chat.ProjectData(ctx, repo); err != nil {
			return DataInfo{}, err
		}
	}
	return d, nil
}

// DeleteProjectData удаляет диалоги и снимки проекта repo.
func (a *SettingsAPI) DeleteProjectData(ctx context.Context, repo string) error {
	if a.core == nil {
		return errors.New("delete project data: the core is not open")
	}
	return a.core.Chat.DeleteProject(ctx, repo)
}

// CheckEditor проверяет, что программа внешнего редактора есть (пусто — системная).
func (a *SettingsAPI) CheckEditor(editor string) error {
	name, _ := EditorCommand(editor, runtime.GOOS, "")
	if _, err := exec.LookPath(name); err != nil {
		return fmt.Errorf("editor %q not found", name)
	}
	return nil
}

// measure — путь и размер файла или каталога (с файлами SQLite рядом: -wal, -shm);
// чего нет — 0.
func measure(path string) DataPath {
	d := DataPath{Path: path}
	if path == "" {
		return d
	}
	for _, p := range []string{path, path + "-wal", path + "-shm"} {
		_ = filepath.WalkDir(p, func(_ string, e fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if e.Type().IsRegular() {
				if info, err := e.Info(); err == nil {
					d.Bytes += info.Size()
				}
			}
			return nil
		})
	}
	return d
}

// RemoteMCP меняет только явно выбранное подключение пользователя.
func (a *SettingsAPI) RemoteMCP(ctx context.Context, action, session, value string) error {
	if a.core == nil || a.core.remote == nil {
		return fmt.Errorf("open the application to connect MCP")
	}
	switch action {
	case "enable":
		return a.core.remote.Enable(value)
	case "disable":
		return a.core.remote.Disable()
	case "trust", "untrust":
		return a.core.remote.SetTrust(value, action == "trust")
	case "pair":
		return a.core.remote.Pair(ctx, session, value)
	default:
		return fmt.Errorf("check MCP action")
	}
}
