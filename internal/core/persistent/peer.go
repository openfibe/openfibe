package persistent

import (
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

// Запоминаем пути установки при старте приложения. Пути из запроса
// или рабочего каталога проекта не участвуют в проверке.
func installedCodex(home, codexHome string) []string {
	paths := []string{filepath.Join(codexHome, "packages", "app-server-daemon", "current", "bin", "codex")}
	if bin, err := exec.LookPath("codex"); err == nil && filepath.IsAbs(bin) {
		paths = append(paths, bin)
	}
	if runtime.GOOS == "darwin" {
		for _, apps := range []string{"/Applications", filepath.Join(home, "Applications")} {
			paths = append(paths, filepath.Join(apps, "ChatGPT.app/Contents/Resources/codex-cli/CodexCLI.app/Contents/MacOS/codex"), filepath.Join(apps, "Codex.app/Contents/Resources/codex"))
		}
	}
	var clients []string
	for _, path := range paths {
		if f, e := os.Stat(path); e == nil && f.Mode().IsRegular() && f.Mode().Perm()&0111 != 0 {
			clients = append(clients, path)
		}
	}
	return clients
}

// Для автодоступа нужен именно наш stdio-помощник, запущенный самим Codex.
// Владелец локальной учётной записи и его установленные программы доверенные.
func (s *Service) trustedPeer(c net.Conn) bool {
	if len(s.clients) == 0 {
		return false
	}
	u, ok := c.(*net.UnixConn)
	if !ok {
		return false
	}
	raw, err := u.SyscallConn()
	if err != nil {
		return false
	}
	var pid int
	if err = raw.Control(func(fd uintptr) { pid = peerPID(int(fd)) }); err != nil || pid <= 1 {
		return false
	}
	child, parent := processFiles(pid)
	if !sameProgram(child, s.exe) {
		return false
	}
	for _, bin := range s.clients {
		if sameProgram(parent, bin) {
			return true
		}
	}
	return false
}

// Обновление Codex может переключить ссылку current или заменить бинарник.
// Сверяем заново только известные пути установки, не ищем программу в PATH клиента.
func sameProgram(actual, installed string) bool {
	if !filepath.IsAbs(actual) || !filepath.IsAbs(installed) {
		return false
	}
	proc, err := os.Stat(actual)
	if err != nil || !proc.Mode().IsRegular() || proc.Mode().Perm()&0111 == 0 {
		return false
	}
	bin, err := os.Stat(installed)
	return err == nil && os.SameFile(proc, bin)
}
