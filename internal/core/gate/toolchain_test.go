package gate

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/openfibe/openfibe/internal/core/toolchain"
)

// swarm-any-language: Hash Lock по шаблонам набора node (DQ_TEST_TAMPERED для
// src/sum.test.ts), node_modules не обходится.
func TestManifestNodeToolchain(t *testing.T) {
	dir := t.TempDir()
	w := func(rel, body string) {
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	w("src/sum.ts", "x")
	w("src/sum.test.ts", "t")
	w("src/x_test.go", "g")
	w("node_modules/lib/a.test.js", "dep")
	node, _ := toolchain.Builtin("node")
	m, err := BuildManifestFor(dir, nil, node.IsTest, node.Deps)
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for k := range m.Hashes {
		keys = append(keys, k)
	}
	if !slices.Equal(keys, []string{"src/sum.test.ts"}) {
		t.Fatalf("frozen = %q", keys)
	}
	w("src/sum.test.ts", "changed")
	tampered, err := VerifyManifest(dir, m)
	if err != nil || !slices.Equal(tampered, []string{"src/sum.test.ts"}) {
		t.Fatalf("tampered = %q, %v", tampered, err)
	}
}
