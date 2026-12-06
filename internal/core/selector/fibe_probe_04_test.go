package selector

import "testing"

// Пустой и бессмысленный вход не паникует и считается неразобранным;
// файл только с package — шаблон «ничего».
func TestFibeProbe04FilterDegenerateInput(t *testing.T) {
	if _, ok := probeRunFilter(nil); ok {
		t.Error("nil: ok = true, want false")
	}
	if _, ok := probeRunFilter([]byte("это не Go")); ok {
		t.Error("мусор: ok = true, want false")
	}
	got, ok := probeRunFilter([]byte("package demo_test\n"))
	if !ok || got != "^$" {
		t.Errorf("только package: (%q, %v), want (\"^$\", true)", got, ok)
	}
}
