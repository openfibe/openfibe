package persistent

import (
	"bytes"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

func peerPID(fd int) int {
	pid, e := unix.GetsockoptInt(fd, unix.SOL_LOCAL, unix.LOCAL_PEERPID)
	if e != nil {
		return 0
	}
	return pid
}

// Перед argv ядро возвращает путь программы. Не используем argv[0] или
// имя процесса, которое запускающая сторона может выбрать сама.
func processFile(pid int) (string, int) {
	info, e := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if e != nil || int(info.Eproc.Ucred.Uid) != os.Geteuid() {
		return "", 0
	}
	data, e := unix.SysctlRaw("kern.procargs2", pid)
	if e != nil || len(data) < 5 {
		return "", 0
	}
	name, _, ok := bytes.Cut(data[4:], []byte{0})
	if !ok || !filepath.IsAbs(string(name)) {
		return "", 0
	}
	return string(name), int(info.Eproc.Ppid)
}

func processFiles(pid int) (string, string) {
	child, ppid := processFile(pid)
	if ppid <= 1 {
		return "", ""
	}
	parent, _ := processFile(ppid)
	return child, parent
}
