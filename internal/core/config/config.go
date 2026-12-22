// Package config загружает профили моделей и настройки OpenFibe слоями
// (~/.config/fibe/ -> .fibe/ репозитория).
package config

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// Kind определяет способ обращения к модели профиля.
type Kind string

const (
	KindLocalStand  Kind = "local_stand"
	KindClaudeSub   Kind = "claude_sub"
	KindCodexSub    Kind = "codex_sub"
	KindAPI         Kind = "api"
	KindCLITemplate Kind = "cli_template"
)

// Форматы API профиля kind api (поле Profile.Format, chat-any-model).
const (
	FormatAnthropic = "anthropic" // Anthropic Messages, по умолчанию
	FormatOpenAI    = "openai"    // Chat Completions
)

// Исполнители агента (поле Profile.Executor): CLIExecutor через claude -p
// и нативный цикл поверх Anthropic Messages API.
const (
	ExecutorCLI    = "cli"
	ExecutorNative = "native"
)

// ExecutorName — действительный исполнитель профиля: поле executor, а пустое — native
// у локального профиля и cli у остальных. Своя программа (program) без поля — cli:
// native её не запустил бы. Профиль api всегда идёт через native.
func (p Profile) ExecutorName() string {
	switch {
	case p.Kind == KindAPI:
		return ExecutorNative
	case p.Executor != "":
		return p.Executor
	case p.Kind == KindLocalStand && p.Program == "":
		return ExecutorNative
	}
	return ExecutorCLI
}

// Lane разделяет бесплатную локальную и платную/подписочную полосы.
type Lane string

const (
	LaneFree Lane = "free"
	LanePaid Lane = "paid"
)

// StandModel описывает известную локальную модель стенда и её кривую слотов.
type StandModel struct {
	Family        string          `yaml:"family" json:"family"`
	ContextWindow int             `yaml:"context_window,omitempty" json:"context_window,omitempty"`
	OptimalJobs   int             `yaml:"optimal_jobs" json:"optimal_jobs"`
	Throughput    map[int]float64 `yaml:"throughput_long_ctx,omitempty" json:"throughput_long_ctx,omitempty"`
}

// Profile описывает модельный профиль OpenFibe.
type Profile struct {
	// Effort задаётся на время вызова, в профиле не хранится.
	Effort              string `yaml:"-" json:"-"`
	CodexSandbox        string `yaml:"codex_sandbox,omitempty" json:"codex_sandbox,omitempty"`
	CodexApprovalPolicy string `yaml:"codex_approval_policy,omitempty" json:"codex_approval_policy,omitempty"`
	Name                string `yaml:"name,omitempty" json:"name"`
	Kind                Kind   `yaml:"kind" json:"kind"`
	Family              string `yaml:"family" json:"family"`
	Lane                Lane   `yaml:"lane" json:"lane"`
	BaseURL             string `yaml:"base_url,omitempty" json:"base_url,omitempty"`
	Model               string `yaml:"model,omitempty" json:"model,omitempty"`
	Program             string `yaml:"program,omitempty" json:"program,omitempty"`
	Executor            string `yaml:"executor,omitempty" json:"executor,omitempty"`
	// Format — формат API профиля kind api; у прочих видов не задаётся.
	Format string `yaml:"format,omitempty" json:"format,omitempty"`
	// Images — принимает ли модель картинки на вход (chat-images); nil — по виду профиля и стенду.
	Images *bool `yaml:"images,omitempty" json:"images,omitempty"`
	// WebSearch — поиск через сервис модели (chat-web); nil — по виду профиля и адресу.
	WebSearch     *bool                 `yaml:"web_search,omitempty" json:"web_search,omitempty"`
	ContextWindow int                   `yaml:"context_window,omitempty" json:"context_window,omitempty"`
	OptimalJobs   int                   `yaml:"optimal_jobs,omitempty" json:"optimal_jobs,omitempty"`
	TimeoutMin    int                   `yaml:"timeout_min,omitempty" json:"timeout_min,omitempty"`
	Models        map[string]StandModel `yaml:"models,omitempty" json:"models,omitempty"`
}

// SkillsConfig — настройки скиллов (только глобальный слой: конфиг репозитория
// приходит вместе с чужим кодом и не разрешает себе исполнение команд).
type SkillsConfig struct {
	AllowShell []string `yaml:"allow_shell,omitempty" json:"allow_shell,omitempty"`
}

