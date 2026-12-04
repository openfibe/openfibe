package run

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/executor"
)

const (
	pcOldProbe      = "package demo_test\n\nimport (\n\t\"testing\"\n\n\t\"example.com/demo\"\n)\n\nfunc TestProbeOldZero(t *testing.T) {\n\tif demo.Add(0, 0) != 0 {\n\t\tt.Fatal(\"старый зонд\")\n\t}\n}\n"
	pcTamperedProbe = "package demo_test\n\nimport \"testing\"\n\n// подмена probe_author: зонд по-прежнему проходит, но ничего не проверяет.\nfunc TestProbeOldZero(t *testing.T) {}\n"
	pcNewProbe      = "package demo_test\n\nimport (\n\t\"testing\"\n\n\t\"example.com/demo\"\n)\n\nfunc TestProbeNewNegative(t *testing.T) {\n\tif got := demo.Add(-2, -3); got != -5 {\n\t\tt.Fatalf(\"got %d, want -5\", got)\n\t}\n}\n"
	pcDoc           = "// Package demo — демонстрационный пакет.\npackage demo\n"
)

func pcGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, string(out))
	}
	return strings.TrimSpace(string(out))
}

func pcLines(s string) []string {
	lines := []string{}
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			lines = append(lines, l)
		}
	}
	sort.Strings(lines)
	return lines
}

// initProbeDemoRepo — демо-репозиторий, в базе которого уже закоммичен зонд прошлой задачи;
// красный тест calc_test.go остаётся незакоммиченным. Возвращает каталог и SHA базы.
func initProbeDemoRepo(t *testing.T) (string, string) {
	t.Helper()
	dir := initDemoRepo(t)
	for name, content := range map[string]string{"fibe_probe_01_test.go": pcOldProbe, "doc.go": pcDoc} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	pcGit(t, dir, "add", "fibe_probe_01_test.go", "doc.go")
	pcGit(t, dir, "commit", "-qm", "зонд прошлой задачи")
	return dir, pcGit(t, dir, "rev-parse", "HEAD")
}

func pcStringList(t *testing.T, v any) []string {
	t.Helper()
	raw, ok := v.([]any)
	if !ok {
		t.Fatalf("ожидали JSON-массив строк, получили %T (%v)", v, v)
	}
	out := make([]string, 0, len(raw))
	for _, x := range raw {
		s, ok := x.(string)
		if !ok {
			t.Fatalf("элемент массива не строка: %v", x)
		}
		out = append(out, s)
	}
	return out
}

