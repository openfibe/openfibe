package gitx

import "testing"

// fix-gate-git-edges (ревью d034574): пустой статус в середине вывода — ошибка.
func TestParseNameStatusEmptyStatusInMiddle(t *testing.T) {
	if _, err := parseNameStatus([]byte("A\x00a.go\x00\x00M\x00b.go\x00")); err == nil {
		t.Fatalf("пустой статус перед непустыми полями: ожидали ошибку")
	}
}
