package snapshot_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/openfibe/openfibe/internal/core/snapshot"
)

func snpHas(t *testing.T, r *snapshot.Repo, tree string) bool {
	t.Helper()
	ok, err := r.Has(context.Background(), tree)
	if err != nil {
		t.Fatal(err)
	}
	return ok
}

// Срок хранения: убираются только ссылки своего диалога, Prune удаляет их объекты.
func TestForgetAndPrune(t *testing.T) {
	ctx := context.Background()
	dir := snpProject(t)
	root := filepath.Join(t.TempDir(), "snapshots")
	r, err := snapshot.Open(ctx, root, dir)
	if err != nil {
		t.Fatal(err)
	}
	snpWrite(t, dir, "a.go", "первое", 0o644)
	t0 := snpTake(t, r, "refs/fibe/s1").Tree
	snpWrite(t, dir, "a.go", "старое", 0o644)
	t1 := snpTake(t, r, "refs/fibe/s1").Tree
	snpWrite(t, dir, "a.go", "среднее", 0o644)
	t2 := snpTake(t, r, "refs/fibe/s12").Tree
	snpWrite(t, dir, "a.go", "новое", 0o644)
	t3 := snpTake(t, r, "refs/fibe/s2").Tree
	snpWrite(t, dir, "a.go", "своё", 0o644)
	if n, err := r.Forget(ctx, "refs/fibe/s1/"); err != nil || n != 2 {
		t.Fatalf("Forget: %d %v", n, err)
	}
	if !snpHas(t, r, t1) || !snpHas(t, r, t0) {
		t.Error("объекты пропали до Prune")
	}
	if err := r.Prune(ctx); err != nil {
		t.Fatal(err)
	}
	if snpHas(t, r, t0) || snpHas(t, r, t1) || !snpHas(t, r, t2) || !snpHas(t, r, t3) {
		t.Errorf("после Prune: t1 %v, t2 %v, t3 %v", snpHas(t, r, t1), snpHas(t, r, t2), snpHas(t, r, t3))
	}
	if e := snpEntries(t, r, t2, "a.go"); e["a.go"].Blob != snpBlob("среднее") {
		t.Errorf("t2: %+v", e)
	}
	if n, err := r.Forget(ctx, "refs/fibe/s1/"); err != nil || n != 0 {
		t.Errorf("повторный Forget: %d %v", n, err)
	}
	for _, bad := range []string{"refs/fibe/", "refs/fibe/s2", "refs/heads/s2/", ""} {
		if _, err := r.Forget(ctx, bad); err == nil {
			t.Errorf("префикс %q принят", bad)
		}
	}
	if !snpHas(t, r, t3) {
		t.Error("негодный префикс убрал снимки")
	}
	// Снимок после уборки снимается как прежде.
	if s := snpTake(t, r, "refs/fibe/s2"); !snpHas(t, r, s.Tree) {
		t.Error("снимок после уборки")
	}
}

// Existing находит теневой репозиторий и без проекта, но не создаёт новый.
func TestExisting(t *testing.T) {
	ctx := context.Background()
	// Проект за символической ссылкой: после удаления раскрывается только предок.
	real := t.TempDir()
	parent := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(real, parent); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(parent, "proj")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	snpWrite(t, dir, "a.go", "a", 0o644)
	root := filepath.Join(t.TempDir(), "snapshots")
	r, err := snapshot.Open(ctx, root, dir)
	if err != nil {
		t.Fatal(err)
	}
	tree := snpTake(t, r, "refs/fibe/x").Tree
	// Последний снимок держит теневой индекс; забываемый должен быть не последним.
	snpWrite(t, dir, "a.go", "b", 0o644)
	snpTake(t, r, "refs/fibe/y")
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	found, ok, err := snapshot.Existing(root, dir)
	if err != nil || !ok || !snpHas(t, found, tree) {
		t.Fatalf("Existing без проекта: %v %v", ok, err)
	}
	if n, err := found.Forget(ctx, "refs/fibe/x/"); err != nil || n != 1 {
		t.Errorf("Forget без проекта: %d %v", n, err)
	}
	if err := found.Prune(ctx); err != nil || snpHas(t, found, tree) {
		t.Errorf("Prune без проекта: %v", err)
	}
	other := filepath.Join(t.TempDir(), "none")
	if _, ok, err := snapshot.Existing(other, dir); ok || err != nil {
		t.Errorf("чужой корень: %v %v", ok, err)
	}
	if _, err := os.Stat(other); !os.IsNotExist(err) {
		t.Errorf("Existing создал каталог: %v", err)
	}
}

// add-gui 5.9, сценарий «Удаление данных проекта»: размер теневого репозитория и его удаление.
func TestSizeAndRemove(t *testing.T) {
	ctx := context.Background()
	dir := snpProject(t)
	root := filepath.Join(t.TempDir(), "snapshots")
	r, err := snapshot.Open(ctx, root, dir)
	if err != nil {
		t.Fatal(err)
	}
	snpWrite(t, dir, "a.go", "первое", 0o644)
	if _, err := r.Take(ctx, "refs/fibe/k/1", nil); err != nil {
		t.Fatal(err)
	}
	var want int64
	dirs, _ := filepath.Glob(filepath.Join(root, "*.git"))
	_ = filepath.Walk(dirs[0], func(_ string, info os.FileInfo, err error) error {
		if err == nil && info.Mode().IsRegular() {
			want += info.Size()
		}
		return nil
	})
	if n, err := r.Size(); err != nil || n <= 0 || n != want {
		t.Fatalf("размер: %d (ждали %d) %v", n, want, err)
	}
	if err := r.Remove(); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := snapshot.Existing(root, dir); ok || err != nil {
		t.Fatalf("после удаления: %v %v", ok, err)
	}
	if n, err := r.Size(); err != nil || n != 0 {
		t.Errorf("размер удалённого: %d %v", n, err)
	}
	if _, err := os.Stat(dir); err != nil {
		t.Errorf("проект: %v", err)
	}
}
