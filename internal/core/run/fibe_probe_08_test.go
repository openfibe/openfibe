package run

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
)

// Зонд: sha256Hex — нижний hex известных векторов (в том числе пустых данных), setArtifactSum
// создаёт карту и перезаписывает ключ.
func TestProbeSha256HexAndSetArtifactSum(t *testing.T) {
	if got := sha256Hex(nil); got != "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855" {
		t.Fatalf("sha256Hex(nil) = %q", got)
	}
	if got := sha256Hex([]byte("abc")); got != "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" {
		t.Fatalf("sha256Hex(abc) = %q", got)
	}
	r := &RunReport{}
	r.setArtifactSum("task.md", []byte("a"))
	r.setArtifactSum("task.md", []byte("b"))
	h := sha256.Sum256([]byte("b"))
	if len(r.ArtifactSHA256) != 1 || r.ArtifactSHA256["task.md"] != hex.EncodeToString(h[:]) {
		t.Fatalf("ожидали одну перезаписанную сумму, получили %v", r.ArtifactSHA256)
	}
}

// Зонд: verifyArtifact — пустая/отсутствующая карта пропускает, нет ключа и чужая сумма
// (в том числе в верхнем регистре) дают ErrArtifactMismatch с нужным текстом.
func TestProbeVerifyArtifact(t *testing.T) {
	data := []byte("содержимое")
	for _, m := range []map[string]string{nil, make(map[string]string)} {
		if err := verifyArtifact(&RunReport{ArtifactSHA256: m}, "c1.patch", data); err != nil {
			t.Fatalf("без карты сверки нет, получили %v", err)
		}
	}
	good := sha256Hex(data)
	rep := &RunReport{ArtifactSHA256: map[string]string{"c1.patch": good}}
	if err := verifyArtifact(rep, "c1.patch", data); err != nil {
		t.Fatalf("совпадение: %v", err)
	}
	err := verifyArtifact(rep, "c2.patch", data)
	if !errors.Is(err, ErrArtifactMismatch) || !strings.Contains(err.Error(), "c2.patch") ||
		!strings.Contains(err.Error(), "нет контрольной суммы") {
		t.Fatalf("нет ключа: %v", err)
	}
	rep.ArtifactSHA256["c1.patch"] = strings.ToUpper(good)
	err = verifyArtifact(rep, "c1.patch", data)
	if !errors.Is(err, ErrArtifactMismatch) || !strings.Contains(err.Error(), "SHA-256 не совпадает") {
		t.Fatalf("сумма в верхнем регистре — точное сравнение строк, получили %v", err)
	}
	if err := verifyArtifact(rep, "c1.patch", append(data, '\n')); !errors.Is(err, ErrArtifactMismatch) {
		t.Fatalf("лишний байт должен ломать сверку: %v", err)
	}
}
