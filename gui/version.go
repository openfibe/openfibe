package main

import (
	"fmt"
	"io"
	"runtime"
)

// version вписывает сборка выпуска: -ldflags "-X main.version=v1.2.3"
// (scripts/build-app.sh). Сведения сборки Go её не знают: у модуля gui в
// подкаталоге свои теги, а корень подключён через replace.
var version string

// appVersion печатает строку версии, если запрошен ровно --version, и говорит,
// обработан ли запуск. Окно при этом не создаётся: выпуск проверяет архив на
// машине его платформы без экрана.
func appVersion(args []string, v string, stdout io.Writer) bool {
	if len(args) != 1 || args[0] != "--version" {
		return false
	}
	if v == "" {
		v = "(devel)"
	}
	fmt.Fprintf(stdout, "fibe-app %s %s/%s %s\n", v, runtime.GOOS, runtime.GOARCH, runtime.Version())
	return true
}
