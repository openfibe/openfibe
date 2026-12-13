package secrets

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const origin = "https://api.z.ai"

func TestFileStore(t *testing.T) {
	ctx := context.Background()
	f := File{Path: filepath.Join(t.TempDir(), "conf", "api-keys.yaml")}
	if _, ok, err := f.Get(ctx, origin); err != nil || ok {
		t.Fatalf("empty store: ok %v err %v", ok, err)
	}
	if err := f.Set(ctx, origin, "sk-one.Two_3"); err != nil {
		t.Fatal(err)
	}
	if err := f.Set(ctx, "http://127.0.0.1:8000", "k2"); err != nil {
		t.Fatal(err)
	}
	if key, ok, err := f.Get(ctx, origin); err != nil || !ok || key != "sk-one.Two_3" {
		t.Fatalf("get: %q %v %v", key, ok, err)
	}
	fi, err := os.Stat(f.Path)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v err %v", fi.Mode(), err)
	}
	if err := f.Delete(ctx, origin); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := f.Get(ctx, origin); ok {
		t.Fatal("key left after delete")
	}
	if key, ok, _ := f.Get(ctx, "http://127.0.0.1:8000"); !ok || key != "k2" {
		t.Fatal("other key lost")
	}
	if err := f.Delete(ctx, origin); err != nil {
		t.Fatalf("delete of a missing key: %v", err)
	}
}

func TestFileStoreWidePermissions(t *testing.T) {
	ctx := context.Background()
	f := File{Path: filepath.Join(t.TempDir(), "api-keys.yaml")}
	if err := f.Set(ctx, origin, "secret-key"); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(f.Path, 0o644); err != nil {
		t.Fatal(err)
	}
	_, _, err := f.Get(ctx, origin)
	if err == nil || !strings.Contains(err.Error(), "0600") || strings.Contains(err.Error(), "secret-key") {
		t.Fatalf("error %v", err)
	}
}

func TestBadKeys(t *testing.T) {
	ctx := context.Background()
	f := File{Path: filepath.Join(t.TempDir(), "api-keys.yaml")}
	for _, key := range []string{"", "with space", `q"uote`, "q'uote", "back\\slash", "new\nline", "кириллица", strings.Repeat("a", 4097)} {
		err := f.Set(ctx, origin, key)
		if err == nil {
			t.Errorf("key %q accepted", key)
			continue
		}
		if key != "" && strings.Contains(err.Error(), key) {
			t.Errorf("error repeats the key: %v", err)
		}
	}
	if err := f.Set(ctx, "not an origin", "k"); err == nil {
		t.Error("bad origin accepted")
	}
}

// fakeSecurity пишет поддельную программу security: аргументы — в args.log,
// stdin — в stdin.log; поведение — по аргументам.
func fakeSecurity(t *testing.T) (prog, dir string) {
	t.Helper()
	dir = t.TempDir()
	prog = filepath.Join(dir, "security")
	script := `#!/bin/sh
d=$(dirname "$0")
echo "$@" >> "$d/args.log"
case "$1" in
-i) cat >> "$d/stdin.log"; exit 0 ;;
find-generic-password)
  if [ -f "$d/fail" ]; then echo "security: SecKeychainSearchCopyNext: The user name or passphrase you entered is not correct." >&2; exit 51; fi
  if [ -f "$d/stored" ]; then cat "$d/stored"; exit 0; fi
  echo "security: SecKeychainSearchCopyNext: The specified item could not be found in the keychain." >&2; exit 44 ;;
delete-generic-password)
  if [ -f "$d/stored" ]; then rm "$d/stored"; exit 0; fi
  exit 44 ;;
esac
exit 1
`
	if err := os.WriteFile(prog, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return prog, dir
}

func TestKeychain(t *testing.T) {
	ctx := context.Background()
	prog, dir := fakeSecurity(t)
	k := Keychain{Program: prog}
	if _, ok, err := k.Get(ctx, origin); err != nil || ok {
		t.Fatalf("missing item: ok %v err %v", ok, err)
	}
	if err := k.Set(ctx, origin, "sk-SECRET-123"); err != nil {
		t.Fatal(err)
	}
	args, _ := os.ReadFile(filepath.Join(dir, "args.log"))
	if strings.Contains(string(args), "sk-SECRET-123") {
		t.Fatalf("key in arguments: %s", args)
	}
	in, _ := os.ReadFile(filepath.Join(dir, "stdin.log"))
	if !strings.Contains(string(in), `add-generic-password -U -s "OpenFibe API key" -a "https://api.z.ai" -w "sk-SECRET-123"`) {
		t.Fatalf("stdin %q", in)
	}
	if err := os.WriteFile(filepath.Join(dir, "stored"), []byte("sk-SECRET-123\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if key, ok, err := k.Get(ctx, origin); err != nil || !ok || key != "sk-SECRET-123" {
		t.Fatalf("get: %q %v %v", key, ok, err)
	}
	if err := k.Delete(ctx, origin); err != nil {
		t.Fatal(err)
	}
	if err := k.Delete(ctx, origin); err != nil {
		t.Fatalf("delete of a missing item: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "fail"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := k.Get(ctx, origin); err == nil || !strings.Contains(err.Error(), "51") {
		t.Fatalf("locked keychain: %v", err)
	}
	if err := k.Set(ctx, origin, `bad"key`); err == nil {
		t.Fatal("bad key accepted")
	}
}
