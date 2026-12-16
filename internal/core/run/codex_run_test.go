package run

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/codex/codextest"
	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
)

// Прогоны роя с профилем codex_sub через настоящего исполнителя и поддельный codex
// (codex-subscription 2.6).

// codexRest ведёт профили codex_sub через DefaultExecutor, остальных — rest.
type codexRest struct{ rest, def executor.Executor }

func (c codexRest) Run(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
	if req.Profile.Kind == config.KindCodexSub {
		return c.def.Run(ctx, req)
	}
	return c.rest.Run(ctx, req)
}

func codexSays(text string) []codextest.Step {
	raw, _ := json.Marshal(text)
	return []codextest.Step{
		{Print: `{"type":"item.completed","item":{"type":"agent_message","text":` + string(raw) + `}}`},
		{Print: `{"type":"turn.completed","usage":{"input_tokens":50,"output_tokens":5}}`},
	}
}

func codexRun(t *testing.T, id string, slider Slider, modes config.Modes, rest executor.Executor, s codextest.Script) (*RunReport, error) {
	t.Helper()
	cfg := mdConfig(modes)
	gpt := roleGPT()
	gpt.Program = codextest.Install(t, s)
	cfg.Profiles["gpt"] = gpt
	spec := uxSpec(initDemoRepo(t), id)
	spec.Slider, spec.Config = slider, cfg
	return NewEngine(codexRest{rest, DefaultExecutor(nil, "")}, uxProber()).RunTask(context.Background(), spec)
}

const codexVerdict = `{"verdict":"winner","winner":"A","candidates":[{"id":"A","status":"complete","defects":[]}],"summary":"ok"}`

// Сценарий «Судья».
func TestCodexJudge(t *testing.T) {
	rep, err := codexRun(t, "cx-judge", SliderBalanced, config.Modes{Balanced: &config.ModeSettings{Judge: "gpt"}},
		&qcfExec{local: writeFix}, codextest.Script{Steps: codexSays(codexVerdict)})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Status != StatusReadyForReview || rep.PaidCalls != 1 {
		t.Fatalf("%s (%s), платных %d", rep.Status, rep.Error, rep.PaidCalls)
	}
	if l, ok := codextest.Exec(t); !ok || !strings.Contains(l.Schema, `"verdict"`) || strings.Contains(strings.Join(l.Tools, " "), "write_file") {
		t.Fatalf("судья запущен не так: %v %q", l.Tools, l.Schema)
	}
}

// Сценарий «Лимит подписки у судьи».
func TestCodexJudgeLimit(t *testing.T) {
	const text = "You've hit your usage limit. Try again later."
	rep, err := codexRun(t, "cx-limit", SliderBalanced, config.Modes{Balanced: &config.ModeSettings{Judge: "gpt"}},
		&qcfExec{local: writeFix}, codextest.Script{Steps: []codextest.Step{{Print: fmt.Sprintf(`{"type":"turn.failed","error":{"message":%q}}`, text)}}, Exit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Status != StatusJudgeUnavailable || !strings.Contains(rep.JudgeUnavailable, text) {
		t.Fatalf("%s, %q", rep.Status, rep.JudgeUnavailable)
	}
}

// Сценарий «Платный кандидат»: патч codex проходит гейт, как любой другой.
func TestCodexPaidCandidate(t *testing.T) {
	args, _ := json.Marshal(map[string]string{"path": "calc.go", "content": qcfGreenPaid})
	rep, err := codexRun(t, "cx-paid", SliderQuality, config.Modes{Quality: &config.ModeSettings{Paid: "gpt", Judge: "claude-opus"}},
		&qcfExec{local: writeFix, judge: qcfJudge("winner", "A")},
		codextest.Script{Steps: append([]codextest.Step{{Call: &codextest.Call{Name: "write_file", Args: string(args)}}}, codexSays("done")...)})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range rep.Candidates {
		if c.Family == "gpt" {
			if !c.GatePassed || !strings.Contains(c.Patch, qcfPaidMark) {
				t.Fatalf("платный кандидат: %+v", c)
			}
			return
		}
	}
	t.Fatalf("платного кандидата нет: %+v", rep.Candidates)
}

// Сценарий «Прогон отменён»: прерывание, а не JUDGE_UNAVAILABLE.
func TestCodexJudgeCancelled(t *testing.T) {
	cfg := mdConfig(config.Modes{Balanced: &config.ModeSettings{Judge: "gpt"}})
	gpt := roleGPT()
	gpt.Program = codextest.Install(t, codextest.Script{Steps: []codextest.Step{{Stuck: true}}})
	cfg.Profiles["gpt"] = gpt
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	spec := uxSpec(initDemoRepo(t), "cx-cancel")
	spec.Config = cfg
	spec.OnEvent = func(ev Event) {
		if ev.Kind == EventStageStart && ev.Stage == StageJudge {
			cancel()
		}
	}
	rep, err := NewEngine(codexRest{&qcfExec{local: writeFix}, DefaultExecutor(nil, "")}, uxProber()).RunTask(ctx, spec)
	if !errors.Is(err, context.Canceled) || (rep != nil && rep.Status == StatusJudgeUnavailable) {
		t.Fatalf("err = %v, %+v", err, rep)
	}
}
