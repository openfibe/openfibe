package app

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/store"
)

// add-gui 5.5, спека desktop-app «Прогоны»: сводка журнала — те же числа, что у
// fibe report. Сверка с настоящим fibe report --json, собранным из этого же дерева.
func TestRunsSummaryMatchesReport(t *testing.T) {
	if testing.Short() {
		t.Skip("собирает fibe")
	}
	tmp := t.TempDir()
	bin := filepath.Join(tmp, "fibe")
	build := exec.Command("go", "build", "-o", bin, "github.com/openfibe/openfibe/cmd/fibe")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build fibe: %v\n%s", err, out)
	}
	home := filepath.Join(tmp, "home")
	global := filepath.Join(home, ".config", "fibe")
	repo, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	journal := filepath.Join(tmp, "journal.db")
	api, attach := NewRunsAPI()
	attach(journal, global)
	ctx := context.Background()

	report := func() []store.Cell {
		t.Helper()
		cmd := exec.Command(bin, "report", "--json", "--repo", repo)
		cmd.Env = append(os.Environ(), "HOME="+home, "FIBE_JOURNAL="+journal)
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("fibe report: %v", err)
		}
		var cells []store.Cell
		if err := json.Unmarshal(out, &cells); err != nil {
			t.Fatalf("parse %q: %v", out, err)
		}
		return cells
	}
	same := func(stage string) {
		t.Helper()
		got, err := api.Summary(ctx, repo)
		if err != nil {
			t.Fatal(err)
		}
		want := report()
		if len(want) == 0 && len(got.Cells) == 0 {
			return
		}
		if !reflect.DeepEqual(got.Cells, want) {
			t.Errorf("%s:\nокно %+v\nfibe  %+v", stage, got.Cells, want)
		}
		// Таблица: те же строки, что печатает fibe report (без выравнивания пробелами).
		cmd := exec.Command(bin, "report", "--repo", repo)
		cmd.Env = append(os.Environ(), "HOME="+home, "FIBE_JOURNAL="+journal)
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("fibe report: %v", err)
		}
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")[1:]
		flat := func(s string) string { return strings.Join(strings.Fields(s), " ") }
		var rows []string
		for _, r := range append([][]string{got.Columns}, got.Rows...) {
			rows = append(rows, flat(strings.Join(r, " ")))
		}
		for i := range lines {
			lines[i] = flat(lines[i])
		}
		if !reflect.DeepEqual(rows, lines) {
			t.Errorf("%s, таблица:\nокно %q\nfibe  %q", stage, rows, lines)
		}
	}

	same("пустой журнал")
	j := store.New(journal)
	now := time.Now().UTC().Truncate(time.Second)
	rows := []store.Entry{
		{RunID: "r1", TaskID: "t1", Repo: repo, Class: "bugfix", Workflow: "best_of_n", LocalModel: "qwen", Executor: "native", FinalStatus: "READY_FOR_REVIEW", PaidCalls: 1, WallSec: 30, JudgeRejectedGreen: true},
		{RunID: "r2", TaskID: "t2", Repo: repo, Class: "bugfix", Workflow: "best_of_n", LocalModel: "qwen", Executor: "native", FinalStatus: "NEEDS_HUMAN", WallSec: 54.5, UsedRepair: true},
		{RunID: "r3", TaskID: "t3", Repo: repo, Class: "", Workflow: "best_of_n", Executor: "cli", FinalStatus: "INTERRUPTED", UsedEscalate: true},
		{RunID: "r4", TaskID: "t4", Repo: "/other", Class: "bugfix", Workflow: "best_of_n", LocalModel: "qwen", Executor: "native", FinalStatus: "READY_FOR_REVIEW"},
	}
	for i, e := range rows {
		e.StartedAt, e.UpdatedAt = now.Add(time.Duration(i)*time.Minute), now
		if err := j.Upsert(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	same("порог по умолчанию")
	// Порог достаточности из конфига — тот же у обоих.
	if err := os.MkdirAll(global, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(global, "profiles.yaml"), []byte("journal_min_n: 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	same("порог из конфига")
	got, err := api.Summary(ctx, repo)
	if err != nil || got.MinN != 2 {
		t.Errorf("порог: %+v %v", got.MinN, err)
	}
	reliable := 0
	for _, c := range got.Cells {
		if c.Reliable {
			reliable++
		}
	}
	if reliable != 1 {
		t.Errorf("достаточных ячеек: %d", reliable)
	}
}

func TestRunsSummaryBadConfig(t *testing.T) {
	global := t.TempDir()
	if err := os.WriteFile(filepath.Join(global, "profiles.yaml"), []byte("journal_min_n: -1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	api, attach := NewRunsAPI()
	attach(filepath.Join(t.TempDir(), "journal.db"), global)
	if _, err := api.Summary(context.Background(), t.TempDir()); err == nil {
		t.Fatal("нет ошибки неверного конфига")
	}
}
