package app

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/openfibe/openfibe/internal/core/chat"
	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/native"
	"github.com/openfibe/openfibe/internal/core/run"
	"github.com/openfibe/openfibe/internal/core/skills"
	"github.com/openfibe/openfibe/internal/core/store"
)

// Paths — где приложение берёт данные; пустое поле — как у fibe.
type Paths struct {
	Sessions  string // "" — history.DefaultPath (FIBE_SESSIONS)
	Journal   string // "" — store.DefaultPath (FIBE_JOURNAL)
	GlobalDir string // "" — config.GlobalDir
	Home      string // "" — os.UserHomeDir; корень глобальных скиллов
	Snapshots string // "" — snapshot.DefaultRoot (FIBE_SNAPSHOTS)
}

// Core — ядро приложения: хранилище диалогов и сервис диалогов.
type Core struct {
	Chat  *chat.Service
	store *history.Store
}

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
	st, err := history.Open(ctx, p.Sessions, nil)
	if err != nil {
		return nil, fmt.Errorf("open chat history: %w", err)
	}
	journal := store.New(p.Journal)
	svc, err := chat.New(ctx, chat.Options{
		Store:  st,
		Config: func(repo string) (*config.Config, error) { return config.Load(p.GlobalDir, repo) },
		Client:       native.NewStreamClient(native.StreamOptions{}),
		SnapshotRoot: p.Snapshots,
		SkillRoots: func(repo string) []skills.Root {
			return skills.DefaultRoots(p.Home, repo)
		},
		Swarm: run.NewEngine(nil, nil).WithJournal(journal),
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
	})
	if err != nil {
		return nil, errors.Join(fmt.Errorf("start chat service: %w", err), st.Close())
	}
	return &Core{Chat: svc, store: st}, nil
}

// Close останавливает ходы и закрывает хранилище.
func (c *Core) Close() error {
	return errors.Join(c.Chat.Close(), c.store.Close())
}
