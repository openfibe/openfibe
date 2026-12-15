package main

import (
	"fmt"
	"io"
	"runtime"
	"runtime/debug"
)

// cmdVersion печатает версию, платформу и версию Go. Версия — из сведений сборки:
// одинаково работает у go install, сборки из клона и архива выпуска.
func cmdVersion(args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 {
		fmt.Fprintf(stderr, "fibe version: unexpected argument %q\n", args[0])
		return 2
	}
	fmt.Fprintf(stdout, "fibe %s %s/%s %s\n", buildVersion(), runtime.GOOS, runtime.GOARCH, runtime.Version())
	return 0
}

// buildVersion — версия программы из сведений сборки; общая с fibe version
// и именем клиента запросов OpenCode (opencode-go, design §3).
func buildVersion() string {
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" {
		return info.Main.Version
	}
	return "(devel)"
}
