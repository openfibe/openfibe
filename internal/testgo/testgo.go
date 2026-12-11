// Package testgo — помощник тестов, которые запускают настоящий go во временных проектах.
// Импортируется только из файлов *_test.go.
package testgo

import (
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
)

const trimPath = "-trimpath"

// Main запускает тесты пакета так, что дочерний go получает -trimpath; вызывается из TestMain:
//
//	func TestMain(m *testing.M) { os.Exit(testgo.Main(m)) }
//
// Без флага путь к t.TempDir() входит в ключ кэша сборки: одинаковый проект собирается
// заново в каждом прогоне, а записи остаются в GOCACHE навсегда. Тесту, которому нужны
// абсолютные пути в стеке или свой GOFLAGS, достаточно t.Setenv("GOFLAGS", ...).
func Main(m interface{ Run() int }) int {
	flags := goflags()
	if !slices.Contains(strings.Fields(flags), trimPath) {
		if err := os.Setenv("GOFLAGS", strings.TrimSpace(flags+" "+trimPath)); err != nil {
			fmt.Fprintf(os.Stderr, "set GOFLAGS for tests: %v\n", err)
			return 1
		}
	}
	return m.Run()
}

// goflags — действующие флаги: из окружения, иначе из файла go env -w, который
// переменная окружения иначе перекрыла бы.
func goflags() string {
	if v := os.Getenv("GOFLAGS"); v != "" {
		return v
	}
	out, err := exec.Command("go", "env", "GOFLAGS").Output()
	if err != nil {
		return "" // go нет в PATH: тесты сами решают, пропускать ли себя
	}
	return strings.TrimSpace(string(out))
}
