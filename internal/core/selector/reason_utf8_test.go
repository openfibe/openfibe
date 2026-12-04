package selector

import (
	"context"
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/openfibe/openfibe/internal/core/executor"
)

// Причина отказа обрезается по рунам, а не по байтам: длинный кириллический текст
// не должен превращаться в невалидный UTF-8 (change improve-ux-and-resilience, задача 7.2).
func TestJudgeUnavailableReasonIsValidUTF8(t *testing.T) {
	repo, sha := initSelectorRepo(t)
	// Сдвиги на 0..3 ASCII-байта гарантируют, что при любом байтовом пороге обрезки
	// хотя бы один вариант режет двухбайтовую руну посередине.
	for shift := 0; shift < 4; shift++ {
		long := strings.Repeat("!", shift) + strings.Repeat("Превышен недельный лимит подписки. ", 40) // ~1.3 КБ кириллицы
		exec := &stubExec{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
			return executor.ExecResult{ExitCode: 1, IsError: true, ResultText: long}, nil
		}}

		_, err := Judge(context.Background(), repo, exec, judgeOpts(sha))
		if err == nil || !errors.Is(err, ErrAgentUnavailable) {
			t.Fatalf("сдвиг %d: ожидали ErrAgentUnavailable, получили %v", shift, err)
		}
		if !utf8.ValidString(err.Error()) {
			t.Fatalf("сдвиг %d: текст ошибки должен быть валидным UTF-8: %q", shift, err.Error())
		}
		if !strings.Contains(err.Error(), "Превышен недельный лимит") {
			t.Fatalf("сдвиг %d: текст ошибки должен содержать начало причины отказа: %q", shift, err.Error())
		}
	}
}
