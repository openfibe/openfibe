package run

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/skills"
)

// add-skills-loader: инъекция скиллов в текст задачи прогона (design §3).

func skWrite(t *testing.T, root, name, body string, frontmatter ...string) string {
	t.Helper()
	dir := filepath.Join(root, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	content := "---\nname: " + name + "\ndescription: тест\n" + strings.Join(frontmatter, "\n")
	if len(frontmatter) > 0 {
		content += "\n"
	}
	content += "---\n\n" + body + "\n"
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		t.Fatal(err)
	}
	return abs
}

// skExec — исполнитель-победитель, запоминающий промпты и число вызовов.
type skExec struct {
	mu      sync.Mutex
	prompts []executor.ExecRequest
}

func (s *skExec) Run(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
	s.mu.Lock()
	s.prompts = append(s.prompts, req)
	s.mu.Unlock()
	if isJudgeCall(req) {
		return judgeAnswer("winner", "B"), nil
	}
	writeFix(req)
	return executor.ExecResult{ExitCode: 0}, nil
}

func (s *skExec) calls() []executor.ExecRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]executor.ExecRequest(nil), s.prompts...)
}

func TestRunTaskInjectsExplicitSkill(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	root := t.TempDir()
	dir := skWrite(t, root, "go-style", "ОШИБКИ-ЧЕРЕЗ-W")
	ex := &skExec{}
	spec := uxSpec(repoDir, "sk-explicit")
	spec.Skills = []string{"go-style"}
	spec.SkillRoots = []skills.Root{{Label: "global", Dir: root}}
	rep, err := NewEngine(ex, uxProber()).RunTask(context.Background(), spec)
	if err != nil {
		t.Fatalf("RunTask: %v", err)
	}
	if rep.Status != StatusReadyForReview {
		t.Fatalf("подготовка: статус %s", rep.Status)
	}
	task := readFile(t, filepath.Join(rep.RunDir, "task.md"))
	if !strings.HasPrefix(task, uxTaskPrompt) || !strings.Contains(task, "ОШИБКИ-ЧЕРЕЗ-W") || !strings.Contains(task, dir) {
		t.Fatalf("task.md должен содержать исходный текст, тело и каталог скилла:\n%s", task)
	}
	local := 0
	for _, req := range ex.calls() {
		if isLocalCall(req) && req.Mode == executor.ModeImplement {
			local++
			if !strings.Contains(req.Prompt, "ОШИБКИ-ЧЕРЕЗ-W") {
				t.Fatalf("промпт кандидата без тела скилла:\n%s", req.Prompt)
			}
		}
	}
	if local == 0 {
		t.Fatalf("не было вызовов кандидатов")
	}
	if len(rep.Skills) != 1 || rep.Skills[0].Name != "go-style" || rep.Skills[0].Reason != "explicit" || rep.Skills[0].Dir != dir {
		t.Fatalf("отчёт: %+v", rep.Skills)
	}
	m := readReportMap(t, rep.RunDir)
	sk, _ := m["skills"].([]any)
	if len(sk) != 1 || sk[0].(map[string]any)["reason"] != "explicit" {
		t.Fatalf("report.json skills: %v", m["skills"])
	}
	if _, ok := m["skill_warnings"]; ok {
		t.Fatalf("без предупреждений поля skill_warnings быть не должно")
	}
}

func TestRunTaskSkillByTrigger(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	root := t.TempDir()
	skWrite(t, root, "calc-rules", "ПРАВИЛА-КАЛЬКУЛЯТОРА", "triggers: [kafka, add]")
	spec := uxSpec(repoDir, "sk-trigger")
	spec.SkillRoots = []skills.Root{{Label: "global", Dir: root}}
	rep, err := NewEngine(&skExec{}, uxProber()).RunTask(context.Background(), spec)
	if err != nil {
		t.Fatalf("RunTask: %v", err)
	}
	if len(rep.Skills) != 1 || rep.Skills[0].Reason != "trigger:add" {
		t.Fatalf("скилл по триггеру: %+v", rep.Skills)
	}
	if !strings.Contains(readFile(t, filepath.Join(rep.RunDir, "task.md")), "ПРАВИЛА-КАЛЬКУЛЯТОРА") {
		t.Fatalf("тело скилла по триггеру должно попасть в task.md")
	}
}

func TestRunTaskNoSkillsKeepsTaskText(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	root := t.TempDir()
	skWrite(t, root, "kafka", "НЕ-ДОЛЖНО-ПОПАСТЬ", "triggers: [kafka]")
	spec := uxSpec(repoDir, "sk-none")
	spec.SkillRoots = []skills.Root{{Label: "global", Dir: root}}
	rep, err := NewEngine(&skExec{}, uxProber()).RunTask(context.Background(), spec)
	if err != nil {
		t.Fatalf("RunTask: %v", err)
	}
	if task := readFile(t, filepath.Join(rep.RunDir, "task.md")); task != uxTaskPrompt {
		t.Fatalf("без скиллов task.md совпадает с текстом задачи, получили:\n%q", task)
	}
	m := readReportMap(t, rep.RunDir)
	if _, ok := m["skills"]; ok {
		t.Fatalf("без скиллов поля skills быть не должно")
	}
	if len(rep.Skills) != 0 || len(rep.SkillWarnings) != 0 {
		t.Fatalf("отчёт: %+v %v", rep.Skills, rep.SkillWarnings)
	}
}

