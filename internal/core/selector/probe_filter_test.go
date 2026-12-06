package selector

import "testing"

// probeRunFilter собирает в шаблон -run только верхнеуровневые Test*/Fuzz*/Example*
// без получателя (кроме TestMain) в порядке объявления.
func TestProbeRunFilterCollectsTopLevelTests(t *testing.T) {
	src := `package demo_test

import "testing"

type suite struct{}

func helper() int { return 1 }

func TestA(t *testing.T) {}

func (s *suite) TestX(t *testing.T) {}

func TestMain(m *testing.M) { m.Run() }

func FuzzB(f *testing.F) {}

func ExampleC() {}
`
	got, ok := probeRunFilter([]byte(src))
	if !ok {
		t.Fatal("ok = false для корректного файла")
	}
	if want := "^(TestA|FuzzB|ExampleC)$"; got != want {
		t.Fatalf("шаблон = %q, want %q", got, want)
	}
}

// Файл без тестовых функций (или только с TestMain) — шаблон, не совпадающий ни с чем.
func TestProbeRunFilterNoTests(t *testing.T) {
	cases := map[string]string{
		"без тестов":      "package demo_test\n\nfunc helperOnly() int { return 1 }\n",
		"только TestMain": "package demo_test\n\nimport (\n\t\"os\"\n\t\"testing\"\n)\n\nfunc TestMain(m *testing.M) { os.Exit(m.Run()) }\n",
	}
	for name, src := range cases {
		got, ok := probeRunFilter([]byte(src))
		if !ok {
			t.Errorf("%s: ok = false", name)
			continue
		}
		if got != "^$" {
			t.Errorf("%s: шаблон = %q, want %q", name, got, "^$")
		}
	}
}

// Неразбираемый файл — фильтр не применяется.
func TestProbeRunFilterSyntaxError(t *testing.T) {
	got, ok := probeRunFilter([]byte("package demo_test\n\nfunc TestBroken(t *testing.T) {\n"))
	if ok {
		t.Fatalf("ok = true для неразбираемого файла, шаблон %q", got)
	}
}

// Имя теста не из ASCII попадает в шаблон как есть.
func TestProbeRunFilterNonASCIIName(t *testing.T) {
	src := "package demo_test\n\nimport \"testing\"\n\nfunc TestПроверка(t *testing.T) {}\n"
	got, ok := probeRunFilter([]byte(src))
	if !ok {
		t.Fatal("ok = false")
	}
	if want := "^(TestПроверка)$"; got != want {
		t.Fatalf("шаблон = %q, want %q", got, want)
	}
}
