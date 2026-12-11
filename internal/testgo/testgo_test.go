package testgo

import (
	"os"
	"path/filepath"
	"testing"
)

// runFunc — подмена *testing.M.
type runFunc func() int

func (f runFunc) Run() int { return f() }

// goflagsInMain возвращает GOFLAGS, который видят тесты пакета под Main.
func goflagsInMain(t *testing.T) string {
	t.Helper()
	var seen string
	if code := Main(runFunc(func() int { seen = os.Getenv("GOFLAGS"); return 7 })); code != 7 {
		t.Fatalf("код Main = %d, ожидали код тестов 7", code)
	}
	return seen
}

func TestMainAddsTrimPath(t *testing.T) {
	for name, c := range map[string]struct{ env, want string }{
		"пусто":               {"", "-trimpath"},
		"флаги пользователя":  {"-tags=x -mod=mod", "-tags=x -mod=mod -trimpath"},
		"флаг уже есть":       {"-trimpath -tags=x", "-trimpath -tags=x"},
		"выключен до запуска": {"-trimpath=false", "-trimpath=false -trimpath"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("GOENV", "off")
			t.Setenv("GOFLAGS", c.env)
			if got := goflagsInMain(t); got != c.want {
				t.Fatalf("GOFLAGS = %q, ожидали %q", got, c.want)
			}
		})
	}
}

// Переменная окружения перекрывает значение из go env -w, поэтому его надо перенести в неё.
func TestMainKeepsFlagsFromGoEnvFile(t *testing.T) {
	file := filepath.Join(t.TempDir(), "env")
	if err := os.WriteFile(file, []byte("GOFLAGS=-tags=fromfile\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOENV", file)
	t.Setenv("GOFLAGS", "")
	if got, want := goflagsInMain(t), "-tags=fromfile -trimpath"; got != want {
		t.Fatalf("GOFLAGS = %q, ожидали %q", got, want)
	}
}

// Без go в PATH тесты пакета всё равно запускаются: часть из них сама себя пропускает.
func TestMainWithoutGo(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	t.Setenv("GOFLAGS", "-tags=x")
	if got, want := goflagsInMain(t), "-tags=x -trimpath"; got != want {
		t.Fatalf("GOFLAGS = %q, ожидали %q", got, want)
	}
}
