package drive

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// Where new versions come from. Tests change these when they build the program.
var (
	updateAPI  = "https://api.github.com/repos/Edx-X11/edx-cloud/releases/latest"
	updateFrom = "https://github.com/Edx-X11/edx-cloud/releases/download/"
	updateMode = "" // what to do for somebody who hasn't chosen
	// AndroidKey says a release was signed with a key that stays the same, which phones insist on for updates.
	AndroidKey = ""
)

// Update is what's known about newer versions.
type Update struct {
	Latest  string    `json:"latest,omitempty"` // only if it's newer than this one
	Page    string    `json:"page,omitempty"`
	How     string    `json:"how"` // "self", "android", "altstore", or "page" when it has to be fetched by hand
	Busy    bool      `json:"busy,omitempty"`
	Ready   bool      `json:"ready,omitempty"` // fetched and checked
	Problem string    `json:"problem,omitempty"`
	Checked time.Time `json:"checked,omitzero"`

	url, sum, name string
}

func newer(a, b string) bool {
	parse := func(s string) (n [3]int, ok bool) {
		f := strings.Split(strings.TrimPrefix(s, "v"), ".")
		if len(f) != 3 {
			return n, false
		}
		for i := range f {
			v, err := strconv.Atoi(f[i])
			if err != nil || v < 0 {
				return n, false
			}
			n[i] = v
		}
		return n, true
	}
	x, ok1 := parse(a)
	y, ok2 := parse(b)
	if !ok1 || !ok2 || y[0] == 0 { // a build from somebody's own computer stays as it is
		return false
	}
	for i := range x {
		if x[i] != y[i] {
			return x[i] > y[i]
		}
	}
	return false
}

// assetName is the end of the name of the download for this device.
func assetName(system, arch string, phone bool) string {
	if phone {
		return map[string]string{"android": "-android.apk", "ios": "-ios-unsigned.ipa"}[system]
	}
	switch system {
	case "windows":
		return map[string]string{"amd64": "-windows-x64.zip", "arm64": "-windows-arm64.zip"}[arch]
	case "darwin":
		return "-mac.dmg"
	case "linux", "freebsd":
		if a := map[string]string{"amd64": "x86_64", "arm64": "arm64", "arm": "armv7"}[arch]; a != "" {
			return "-" + system + "-" + a + ".tar.gz"
		}
	}
	return ""
}

// how says what this copy can do for itself.
func (a *App) how() string {
	if a.opt.Mobile {
		if runtime.GOOS == "ios" {
			return "altstore"
		}
		if AndroidKey != "" {
			return "android"
		}
		return "page"
	}
	exe, err := a.exe()
	if err != nil || assetName(runtime.GOOS, runtime.GOARCH, false) == "" {
		return "page"
	}
	dir := filepath.Dir(exe)
	if runtime.GOOS == "darwin" {
		app, ok := bundle(exe)
		if !ok {
			return "page"
		}
		dir = filepath.Dir(app)
	}
	f, err := os.CreateTemp(dir, ".edx-*") // installed by a package manager, it's that which updates it
	if err != nil {
		return "page"
	}
	f.Close()
	os.Remove(f.Name())
	return "self"
}

// program is where this one was started from, asked before an update renames anything.
var program, programErr = func() (string, error) {
	e, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(e)
}()

func (a *App) exe() (string, error) { return program, programErr }

// bundle finds the Mac app a program is in.
func bundle(exe string) (string, bool) {
	d := filepath.Dir(exe)
	if filepath.Base(d) != "MacOS" || filepath.Base(filepath.Dir(d)) != "Contents" {
		return "", false
	}
	app := filepath.Dir(filepath.Dir(d))
	return app, strings.HasSuffix(app, ".app")
}

func get(ctx context.Context, url string, most int64) ([]byte, error) {
	r, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, err
	}
	r.Header.Set("User-Agent", "EDX-Drive")
	res, err := http.DefaultClient.Do(r)
	if err != nil {
		return nil, errors.New("GitHub can't be reached")
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, errors.New("GitHub said " + res.Status)
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, most+1))
	if err == nil && int64(len(b)) > most {
		err = errors.New("that download is far too big")
	}
	return b, err
}

