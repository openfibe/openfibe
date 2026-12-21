package persistent

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

func peerPID(fd int) int {
	u, e := unix.GetsockoptUcred(fd, unix.SOL_SOCKET, unix.SO_PEERCRED)
	if e != nil || int(u.Uid) != os.Geteuid() {
		return 0
	}
	return int(u.Pid)
}
func processFiles(pid int) (string, string) {
	root := fmt.Sprintf("/proc/%d", pid)
	status, e := os.ReadFile(root + "/status")
	if e != nil {
		return "", ""
	}
	for _, line := range strings.Split(string(status), "\n") {
		if raw, ok := strings.CutPrefix(line, "PPid:"); ok {
			ppid, e := strconv.Atoi(strings.TrimSpace(raw))
			if e != nil || ppid <= 1 {
				return "", ""
			}
			return root + "/exe", fmt.Sprintf("/proc/%d/exe", ppid)
		}
	}
	return "", ""
}
