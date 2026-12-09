package run

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// workspace-boundaries: гейт doctor без песочницы идёт в репозитории пользователя,
// git и go.work выше каталога ему доступны.
func TestDoctorGateInSubdirKeepsEnv(t *testing.T) {
	root := t.TempDir()
	c := exec.Command("git", "init", "-q")
	c.Dir = root
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	if err := os.WriteFile(filepath.Join(root, "go.work"), []byte("go 1.22\n\nuse ./sub\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(root, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	rep := NewEngine(nil, nil).Doctor(context.Background(), sub, nil, `git rev-parse --show-toplevel && test "$(go env GOWORK)" != off`, time.Minute)
	if got := gateCheck(t, rep); !got.OK || !strings.Contains(got.Details, "passed=true") {
		t.Fatalf("гейт doctor в подкаталоге: %+v", got)
	}
}
