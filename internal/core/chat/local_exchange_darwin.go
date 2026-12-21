package chat

import "golang.org/x/sys/unix"

func exchangeLocal(left, right string) error { return unix.RenamexNp(left, right, unix.RENAME_SWAP) }

func localMount(path string) (uint64, error) {
	var st unix.Stat_t
	err := unix.Lstat(path, &st)
	return uint64(st.Dev), err
}

func probeSwap(fd int) error { return unix.RenameatxNp(fd, "old", fd, "new", unix.RENAME_SWAP) }

func stickyOverride(_, _ uint32) error {
	if unix.Geteuid() == 0 {
		return nil
	}
	return unix.EPERM
}

func stickyOwner(user uint32) error { return nil }
