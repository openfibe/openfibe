package store

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// add-journal-store, правка по ревью 5c030da: блокировки SQLite, экранирование пути,
// ожидание блокировки при чтении, порядок строк в пределах секунды.

const lockProbeEnv = "FIBE_STORE_LOCK_PROBE"

// TestHelperLockProbe — дочерний процесс: пытается взять блокировку записи без ожидания.
func TestHelperLockProbe(t *testing.T) {
	path := os.Getenv(lockProbeEnv)
	if path == "" {
		t.Skip("вспомогательный процесс")
	}
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(0)")
	if err != nil {
		fmt.Println("ERR", err)
		return
	}
	defer db.Close()
	conn, err := db.Conn(context.Background())
	if err != nil {
		fmt.Println("ERR", err)
		return
	}
	defer conn.Close()
	if _, err := conn.ExecContext(context.Background(), "BEGIN IMMEDIATE"); err != nil {
		fmt.Println("BUSY")
		return
	}
	_, _ = conn.ExecContext(context.Background(), "ROLLBACK")
	fmt.Println("GOT")
}

// Upsert другой горутины не должен снимать блокировку, которую держит процесс:
// иначе второй процесс пишет одновременно с незавершённой транзакцией.
func TestUpsertKeepsProcessLocks(t *testing.T) {
	path := tmpPath(t)
	j := New(path)
	mustUpsert(t, j, sampleEntry("r0", "/repo"))

	// Срок ожидания: COMMIT под нагрузкой застаёт короткое чтение соседа.
	holder, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Close()
	conn, err := holder.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- j.Upsert(ctx, sampleEntry("r1", "/repo")) }()
	time.Sleep(300 * time.Millisecond) // Upsert дошёл до ожидания блокировки

	cmd := exec.Command(os.Args[0], "-test.run=^TestHelperLockProbe$")
	cmd.Env = append(os.Environ(), lockProbeEnv+"="+path)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("дочерний процесс: %v\n%s", err, out)
	}
	if _, err := conn.ExecContext(ctx, "COMMIT"); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatalf("Upsert после снятия блокировки: %v", err)
	}
	if !strings.Contains(string(out), "BUSY") {
		t.Fatalf("второй процесс получил блокировку записи посреди чужой транзакции: %s", out)
	}
	if es := mustEntries(t, j, "/repo"); len(es) != 2 {
		t.Fatalf("ожидали две строки, получили %d", len(es))
	}
}

func TestJournalPathWithURISpecialChars(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "a?b#c%25d e")
	path := filepath.Join(dir, "journal.db")
	j := New(path)
	mustUpsert(t, j, sampleEntry("r1", "/repo"))
	if st, err := os.Stat(path); err != nil || st.Size() == 0 {
		t.Fatalf("база должна лежать ровно по пути %s: %v", path, err)
	}
	if st, _ := os.Stat(path); st.Mode().Perm() != 0o600 {
		t.Fatalf("права файла: %v", st.Mode().Perm())
	}
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range ents {
		if e.Name() != "journal.db" {
			t.Fatalf("лишний файл в каталоге журнала: %s", e.Name())
		}
	}
	if es := mustEntries(t, j, "/repo"); len(es) != 1 {
		t.Fatalf("чтение по тому же пути: %d строк", len(es))
	}
	if cs := mustStats(t, j, "/repo", 1); len(cs) != 1 {
		t.Fatalf("сводка по тому же пути: %d ячеек", len(cs))
	}
}

// Чтение ждёт эксклюзивную блокировку писателя, а не отказывает сразу.
func TestReadWaitsForWriter(t *testing.T) {
	path := tmpPath(t)
	j := New(path)
	mustUpsert(t, j, sampleEntry("r1", "/repo"))
	holder, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Close()
	conn, err := holder.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, "BEGIN EXCLUSIVE"); err != nil {
		t.Fatal(err)
	}
	go func() {
		time.Sleep(300 * time.Millisecond)
		_, _ = conn.ExecContext(ctx, "COMMIT")
	}()
	if _, err := j.Stats(ctx, "/repo", 1); err != nil {
		t.Fatalf("Stats под эксклюзивной блокировкой должен дождаться её: %v", err)
	}
}

func TestEntriesOrderWithinSecond(t *testing.T) {
	j := New(tmpPath(t))
	t0 := time.Date(2026, 12, 7, 10, 0, 5, 0, time.UTC)
	whole := sampleEntry("b-whole", "/repo")
	whole.StartedAt = t0
	frac := sampleEntry("a-frac", "/repo")
	frac.StartedAt = t0.Add(100 * time.Millisecond)
	mustUpsert(t, j, frac)
	mustUpsert(t, j, whole)
	es := mustEntries(t, j, "/repo")
	if len(es) != 2 || es[0].RunID != "b-whole" || es[1].RunID != "a-frac" {
		t.Fatalf("порядок started_at в пределах секунды: %v, %v", es[0].RunID, es[1].RunID)
	}
}
