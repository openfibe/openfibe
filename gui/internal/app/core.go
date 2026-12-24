package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"

	"github.com/openfibe/openfibe/internal/core/chat"
	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/native"
	"github.com/openfibe/openfibe/internal/core/persistent"
	"github.com/openfibe/openfibe/internal/core/run"
	"github.com/openfibe/openfibe/internal/core/sandbox"
	"github.com/openfibe/openfibe/internal/core/secrets"
	"github.com/openfibe/openfibe/internal/core/skills"
	"github.com/openfibe/openfibe/internal/core/snapshot"
	"github.com/openfibe/openfibe/internal/core/store"
	"github.com/openfibe/openfibe/internal/core/tooldiag"
	"github.com/openfibe/openfibe/internal/core/workspace"
)

// Paths — где приложение берёт данные; пустое поле — как у fibe.
type Paths struct {
	AutomaticMCP bool   // запуск настольного приложения
	Sessions     string // "" — history.DefaultPath (FIBE_SESSIONS)
	Journal      string // "" — store.DefaultPath (FIBE_JOURNAL)
	GlobalDir    string // "" — config.GlobalDir
	Home         string // "" — os.UserHomeDir; корень глобальных скиллов
	Snapshots    string // "" — snapshot.DefaultRoot (FIBE_SNAPSHOTS)
	// Keys — ключи моделей по API; nil — DefaultKeys для этой системы.
	Keys secrets.Store
	// Version — версия приложения для имени клиента у OpenCode (opencode-go, design §3).
	Version string
}

// Core — ядро приложения: хранилище диалогов и сервис диалогов.
type Core struct {
	Chat   *chat.Service
	remote *persistent.Service
	Store  *history.Store
	// Workspace — ветки и ворктри проектов; реестр блокировок ворктри общий с роем.
	Workspace *workspace.Service
	Keys      secrets.Store // ключи моделей по API
	Journal   string        // путь журнала прогонов
	Paths     Paths         // пути данных, все заполнены (кроме журнала без дома)
	diag      *tooldiag.Logger

	// configMu — записи конфига по очереди: общий замок экрана настроек и сохранения набора роя.
	configMu sync.Mutex

	cleanupDone chan struct{}
	cleanupErr  error
	stopCleanup context.CancelFunc
}

// swarmExecutor — исполнитель роя приложения: ключи и версия — из p (opencode-go, design §3).
func swarmExecutor(p Paths) executor.Executor { return run.DefaultExecutor(p.Keys, p.Version) }

