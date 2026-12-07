package gitx

import (
	"strings"
	"testing"
)

// fix-gate-git-edges: неизвестный статус в перечне изменений — ошибка, а не пропуск.

func TestParseNameStatus(t *testing.T) {
	ch, err := parseNameStatus([]byte("M\x00b.go\x00A\x00a.go\x00D\x00c.go\x00T\x00d.go\x00"))
	if err != nil {
		t.Fatalf("parseNameStatus: %v", err)
	}
	if strings.Join(ch.Added, ",") != "a.go" || strings.Join(ch.Modified, ",") != "b.go,d.go" || strings.Join(ch.Deleted, ",") != "c.go" {
		t.Fatalf("разбор: %+v", ch)
	}
	for _, st := range []string{"X", "U", "C100", "R090"} {
		_, err := parseNameStatus([]byte("A\x00ok.go\x00" + st + "\x00a.go\x00"))
		if err == nil || !strings.Contains(err.Error(), st) || !strings.Contains(err.Error(), "a.go") {
			t.Fatalf("статус %s: ожидали ошибку со статусом и путём, получили %v", st, err)
		}
	}
	if _, err := parseNameStatus([]byte("A\x00")); err == nil {
		t.Fatalf("обрезанный вывод должен быть ошибкой")
	}
	empty, err := parseNameStatus(nil)
	if err != nil || len(empty.Added)+len(empty.Modified)+len(empty.Deleted) != 0 {
		t.Fatalf("пустой вывод: %+v %v", empty, err)
	}
}
