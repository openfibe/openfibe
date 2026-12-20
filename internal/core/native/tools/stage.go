package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/openfibe/openfibe/internal/core/proc"
	"github.com/openfibe/openfibe/internal/core/sandbox"
)

// CommandOutcome отделяет код процесса от текста для модели.
type CommandOutcome struct {
	Outcome  string
	ExitCode *int
	Sandbox  bool
	Result   Result
}

// StageCommand использует разрешения терминала. Даже после согласия человека
// исполняется исходный argv, без повторного разбора и без оболочки.
func (s *Set) StageCommand(ctx context.Context, argv []string, subdir string, timeout time.Duration) CommandOutcome {
	fail := func(kind string, err error) CommandOutcome {
		if ctx.Err() != nil {
			kind = "cancelled"
		}
		return CommandOutcome{Outcome: kind, Result: errRes(err)}
	}
	if !s.asks() || len(argv) == 0 || s.tainted != nil {
		return fail("denied", errors.New("stage commands are unavailable"))
	}
	dir, err := s.resolve(filepath.Clean(subdir), false)
	if err != nil {
		return fail("denied", err)
	}
	check := *s
	check.root = dir
	cmd := strings.Join(argv, " ")
	words, err := check.checkCommand(cmd)
	if errors.Is(err, errSecretArg) {
		return fail("denied", err)
	}
	listed := err == nil && slices.Equal(words, argv) && words[0] != "rm" && words[0] != "grep" && words[0] != "rg"
	var env sandbox.Env
	if !listed {
		raw, err := json.Marshal(argv)
		if err != nil {
			return fail("launch_error", fmt.Errorf("encode stage arguments: %w", err))
		}
		label := fmt.Sprintf("stage in %q: %s", filepath.Clean(subdir), raw)
		d, err := s.approve(ctx, ApprovalRequest{Command: label, Secrets: secretWords(cmd)})
		if err != nil {
			return fail("launch_error", err)
		}
		if !d.Allow {
			return fail("denied", errors.New(strings.TrimSpace("stage command denied "+d.Refusal+" "+d.Comment)))
		}
		env = d.In
	}
	out := CommandOutcome{Outcome: "launch_error", Sandbox: env != nil}
	if timeout == 0 {
		timeout = s.terminalTimeout
	}
	check.terminalTimeout = timeout
	out.Result = s.change(ctx, "", func() Result {
		current, err := s.resolve(filepath.Clean(subdir), false)
		if err != nil || current != dir {
			out.Outcome = "denied"
			return errRes(errors.New("stage directory changed"))
		}
		runCtx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		var res proc.Result
		if box, ok := env.(*sandbox.Container); ok {
			res, err = box.RunIn(runCtx, s.root, dir, argv[0], argv[1:]...)
		} else if env != nil {
			res, err = env.Run(runCtx, dir, argv[0], argv[1:]...)
		} else {
			vars := append(os.Environ(), "PWD="+dir, "GIT_PAGER=cat", "PAGER=cat")
			if listed {
				vars = append(vars, sandbox.HostEnv(s.root)...)
				vars = append(vars, goOfflineEnv...)
				vars = append(vars, "GOWORK="+goWork(s.root))
			}
			res, err = proc.RunNoLinger(runCtx, dir, vars, nil, proc.DefaultGracePeriod, argv[0], argv[1:]...)
		}
		switch {
		case res.TimedOut || errors.Is(err, context.DeadlineExceeded):
			out.Outcome = "timeout"
		case errors.Is(err, context.Canceled):
			out.Outcome = "cancelled"
		case errors.Is(err, sandbox.ErrRuntime), errors.Is(err, sandbox.ErrTainted):
			out.Outcome = "blocked"
		case err == nil || res.ExitCode > 0:
			out.Outcome = "exit"
			out.ExitCode = &res.ExitCode
		}
		return check.commandResult(res, err)
	})
	if check.tainted != nil {
		s.tainted = check.tainted
	}
	if ctx.Err() != nil && out.Outcome == "launch_error" {
		out.Outcome = "cancelled"
	}
	out.Result.Content = truncate(out.Result.Content, s.maxOutput)
	return out
}
