package app

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"time"

	"github.com/openfibe/openfibe/internal/core/proc"
)

// gitFix — как поставить git.
const gitFix = "on macOS run xcode-select --install, on Debian and Ubuntu sudo apt install git, on Fedora sudo dnf install git"

// InstallGit просит macOS поставить инструменты разработчика с git: открывается
// системное окно, дальше решает пользователь.
func InstallGit(ctx context.Context) error {
	if runtime.GOOS != "darwin" {
		return errors.New("install git: " + gitFix)
	}
	res, err := proc.Run(ctx, "/", nil, nil, time.Second, "/usr/bin/xcode-select", "--install")
	if err != nil {
		return fmt.Errorf("install git: %w (%s)", err, strings.TrimSpace(string(res.Stderr)))
	}
	return nil
}
