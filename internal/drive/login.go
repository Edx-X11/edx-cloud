package drive

import (
	"encoding/xml"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// Starting when the person signs in to their computer. It's off until they ask, and undone the same way.

const winRun = `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`

func loginFile() string {
	h, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	switch runtime.GOOS {
	case "darwin":
		return filepath.Join(h, "Library", "LaunchAgents", "xyz.etworks.edxdrive.plist")
	case "linux", "freebsd":
		d, err := os.UserConfigDir()
		if err != nil {
			return ""
		}
		return filepath.Join(d, "autostart", "edx-drive.desktop")
	}
	return ""
}

func (a *App) atLogin() bool {
	if a.opt.Mobile {
		return false
	}
	if runtime.GOOS == "windows" {
		return quietly("reg", "query", winRun, "/v", "EDX Drive").Run() == nil
	}
	_, err := os.Stat(loginFile())
	return err == nil
}

func (a *App) setAtLogin(on bool) error {
	if a.opt.Mobile {
		return errors.New("phones decide that themselves")
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if p, err := filepath.EvalSymlinks(exe); err == nil {
		exe = p
	}
	args := []string{"serve", "--data", a.dir}
	if runtime.GOOS == "windows" {
		if !on {
			return quietly("reg", "delete", winRun, "/v", "EDX Drive", "/f").Run()
		}
		// the one without a window, if it's beside this one
		if g := filepath.Join(filepath.Dir(exe), "EDX Drive.exe"); !strings.EqualFold(g, exe) {
			if _, err := os.Stat(g); err == nil {
				exe = g
			}
		}
		return quietly("reg", "add", winRun, "/v", "EDX Drive", "/t", "REG_SZ", "/d", `"`+exe+`" serve --data "`+a.dir+`"`, "/f").Run()
	}
	f := loginFile()
	if f == "" {
		return errors.New("this system has no way to do that")
	}
	if !on {
		return os.Remove(f)
	}
	if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
		return err
	}
	var b strings.Builder
	if runtime.GOOS == "darwin" {
		b.WriteString(xml.Header + `<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">` + "\n<plist version=\"1.0\"><dict><key>Label</key><string>xyz.etworks.edxdrive</string><key>RunAtLoad</key><true/><key>ProgramArguments</key><array>")
		for _, s := range append([]string{exe}, args...) {
			b.WriteString("<string>")
			xml.EscapeText(&b, []byte(s))
			b.WriteString("</string>")
		}
		b.WriteString("</array></dict></plist>\n")
	} else {
		quote := func(s string) string {
			return `"` + strings.NewReplacer(`\`, `\\\\`, `"`, `\\"`, "`", "\\\\`", "$", `\\$`, "%", "%%").Replace(s) + `"`
		}
		b.WriteString("[Desktop Entry]\nType=Application\nName=EDX Drive\nExec=" + quote(exe))
		for _, s := range args {
			b.WriteString(" " + quote(s))
		}
		b.WriteString("\nTerminal=false\n")
	}
	return os.WriteFile(f, []byte(b.String()), 0o644)
}

func quietly(name string, args ...string) *exec.Cmd {
	c := exec.Command(name, args...)
	noWindow(c)
	return c
}