// look asks GitHub for the newest version.
func (a *App) look(ctx context.Context) error {
	u := Update{How: a.how(), Checked: time.Now().UTC()}
	err := func() error {
		b, err := get(ctx, updateAPI, 4<<20)
		if err != nil {
			return err
		}
		var r struct {
			Tag    string `json:"tag_name"`
			Page   string `json:"html_url"`
			Assets []struct {
				Name string `json:"name"`
				URL  string `json:"browser_download_url"`
			} `json:"assets"`
		}
		if err := json.Unmarshal(b, &r); err != nil {
			return errors.New("GitHub's answer can't be read")
		}
		if !newer(r.Tag, Version) {
			return nil
		}
		u.Latest, u.Page = strings.TrimPrefix(r.Tag, "v"), r.Page
		want := "EDX-Drive-" + u.Latest + assetName(runtime.GOOS, runtime.GOARCH, a.opt.Mobile)
		sums := ""
		for _, x := range r.Assets {
			if !strings.HasPrefix(x.URL, updateFrom) {
				continue
			}
			if x.Name == want {
				u.url, u.name = x.URL, x.Name
			}
			if x.Name == "SHA256SUMS" {
				sums = x.URL
			}
		}
		if u.url == "" || sums == "" {
			u.How = "page"
			return nil
		}
		if b, err = get(ctx, sums, 1<<20); err != nil {
			return err
		}
		for _, l := range strings.Split(string(b), "\n") {
			if f := strings.Fields(l); len(f) == 2 && strings.TrimPrefix(f[1], "*") == u.name && len(f[0]) == 64 {
				u.sum = f[0]
			}
		}
		if u.sum == "" {
			u.How = "page"
		}
		return nil
	}()
	a.mu.Lock()
	if a.update.Busy || a.update.Ready && a.update.Latest == u.Latest {
		a.mu.Unlock()
		return nil
	}
	if err != nil {
		u.Problem = err.Error()
	}
	a.update = u
	a.mu.Unlock()
	a.tell("state")
	return err
}

// fetch downloads the new version, checks it, and gets it ready. Nothing in use is changed yet, except that programs
// that can replace themselves have been, and only need starting again.
func (a *App) fetch(ctx context.Context) error {
	a.mu.Lock()
	u := a.update
	if u.Busy || u.Ready || u.url == "" || u.How != "self" && u.How != "android" {
		a.mu.Unlock()
		return nil
	}
	a.update.Busy, a.update.Problem = true, ""
	a.mu.Unlock()
	a.tell("state")
	err := func() error {
		b, err := get(ctx, u.url, 300<<20)
		if err != nil {
			return err
		}
		if h := sha256.Sum256(b); !strings.EqualFold(hex.EncodeToString(h[:]), u.sum) {
			return errors.New("the download was damaged: nothing was changed")
		}
		if u.How == "android" {
			d := filepath.Join(a.dir, "update")
			if err := os.MkdirAll(d, 0o700); err != nil {
				return err
			}
			return writePrivate(filepath.Join(d, "app.apk"), b)
		}
		exe, err := a.exe()
		if err != nil {
			return err
		}
		return replace(ctx, exe, u.name, b, u.Latest)
	}()
	a.mu.Lock()
	a.update.Busy, a.update.Ready = false, err == nil
	if err != nil {
		a.update.Problem = err.Error()
	}
	a.mu.Unlock()
	if err == nil && u.How == "android" {
		fmt.Println("edx-update-ready") // the app is listening
	}
	a.tell("state")
	return err
}

// unpack takes the named files out of a .zip or .tar.gz.
func unpack(name string, b []byte, want map[string]bool) (map[string][]byte, error) {
	out := map[string][]byte{}
	const most = 200 << 20
	if strings.HasSuffix(name, ".zip") {
		z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
		if err != nil {
			return nil, err
		}
		for _, f := range z.File {
			n := f.Name[strings.LastIndexByte(f.Name, '/')+1:]
			if !want[n] {
				continue
			}
			r, err := f.Open()
			if err != nil {
				return nil, err
			}
			out[n], err = io.ReadAll(io.LimitReader(r, most))
			r.Close()
			if err != nil {
				return nil, err
			}
		}
		return out, nil
	}
	g, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	t := tar.NewReader(g)
	for {
		h, err := t.Next()
		if err == io.EOF {
			return out, nil
		}
		if err != nil {
			return nil, err
		}
		if n := h.Name[strings.LastIndexByte(h.Name, '/')+1:]; h.Typeflag == tar.TypeReg && want[n] {
			if out[n], err = io.ReadAll(io.LimitReader(t, most)); err != nil {
				return nil, err
			}
		}
	}
}

