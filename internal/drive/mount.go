package drive

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

// Everything in EDX Drive can also be an ordinary drive on the computer it runs on: a letter in Explorer, or a disk in
// Finder. It's WebDAV, on the address only this computer can reach. Systems balk at sending a password over a plain
// address, so the way in is a long secret in the path instead.

const mountName = "EDX-Drive"

func (a *App) mountPath() string { return "/mnt/" + a.cfg.MountKey + "/" + mountName }

func (a *App) mountHandler(w http.ResponseWriter, r *http.Request) {
	key, rest, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/mnt/"), "/")
	a.mu.RLock()
	want, on := a.cfg.MountKey, a.cfg.Mount
	a.mu.RUnlock()
	if !on || want == "" || !same(key, want) || rest != mountName && !strings.HasPrefix(rest, mountName+"/") {
		http.NotFound(w, r)
		return
	}
	u := owner
	a.davServe(w, r, &u, "/mnt/"+key+"/"+mountName)
}

func said(c *exec.Cmd) error {
	b, err := c.CombinedOutput()
	if err == nil {
		return nil
	}
	if s := strings.Join(strings.Fields(string(b)), " "); s != "" {
		return errors.New(s)
	}
	return err
}

// mount connects the drive for as long as the context lasts.
func (a *App) mount(ctx context.Context) error {
	a.mu.Lock()
	if a.cfg.MountKey == "" {
		a.cfg.MountKey = token(20)
		a.cfg.save(a.dir)
	}
	address := fmt.Sprintf("http://127.0.0.1:%d%s", a.web, a.mountPath())
	letter := a.cfg.MountLetter
	a.mu.Unlock()
	at := ""
	var undo func()
	switch runtime.GOOS {
	case "windows":
		at = letter
		if at == "" {
			for c := 'Z'; c >= 'F'; c-- {
				if _, err := os.Stat(string(c) + `:\`); err != nil {
					at = string(c) + ":"
					break
				}
			}
		}
		quietly("net", "use", at, "/delete", "/y").Run() // one left from last time
		if err := said(quietly("net", "use", at, address, "/persistent:no")); err != nil {
			return fmt.Errorf("Windows couldn't connect %s: %w. If it mentions the network name or WebClient, turn on the WebClient service", at, err)
		}
		share := strings.ReplaceAll(fmt.Sprintf(`\\127.0.0.1@%d%s`, a.web, strings.ReplaceAll(a.mountPath(), "/", `\`)), `\`, "#")
		quietly("reg", "add", `HKCU\Software\Microsoft\Windows\CurrentVersion\Explorer\MountPoints2\`+share, "/v", "_LabelFromReg", "/d", "EDX Drive", "/f").Run()
		undo = func() { quietly("net", "use", at, "/delete", "/y").Run() }
		at += `\`
	case "darwin":
		at = filepath.Join(a.dir, "mounted", "EDX Drive")
		exec.Command("/sbin/umount", "-f", at).Run()
		if err := os.MkdirAll(at, 0o700); err != nil {
			return err
		}
		if err := said(exec.CommandContext(ctx, "/sbin/mount_webdav", "-S", "-v", "EDX Drive", address+"/", at)); err != nil {
			return fmt.Errorf("macOS couldn't connect it: %w", err)
		}
		undo = func() { exec.Command("/sbin/umount", "-f", at).Run() }
	case "linux":
		if _, err := exec.LookPath("gio"); err != nil {
			return errors.New("this needs a desktop with GVfs, such as GNOME, Cinnamon or Xfce")
		}
		dav := strings.Replace(address, "http://", "dav://", 1) + "/"
		if err := said(exec.CommandContext(ctx, "gio", "mount", dav)); err != nil && !strings.Contains(err.Error(), "already mounted") {
			return fmt.Errorf("your desktop couldn't connect it: %w", err)
		}
		at = dav
		undo = func() { exec.Command("gio", "mount", "-u", dav).Run() }
	default:
		return errors.New("this system has no way to do that")
	}
	a.mu.Lock()
	a.mounted = at
	a.mu.Unlock()
	a.tell("state")
	<-ctx.Done()
	undo()
	a.mu.Lock()
	a.mounted = ""
	a.mu.Unlock()
	return nil
}

func (a *App) reveal() error {
	a.mu.RLock()
	at := a.mounted
	a.mu.RUnlock()
	if at == "" {
		return errors.New("it isn't connected just now")
	}
	switch runtime.GOOS {
	case "windows":
		return exec.Command("explorer", at).Start()
	case "darwin":
		return exec.Command("open", at).Start()
	}
	return exec.Command("gio", "open", at).Start()
}

// ------------------------------------------------------------------------------- shares on a NAS or Windows

// SMB is how to connect to a shared folder on a NAS or another Windows computer.
type SMB struct {
	User     string `json:"user,omitempty"`
	Password string `json:"password,omitempty"`
}

var (
	hostName  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,250}$`)
	shareName = regexp.MustCompile(`^[^\\/:*?"<>|\x00-\x1f]{1,80}(/[^\\/:*?"<>|\x00-\x1f]{1,120})*$`)
)

// shareOf reads \\nas\photos, //nas/photos, smb://nas/photos or nas/photos.
func shareOf(s string) (host, share string, err error) {
	s = strings.ReplaceAll(strings.TrimSpace(s), `\`, "/")
	s = strings.Trim(strings.TrimPrefix(s, "smb:"), "/")
	host, share, _ = strings.Cut(s, "/")
	if !hostName.MatchString(host) || !shareName.MatchString(share) || strings.Contains("/"+share+"/", "/../") {
		return "", "", errors.New(`give the computer and the shared folder, like \\nas\photos`)
	}
	return host, share, nil
}

func (a *App) shareRoutesSMB(in func(string, bool, handler)) {
	in("POST /api/smb", true, func(w http.ResponseWriter, r *http.Request, u *User) error {
		var q struct{ Share, User, Password, Name string }
		if !read(w, r, &q) {
			return nil
		}
		host, share, err := shareOf(q.Share)
		if err != nil {
			return err
		}
		path, keep := "", false
		switch runtime.GOOS {
		case "windows":
			path, keep = `\\`+host+`\`+strings.ReplaceAll(share, "/", `\`), true
			if err := connectShare(path, q.User, q.Password); err != nil {
				return err
			}
		case "darwin": // Finder asks for the password itself, and can keep it in the keychain
			if u.Name != "" {
				return errors.New("do this at the Mac itself: macOS asks for the password there")
			}
			x := url.URL{Scheme: "smb", Host: host, Path: "/" + share}
			if q.User != "" {
				x.User = url.User(q.User)
			}
			had := map[string]bool{}
			for _, m := range mounted() {
				had[m.Path] = true
			}
			if err := exec.Command("open", x.String()).Run(); err != nil {
				return errors.New("Finder couldn't open that")
			}
			top, deeper, _ := strings.Cut(share, "/")
			for end := time.Now().Add(100 * time.Second); path == "" && time.Now().Before(end) && r.Context().Err() == nil; time.Sleep(time.Second) {
				for _, m := range mounted() {
					if m.Network && (!had[m.Path] || strings.EqualFold(m.Name, top)) {
						path = filepath.Join(m.Path, filepath.FromSlash(deeper))
					}
				}
			}
			if path == "" {
				return errors.New("Finder didn't connect it. Once it does, it's listed when you add a location")
			}
		default:
			return errors.New("connect it in your file manager first: then it's listed when you add a location")
		}
		if i, err := os.Stat(path); err != nil || !i.IsDir() {
			return errors.New("that shared folder can't be opened: check its name, and what you're allowed to see")
		}
		if q.Name = strings.TrimSpace(q.Name); q.Name == "" || len(q.Name) > 80 {
			q.Name = share[strings.LastIndexByte(share, '/')+1:] + " on " + host
		}
		id := ""
		err = a.edit(func(c *Config) error {
			l := c.addLocation(Location{Name: q.Name, Kind: "folder", Path: path, Icon: "share"})
			id = l.ID
			if keep && q.User != "" {
				c.SMB[id] = SMB{q.User, q.Password}
			}
			a.open(*l)
			return nil
		})
		if err != nil {
			return err
		}
		a.note(r, u, "connected the shared folder "+share+" on "+host)
		answer(w, id)
		return nil
	})
	in("GET /api/nas", true, func(w http.ResponseWriter, r *http.Request, u *User) error {
		ctx, stop := context.WithTimeout(r.Context(), 3500*time.Millisecond)
		defer stop()
		answer(w, findNAS(ctx))
		return nil
	})
	in("POST /api/mount/open", true, func(w http.ResponseWriter, r *http.Request, u *User) error {
		if u.Name != "" {
			return errors.New("that opens on the computer EDX Drive runs on")
		}
		if err := a.reveal(); err != nil {
			return err
		}
		answer(w, true)
		return nil
	})
}

// reconnect signs in to a shared folder again, before its location is opened.
func (a *App) reconnect(l *Location) {
	a.mu.RLock()
	s, ok := a.cfg.SMB[l.ID]
	a.mu.RUnlock()
	if ok {
		connectShare(l.Path, s.User, s.Password)
	}
}
