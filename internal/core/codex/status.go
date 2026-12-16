package codex

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/openfibe/openfibe/internal/core/proc"
)

// statusTimeout — сколько ждём `codex login status` (design §5).
const statusTimeout = 10 * time.Second

// Status узнаёт у codex, выполнен ли вход через ChatGPT: команда локальная и к
// модели не обращается. Вход по ключу API — отказ: тексты codex (в них часть
// ключа) наружу не выводятся никогда. Любой неопознанный ответ тоже отказ —
// лучше лишний отказ, чем оплата со счёта API.
func Status(ctx context.Context, program string) error {
	if program == "" {
		program = "codex"
	}
	if _, err := exec.LookPath(program); err != nil {
		return fmt.Errorf("%s is not installed or not on PATH", program)
	}
	ctx, cancel := context.WithTimeout(ctx, statusTimeout)
	defer cancel()
	res, err := proc.Run(ctx, "", Env(os.Environ()), nil, 0, program, "login", "status")
	out := string(res.Stderr) + "\n" + string(res.Stdout)
	switch {
	case strings.Contains(out, "API key configured"):
		return errors.New("codex is signed in with an API key, so a subscription profile would spend the API balance; run codex login to sign in with ChatGPT")
	case errors.Is(err, context.DeadlineExceeded) || res.TimedOut:
		return errors.New("codex login status did not answer in time, run codex login")
	case err != nil:
		return fmt.Errorf("run codex login status: %w", err)
	case res.ExitCode == 0 && strings.Contains(out, "Logged in using"):
		return nil
	case strings.Contains(out, "Not logged in"):
		return errors.New("codex is not signed in, run codex login")
	default:
		return fmt.Errorf("codex login status gave an unexpected answer (exit code %d), sign-in state unknown, run codex login", res.ExitCode)
	}
}