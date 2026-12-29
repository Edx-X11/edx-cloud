package drive

import (
	"errors"
	"fmt"
	"strings"
	"syscall"
	"unsafe"
)

var addConnection = syscall.NewLazyDLL("mpr.dll").NewProc("WNetAddConnection2W")

// connectShare signs in to a share the way Explorer does. The password goes to Windows itself, not on a command line.
func connectShare(path, user, password string) error {
	f := strings.SplitN(strings.TrimPrefix(path, `\\`), `\`, 3)
	if len(f) < 2 {
		return errors.New("that isn't a shared folder")
	}
	remote, err := syscall.UTF16PtrFromString(`\\` + f[0] + `\` + f[1])
	if err != nil {
		return err
	}
	var u, p *uint16
	if user != "" {
		if u, err = syscall.UTF16PtrFromString(user); err != nil {
			return err
		}
		if p, err = syscall.UTF16PtrFromString(password); err != nil {
			return err
		}
	}
	r := struct {
		scope, kind, display, usage      uint32
		local, remote, comment, provider *uint16
	}{kind: 1, remote: remote}
	code, _, _ := addConnection.Call(uintptr(unsafe.Pointer(&r)), uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(u)), 4) // 4: don't remember
	switch code {
	case 0, 85, 1219: // connected already, perhaps by Explorer as somebody else: use it
		return nil
	case 5, 86, 1326:
		return errors.New("it didn't accept that name and password")
	case 53, 67, 1203, 1231:
		return errors.New("there's no such computer or shared folder")
	}
	return fmt.Errorf("Windows couldn't connect: %w", syscall.Errno(code))
}
