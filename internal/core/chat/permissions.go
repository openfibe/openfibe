package chat

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"

	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/native/tools"
	"github.com/openfibe/openfibe/internal/core/sandbox"
)

// Режим разрешений диалога (chat-permissions, design §1–§5): решает то, что
// иначе решала бы карточка команды или карточка чтения страницы.
const (
	PermAsk     = "ask"     // карточка и ожидание
	PermAllow   = "allow"   // без вопроса
	PermDeny    = "deny"    // отказ без вопроса
	PermSandbox = "sandbox" // команды — в песочнице команд диалога, адреса — как ask
)

// Тексты отказа режима Deny для модели.
const (
	denyCommand = "the permission mode Deny rejects commands that need the user's approval; use the allowed commands, or ask the user to change the mode"
	denyFetch   = "the permission mode Deny rejects reading addresses that need the user's approval: "
)

// maxSecretScan — предел обхода рабочей копии при поиске секретов для песочницы.
const maxSecretScan = 200000

func validPermissions(p string) error {
	switch p {
	case PermAsk, PermAllow, PermDeny, PermSandbox:
		return nil
	}
	return fmt.Errorf("unknown permission mode %q (allowed: ask, allow, deny, sandbox)", p)
}

// SetPermissions выбирает режим разрешений; действует со следующего решения.
func (s *Service) SetPermissions(ctx context.Context, id, perm string) error {
	if err := validPermissions(perm); err != nil {
		return fmt.Errorf("set permission mode: %w", err)
	}
	if perm == PermSandbox {
		x, err := s.opts.Store.Session(ctx, id)
		if err != nil {
			return err
		}
		if !s.sandboxReady(x.Repo) {
			return errors.New("set permission mode: the sandbox mode needs the sandbox section in the global config")
		}
	}
	return s.update(ctx, id, func(x *history.Session) { x.Permissions = perm })
}

// sandboxReady — у репозитория есть песочница для команд диалога.
func (s *Service) sandboxReady(repo string) bool {
	if s.opts.Sandbox == nil {
		return false
	}
	cfg, err := s.opts.Config(repo)
	return err == nil && cfgSandbox(cfg)
}

func cfgSandbox(cfg *config.Config) bool { return cfg != nil && cfg.Sandbox.Image != "" }

// newPermissions — режим нового диалога из настроек; Sandbox без песочницы — Ask.
func (s *Service) newPermissions(app config.AppSettings, cfg *config.Config) string {
	p := app.NewChatPermissions
	if validPermissions(p) != nil || (p == PermSandbox && (s.opts.Sandbox == nil || !cfgSandbox(cfg))) {
		return PermAsk
	}
	return p
}

// permissions — режим диалога в момент решения; сбой чтения — Ask: спросить
// человека безопаснее, чем решить за него.
func (s *Service) permissions(id string) string {
	x, err := s.opts.Store.Session(context.Background(), id)
	if err != nil || validPermissions(x.Permissions) != nil {
		return PermAsk
	}
	return x.Permissions
}

// commandSandbox — песочница команд диалога: контейнер из раздела sandbox,
// рабочая копия только на чтение, секреты закрыты. Причина — почему её нет.
func (r *turnRun) commandSandbox(dir string) (sandbox.Env, string) {
	const prefix = "the permission mode Sandbox cannot run the command: "
	if r.s.opts.Sandbox == nil {
		return nil, prefix + "the sandbox is not available in this app"
	}
	cfg, err := r.s.opts.Config(r.model.project)
	if err != nil {
		return nil, prefix + err.Error()
	}
	if !cfgSandbox(cfg) {
		return nil, prefix + "the sandbox section is missing in the global config; ask the user to add it or change the mode"
	}
	env, err := r.s.opts.Sandbox(r.ctx, cfg)
	if err != nil {
		return nil, prefix + err.Error()
	}
	c, ok := env.(*sandbox.Container)
	if !ok {
		return nil, prefix + "the sandbox has no read-only variant"
	}
	root, hide, err := secretPaths(dir, maxSecretScan)
	if err != nil {
		return nil, prefix + err.Error()
	}
	return c.ReadOnly(root, hide), ""
}

// secretPaths — файлы и каталоги секретов рабочей копии по перечню
// инструментов, кроме .git; найденный каталог не обходится дальше. Обход идёт
// от настоящего каталога, как его монтирует песочница: корень-ссылку WalkDir
// не раскрывает, и секреты остались бы открытыми. Возвращает и этот корень:
// песочница сверит его с монтируемым каталогом. Больше limit записей — отказ.
func secretPaths(root string, limit int) (string, []string, error) {
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", nil, fmt.Errorf("look for secret files: %w", err)
	}
	var out []string
	n := 0
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == root {
			return nil
		}
		if n++; n > limit {
			return fmt.Errorf("the working copy has more than %d files and directories, too many to hide secrets", limit)
		}
		if d.IsDir() && d.Name() == ".git" {
			return filepath.SkipDir
		}
		if tools.IsSecret(p) {
			out = append(out, p)
			if d.IsDir() {
				return filepath.SkipDir
			}
		}
		return nil
	})
	if err != nil {
		return "", nil, fmt.Errorf("look for secret files: %w", err)
	}
	return root, out, nil
}
