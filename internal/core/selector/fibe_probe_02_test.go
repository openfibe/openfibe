package selector

import (
	"context"
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/openfibe/openfibe/internal/core/executor"
)

// Зонд: четырёхбайтовые руны не ломают UTF-8, а 200 кириллических рун (400 байт) не обрезаются.
func TestProbeReasonEmojiAndModerateCyrillic(t *testing.T) {
	repo, sha := initSelectorRepo(t)
	for _, text := range []string{strings.Repeat("😀", 1000), strings.Repeat("ж", 200)} {
		text := text
		ex := &stubExec{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
			return executor.ExecResult{ExitCode: 1, IsError: true, ResultText: text}, nil
		}}
		_, err := Judge(context.Background(), repo, ex, judgeOpts(sha))
		if err == nil || !errors.Is(err, ErrAgentUnavailable) {
			t.Fatalf("ожидали ErrAgentUnavailable, получили %v", err)
		}
		if !utf8.ValidString(err.Error()) {
			t.Fatalf("невалидный UTF-8: %q", err.Error())
		}
		if strings.HasPrefix(text, "ж") && !strings.Contains(err.Error(), text) {
			t.Fatalf("200 рун не должны обрезаться: %q", err.Error())
		}
	}
}