// runs checks that a new program starts on this computer and is the version it should be.
func runs(ctx context.Context, exe, version string) error {
	x, stop := context.WithTimeout(ctx, 20*time.Second)
	defer stop()
	c := exec.CommandContext(x, exe, "version")
	noWindow(c)
	b, err := c.Output()
	if err != nil || !strings.Contains(string(b), version) {
		return errors.New("the new version doesn't start on this computer: nothing was changed")
	}
	return nil
}

func replace(ctx context.Context, exe, name string, b []byte, version string) error {
	if strings.HasSuffix(name, ".dmg") {
		return replaceApp(ctx, exe, b, version)
	}
	dir := filepath.Dir(exe)
	want := map[string]bool{"edx-drive": true}
	if strings.HasSuffix(name, ".zip") {
		want = map[string]bool{"EDX Drive.exe": true, "edx-drive-cli.exe": true}
	}
	files, err := unpack(name, b, want)
	if err != nil {
		return errors.New("the download can't be unpacked: nothing was changed")
	}
	type swap struct{ now, fresh, old string }
	var l []swap
	defer func() {
		for _, s := range l {
			os.Remove(s.fresh)
		}
	}()
	add := func(now string, b []byte) error {
		// a program by its own name, so that it starts the usual way
		s := swap{now, filepath.Join(dir, ".new-"+filepath.Base(now)), now + ".old"}
		l = append(l, s)
		return os.WriteFile(s.fresh, b, 0o755)
	}
	if len(want) == 1 {
		if files["edx-drive"] == nil {
			return errors.New("the download isn't what was expected: nothing was changed")
		}
		if err := add(exe, files["edx-drive"]); err != nil {
			return err
		}
	} else {
		for n := range want {
			now := filepath.Join(dir, n)
			if strings.EqualFold(filepath.Base(exe), n) {
				now = exe
			} else if _, err := os.Stat(now); err != nil {
				continue
			}
			if files[n] == nil {
				return errors.New("the download isn't what was expected: nothing was changed")
			}
			if err := add(now, files[n]); err != nil {
				return err
			}
		}
		if len(l) == 0 {
			return errors.New("this program has been renamed, so it can't tell which one it is: update it by hand")
		}
	}
	// the one with a console can say its version
	try := l[0].fresh
	for _, s := range l {
		if strings.Contains(s.now, "cli") {
			try = s.fresh
		}
	}
	if err := runs(ctx, try, version); err != nil && !(runtime.GOOS == "windows" && !strings.Contains(try, "cli")) {
		return err
	}
	for i, s := range l { // Windows lets a running program be renamed, though not deleted
		os.Remove(s.old)
		err := os.Rename(s.now, s.old)
		if err == nil {
			if err = os.Rename(s.fresh, s.now); err != nil {
				os.Rename(s.old, s.now)
			}
		}
		if err != nil {
			for _, t := range l[:i] { // all or none
				os.Rename(t.now, t.fresh)
				os.Rename(t.old, t.now)
			}
			return errors.New("the new version couldn't be put in place: nothing was changed")
		}
	}
	return nil
}

