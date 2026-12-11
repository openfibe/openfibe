package native

import (
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/executor"
)

// add-native-condensation (ревью 1e315fe): хвост, повторное сжатие скилла, обрезка по руне.

func TestCondenseKeepsTail(t *testing.T) {
	f, _ := condRun(t, nil,
		fakeOK(fakeMessage("tool_use", "", fakeToolUse("t1", "read_file", `{"path":"big.txt"}`))),
		condReadSmall("t2", ""),
		fakeOK(fakeMessage("tool_use", "", condThinking, fakeToolUse("t3", "read_file", `{"path":"big.txt"}`))),
		condReadSmall("t4", condUsage(701)),
		fakeOK(fakeMessage("end_turn", "", fakeText("ок"))),
	)
	if got := condResult(t, f, 4, 2, 0); !strings.HasPrefix(got, "[output condensed: ") {
		t.Fatalf("сообщение вне хвоста не сжато: %.80q", got)
	}
	for i := 3; i <= 6; i++ {
		if !condSameMsg(t, f, 4, i, 3, i) {
			t.Fatalf("сообщение хвоста %d изменилось", i)
		}
	}
	if b := condBlocks(t, f, 4, 5); len(b) == 0 || b[0]["type"] != "thinking" {
		t.Fatalf("thinking в хвосте удалён: %v", b)
	}
	if !strings.Contains(condResult(t, f, 4, 6, 0), strings.Repeat("x", 5000)) {
		t.Fatal("вывод в хвосте сжат")
	}
}

func TestCondenseSkillNotRecut(t *testing.T) {
	f, _ := condRun(t, []executor.SkillRef{{Name: "big", Body: strings.Repeat("a", 30000)}},
		fakeOK(fakeMessage("tool_use", "", fakeToolUse("t1", "invoke_skill", `{"name":"big"}`))),
		condReadSmall("t2", ""),
		condReadSmall("t3", ""),
		condReadSmall("t4", condUsage(701)),
		condReadSmall("t5", condUsage(701)),
		fakeOK(fakeMessage("end_turn", "", fakeText("ок"))),
	)
	first, second := condResult(t, f, 4, 2, 0), condResult(t, f, 5, 2, 0)
	if !strings.Contains(first, "[skill condensed: 20000 bytes shown of 30000]") {
		t.Fatalf("первое сжатие: %q", first[min(len(first), 20000):])
	}
	if second != first {
		t.Fatalf("повторное сжатие изменило скилл: %q", second[min(len(second), 20000):])
	}
}

func TestCondenseSkillMidRune(t *testing.T) {
	f, _ := condRun(t, []executor.SkillRef{{Name: "cjk", Body: strings.Repeat("日", 6700)}},
		fakeOK(fakeMessage("tool_use", "", fakeToolUse("t1", "invoke_skill", `{"name":"cjk"}`))),
		condReadSmall("t2", ""),
		condReadSmall("t3", ""),
		condReadSmall("t4", condUsage(701)),
		fakeOK(fakeMessage("end_turn", "", fakeText("ок"))),
	)
	want := strings.Repeat("日", 6666) + "\n[skill condensed: 19998 bytes shown of 20100]"
	if got := condResult(t, f, 4, 2, 0); got != want {
		t.Fatalf("обрезка скилла: длина %d, хвост %q", len(got), got[max(0, len(got)-60):])
	}
}
