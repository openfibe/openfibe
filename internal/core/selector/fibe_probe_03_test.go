package selector

import "testing"

// Порядок объявления сохраняется; не-тестовые префиксы, методы, var/type/const
// отбрасываются.
func TestFibeProbe03FilterOrderAndPrefixes(t *testing.T) {
	src := `package demo_test

import "testing"

var TestVar = 1

type TestType struct{}

const ExampleConst = 2

func BenchmarkX(b *testing.B) {}

func ZTest(t *testing.T) {}

func ExampleZ() {}

func TestB(t *testing.T) {}

func (TestType) ExampleMethod() {}

func FuzzA(f *testing.F) {}

func TestMain(m *testing.M) {}

func Test(t *testing.T) {}
`
	got, ok := probeRunFilter([]byte(src))
	if !ok {
		t.Fatal("ok = false")
	}
	want := "^(ExampleZ|TestB|FuzzA|Test)$"
	if got != want {
		t.Fatalf("шаблон = %q, want %q", got, want)
	}
}
