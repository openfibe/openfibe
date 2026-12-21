//go:build darwin || linux

package chat

import "golang.org/x/sys/unix"

func localWritable(dir, file string) error {
	if err := unix.Access(dir, unix.W_OK|unix.X_OK); err != nil {
		return err
	}
	var parent, target unix.Stat_t
	if err := unix.Lstat(dir, &parent); err != nil {
		return err
	}
	if parent.Mode&unix.S_ISVTX == 0 {
		return nil
	}
	if err := unix.Lstat(file, &target); err != nil {
		return err
	}
	user := uint32(unix.Geteuid())
	if user == parent.Uid || user == target.Uid {
		if e := stickyOwner(user); e != nil {
			return e
		}
	}
	return stickyAccess(user, parent.Uid, target.Uid, func() error { return stickyOverride(target.Uid, target.Gid) })
}

func stickyAccess(user, dir, file uint32, override func() error) error {
	if user == dir || user == file {
		return nil
	}
	return override()
}
