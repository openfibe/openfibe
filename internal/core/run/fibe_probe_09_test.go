package run

import (
	"testing"

	"github.com/openfibe/openfibe/internal/core/swarm"
)

// Зонд: saveArtifacts строит суммы патчей и repair1.patch, не включает логи гейта и не
// создаёт task.md из ничего; повторное сохранение без Repair убирает repair1.patch.
func TestProbeSaveArtifactsRepairAndLogs(t *testing.T) {
	runDir := t.TempDir()
	rep := &RunReport{
		TaskID: "probe-sums",
		RunDir: runDir,
		Candidates: []swarm.CandidateResult{
			{Index: 1, Patch: "p1"},
			{Index: 2, Patch: ""},
		},
		Repair: &swarm.CandidateResult{Index: 1, Patch: "rp"},
	}
	if err := saveArtifacts(rep); err != nil {
		t.Fatal(err)
	}
	sums := csSums(t, runDir)
	want := map[string]string{
		"c1.patch": csSum("p1"), "c2.patch": csSum(""), "repair1.patch": csSum("rp"),
	}
	if len(sums) != len(want) {
		t.Fatalf("ожидали ровно %v, получили %v", want, sums)
	}
	for k, v := range want {
		if sums[k] != v {
			t.Fatalf("%s: %q != %q", k, sums[k], v)
		}
	}
	rep.Repair = nil
	if err := saveArtifacts(rep); err != nil {
		t.Fatal(err)
	}
	sums = csSums(t, runDir)
	if _, ok := sums["repair1.patch"]; ok || len(sums) != 2 {
		t.Fatalf("после снятия Repair repair1.patch в блоке быть не должно: %v", sums)
	}
}

// Зонд: в отчёте нового прогона сумма task.md и патчей совпадает с файлами каталога,
// лишних ключей (логи гейта) нет.
func TestProbeRunTaskSumMatchesFiles(t *testing.T) {
	repoDir := initDemoRepo(t)
	prev := runJudgeUnavailable(t, repoDir, "probe-taskmd")
	sums := csSums(t, prev.RunDir)
	csAssertFileSum(t, prev.RunDir, sums, "task.md")
	csAssertFileSum(t, prev.RunDir, sums, "c1.patch")
	for k := range sums {
		if k != "task.md" && k != "c1.patch" && k != "c2.patch" {
			t.Fatalf("лишний ключ %q в блоке: %v", k, csKeys(sums))
		}
	}
}
