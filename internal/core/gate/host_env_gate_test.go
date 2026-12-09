package gate

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// workspace-boundaries: неотслеживаемый go.work пользователя выше рабочей копии
// не делает гейт красным.
func TestGateGreenWithUserGoWorkAbove(t *testing.T) {
	user := t.TempDir()
	ws := filepath.Join(user, ".fibe", "wt", "c1")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	for path, content := range map[string]string{
		filepath.Join(user, "go.mod"):  "module example.com/a\n\ngo 1.22\n",
		filepath.Join(user, "go.work"): "go 1.22\n\nuse .\n",
		filepath.Join(ws, "go.mod"):    "module example.com/a\n\ngo 1.22\n",
		filepath.Join(ws, "a.go"):      "package a\n",
	} {
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	res, err := Run(context.Background(), ws, "go build ./...", time.Minute)
	if err != nil || !res.Passed {
		t.Fatalf("гейт: %v, %+v", err, res)
	}
}