// replaceApp swaps a Mac app for the one in a disk image.
func replaceApp(ctx context.Context, exe string, b []byte, version string) error {
	app, ok := bundle(exe)
	if !ok {
		return errors.New("this isn't running from the app: update it by hand")
	}
	tmp, err := os.MkdirTemp("", "edx-update-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	img, at := filepath.Join(tmp, "new.dmg"), filepath.Join(tmp, "image")
	if err := os.WriteFile(img, b, 0o600); err != nil {
		return err
	}
	if err := exec.CommandContext(ctx, "hdiutil", "attach", "-nobrowse", "-readonly", "-quiet", "-mountpoint", at, img).Run(); err != nil {
		return errors.New("the download can't be opened: nothing was changed")
	}
	defer exec.Command("hdiutil", "detach", "-force", "-quiet", at).Run()
	fresh := filepath.Join(filepath.Dir(app), ".new-"+filepath.Base(app))
	os.RemoveAll(fresh)
	defer os.RemoveAll(fresh)
	if err := exec.CommandContext(ctx, "ditto", filepath.Join(at, "EDX Drive.app"), fresh).Run(); err != nil {
		return errors.New("the new version couldn't be copied: nothing was changed")
	}
	if err := exec.CommandContext(ctx, "codesign", "--verify", "--deep", fresh).Run(); err != nil {
		return errors.New("the new version is damaged: nothing was changed")
	}
	if err := runs(ctx, filepath.Join(fresh, "Contents", "MacOS", "edx-drive"), version); err != nil {
		return err
	}
	old := filepath.Join(filepath.Dir(app), ".old-"+filepath.Base(app))
	os.RemoveAll(old)
	if err := os.Rename(app, old); err != nil {
		return errors.New("the new version couldn't be put in place: nothing was changed")
	}
	if err := os.Rename(fresh, app); err != nil {
		os.Rename(old, app)
		return errors.New("the new version couldn't be put in place: nothing was changed")
	}
	return nil
}

// sweepUpdate clears away the version before, once this one runs.
func (a *App) sweepUpdate() {
	os.RemoveAll(filepath.Join(a.dir, "update"))
	exe, err := a.exe()
	if err != nil || a.opt.Mobile {
		return
	}
	if app, ok := bundle(exe); ok {
		os.RemoveAll(filepath.Join(filepath.Dir(app), ".old-"+filepath.Base(app)))
		return
	}
	os.Remove(exe + ".old")
	if runtime.GOOS == "windows" {
		for _, n := range []string{"EDX Drive.exe", "edx-drive-cli.exe"} {
			os.Remove(filepath.Join(filepath.Dir(exe), n+".old"))
		}
	}
}

// keepUpdated looks once a day, and if the person has chosen, fetches and starts new versions by itself in the small
// hours, or whenever nothing is going on.
func (a *App) keepUpdated(ctx context.Context) {
	wait := time.Minute
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = 30 * time.Minute
		a.mu.RLock()
		mode, u := a.cfg.Updates, a.update
		a.mu.RUnlock()
		if mode == "" {
			mode = updateMode
		}
		if mode == "off" || Version == "dev" {
			continue
		}
		if time.Since(u.Checked) > 24*time.Hour {
			a.look(ctx)
		}
		if mode != "auto" {
			continue
		}
		a.fetch(ctx)
		a.mu.RLock()
		ready := a.update.Ready && a.update.How == "self"
		for _, t := range a.transfers {
			if t.State == "running" || t.State == "asking" {
				ready = false
			}
		}
		a.mu.RUnlock()
		if ready && a.moving.Load() == 0 {
			a.again()
		}
	}
}

// again stops, and has the program start afresh.
func (a *App) again() {
	a.restart.Store(true)
	select {
	case a.quit <- struct{}{}:
	default:
	}
}

// Restart says whether it stopped so that the new version can start.
func (a *App) Restart() bool { return a.restart.Load() }

func (a *App) updateRoutes(in func(string, bool, handler)) {
	in("POST /api/update", true, func(w http.ResponseWriter, r *http.Request, u *User) error {
		var q struct{ Do string }
		if !read(w, r, &q) {
			return nil
		}
		switch q.Do {
		case "look":
			if Version == "dev" {
				return errors.New("this copy was built by hand, so it doesn't update itself")
			}
			if err := a.look(r.Context()); err != nil {
				return err
			}
		case "fetch":
			go a.fetch(a.background)
		case "start":
			a.mu.RLock()
			ok := a.update.Ready && a.update.How == "self"
			a.mu.RUnlock()
			if !ok {
				return errors.New("there's nothing to start yet")
			}
			a.again()
		default:
			return errors.New("that isn't a request")
		}
		answer(w, true)
		return nil
	})
}

// again is the command line for a fresh start, which needn't open another page in the browser.
func again(args []string) []string {
	out := append([]string{}, args...)
	if len(out) == 1 || strings.HasPrefix(out[1], "-") {
		out = append([]string{out[0], "serve"}, out[1:]...)
	}
	return out
}
