package gitx_test

import (
	"testing"

	"github.com/openfibe/openfibe/internal/core/gitx"
)

// Зонд: пустой ввод — пусто без ошибки; атрибут до worktree — ошибка.
func TestProbe39ParseEmptyAndMalformed(t *testing.T) {
	for _, in := range []string{"", "\x00", "\x00\x00"} {
		got, err := gitx.ParseWorktreeList([]byte(in))
		if err != nil || len(got) != 0 {
			t.Errorf("%q: got %+v, %v", in, got, err)
		}
	}
	for _, in := range []string{
		"HEAD abc\x00",
		"branch refs/heads/x\x00worktree /a\x00\x00",
		"worktree /a\x00HEAD a\x00\x00detached\x00",
		"bogus\x00worktree /a\x00",
	} {
		if got, err := gitx.ParseWorktreeList([]byte(in)); err == nil {
			t.Errorf("%q: want error, got %+v", in, got)
		}
	}
}
