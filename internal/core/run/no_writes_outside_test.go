package run

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/openfibe/openfibe/internal/core/selector"
)

// Замороженный тест change'а no-writes-outside, сценарий «Старый каталог не удаляется».
func TestProbeFilesKeepOutOfStaleDir(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root пишет и в закрытый каталог")
	}
	for name, linked := range map[string]bool{"каталог": false, "ссылка": true} {
		t.Run(name, func(t *testing.T) {
			runDir := t.TempDir()
			probes := filepath.Join(runDir, "probes")
			stale := probes
			if linked {
				stale = t.TempDir()
				if err := os.Symlink(stale, probes); err != nil {
					t.Fatal(err)
				}
			} else if err := os.Mkdir(probes, 0o755); err != nil {
				t.Fatal(err)
			}
			// Закрыт сам каталог прогона: probes из него не убрать, а внутрь писать можно.
			if err := os.Chmod(runDir, 0o555); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(runDir, 0o755) })
			saveProbeFiles(runDir, &selector.ProbeMatrix{
				Sources: map[string][]byte{"sub/fibe_probe_01_test.go": []byte("package x\n")},
				Logs:    map[string]map[int]string{"sub/fibe_probe_01_test.go": {1: "упал"}},
			})
			entries, err := os.ReadDir(stale)
			if err != nil || len(entries) != 0 {
				t.Errorf("в старом каталоге появилось %v, %v", entries, err)
			}
		})
	}
}