// SandboxConfig — настройки песочницы (design add-sandbox §9). Раздел читается
// только из глобального конфига: конфиг репозитория приходит вместе с чужим кодом
// и не должен менять среду исполнения.
type SandboxConfig struct {
	Runtime string `yaml:"runtime,omitempty" json:"runtime,omitempty"`
	Image   string `yaml:"image,omitempty"   json:"image,omitempty"`
}

// Config содержит объединённые профили и базовые настройки запуска.
type Config struct {
	DefaultLocal     string        `yaml:"default_local,omitempty" json:"default_local,omitempty"`
	DefaultPaid      string        `yaml:"default_paid,omitempty" json:"default_paid,omitempty"`
	GateCmd          string        `yaml:"gate_cmd,omitempty" json:"gate_cmd,omitempty"`
	GateTimeoutMin   int           `yaml:"gate_timeout_min,omitempty" json:"gate_timeout_min,omitempty"`
	RepairTimeoutMin int           `yaml:"repair_timeout_min,omitempty" json:"repair_timeout_min,omitempty"`
	AgentTimeoutMin  int           `yaml:"agent_timeout_min,omitempty" json:"agent_timeout_min,omitempty"`
	JournalMinN      int           `yaml:"journal_min_n,omitempty" json:"journal_min_n,omitempty"`
	KeepProbes       *bool         `yaml:"keep_probes,omitempty" json:"keep_probes,omitempty"`
	Skills           SkillsConfig  `yaml:"skills,omitempty" json:"skills,omitempty"`
	Sandbox          SandboxConfig `yaml:"sandbox,omitempty" json:"sandbox,omitempty"`
	// Toolchain — явный набор инструментов проекта (swarm-any-language); nil — не
	// задан, набор определяется по манифесту. Слой репозитория заменяет его целиком.
	Toolchain *ToolchainConfig `yaml:"toolchain,omitempty" json:"toolchain,omitempty"`
	// Modes — параметры режимов (add-gui, design §9); только в общем конфиге.
	Modes    Modes              `yaml:"modes,omitempty" json:"modes,omitempty"`
	Profiles map[string]Profile `yaml:"profiles" json:"profiles"`
	// RepoDir — каталог, чей .fibe/profiles.yaml прочитан; RepoExec — поля слоя
	// репозитория, решающие, что запускать и куда отправлять код. Заполняет Load,
	// в YAML и JSON полей нет (design sandbox-repo-trust §1).
	RepoDir  string   `yaml:"-" json:"-"`
	RepoExec []string `yaml:"-" json:"-"`
}

// ShouldKeepProbes возвращает true, если сохранение прошедших зондов вторым коммитом включено.
func (c *Config) ShouldKeepProbes() bool {
	if c == nil || c.KeepProbes == nil {
		return true
	}
	return *c.KeepProbes
}

// GlobalDir возвращает стандартный каталог глобальной конфигурации ~/.config/fibe.
func GlobalDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home directory: %w", err)
	}
	return filepath.Join(home, ".config", "fibe"), nil
}

// Load загружает profiles.yaml из globalDir, затем переопределяет ключи из repoDir/.fibe/profiles.yaml.
// Отсутствие одного или обоих файлов не считается ошибкой — возвращается пустая конфигурация.
func Load(globalDir, repoDir string) (*Config, error) {
	return load(globalDir, repoDir, nil)
}

// load — Load, где содержимое слоя с путём из override берётся оттуда, а не с
// диска: так запись проверяет новый файл до того, как его записать.
func load(globalDir, repoDir string, override map[string][]byte) (*Config, error) {
	merged := &Config{
		Profiles: make(map[string]Profile),
	}

	paths := make([]string, 0, 2)
	if globalDir != "" {
		paths = append(paths, filepath.Join(globalDir, "profiles.yaml"))
	}
	if repoDir != "" {
		paths = append(paths, filepath.Join(repoDir, ".fibe", "profiles.yaml"))
	}

	// Слой репозитория отличается от глобального: skills.allow_shell разрешён
	// только в глобальном (репозиторный конфиг приходит вместе с чужим кодом
	// и не должен сам себе разрешать исполнение команд).
	repoPath := ""
	if repoDir != "" {
		repoPath = filepath.Join(repoDir, ".fibe", "profiles.yaml")
	}
	for _, p := range paths {
		layer, err := readLayer(p, override)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return nil, fmt.Errorf("load config %s: %w", p, err)
		}
		if p == repoPath {
			if err := checkRepoLayer(layer); err != nil {
				return nil, fmt.Errorf("load config %s: %w", p, err)
			}
		}
		// Слой репозитория запоминается для проверки доверия (design sandbox-repo-trust §1).
		if p == repoPath {
			merged.RepoDir = repoDir
			merged.RepoExec = repoExecFields(layer)
		}
		mergeConfig(merged, layer)
	}

	for name, prof := range merged.Profiles {
		if prof.Name == "" {
			prof.Name = name
			merged.Profiles[name] = prof
		}
	}
	// Локальный профиль по умолчанию обязан быть бесплатным: рой пошёл бы ему мимо
	// бюджета платных вызовов (design local-lane-stays-local §3). Отсутствующий
	// профиль — не ошибка загрузки, о нём скажет прогон.
	if merged.DefaultLocal != "" {
		if prof, ok := merged.Profiles[merged.DefaultLocal]; ok && prof.Lane == LanePaid {
			return nil, fmt.Errorf("load config: default_local %s is in the paid lane, the local lane must be free", merged.DefaultLocal)
		}
	}
	if err := checkAPIRoles(merged); err != nil {
		return nil, fmt.Errorf("load config: %w", err)
	}
	if err := validateModes(merged); err != nil {
		return nil, fmt.Errorf("load config: %w", err)
	}
	return merged, nil
}

