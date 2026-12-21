package chat

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

func exchangeLocal(left, right string) error {
	return unix.Renameat2(unix.AT_FDCWD, left, unix.AT_FDCWD, right, unix.RENAME_EXCHANGE)
}

func localMount(path string) (uint64, error) {
	var st unix.Statx_t
	err := unix.Statx(unix.AT_FDCWD, path, unix.AT_SYMLINK_NOFOLLOW, unix.STATX_MNT_ID, &st)
	if err == nil && st.Mask&unix.STATX_MNT_ID != 0 {
		return st.Mnt_id, nil
	}
	return fdMount(path)
}

// Ядра до 5.8 отдают mnt_id в fdinfo. Номер устройства не различает bind-mount.
func fdMount(path string) (id uint64, err error) {
	fd, e := unix.Open(path, unix.O_PATH|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if e != nil {
		return 0, e
	}
	defer func() { err = errors.Join(err, unix.Close(fd)) }()
	data, e := os.ReadFile(fmt.Sprintf("/proc/self/fdinfo/%d", fd))
	if e != nil {
		return 0, e
	}
	for _, line := range strings.Split(string(data), "\n") {
		if value, ok := strings.CutPrefix(line, "mnt_id:"); ok {
			return strconv.ParseUint(strings.TrimSpace(value), 10, 64)
		}
	}
	return 0, unix.ENOTSUP
}

func probeSwap(fd int) error { return unix.Renameat2(fd, "old", fd, "new", unix.RENAME_EXCHANGE) }

// В Linux даже у UID 0 эффективное право обходить sticky-бит может быть снято.
func stickyOverride(uid, gid uint32) error {
	hdr := unix.CapUserHeader{Version: unix.LINUX_CAPABILITY_VERSION_3}
	var caps [2]unix.CapUserData
	if err := unix.Capget(&hdr, &caps[0]); err != nil {
		return fmt.Errorf("read effective capabilities: %w", err)
	}
	if caps[0].Effective&(1<<unix.CAP_FOWNER) == 0 {
		return unix.EPERM
	}
	if err := mappedOwner("uid", uid); err != nil {
		return err
	}
	return mappedOwner("gid", gid)
}

// Для обхода sticky-бита ядру нужны оба идентификатора inode в текущем
// пространстве имён. В неполной карте overflow нельзя отличить от подстановки.
func mappedOwner(kind string, id uint32) error {
	data, err := os.ReadFile("/proc/self/" + kind + "_map")
	if err != nil {
		return fmt.Errorf("read %s mapping: %w", kind, err)
	}
	inside, full := mappedID(string(data), id)
	if !inside {
		return unix.EPERM
	}
	if full {
		return nil
	}
	raw, err := os.ReadFile("/proc/sys/kernel/overflow" + kind)
	if err != nil {
		return fmt.Errorf("read overflow %s: %w", kind, err)
	}
	overflow, err := strconv.ParseUint(strings.TrimSpace(string(raw)), 10, 32)
	if err != nil {
		return fmt.Errorf("parse overflow %s: %w", kind, err)
	}
	if uint64(id) == overflow {
		return unix.EPERM
	}
	return nil
}

func mappedID(mapping string, id uint32) (inside, full bool) {
	var total uint64
	for _, line := range strings.Split(strings.TrimSpace(mapping), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 3 {
			return false, false
		}
		start, e := strconv.ParseUint(fields[0], 10, 32)
		count, err := strconv.ParseUint(fields[2], 10, 32)
		if e != nil || err != nil {
			return false, false
		}
		total += count
		if uint64(id) >= start && uint64(id) < start+count {
			inside = true
		}
	}
	return inside, total == 1<<32-1
}

func stickyOwner(user uint32) error { return mappedOwner("uid", user) }
