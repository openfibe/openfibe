package gitx

import (
	"strings"
	"testing"
)

// Граничные случаи разбора git diff --name-status -z.
func TestProbeParseNameStatusEdges(t *testing.T) {
	// Пустое поле в конце — норма; пути с пробелами и юникодом; сортировка.
	ch, err := parseNameStatus([]byte("A\x00z dir/ф.go\x00A\x00a.go\x00M\x00m.go\x00\x00"))
	if err != nil {
		t.Fatalf("ошибка: %v", err)
	}
	if strings.Join(ch.Added, "|") != "a.go|z dir/ф.go" || strings.Join(ch.Modified, "|") != "m.go" || len(ch.Deleted) != 0 {
		t.Fatalf("разбор: %+v", ch)
	}
	bad := map[string]string{
		"пустой статус перед полями": "A\x00a.go\x00\x00b.go\x00",
		"обрезан после M":            "M\x00",
		"пустой путь":                "A\x00\x00",
		"неизвестный в начале":       "Z\x00a.go\x00",
		"строчная буква":             "a\x00a.go\x00",
	}
	for name, in := range bad {
		if _, err := parseNameStatus([]byte(in)); err == nil {
			t.Errorf("%s: ожидали ошибку", name)
		}
	}
	_, err = parseNameStatus([]byte("D\x00x.go\x00Q\x00y.go\x00"))
	if err == nil || !strings.Contains(err.Error(), `"Q"`) || !strings.Contains(err.Error(), "y.go") {
		t.Errorf("текст ошибки: %v", err)
	}
	// Только завершающие нули — пустой результат без ошибки.
	if c, err := parseNameStatus([]byte("\x00")); err != nil || len(c.Added)+len(c.Modified)+len(c.Deleted) != 0 {
		t.Errorf("только нуль: %+v %v", c, err)
	}
}