// checkRepoLayer — правила слоя репозитория: он приходит вместе с чужим кодом.
func checkRepoLayer(layer *Config) error {
	if len(layer.Skills.AllowShell) > 0 {
		return errors.New("skills.allow_shell can be set only in the shared config (~/.config/fibe/profiles.yaml)")
	}
	// Пустой раздел sandbox: {} — не ошибка: в нём нет ни одного заданного поля.
	if layer.Sandbox != (SandboxConfig{}) {
		return errors.New("sandbox can be set only in the shared config (~/.config/fibe/profiles.yaml)")
	}
	// Модель и адрес профиля API решают, сколько стоит ход по ключу пользователя и
	// куда уходит код (chat-any-model, решение 8).
	for name, prof := range layer.Profiles {
		if prof.Kind == KindAPI {
			return fmt.Errorf("profile %s: kind api can be set only in the shared config (~/.config/fibe/profiles.yaml)", name)
		}
	}
	// Режим решает, какие модели получат код и сколько платных вызовов
	// потратить: чужой репозиторий не должен решать это за пользователя.
	if !layer.Modes.empty() {
		return errors.New("modes can be set only in the shared config (~/.config/fibe/profiles.yaml)")
	}
	return nil
}

// repoExecFields перечисляет program и base_url непустых профилей слоя как
// profiles.<имя>.<поле>, по возрастанию.
func repoExecFields(layer *Config) []string {
	fields := make([]string, 0)
	for name, prof := range layer.Profiles {
		if prof.BaseURL != "" {
			fields = append(fields, "profiles."+name+".base_url")
		}
		if prof.Program != "" {
			fields = append(fields, "profiles."+name+".program")
		}
	}
	// Подготовка идёт с сетью, commands дают модели новые программы
	// (swarm-any-language, решение 8); check и tests — как gate_cmd.
	if tc := layer.Toolchain; tc != nil {
		if tc.Setup != "" {
			fields = append(fields, "toolchain.setup")
		}
		if len(tc.Commands) > 0 {
			fields = append(fields, "toolchain.commands")
		}
	}
	slices.Sort(fields)
	return fields
}