// Open собирает ядро: sessions.db, конфиг fibe, поток к модели, рой с журналом.
// Движок роя передаётся всегда: без него подтверждение прогона из прежнего
// запуска осталось бы без исполнителя (D-075, follow-up 6).
func Open(ctx context.Context, p Paths) (*Core, error) {
	var err error
	if p.Sessions == "" {
		if p.Sessions, err = history.DefaultPath(); err != nil {
			return nil, fmt.Errorf("locate chat history: %w", err)
		}
	}
	if p.Journal == "" {
		if p.Journal, err = store.DefaultPath(); err != nil {
			p.Journal = ""
		}
	}
	if p.GlobalDir == "" {
		p.GlobalDir, _ = config.GlobalDir()
	}
	if p.Home == "" {
		p.Home, _ = os.UserHomeDir()
	}
	if p.Snapshots == "" {
		p.Snapshots, _ = snapshot.DefaultRoot()
	}
	if p.Keys == nil {
		p.Keys = DefaultKeys(runtime.GOOS, p.GlobalDir)
	}
	st, err := history.Open(ctx, p.Sessions, nil)
	if err != nil {
		return nil, fmt.Errorf("open chat history: %w", err)
	}
	journal := store.New(p.Journal)
	engine := run.NewEngine(swarmExecutor(p), nil).WithJournal(journal)
	c := &Core{Store: st, Keys: p.Keys, Journal: p.Journal, Paths: p, cleanupDone: make(chan struct{})}
	opts := chat.Options{
		Store:     st,
		BuildOnly: true,
		Config:    func(repo string) (*config.Config, error) { return config.Load(p.GlobalDir, repo) },
		App: func() (config.AppSettings, error) {
			s, _, err := config.LoadApp(p.GlobalDir)
			return s, err
		},
		Sandbox: func(ctx context.Context, cfg *config.Config) (sandbox.Env, error) {
			return sandbox.ForUserContext(ctx, cfg.Sandbox.Runtime, cfg.Sandbox.Image, "")
		},
		Client:       native.NewStreamClient(native.StreamOptions{Version: p.Version}),
		SnapshotRoot: p.Snapshots,
		WorktreeRoot: filepath.Join(filepath.Dir(p.Sessions), "worktrees"),
		SkillRoots: func(repo string) []skills.Root {
			return skills.DefaultRoots(p.Home, repo)
		},
		Keys:          p.Keys,
		SaveToolchain: c.SaveToolchain,
		Swarm:         engine,
		SwarmHistory: func(repo string, cfg *config.Config) []store.Cell {
			key, err := store.RepoKey(repo)
			if err != nil {
				return nil
			}
			cells, err := journal.Stats(context.Background(), key, store.ResolveMinN(cfg.JournalMinN))
			if err != nil {
				return nil
			}
			return cells
		},
	}
	// Диагностика отмен инструментов (diagnose-tool-context-cancellation):
	// включается настройкой запуска OPENFIBE_TOOL_DIAGNOSTICS=1. Журнал недоступен —
	// предупреждение пользователю; результаты инструментов и правила снимков
	// сохраняются прежними.
	if tooldiag.Enabled() {
		if p.Home == "" {
			opts.ToolDiag = tooldiag.Nop()
		} else {
			sink, diagErr := tooldiag.SinkFor(filepath.Join(p.Home, ".local", "share", "fibe"))
			if diagErr == nil {
				c.diag, _ = sink.(*tooldiag.Logger)
			}
			opts.ToolDiag = sink
		}
	}
	svc, err := chat.New(ctx, opts)
	if err != nil {
		return nil, errors.Join(fmt.Errorf("start chat service: %w", err), st.Close(), c.closeDiag())
	}
	c.Chat = svc
	exe, exeErr := os.Executable()
	if exeErr != nil {
		return nil, errors.Join(fmt.Errorf("locate MCP helper: %w", exeErr), svc.Close(), st.Close(), c.closeDiag())
	}
	if p.AutomaticMCP {
		c.remote = persistent.OpenDesktop(p.Home, os.Getenv("CODEX_HOME"), exe, svc)
	} else {
		c.remote = persistent.New(p.Home, os.Getenv("CODEX_HOME"), exe, svc)
	}
	c.Workspace = newWorkspace(engine.WorktreeLocks(), st, svc)
	// Уборка снимков старше срока хранения — в фоне, окно её не ждёт (design §7.2).
	cctx, cancel := context.WithCancel(context.Background())
	c.stopCleanup = cancel
	go func() {
		defer close(c.cleanupDone)
		c.cleanupErr = svc.Cleanup(cctx)
	}()
	return c, nil
}

// CleanupDone закрывается, когда уборка при запуске закончилась.
func (c *Core) CleanupDone() <-chan struct{} { return c.cleanupDone }

// CleanupErr — ошибка уборки при запуске; читать после CleanupDone.
func (c *Core) CleanupErr() error { return c.cleanupErr }

func (c *Core) closeDiag() error {
	if c.diag != nil {
		return c.diag.Close()
	}
	return nil
}

// Close прерывает уборку, останавливает ходы и закрывает хранилище.
func (c *Core) Close() error {
	c.stopCleanup()
	<-c.cleanupDone
	return errors.Join(c.remote.Close(), c.Chat.Close(), c.Store.Close(), c.closeDiag())
}

// DefaultKeys — хранилище ключей API системы goos; переехало в secrets.Default
// (advisory-reviewers §4), обёртка оставлена по прежним вызовам приложения.
func DefaultKeys(goos, globalDir string) secrets.Store {
	return secrets.Default(goos, globalDir)
}
