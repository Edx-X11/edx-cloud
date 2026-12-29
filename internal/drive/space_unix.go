//go:build linux || darwin || freebsd

package drive

import (
	"os/exec"
	"syscall"
)

func noWindow(*exec.Cmd) {}

// space is the room left on a disk, and its size.
func space(p string) (free, all uint64) {
	var s syscall.Statfs_t
	if syscall.Statfs(p, &s) != nil {
		return 0, 0
	}
	return uint64(max(0, int64(s.Bavail))) * uint64(s.Bsize), uint64(s.Blocks) * uint64(s.Bsize)
}

// hide does nothing: the dot in front of the name is enough.
func hide(string) {}