func readLayer(path string, override map[string][]byte) (*Config, error) {
	data, ok := override[path]
	if !ok {
		var err error
		if data, err = os.ReadFile(path); err != nil {
			return nil, err
		}
	}
	// Ключи modes — до разбора в структуру: ошибка называет режим и поле.
	if err := checkModeKeys(data); err != nil {
		return nil, err
	}
	if err := checkProfileImages(data); err != nil {
		return nil, err
	}
	if err := checkAppOnlyKeys(data); err != nil {
		return nil, err
	}
	var cfg Config
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("parse YAML: %w", err)
	}
	if cfg.GateTimeoutMin < 0 {
		return nil, fmt.Errorf("gate_timeout_min must not be negative: %d", cfg.GateTimeoutMin)
	}
	if cfg.RepairTimeoutMin < 0 {
		return nil, fmt.Errorf("repair_timeout_min must not be negative: %d", cfg.RepairTimeoutMin)
	}
	if cfg.AgentTimeoutMin < 0 {
		return nil, fmt.Errorf("agent_timeout_min must not be negative: %d", cfg.AgentTimeoutMin)
	}
	if cfg.JournalMinN < 0 {
		return nil, fmt.Errorf("journal_min_n must not be negative: %d", cfg.JournalMinN)
	}
	if err := cfg.Toolchain.validate(); err != nil {
		return nil, err
	}
	switch cfg.Sandbox.Runtime {
	case "", "docker", "podman":
	default:
		return nil, fmt.Errorf("sandbox.runtime: unknown runtime %q (allowed: docker, podman)", cfg.Sandbox.Runtime)
	}
	for name, prof := range cfg.Profiles {
		if err := checkAPIProfile(name, &prof); err != nil {
			return nil, err
		}
		if err := checkCodexSubProfile(name, &prof); err != nil {
			return nil, err
		}
		switch prof.Executor {
		case "", ExecutorCLI:
		case ExecutorNative:
			if prof.Kind != KindLocalStand {
				return nil, fmt.Errorf("profile %s: executor native supports only kind local_stand", name)
			}
		default:
			return nil, fmt.Errorf("profile %s: unknown executor %s", name, prof.Executor)
		}
		// Учётные данные в base_url видны в аргументах процесса и в отчёте; адрес
		// вне http/https и без хоста работать не мог. Сам адрес в текст не берём
		// (design local-lane-edges §1).
		if prof.BaseURL != "" {
			u, err := url.Parse(prof.BaseURL)
			if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
				return nil, fmt.Errorf("profile %s: base_url is not a valid http or https URL", name)
			}
			if u.User != nil {
				return nil, fmt.Errorf("profile %s: base_url must not contain a user name or password, it would show up in reports and in the process list", name)
			}
		}
		// Полоса задаёт вид профиля: claude пользователя платит подпиской (design
		// local-lane-stays-local §2). cli_template с чужой program — на совести
		// пользователя; program с именем claude (в любом регистре) — платный
		// (design local-lane-edges §1). Незаданная полоса: free у стенда, paid у прочих.
		runsClaude := prof.Kind != KindLocalStand && prof.Kind != KindAPI
		if prof.Kind == KindCLITemplate && prof.Program != "" && !strings.EqualFold(filepath.Base(prof.Program), "claude") {
			runsClaude = false
		}
		if prof.Lane == "" {
			if prof.Kind == KindLocalStand {
				prof.Lane = LaneFree
			} else {
				prof.Lane = LanePaid
			}
		}
		if prof.Lane != LaneFree && prof.Lane != LanePaid {
			return nil, fmt.Errorf("profile %s: unknown lane %q (allowed: free, paid)", name, prof.Lane)
		}
		if runsClaude && prof.Lane == LaneFree {
			return nil, fmt.Errorf("profile %s: kind %q runs the claude CLI on your paid account, lane must be paid", name, prof.Kind)
		}
		// Поиск есть только у Claude и у API формата anthropic (chat-web, design §1).
		if prof.WebSearch != nil && *prof.WebSearch && !runsClaude && (prof.Kind != KindAPI || prof.Format != FormatAnthropic) {
			return nil, fmt.Errorf("profile %s: web_search is available only for Claude and kind api with format anthropic", name)
		}
		cfg.Profiles[name] = prof
	}
	return &cfg, nil
}

func mergeConfig(dst, src *Config) {
	if src.DefaultLocal != "" {
		dst.DefaultLocal = src.DefaultLocal
	}
	if src.DefaultPaid != "" {
		dst.DefaultPaid = src.DefaultPaid
	}
	if src.GateCmd != "" {
		dst.GateCmd = src.GateCmd
	}
	if src.GateTimeoutMin != 0 {
		dst.GateTimeoutMin = src.GateTimeoutMin
	}
	if src.RepairTimeoutMin != 0 {
		dst.RepairTimeoutMin = src.RepairTimeoutMin
	}
	if src.AgentTimeoutMin != 0 {
		dst.AgentTimeoutMin = src.AgentTimeoutMin
	}
	if src.JournalMinN != 0 {
		dst.JournalMinN = src.JournalMinN
	}
	if src.KeepProbes != nil {
		v := *src.KeepProbes
		dst.KeepProbes = &v
	}
	if len(src.Skills.AllowShell) > 0 {
		dst.Skills.AllowShell = src.Skills.AllowShell
	}
	if src.Sandbox.Runtime != "" {
		dst.Sandbox.Runtime = src.Sandbox.Runtime
	}
	if src.Sandbox.Image != "" {
		dst.Sandbox.Image = src.Sandbox.Image
	}
	if !src.Modes.empty() {
		dst.Modes = src.Modes
	}
	if src.Toolchain != nil {
		tc := *src.Toolchain
		dst.Toolchain = &tc
	}
	for name, prof := range src.Profiles {
		prof.Name = name
		dst.Profiles[name] = prof
	}
}
