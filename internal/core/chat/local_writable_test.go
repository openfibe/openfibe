//go:build linux || darwin

package chat

import (
	"os"
	"testing"
)

func TestLocalStickyAccess(t *testing.T) {

	deny := func() error { return os.ErrPermission }
	allow := func() error { return nil }
	if stickyAccess(1, 2, 3, deny) == nil || stickyAccess(1, 1, 3, deny) != nil || stickyAccess(1, 2, 1, deny) != nil || stickyAccess(0, 2, 3, deny) == nil || stickyAccess(1, 2, 3, allow) != nil {
		t.Fatal("incorrect sticky directory admission")
	}
}
