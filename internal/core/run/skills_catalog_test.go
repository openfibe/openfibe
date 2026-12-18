package run

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/skills"
)

// add-native-skills: каталог скиллов для кандидатов роя.

// catExec — исполнитель-победитель, который «загружает» скилл net у кандидатов.
type catExec struct{ skExec }

func (c *catExec) Run(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
	res, err := c.skExec.Run(ctx, req)
	if req.Mode == executor.ModeImplement && !isJudgeCall(req) {
		res.SkillsInvoked = []string{"net"}
	}
	return res, err
}

func TestCandidatesGetSkillCatalog(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	root := t.TempDir()
	skWrite(t, root, "go-style", "ОШИБКИ-ЧЕРЕЗ-W")
	skWrite(t, root, "net", "сеть")
	skWrite(t, root, "ver", "версия: !`echo SHELL-OK-42`")
	spec := uxSpec(repoDir, "sk-catalog")
	cfg := *spec.Config
	cfg.Skills.AllowShell = []string{"ver"}
	spec.Config = &cfg
	spec.Skills = []string{"go-style"}
	spec.SkillRoots = []skills.Root{{Label: "global", Dir: root}}
	ex := &catExec{}
	rep, err := NewEngine(ex, uxProber()).RunTask(context.Background(), spec)
	if err != nil {
		t.Fatalf("RunTask: %v", err)
	}
	if rep.Status != StatusReadyForReview {
		t.Fatalf("статус %s", rep.Status)
	}
	implement := 0
	for _, req := range ex.calls() {
		if req.Mode != executor.ModeImplement || isJudgeCall(req) {
			continue
		}
		implement++
		var names []string
		for _, s := range req.Skills {
			names = append(names, s.Name)
			if s.Name == "ver" && (strings.Contains(s.Body, "SHELL-OK-42") || !strings.Contains(s.Body, skills.ShellStub)) {
				t.Fatalf("тело ver в каталоге: %q", s.Body)
			}
			if s.Name == "net" && s.Description != "тест" {
				t.Fatalf("описание net: %q", s.Description)
			}
		}
		if strings.Join(names, ",") != "net,ver" {
			t.Fatalf("каталог кандидата: %v", names)
		}
	}
	if implement == 0 {
		t.Fatal("нет запросов кандидатов")
	}
	m := readReportMap(t, rep.RunDir)
	cands, _ := m["candidates"].([]any)
	if len(cands) == 0 {
		t.Fatalf("нет кандидатов в report.json")
	}
	c0, _ := cands[0].(map[string]any)
	inv, _ := c0["skills_invoked"].([]any)
	if len(inv) != 1 || inv[0] != "net" {
		t.Fatalf("skills_invoked: %v", c0["skills_invoked"])
	}
}

func TestNoSkillRootsNoCatalog(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	ex := &skExec{}
	rep, err := NewEngine(ex, uxProber()).RunTask(context.Background(), uxSpec(repoDir, "sk-nocat"))
	if err != nil {
		t.Fatalf("RunTask: %v", err)
	}
	if rep.Status != StatusReadyForReview {
		t.Fatalf("статус %s", rep.Status)
	}
	for _, req := range ex.calls() {
		if len(req.Skills) != 0 {
			t.Fatalf("каталог без корней поиска: %v", req.Skills)
		}
	}
	m := readReportMap(t, rep.RunDir)
	cands, _ := m["candidates"].([]any)
	for _, c := range cands {
		if _, ok := c.(map[string]any)["skills_invoked"]; ok {
			t.Fatal("skills_invoked без вызовов должен отсутствовать")
		}
	}
}

func TestSkippedSkillStaysInCatalog(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	root := t.TempDir()
	skWrite(t, root, "huge", strings.Repeat("ж", 20000))
	spec := uxSpec(repoDir, "sk-huge")
	spec.Skills = []string{"huge"}
	spec.SkillRoots = []skills.Root{{Label: "global", Dir: root}}
	ex := &skExec{}
	rep, err := NewEngine(ex, uxProber()).RunTask(context.Background(), spec)
	if err != nil {
		t.Fatalf("RunTask: %v", err)
	}
	if rep.Status != StatusReadyForReview {
		t.Fatalf("статус %s", rep.Status)
	}
	implement := 0
	for _, req := range ex.calls() {
		if req.Mode != executor.ModeImplement || isJudgeCall(req) {
			continue
		}
		implement++
		if len(req.Skills) != 1 || req.Skills[0].Name != "huge" {
			t.Fatalf("каталог кандидата: %v", req.Skills)
		}
	}
	if implement == 0 {
		t.Fatal("нет запросов кандидатов")
	}
}

// doCatExec — plExec, запоминающий запросы кандидатов.
type doCatExec struct {
	*plExec
	mu   sync.Mutex
	reqs []executor.ExecRequest
}

func (d *doCatExec) Run(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
	if req.Mode == executor.ModeImplement && req.JSONSchema == "" && !isJudgeCall(req) {
		d.mu.Lock()
		d.reqs = append(d.reqs, req)
		d.mu.Unlock()
	}
	return d.plExec.Run(ctx, req)
}

func TestDoTaskSkillCatalog(t *testing.T) {
	repoDir := plRepo(t)
	root := t.TempDir()
	skWrite(t, root, "go-style", "СКИЛЛ-ДЛЯ-DO")
	skWrite(t, root, "net", "сеть")
	ex := &doCatExec{plExec: &plExec{answers: answers(plAnswer(plPlan()))}}
	spec := plDoSpec(repoDir, "sk-do-cat")
	spec.Skills = []string{"go-style"}
	spec.SkillRoots = []skills.Root{{Label: "global", Dir: root}}
	if _, err := NewEngine(ex, uxProber()).DoTask(context.Background(), spec); err != nil {
		t.Fatalf("DoTask: %v", err)
	}
	ex.mu.Lock()
	defer ex.mu.Unlock()
	if len(ex.reqs) == 0 {
		t.Fatal("нет запросов кандидатов")
	}
	for _, req := range ex.reqs {
		if len(req.Skills) != 1 || req.Skills[0].Name != "net" {
			t.Fatalf("каталог кандидата fibe do: %v", req.Skills)
		}
	}
}
