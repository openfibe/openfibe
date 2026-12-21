package chat

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func TestLocalMountFallback(t *testing.T) {
	dir := t.TempDir()
	id, err := fdMount(dir)
	if err != nil || id == 0 {
		t.Fatal(id, err)
	}
	if got, err := localMount(dir); err != nil || got != id {
		t.Fatal(got, id, err)
	}
}

// Тестовый контейнер создаёт чужой sticky-каталог вне репозитория.
func TestLinuxStickyExchange(t *testing.T) {
	dir := os.Getenv("OPENFIBE_TEST_STICKY")
	if dir == "" {
		t.Skip("requires a disposable container fixture")
	}
	dst := filepath.Join(dir, "target")
	info, e := os.Lstat(dir)
	if e != nil || !info.IsDir() || info.Mode()&os.ModeSticky == 0 {
		t.Fatal("invalid sticky fixture", e)
	}
	info, e = os.Lstat(dst)
	if e != nil || !info.Mode().IsRegular() || info.Size() != 0 || filepath.Dir(dir) != "/tmp" || !strings.HasPrefix(filepath.Base(dir), "openfibe-sticky.") {
		t.Fatal("invalid exchange target", e)
	}
	src := filepath.Join(t.TempDir(), "new")
	if err := os.WriteFile(src, nil, 0600); err != nil {
		t.Fatal(err)
	}
	probe := localWritable(dir, dst)
	actual := exchangeLocal(src, dst)
	t.Logf("uid=%d probe=%v exchange=%v", os.Geteuid(), probe, actual)
	if (probe == nil) != (actual == nil) || actual != nil && (!errors.Is(actual, unix.EPERM) || !errors.Is(probe, unix.EPERM)) {
		t.Fatal(probe, actual)
	}
}

func TestStickyNamespaceMapping(t *testing.T) {
	for _, tc := range []struct {
		mapping      string
		id           uint32
		inside, full bool
	}{
		{"0 0 4294967295", 65534, true, true},
		{"1000 1000 1", 65534, false, false},
		{"1000 1000 1", 1000, true, false},
		{"0 1000 1\n1 200000 65536", 65534, true, false},
		{"0 1000 1\n1 200000 65536", 65537, false, false},
	} {
		if inside, full := mappedID(tc.mapping, tc.id); inside != tc.inside || full != tc.full {
			t.Fatal(tc, inside, full)
		}
	}
}
