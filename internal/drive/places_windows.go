package drive

import (
	"syscall"
	"unsafe"
)

var driveType = syscall.NewLazyDLL("kernel32.dll").NewProc("GetDriveTypeW")

// mounted lists the disks and network shares that are plugged in or connected.
func mounted() []Mounted {
	out := []Mounted{}
	for c := 'A'; c <= 'Z'; c++ {
		d := string(c) + `:\`
		p, _ := syscall.UTF16PtrFromString(d)
		switch t, _, _ := driveType.Call(uintptr(unsafe.Pointer(p))); t {
		case 2, 3, 4: // removable, fixed, network
			out = append(out, Mounted{d, d, t == 4})
		}
	}
	return out
}
