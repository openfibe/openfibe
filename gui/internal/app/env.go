package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/openfibe/openfibe/internal/core/codex"
	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/gitx"
	"github.com/openfibe/openfibe/internal/core/proc"
	"github.com/openfibe/openfibe/internal/core/run"
)

// pathMark — метка вокруг PATH в выводе шелла: приветствия профиля её не задевают.
const pathMark = "__FIBE_PATH__"

// PathResult — PATH, с которым приложение ищет программы пользователя.
type PathResult struct {
	Path      string
	FromShell bool   // взят у шелла входа
	Reason    string // почему не у шелла; "" — у шелла
}

// ShellPATH берёт PATH у шелла входа пользователя, как в его терминале
// (design §10): приложение из Finder получает урезанный PATH. Шелл
// запускается один раз как входной и интерактивный, со сроком timeout, и
// снимается вместе с потомками. При неудаче — current и обычные каталоги
// программ, с причиной.
func ShellPATH(ctx context.Context, shell string, timeout time.Duration, current, home string) PathResult {
	fallback := func(reason string) PathResult {
		return PathResult{Path: fallbackPATH(current, home), Reason: reason}
	}
	if shell == "" {
		return fallback("SHELL is not set")
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := fmt.Sprintf(`printf '%%s%%s%%s' %s "$PATH" %s`, pathMark, pathMark)
	res, err := proc.Run(ctx, "", nil, nil, 500*time.Millisecond, shell, "-l", "-i", "-c", cmd)
	switch {
	case res.TimedOut || errors.Is(ctx.Err(), context.DeadlineExceeded):
		return fallback(fmt.Sprintf("login shell %s did not answer in %v", shell, timeout))
	case res.ExitCode > 0:
		return fallback(fmt.Sprintf("login shell %s failed with exit code %d", shell, res.ExitCode))
	case err != nil:
		return fallback(fmt.Sprintf("run login shell %s: %v", shell, err))
	}
	out := string(res.Stdout)
	i := strings.Index(out, pathMark)
	j := strings.LastIndex(out, pathMark)
	if i < 0 || j <= i || strings.TrimSpace(out[i+len(pathMark):j]) == "" {
		return fallback(fmt.Sprintf("login shell %s did not print PATH", shell))
	}
	return PathResult{Path: out[i+len(pathMark) : j], FromShell: true}
}

// fallbackPATH — current и обычные каталоги программ, без повторов.
func fallbackPATH(current, home string) string {
	dirs := filepath.SplitList(current)
	dirs = append(dirs, "/opt/homebrew/bin", "/usr/local/bin", "/usr/local/go/bin")
	if home != "" {
		dirs = append(dirs, filepath.Join(home, "go", "bin"), filepath.Join(home, ".local", "bin"))
	}
	dirs = append(dirs, "/usr/bin", "/bin", "/usr/sbin", "/sbin")
	seen := map[string]bool{}
	var out []string
	for _, d := range dirs {
		if d != "" && !seen[d] {
			seen[d] = true
			out = append(out, d)
		}
	}
	return strings.Join(out, string(os.PathListSeparator))
}

// EnvItem — одна проверка экрана окружения.
type EnvItem struct {
	Name   string
	OK     bool
	Detail string // что найдено или почему нет
	Fix    string // как исправить; "" — нечего
}

// EnvReport — что из нужного приложению готово (спека «Проверка окружения»).
type EnvReport struct {
	Items []EnvItem
	PATH  PathResult
}

// Ready — всё готово.
func (r EnvReport) Ready() bool {
	for _, it := range r.Items {
		if !it.OK {
			return false
		}
	}
	return true
}

// EnvDeps — откуда проверка берёт данные.
type EnvDeps struct {
	GlobalDir string                       // каталог общего конфига fibe
	Repo      string                       // проект; "" — только общий конфиг
	LookPath  func(string) (string, error) // nil — exec.LookPath
	Installed func() error                 // git — не заглушка macOS; nil — gitx.Installed
	Timeout   time.Duration                // ответ модели; 0 — 3 с
}

// CheckEnv проверяет профили, локальную модель, git, go и claude. Гейт и
// платные вызовы не запускаются: модель спрашивается только о списке моделей.
func CheckEnv(ctx context.Context, d EnvDeps) EnvReport {
	if d.LookPath == nil {
		d.LookPath = exec.LookPath
	}
	if d.Installed == nil {
		d.Installed = gitx.Installed
	}
	if d.Timeout <= 0 {
		d.Timeout = 3 * time.Second
	}
	var r EnvReport
	path := filepath.Join(d.GlobalDir, "profiles.yaml")
	cfg, profiles := loadProfiles(d.GlobalDir, d.Repo, path)
	r.Items = append(r.Items, profiles, checkModel(ctx, cfg, d.Timeout))
	for _, p := range []struct{ name, fix string }{
		{"git", gitFix},
		{"go", "install Go from https://go.dev/dl/ and make sure it is in PATH"},
		{"claude", "install Claude Code to use paid models: https://claude.com/claude-code"},
	} {
		if p.name == "claude" && !claudeShown(cfg) {
			continue // spec «Проверка окружения»: claude не показываем без причины
		}
		it := EnvItem{Name: p.name}
		if found, err := d.LookPath(p.name); err == nil {
			it.OK, it.Detail = true, found
			if p.name == "git" && d.Installed() != nil {
				it.OK, it.Detail, it.Fix = false, found+" only offers to install the developer tools", p.fix
			}
		} else {
			it.Detail, it.Fix = "not found in PATH", p.fix
		}
		r.Items = append(r.Items, it)
	}
	if it, show := checkCodex(ctx, cfg); show {
		r.Items = append(r.Items, it)
	}
	return r
}

// claudeShown — строку claude показываем, если профилей codex_sub нет или хоть
// один профиль запускает claude (spec desktop-app «Проверка окружения»).
func claudeShown(cfg *config.Config) bool {
	if cfg == nil {
		return true
	}
	hasCodex := false
	for _, p := range cfg.Profiles {
		switch p.Kind {
		case config.KindClaudeSub:
			return true
		case config.KindLocalStand, config.KindCLITemplate:
			if p.ExecutorName() == config.ExecutorNative {
				continue
			}
			if p.Program == "" || strings.EqualFold(filepath.Base(p.Program), "claude") {
				return true
			}
		case config.KindCodexSub:
			hasCodex = true
		}
	}
	return !hasCodex
}

// checkCodex — строка codex: есть ли в конфиге профиль codex_sub. Готовность —
// путь от codex.Find и вход от codex.Status; их текст и есть причина, он уже
// называет команду входа. К модели проверка не обращается.
func checkCodex(ctx context.Context, cfg *config.Config) (EnvItem, bool) {
	if cfg == nil {
		return EnvItem{}, false
	}
	names := make([]string, 0, len(cfg.Profiles))
	for n := range cfg.Profiles {
		names = append(names, n)
	}
	slices.Sort(names)
	var programs []string
	for _, n := range names {
		p := cfg.Profiles[n]
		if p.Kind == config.KindCodexSub && !slices.Contains(programs, p.Program) {
			programs = append(programs, p.Program)
		}
	}
	if len(programs) == 0 {
		return EnvItem{}, false
	}
	it := EnvItem{Name: "codex"}
	// Чужой конфиг не решает, что запустится: доверие — до программы.
	if err := run.CheckRepoTrust(ctx, cfg); err != nil {
		it.Detail, it.Fix = err.Error(), "move the profile to the shared config"
		return it, true
	}
	var details []string
	it.OK = true
	for _, prog := range programs {
		path, err := codex.Find(prog)
		if err == nil {
			err = codex.Status(ctx, prog)
		}
		if err != nil {
			it.OK = false
			details = append(details, err.Error())
		} else {
			details = append(details, path)
		}
	}
	it.Detail = strings.Join(details, ", ")
	return it, true
}

func loadProfiles(globalDir, repo, path string) (*config.Config, EnvItem) {
	it := EnvItem{Name: "profiles"}
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		it.Detail = "no config at " + path
		it.Fix = "create it from the example with the button below"
		return nil, it
	} else if err != nil {
		it.Detail = fmt.Sprintf("read %s: %v", path, err)
		return nil, it
	}
	cfg, err := config.Load(globalDir, repo)
	if err != nil {
		it.Detail = err.Error()
		it.Fix = "fix the config file"
		return nil, it
	}
	it.OK, it.Detail = true, path
	return cfg, it
}

