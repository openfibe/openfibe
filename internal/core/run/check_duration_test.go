package run

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
)

// prefer-swarm-for-code 2.1: кандидаты, дожим и эскалация получают наибольшую
// длительность проверки базы; после автора тестов она падает сразу.
func TestCheckDurationReachesCandidates(t *testing.T) {
	spec := taSpec(initDemoRepo(t), "check-dur", SliderBalanced)
	// Зелёная база «проверяется» секунду; с тестом автора проверка падает без задержки.
	spec.GateCmd = "go test -count=1 ./... && sleep 1"
	ex := &taRecorder{cand: func(executor.ExecRequest) {}}
	rep, err := NewEngine(ex, uxProber()).RunTask(context.Background(), spec)
	if err != nil || rep.Repair == nil || !rep.Escalated {
		t.Fatalf("RunTask: %v, %+v", err, rep)
	}
	n := 0
	for _, r := range ex.reqs {
		if r.Mode != executor.ModeImplement {
			if r.CheckDuration != 0 {
				t.Errorf("режим %s получил длительность проверки", r.Mode)
			}
			continue
		}
		n++
		if r.CheckDuration < time.Second {
			t.Errorf("длительность проверки %s", r.CheckDuration)
		}
	}
	if n != 4 { // два кандидата, дожим, эскалация
		t.Errorf("исполнителей с правкой %d", n)
	}
}

// Сценарий «Отклонённая попытка автора тестов»: её долгий гейт — не длительность проверки.
func TestCheckDurationSkipsRejectedAttempt(t *testing.T) {
	ex := &taRecorder{ta: func(_ context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		body := taRedTest
		if req.Profile.Lane != config.LanePaid { // зелёный и долгий: задачу не воспроизводит
			body = "package demo\n\nimport (\n\t\"testing\"\n\t\"time\"\n)\n\nfunc TestSlow(t *testing.T) { time.Sleep(4 * time.Second) }\n"
		}
		return executor.ExecResult{}, os.WriteFile(filepath.Join(req.WorkDir, taTestFile), []byte(body), 0o644)
	}}
	rep, err := NewEngine(ex, uxProber()).RunTask(context.Background(), taSpec(initDemoRepo(t), "check-rej", SliderBalanced))
	if err != nil || rep.TestAuthor == nil || len(rep.TestAuthor.Attempts) != 2 || !rep.TestAuthor.Attempts[1].Accepted {
		t.Fatalf("RunTask: %v, %+v", err, rep)
	}
	// Отклонённый гейт дольше базы на сон теста; сама база под нагрузкой бывает любой.
	rejected := rep.TestAuthor.Attempts[0].GateDuration
	n := 0
	for _, r := range ex.reqs {
		if r.Mode == executor.ModeImplement {
			if n++; r.CheckDuration == 0 || r.CheckDuration >= rejected {
				t.Errorf("длительность проверки %s", r.CheckDuration)
			}
		}
	}
	if n == 0 {
		t.Error("кандидатов нет")
	}
}
