//go:build linux || darwin || freebsd

package drive

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

var netKinds = []string{"cifs", "smb3", "smbfs", "nfs", "nfs4", "fuse.sshfs", "fuse.rclone", "davfs", "webdav", "afpfs", "fuse.davfs2", "9p", "ncpfs"}

// mounted lists the disks and network shares that are plugged in or connected.
func mounted() []Mounted {
	out := []Mounted{}
	add := func(dir, kind string) {
		network := slices.Contains(netKinds, kind)
		removable := strings.HasPrefix(dir, "/media/") || strings.HasPrefix(dir, "/run/media/") || strings.HasPrefix(dir, "/mnt/") || strings.HasPrefix(dir, "/Volumes/")
		if network || removable {
			out = append(out, Mounted{filepath.Base(dir), dir, network})
		}
	}
	if runtime.GOOS == "ios" {
		return out
	}
	if runtime.GOOS == "android" {
		l, _ := os.ReadDir("/storage")
		for _, e := range l {
			if e.Name() != "emulated" && e.Name() != "self" {
				out = append(out, Mounted{"SD card " + e.Name(), "/storage/" + e.Name(), false})
			}
		}
		if len(l) == 0 { // it may not be listed, but is always there
			return out
		}
		return append(out, Mounted{"Phone storage", "/storage/emulated/0", false})
	}
	if b, err := os.ReadFile("/proc/self/mounts"); err == nil {
		for _, l := range strings.Split(string(b), "\n") {
			if f := strings.Fields(l); len(f) > 2 {
				add(strings.NewReplacer(`\040`, " ", `\011`, "\t", `\134`, `\`).Replace(f[1]), f[2])
			}
		}
		return out
	}
	// "//me@nas/photos on /Volumes/photos (smbfs, nodev, ...)", the same on macOS and FreeBSD
	b, _ := exec.Command("/sbin/mount").Output()
	for _, l := range strings.Split(string(b), "\n") {
		_, rest, ok := strings.Cut(l, " on ")
		if i := strings.LastIndex(rest, " ("); ok && i > 0 {
			kind, _, _ := strings.Cut(strings.TrimSuffix(rest[i+2:], ")"), ",")
			add(rest[:i], kind)
		}
	}
	return out
}