func TestRunTaskUnknownSkillStartsNothing(t *testing.T) {
	for name, roots := range map[string][]skills.Root{
		"с корнями":  {{Label: "global", Dir: t.TempDir()}},
		"без корней": nil,
	} {
		repoDir := initDemoRepo(t)
		ex := &skExec{}
		rj := &recJournal{}
		spec := uxSpec(repoDir, "sk-unknown")
		spec.Skills = []string{"nope"}
		spec.SkillRoots = roots
		rep, err := NewEngine(ex, uxProber()).WithJournal(rj).RunTask(context.Background(), spec)
		if rep != nil || !errors.Is(err, skills.ErrUnknownSkill) || !strings.Contains(err.Error(), "nope") {
			t.Fatalf("%s: ожидали ErrUnknownSkill без отчёта, получили %v, %v", name, rep, err)
		}
		if len(ex.calls()) != 0 || rj.calls() != 0 {
			t.Fatalf("%s: исполнитель и журнал не должны вызываться", name)
		}
		if _, err := os.Stat(filepath.Join(repoDir, ".fibe", "runs", "sk-unknown")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s: каталог прогона не должен создаваться (stat: %v)", name, err)
		}
	}
}

func TestRunTaskSkillShellStubAndAllowed(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	root := t.TempDir()
	skWrite(t, root, "net", "сеть: !`echo НЕ-ИСПОЛНЯТЬ`")
	skWrite(t, root, "ver", "версия: !`echo SHELL-OK-42`")
	spec := uxSpec(repoDir, "sk-shell")
	cfg := *spec.Config
	cfg.Skills.AllowShell = []string{"ver"}
	spec.Config = &cfg
	spec.Skills = []string{"net", "ver"}
	spec.SkillRoots = []skills.Root{{Label: "global", Dir: root}}
	rep, err := NewEngine(&skExec{}, uxProber()).RunTask(context.Background(), spec)
	if err != nil {
		t.Fatalf("RunTask: %v", err)
	}
	task := readFile(t, filepath.Join(rep.RunDir, "task.md"))
	if strings.Contains(task, "НЕ-ИСПОЛНЯТЬ") || !strings.Contains(task, "сеть: "+skills.ShellStub) || !strings.Contains(task, "версия: SHELL-OK-42") {
		t.Fatalf("рендеринг вставок в task.md:\n%s", task)
	}
	if len(rep.SkillWarnings) != 1 || !strings.Contains(rep.SkillWarnings[0], "net") {
		t.Fatalf("предупреждения: %v", rep.SkillWarnings)
	}
	m := readReportMap(t, rep.RunDir)
	if w, _ := m["skill_warnings"].([]any); len(w) != 1 {
		t.Fatalf("report.json skill_warnings: %v", m["skill_warnings"])
	}
}

func TestDoTaskWithSkill(t *testing.T) {
	repoDir := plRepo(t)
	root := t.TempDir()
	skWrite(t, root, "go-style", "СКИЛЛ-ДЛЯ-DO")
	ex := &plExec{answers: answers(plAnswer(plPlan()))}
	spec := plDoSpec(repoDir, "sk-do")
	spec.Skills = []string{"go-style"}
	spec.SkillRoots = []skills.Root{{Label: "global", Dir: root}}
	rep, err := NewEngine(ex, uxProber()).DoTask(context.Background(), spec)
	if err != nil {
		t.Fatalf("DoTask: %v", err)
	}
	if len(rep.Skills) != 1 || rep.Skills[0].Name != "go-style" {
		t.Fatalf("отчёт fibe do: %+v", rep.Skills)
	}
	if !strings.Contains(readFile(t, filepath.Join(rep.RunDir, "task.md")), "СКИЛЛ-ДЛЯ-DO") {
		t.Fatalf("тело скилла должно попасть в task.md прогона fibe do")
	}
}

func TestDoTaskUnknownSkillBeforePlanner(t *testing.T) {
	repoDir := plRepo(t)
	ex := &plExec{answers: answers(plAnswer(plPlan()))}
	spec := plDoSpec(repoDir, "sk-do-unknown")
	spec.Skills = []string{"nope"}
	spec.SkillRoots = []skills.Root{{Label: "global", Dir: t.TempDir()}}
	rep, err := NewEngine(ex, uxProber()).DoTask(context.Background(), spec)
	if rep != nil || !errors.Is(err, skills.ErrUnknownSkill) {
		t.Fatalf("ожидали ErrUnknownSkill без отчёта, получили %v, %v", rep, err)
	}
	if ex.planCalls() != 0 {
		t.Fatalf("планировщик не должен вызываться, вызовов: %d", ex.planCalls())
	}
}
