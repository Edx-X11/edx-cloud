package drive

import (
	"os"
	"os/exec"
	"syscall"
	"unsafe"
)

var freeSpace = syscall.NewLazyDLL("kernel32.dll").NewProc("GetDiskFreeSpaceExW")

// StartAgain starts the new version, now that this one has let go of its ports.
func StartAgain() error {
	if programErr != nil {
		return programErr
	}
	c := exec.Command(program, again(os.Args)[1:]...)
	c.Stdout, c.Stderr = os.Stdout, os.Stderr
	return c.Start()
}

// noWindow keeps a console from flashing up.
func noWindow(c *exec.Cmd) { c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true} }

// space is the room left on a disk, and its size.
func space(p string) (free, all uint64) {
	n, err := syscall.UTF16PtrFromString(p)
	if err != nil {
		return 0, 0
	}
	var total uint64
	if r, _, _ := freeSpace.Call(uintptr(unsafe.Pointer(n)), uintptr(unsafe.Pointer(&free)), uintptr(unsafe.Pointer(&all)), uintptr(unsafe.Pointer(&total))); r == 0 {
		return 0, 0
	}
	return free, all
}

// hide marks a folder hidden, since Windows doesn't go by the dot.
func hide(p string) {
	if n, err := syscall.UTF16PtrFromString(p); err == nil {
		if a, err := syscall.GetFileAttributes(n); err == nil && a&syscall.FILE_ATTRIBUTE_HIDDEN == 0 {
			syscall.SetFileAttributes(n, a|syscall.FILE_ATTRIBUTE_HIDDEN)
		}
	}
}