// Сквозной прогон: в базе есть зонд прошлой задачи, probe_author переписывает его,
// удаляет файл базы и создаёт новый зонд. В матрицу, промпт судьи и коммит зондов попадает
// только новый файл; правки файлов базы видны в probes.tampered_files и не доходят до ветки
// при любой настройке сохранения зондов.
func TestRunTaskUsesOnlyNewProbesAndReportsTampering(t *testing.T) {
	cases := []struct {
		name        string
		taskID      string
		keepProbes  bool
		wantCommits int
		wantChanged []string
	}{
		{"зонды сохраняются", "pc-keep", true, 2, []string{"calc.go", "calc_test.go", "fibe_probe_02_test.go"}},
		{"зонды не сохраняются", "pc-drop", false, 1, []string{"calc.go", "calc_test.go"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repoDir, baseSHA := initProbeDemoRepo(t)
			var judgePrompt string
			ex := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
				if isProbeCall(req) {
					if err := os.WriteFile(filepath.Join(req.WorkDir, "fibe_probe_01_test.go"), []byte(pcTamperedProbe), 0o644); err != nil {
						t.Errorf("подмена зонда базы: %v", err)
					}
					if err := os.Remove(filepath.Join(req.WorkDir, "doc.go")); err != nil {
						t.Errorf("удаление файла базы: %v", err)
					}
					if err := os.WriteFile(filepath.Join(req.WorkDir, "fibe_probe_02_test.go"), []byte(pcNewProbe), 0o644); err != nil {
						t.Errorf("новый зонд: %v", err)
					}
					return executor.ExecResult{ExitCode: 0}, nil
				}
				if isJudgeCall(req) {
					judgePrompt = req.Prompt
					return judgeAnswer("winner", "B"), nil
				}
				writeFix(req)
				return executor.ExecResult{ExitCode: 0}, nil
			}}

			spec := uxSpec(repoDir, tc.taskID)
			spec.ForceProbes = true
			keep := tc.keepProbes
			spec.KeepProbes = &keep
			rep, err := NewEngine(ex, uxProber()).RunTask(context.Background(), spec)
			if err != nil {
				t.Fatalf("RunTask: %v", err)
			}
			branch := "fibe/" + tc.taskID
			if rep.Status != StatusReadyForReview || rep.Branch != branch || rep.WinnerIndex != 2 {
				t.Fatalf("неожиданный отчёт: status=%s branch=%s winner=%d error=%q", rep.Status, rep.Branch, rep.WinnerIndex, rep.Error)
			}
			if rep.PaidCalls != 2 {
				t.Fatalf("ожидали PaidCalls=2 (зонды + судья), получили %d", rep.PaidCalls)
			}

			// Матрица: только новый зонд, он проходит на обоих кандидатах.
			if rep.Probes == nil {
				t.Fatalf("матрица зондов должна быть в отчёте")
			}
			wantProbes := []string{"fibe_probe_02_test.go"}
			if !reflect.DeepEqual(rep.Probes.FileNames, wantProbes) {
				t.Fatalf("Probes.FileNames: получили %v, ожидали %v", rep.Probes.FileNames, wantProbes)
			}
			if len(rep.Probes.Results) != 1 || rep.Probes.Results["fibe_probe_02_test.go"][1] != "pass" || rep.Probes.Results["fibe_probe_02_test.go"][2] != "pass" {
				t.Fatalf("Probes.Results: ожидали только новый зонд со статусом pass у c1 и c2, получили %+v", rep.Probes.Results)
			}
			if len(rep.Probes.SkippedFiles) != 0 {
				t.Fatalf("отброшенных зондов быть не должно, получили %v", rep.Probes.SkippedFiles)
			}
			wantTampered := []string{"doc.go", "fibe_probe_01_test.go"}
			if !reflect.DeepEqual(rep.Probes.TamperedFiles, wantTampered) {
				t.Fatalf("Probes.TamperedFiles: получили %v, ожидали %v", rep.Probes.TamperedFiles, wantTampered)
			}

			// Промпт судьи: только новый зонд.
			if !strings.Contains(judgePrompt, "fibe_probe_02_test.go") {
				t.Fatalf("промпт судьи должен содержать новый зонд, получили:\n%s", judgePrompt)
			}
			if strings.Contains(judgePrompt, "fibe_probe_01_test.go") {
				t.Fatalf("промпт судьи не должен содержать зонд прошлой задачи, получили:\n%s", judgePrompt)
			}

			// Ветка: файлы базы не тронуты, новый зонд — отдельным коммитом зондов (если они сохраняются).
			if rep.BranchCommits != tc.wantCommits {
				t.Fatalf("BranchCommits: получили %d, ожидали %d", rep.BranchCommits, tc.wantCommits)
			}
			if got := pcGit(t, repoDir, "rev-list", "--count", baseSHA+".."+branch); got != map[int]string{1: "1", 2: "2"}[tc.wantCommits] {
				t.Fatalf("в ветке %s коммитов поверх базы: %s, ожидали %d", branch, got, tc.wantCommits)
			}
			if got := gitShow(t, repoDir, branch+":fibe_probe_01_test.go"); got != pcOldProbe {
				t.Fatalf("зонд прошлой задачи в ветке должен совпадать с базой, получили:\n%s", got)
			}
			if got := gitShow(t, repoDir, branch+":doc.go"); got != pcDoc {
				t.Fatalf("удалённый probe_author файл базы должен остаться в ветке без изменений, получили:\n%s", got)
			}
			if got := pcLines(pcGit(t, repoDir, "diff", "--name-only", baseSHA, branch)); !reflect.DeepEqual(got, tc.wantChanged) {
				t.Fatalf("изменённые относительно базы файлы ветки: получили %v, ожидали %v", got, tc.wantChanged)
			}
			if tc.keepProbes {
				if got := gitShow(t, repoDir, branch+":fibe_probe_02_test.go"); got != pcNewProbe {
					t.Fatalf("новый зонд в ветке отличается от написанного probe_author:\n%s", got)
				}
				if got := pcLines(pcGit(t, repoDir, "show", "--name-only", "--format=", branch)); !reflect.DeepEqual(got, wantProbes) {
					t.Fatalf("коммит зондов должен добавлять только новый зонд, получили %v", got)
				}
			}

			// report.json несёт сужённую матрицу и перечень проигнорированных изменений.
			m := readReportMap(t, rep.RunDir)
			probes, ok := m["probes"].(map[string]any)
			if !ok {
				t.Fatalf("report.json: нет объекта probes: %v", m["probes"])
			}
			if got := pcStringList(t, probes["tampered_files"]); !reflect.DeepEqual(got, wantTampered) {
				t.Fatalf("report.json: probes.tampered_files=%v, ожидали %v", got, wantTampered)
			}
			if got := pcStringList(t, probes["file_names"]); !reflect.DeepEqual(got, wantProbes) {
				t.Fatalf("report.json: probes.file_names=%v, ожидали %v", got, wantProbes)
			}
		})
	}
}
