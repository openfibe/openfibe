package sandbox

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// add-gui 5.9: песочница пользователя из раздела sandbox — та же, что у fibe --sandbox.
func TestForUser(t *testing.T) {
	cache := t.TempDir()
	c, err := ForUser("podman", "golang:1.27", cache)
	if err != nil {
		t.Fatal(err)
	}
	if c.Info() != (Info{Runtime: "podman", Image: "golang:1.27"}) {
		t.Errorf("среда: %+v", c.Info())
	}
	dir := filepath.Join(cache, "fibe", "sandbox", "gocache")
	if st, err := os.Stat(dir); err != nil || st.Mode().Perm() != 0o700 || c.buildCache != dir {
		t.Errorf("кэш сборки: %v %v %q", st, err, c.buildCache)
	}
	if c.uid != os.Getuid() || c.gid != os.Getgid() {
		t.Errorf("пользователь: %d:%d", c.uid, c.gid)
	}
	if _, err := ForUser("", " ", cache); err == nil || !strings.Contains(err.Error(), "sandbox.image") {
		t.Errorf("без образа: %v", err)
	}
	if _, err := ForUser("lxc", "img", cache); err == nil {
		t.Error("неизвестная среда")
	}
}
