package codex

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/openfibe/openfibe/internal/core/proc"
)

// statusTimeout — сколько ждём `codex login status` (design §5).
const statusTimeout = 10 * time.Second

// Status узнаёт у codex, выполнен ли вход через ChatGPT: команда локальная и к
// модели не обращается. Её вывод наружу не попадает: в нём бывает часть ключа
// или почта. Всё, кроме входа через ChatGPT, — отказ: вход по ключу, Bedrock и
// незнакомый ответ могут означать оплату с чужого счёта.
func Status(ctx context.Context, program string) error {
	where, err := find(program, appDirs())
	if err != nil {
		return err
	}
	return status(ctx, where)
}

func status(ctx context.Context, where location) error {
	ctx, cancel := context.WithTimeout(ctx, statusTimeout)
	defer cancel()
	// Не каталог проекта: его .codex/config.toml на ответ влиять не должен.
	res, err := proc.Run(ctx, os.TempDir(), Env(os.Environ()), nil, 0, where.path, "login", "status")
	var lines []string
	for _, l := range strings.Split(string(res.Stderr)+"\n"+string(res.Stdout), "\n") {
		lines = append(lines, strings.TrimSpace(l))
	}
	has := func(prefix string) bool {
		for _, l := range lines {
			if strings.HasPrefix(l, prefix) {
				return true
			}
		}
		return false
	}
	switch {
	case errors.Is(err, context.DeadlineExceeded) || res.TimedOut:
		return fmt.Errorf("codex login status did not answer in time, run %s: %w", where.login, context.DeadlineExceeded)
	case has("API key configured"):
		return fmt.Errorf("codex is signed in with an API key, not a ChatGPT subscription, run %s", where.login)
	case has("Not logged in"):
		return fmt.Errorf("codex is not signed in, run %s", where.login)
	case err != nil: // ненулевой код выхода — тоже ошибка запуска
		return fmt.Errorf("check codex sign-in: %w, run %s", err, where.login)
	}
	for _, l := range lines {
		if l == "Logged in using ChatGPT" {
			return nil
		}
	}
	return fmt.Errorf("codex is not signed in with ChatGPT or gave an unknown answer, run %s", where.login)
}