func checkModel(ctx context.Context, cfg *config.Config, timeout time.Duration) EnvItem {
	it := EnvItem{Name: "local model"}
	if cfg == nil {
		it.Detail, it.Fix = "no config", "create the config first"
		return it
	}
	// Чужой конфиг не решает, куда идёт запрос: доверие — до сети.
	if err := run.CheckRepoTrust(ctx, cfg); err != nil {
		it.Detail, it.Fix = err.Error(), "move the profile to the shared config"
		return it
	}
	prof, ok := cfg.Profiles[cfg.DefaultLocal]
	if cfg.DefaultLocal == "" || !ok || prof.BaseURL == "" {
		it.Detail, it.Fix = "no default_local profile with base_url", "set default_local in the config"
		return it
	}
	url := strings.TrimRight(prof.BaseURL, "/") + "/v1/models"
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		it.Detail = fmt.Sprintf("%s: %v", prof.BaseURL, err)
		return it
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		it.Detail, it.Fix = fmt.Sprintf("%s: %v", prof.BaseURL, err), "start the model server or fix base_url"
		return it
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		it.Detail, it.Fix = fmt.Sprintf("%s: %s", prof.BaseURL, resp.Status), "check base_url"
		return it
	}
	it.OK, it.Detail = true, prof.BaseURL
	return it
}

// exampleProfiles — пример общего конфига: локальный стенд и подписка Claude.
var exampleProfiles = []byte(`# OpenFibe profiles: see README "Configuration".
default_local: stand
default_paid: claude-sonnet
profiles:
  stand:
    kind: local_stand
    executor: native
    family: qwen
    lane: free
    base_url: http://127.0.0.1:8004
  claude-sonnet:
    kind: claude_sub
    family: claude
    lane: paid
    model: sonnet
`)

// CreateProfiles создаёт общий конфиг из примера (файл 0600, каталог 0700).
// Существующий файл не трогается: ошибка с os.ErrExist.
func CreateProfiles(globalDir string) (string, error) {
	if err := os.MkdirAll(globalDir, 0o700); err != nil {
		return "", fmt.Errorf("create config directory: %w", err)
	}
	path := filepath.Join(globalDir, "profiles.yaml")
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", fmt.Errorf("create %s: %w", path, err)
	}
	_, werr := io.Copy(f, bytes.NewReader(exampleProfiles))
	if err := errors.Join(werr, f.Close()); err != nil {
		return "", fmt.Errorf("write %s: %w", path, err)
	}
	return path, nil
}
