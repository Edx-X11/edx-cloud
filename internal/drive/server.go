package drive

import (
	"archive/zip"
	"context"
	"crypto/tls"
	"embed"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Edx-X11/edx-cloud/internal/cloud"
	"github.com/Edx-X11/edx-cloud/internal/localsend"
	"github.com/Edx-X11/edx-cloud/internal/nearby"
	"github.com/Edx-X11/edx-cloud/internal/qr"
)

//go:embed web
var webFiles embed.FS

func answer(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(v)
}

func answerBody(w io.Writer, v any) { json.NewEncoder(w).Encode(v) }

func fail(w http.ResponseWriter, code int, text string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]string{"error": text})
}

// refuse turns an error into an answer a person can read, without giving away where things are on the computer.
func refuse(w http.ResponseWriter, err error) {
	code, text := explain(err)
	fail(w, code, text)
}

func explain(err error) (int, string) {
	var ce cloud.Error
	var pe *fs.PathError
	var le *os.LinkError
	switch {
	case errors.Is(err, errNotYours), errors.Is(err, errReadOnly):
		return 403, err.Error()
	case errors.Is(err, errWait):
		return 429, err.Error()
	case errors.Is(err, fs.ErrNotExist):
		return 404, "that isn't there any more"
	case errors.Is(err, fs.ErrExist):
		return 409, "something with that name is there already"
	case errors.Is(err, fs.ErrPermission):
		return 403, "this computer won't allow that"
	case errors.As(err, &ce) && ce.Code == 404:
		return 404, "that isn't there any more"
	case errors.As(err, &pe):
		return 400, pe.Err.Error()
	case errors.As(err, &le):
		return 400, le.Err.Error()
	}
	return 400, err.Error()
}

func read(w http.ResponseWriter, r *http.Request, into any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(into); err != nil {
		fail(w, 400, "that request can't be read")
		return false
	}
	return true
}

type handler func(w http.ResponseWriter, r *http.Request, u *User) error

// handler answers everything. Here is true on the address only this computer can reach.
func (a *App) handler(here bool) http.Handler {
	m := http.NewServeMux()
	// signed in, and for anything that changes something, sent by our own page: other sites can't add the header
	in := func(pattern string, admin bool, f handler) {
		m.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			u := a.who(r, here)
			if u == nil {
				fail(w, 401, "sign in first")
				return
			}
			if r.Method != "GET" && r.Header.Get("X-EDX") == "" {
				fail(w, 403, "that didn't come from EDX Drive's page")
				return
			}
			if a.held(u) && !slices.Contains([]string{"/api/state", "/api/me/totp", "/api/qr", "/api/events"}, r.URL.Path) {
				fail(w, 403, "set up two-step sign-in first")
				return
			}
			if admin && !u.Admin {
				fail(w, 403, "only an admin can do that")
				return
			}
			if err := f(w, r, u); err != nil {
				refuse(w, err)
			}
		})
	}

	m.HandleFunc("GET /api/hello", func(w http.ResponseWriter, r *http.Request) {
		a.mu.RLock()
		defer a.mu.RUnlock()
		answer(w, map[string]any{"app": "EDX Drive", "name": a.cfg.Name, "ready": a.hasAdmin(), "here": here, "version": Version})
	})
	if here {
		m.HandleFunc("/mnt/", a.mountHandler)
		m.HandleFunc("GET /open", func(w http.ResponseWriter, r *http.Request) {
			if !same(r.FormValue("token"), a.openToken) {
				http.Redirect(w, r, "/", http.StatusSeeOther)
				return
			}
			a.signIn(w, r, session{Local: true})
			http.Redirect(w, r, "/", http.StatusSeeOther)
		})
	}
	m.HandleFunc("POST /api/login", func(w http.ResponseWriter, r *http.Request) {
		var q struct{ Name, Password, Code string }
		if r.Header.Get("X-EDX") == "" {
			fail(w, 403, "that didn't come from EDX Drive's page")
			return
		}
		if !read(w, r, &q) {
			return
		}
		u, err := a.checkUser(r.Context(), from(r), strings.TrimSpace(q.Name), q.Password)
		if err == nil {
			if err = a.second(u.Name, q.Code); err != nil && !errors.Is(err, errCode) {
				a.guard.note(from(r), false)
			}
		}
		if err != nil {
			code := 401
			if errors.Is(err, errWait) {
				code = 429
			}
			if errors.Is(err, errCode) {
				code = 428
			} else {
				a.record(Event{Who: q.Name, From: from(r), What: "couldn't sign in: " + err.Error(), Bad: true})
			}
			fail(w, code, err.Error())
			return
		}
		a.signIn(w, r, session{User: u.Name, Proof: hashed(u.Password)})
		a.note(r, u, "signed in")
		answer(w, true)
	})
	m.HandleFunc("POST /api/join", a.join)
	m.HandleFunc("POST /api/logout", func(w http.ResponseWriter, r *http.Request) {
		if c, err := r.Cookie(cookieName); err == nil && r.Header.Get("X-EDX") != "" {
			a.mu.Lock()
			delete(a.sessions, hashed(c.Value))
			a.saveSessions()
			a.mu.Unlock()
		}
		http.SetCookie(w, &http.Cookie{Name: cookieName, Path: "/", MaxAge: -1, HttpOnly: true, Secure: r.TLS != nil, SameSite: http.SameSiteStrictMode})
		answer(w, true)
	})
	in("GET /api/events", false, func(w http.ResponseWriter, r *http.Request, u *User) error { a.events.serve(w, r); return nil })
	in("GET /api/state", false, func(w http.ResponseWriter, r *http.Request, u *User) error {
		answer(w, a.state(u, here))
		return nil
	})

	a.fileRoutes(in)
	a.adminRoutes(in, here)
	a.shareRoutes(m, in)
	a.accountRoutes(in)
	a.syncRoutes(in)
	a.netRoutes(in)
	a.updateRoutes(in)
	a.shareRoutesSMB(in)
	m.Handle("/x/", a.codes.Handler())
	if !here {
		m.Handle("/n/", a.nearby.Handler())
	}
	m.Handle("/dav/", http.HandlerFunc(a.dav))
	m.Handle("/dav", http.HandlerFunc(a.dav))

	static, _ := fs.Sub(webFiles, "web")
	files := http.FileServerFS(static)
	m.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if here && r.Method == "OPTIONS" { // Windows asks at the top before it looks where it was told
			w.Header().Set("DAV", "1, 2")
			w.Header().Set("MS-Author-Via", "DAV")
			w.Header().Set("Allow", "OPTIONS, GET, HEAD, PROPFIND")
			return
		}
		if r.Method != "GET" && r.Method != "HEAD" {
			http.Error(w, "not that", http.StatusMethodNotAllowed)
			return
		}
		if r.URL.Path != "/" {
			if i, err := fs.Stat(static, strings.TrimPrefix(path.Clean(r.URL.Path), "/")); err != nil || i.IsDir() {
				http.NotFound(w, r)
				return
			}
		}
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("ETag", `"`+Version+"-"+strconv.FormatInt(a.start.Unix(), 36)+`"`)
		files.ServeHTTP(w, r)
	})

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if here {
			// a web page elsewhere can point its own name at 127.0.0.1 and knock: only our own names are answered
			h, _, err := net.SplitHostPort(r.Host)
			if err != nil || h != "127.0.0.1" && h != "localhost" {
				http.Error(w, "not here", http.StatusMisdirectedRequest)
				return
			}
		}
		for _, p := range []string{"/api/upload", "/api/file", "/api/zip", "/s/", "/dav/", "/mnt/", "/n/file/", "/x/file"} {
			if strings.HasPrefix(r.URL.Path, p) {
				a.moving.Add(1)
				defer a.moving.Add(-1)
				break
			}
		}
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data: blob:; style-src 'self' 'unsafe-inline'; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'")
		m.ServeHTTP(w, r)
	})
}

// ----------------------------------------------------------------------------------------------- state

// held says whether somebody has to set up two-step sign-in before anything else.
func (a *App) held(u *User) bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.cfg.NeedTOTP && u.Name != "" && u.TOTP == ""
}

func (a *App) state(u *User, here bool) map[string]any {
	if a.held(u) {
		a.mu.RLock()
		defer a.mu.RUnlock()
		return map[string]any{"held": true, "name": a.cfg.Name, "user": u.Name, "version": Version}
	}
	reach := a.Reach()
	a.mu.RLock()
	defer a.mu.RUnlock()
	type loc struct {
		Location
		Can    string `json:"can"`
		Broken string `json:"broken,omitempty"`
		Free   uint64 `json:"free,omitempty"`
		Disk   uint64 `json:"disk,omitempty"`
		Bin    bool   `json:"bin"`
	}
	locs := []loc{}
	for _, l := range a.cfg.Locations {
		can := u.can(l.ID)
		if can == "" {
			continue
		}
		x := loc{Location: l, Can: can, Broken: a.broken[l.ID]}
		if f, ok := a.stores[l.ID].(*folder); ok {
			x.Free, x.Disk = space(f.path)
		}
		if n, ok := a.cfg.Net[l.ID]; ok {
			x.Path = n.URL
		}
		x.Bin = l.Kind != "network"
		if !u.Admin {
			x.Path = ""
		}
		locs = append(locs, x)
	}
	shares := []Share{}
	for _, s := range a.cfg.Shares {
		if u.Admin || strings.EqualFold(s.By, u.Name) {
			if s.Password != "" {
				s.Password = "yes"
			}
			shares = append(shares, s)
		}
	}
	out := map[string]any{"version": Version, "system": runtime.GOOS, "name": a.cfg.Name, "here": here, "user": u.Name, "admin": u.Admin, "ready": a.hasAdmin(),
		"locations": locs, "shares": shares, "transfers": a.shown(u), "reach": reach, "mobile": a.opt.Mobile}
	if a.opt.Mobile && u.Admin {
		out["phone"] = map[string]any{"files": a.opt.Phone != "", "loc": a.cfg.PhoneLoc}
	}
	if x := a.cfg.user(u.Name); u.Name != "" && x != nil {
		type app struct {
			ID   string    `json:"id"`
			Name string    `json:"name"`
			Made time.Time `json:"made"`
		}
		apps := []app{}
		for _, p := range x.Apps {
			apps = append(apps, app{p.ID, p.Name, p.Made})
		}
		out["me"] = map[string]any{"totp": x.TOTP != "", "spare": len(x.Spare), "apps": apps}
	}
	if u.Admin {
		out["update"], out["updates"] = a.update, a.cfg.Updates
		out["jobs"] = append([]Job{}, a.cfg.Jobs...)
		type person struct {
			Name   string            `json:"name"`
			Admin  bool              `json:"admin"`
			TOTP   bool              `json:"totp"`
			Waits  bool              `json:"waits"` // invited, and hasn't chosen a password
			Access map[string]string `json:"access"`
		}
		people := []person{}
		for _, x := range a.cfg.Users {
			people = append(people, person{x.Name, x.Admin, x.TOTP != "", x.Password == "", x.Access})
		}
		keys := map[string]bool{}
		for k, v := range a.cfg.Keys {
			keys[k] = v.ID != ""
		}
		c, _ := a.certs.get(nil)
		out["users"], out["keys"], out["fingerprint"] = people, keys, fingerprint(c.Certificate[0])
		certErr := ""
		a.certs.mu.Lock()
		if a.certs.err != nil {
			certErr = a.certs.err.Error()
		}
		a.certs.mu.Unlock()
		out["settings"] = map[string]any{"name": a.cfg.Name, "port": a.cfg.Port, "anywhere": a.cfg.Anywhere, "address": a.cfg.Address, "cert": a.cfg.Cert, "key": a.cfg.Key,
			"certProblem": certErr, "atLogin": a.login, "nearby": a.cfg.Nearby, "nearbyProblem": a.nearbyErr, "pin": a.cfg.PIN, "autoTake": a.cfg.AutoTake, "inbox": a.cfg.Inbox, "trusted": a.cfg.Trusted,
			"needTOTP": a.cfg.NeedTOTP, "mount": a.cfg.Mount, "mountLetter": a.cfg.MountLetter, "mounted": a.mounted, "mountProblem": a.mountErr, "localSend": a.cfg.LocalSend, "localSendProblem": a.sendErr, "ftp": a.cfg.FTP, "ftpPort": a.cfg.FTPPort, "ftpPlain": a.cfg.FTPPlain, "ftpProblem": a.ftpErr}
	}
	return out
}

func (a *App) shown(u *User) []Transfer { // with mu held
	out := []Transfer{}
	for _, t := range a.transfers {
		if u.Admin || t.by != "" && strings.EqualFold(t.by, u.Name) {
			out = append(out, *t)
		}
	}
	return out
}

// ----------------------------------------------------------------------------------------------- files

// at finds the location and path a request is about.
func (a *App) at(r *http.Request, u *User, write bool) (Store, string, error) {
	s, err := a.store(u, r.FormValue("loc"), write)
	if err != nil {
		return nil, "", err
	}
	p, err := clean(r.FormValue("path"))
	return s, p, err
}

func cleanAll(l []string) ([]string, error) {
	if len(l) == 0 {
		return nil, errors.New("nothing is chosen")
	}
	out := make([]string, len(l))
	for i, p := range l {
		c, err := clean(p)
		if err != nil {
			return nil, err
		}
		out[i] = c
	}
	return out, nil
}

func (a *App) fileRoutes(in func(string, bool, handler)) {
	in("GET /api/list", false, func(w http.ResponseWriter, r *http.Request, u *User) error {
		s, p, err := a.at(r, u, false)
		if err != nil {
			return err
		}
		l, err := s.List(r.Context(), p)
		if err != nil {
			return err
		}
		answer(w, l)
		return nil
	})
	in("GET /api/file", false, func(w http.ResponseWriter, r *http.Request, u *User) error {
		s, p, err := a.at(r, u, false)
		if err != nil {
			return err
		}
		return serveFile(w, r, s, p, r.FormValue("view") != "")
	})
	in("GET /api/thumb", false, func(w http.ResponseWriter, r *http.Request, u *User) error {
		s, p, err := a.at(r, u, false)
		if err != nil {
			return err
		}
		return a.serveThumb(w, r, r.FormValue("loc"), s, p)
	})
	in("GET /api/zip", false, func(w http.ResponseWriter, r *http.Request, u *User) error {
		s, err := a.store(u, r.FormValue("loc"), false)
		if err != nil {
			return err
		}
		l, err := cleanAll(r.Form["path"])
		if err != nil {
			return err
		}
		return serveZip(w, r, s, l, r.FormValue("name"))
	})
	in("GET /api/upload", false, func(w http.ResponseWriter, r *http.Request, u *User) error {
		s, err := a.store(u, r.FormValue("loc"), true)
		if err != nil {
			return err
		}
		answer(w, map[string]int64{"have": a.uploaded(s, uploadID(u.Name, r.FormValue("loc"), r.FormValue("id")))})
		return nil
	})
	in("PUT /api/upload", false, func(w http.ResponseWriter, r *http.Request, u *User) error {
		s, p, err := a.at(r, u, true)
		if err != nil {
			return err
		}
		return a.upload(w, r, s, uploadID(u.Name, r.FormValue("loc"), r.FormValue("id")), p, r.FormValue("exists"))
	})
	in("POST /api/mkdir", false, func(w http.ResponseWriter, r *http.Request, u *User) error {
		s, p, err := a.at(r, u, true)
		if err != nil {
			return err
		}
		if err := goodName(path.Base(p)); err != nil {
			return err
		}
		if err := s.Mkdir(r.Context(), p); err != nil {
			return err
		}
		a.tell("files")
		answer(w, true)
		return nil
	})
	in("POST /api/rename", false, func(w http.ResponseWriter, r *http.Request, u *User) error {
		var q struct{ Loc, Path, Name string }
		if !read(w, r, &q) {
			return nil
		}
		s, err := a.store(u, q.Loc, true)
		if err != nil {
			return err
		}
		p, err := clean(q.Path)
		if err != nil {
			return err
		}
		if err := goodName(q.Name); err != nil {
			return err
		}
		to, err := clean(path.Join(path.Dir(p), q.Name))
		if err != nil {
			return err
		}
		if err := s.Rename(r.Context(), p, to); err != nil {
			return err
		}
		a.tell("files")
		answer(w, to)
		return nil
	})
	in("POST /api/move", false, func(w http.ResponseWriter, r *http.Request, u *User) error {
		var q struct {
			Loc   string
			Paths []string
			To    string
			Dir   string
			Copy  bool
		}
		if !read(w, r, &q) {
			return nil
		}
		s, err := a.store(u, q.Loc, !q.Copy)
		if err != nil {
			return err
		}
		d, err := a.store(u, q.To, true)
		if err != nil {
			return err
		}
		l, err := cleanAll(q.Paths)
		if err != nil {
			return err
		}
		dir, err := clean(q.Dir)
		if err != nil {
			return err
		}
		for _, p := range l {
			if p == "." {
				return errors.New("that's the whole location")
			}
			if s == d && (dir == p || strings.HasPrefix(dir, p+"/")) {
				return errors.New("a folder can't go inside itself")
			}
		}
		t := a.begin(&Transfer{Way: "copy", Who: a.nameOf(q.To), Files: bases(l), Count: len(l), State: "running", by: u.Name})
		if !q.Copy {
			a.change(t, func() { t.Way = "move" })
		}
		done := make(chan error, 1)
		ctx, stop := context.WithCancel(a.background)
		a.change(t, func() { t.cancel = stop })
		go func() {
			defer stop()
			err := a.relocate(ctx, s, d, l, dir, q.Copy, t)
			if err != nil {
				_, text := explain(err)
				err = errors.New(text)
			}
			a.finish(t, err)
			a.tell("files")
			done <- err
		}()
		select { // most are over in a moment, and can be answered with how they went
		case err := <-done:
			if err != nil {
				return err
			}
			answer(w, map[string]bool{"done": true})
		case <-time.After(1500 * time.Millisecond):
			answer(w, map[string]bool{"done": false})
		}
		return nil
	})
	in("POST /api/delete", false, func(w http.ResponseWriter, r *http.Request, u *User) error {
		var q struct {
			Loc   string
			Paths []string
		}
		if !read(w, r, &q) {
			return nil
		}
		s, err := a.store(u, q.Loc, true)
		if err != nil {
			return err
		}
		l, err := cleanAll(q.Paths)
		if err != nil {
			return err
		}
		defer a.tell("files")
		for _, p := range l {
			if err := s.Delete(r.Context(), p); err != nil {
				return err
			}
		}
		a.note(r, u, "deleted "+strings.Join(bases(l[:min(3, len(l))]), ", ")+map[bool]string{true: " and more"}[len(l) > 3])
		answer(w, true)
		return nil
	})
	local := func(r *http.Request, u *User, write bool) (*folder, string, error) {
		s, p, err := a.at(r, u, write)
		if err != nil {
			return nil, "", err
		}
		f, ok := s.(*folder)
		if !ok {
			return nil, "", errors.New("that works for folders on this computer, not cloud accounts: use the service's own page")
		}
		return f, p, nil
	}
	in("GET /api/bin", false, func(w http.ResponseWriter, r *http.Request, u *User) error {
		f, _, err := local(r, u, false)
		if err != nil {
			return err
		}
		answer(w, f.binned())
		return nil
	})
	in("POST /api/bin", false, func(w http.ResponseWriter, r *http.Request, u *User) error {
		f, _, err := local(r, u, true)
		if err != nil {
			return err
		}
		var q struct {
			IDs     []string
			Restore bool
		}
		if !read(w, r, &q) {
			return nil
		}
		defer a.tell("files")
		for _, id := range q.IDs {
			if q.Restore {
				_, err = f.restore(id)
			} else {
				err = f.forget(id)
			}
			if err != nil {
				return err
			}
		}
		answer(w, true)
		return nil
	})
	in("GET /api/search", false, func(w http.ResponseWriter, r *http.Request, u *User) error {
		f, p, err := local(r, u, false)
		if err != nil {
			return err
		}
		q := strings.TrimSpace(r.FormValue("q"))
		if q == "" {
			answer(w, []Found{})
			return nil
		}
		l, err := f.search(r.Context(), p, q, 500)
		if err != nil {
			return err
		}
		answer(w, l)
		return nil
	})
	in("GET /api/usage", false, func(w http.ResponseWriter, r *http.Request, u *User) error {
		f, p, err := local(r, u, false)
		if err != nil {
			return err
		}
		x, err := f.usage(r.Context(), p)
		if err != nil {
			return err
		}
		answer(w, x)
		return nil
	})
	in("GET /api/duplicates", false, func(w http.ResponseWriter, r *http.Request, u *User) error {
		f, p, err := local(r, u, false)
		if err != nil {
			return err
		}
		x, err := f.duplicates(r.Context(), p)
		if err != nil {
			return err
		}
		answer(w, x)
		return nil
	})
}

func (a *App) nameOf(loc string) string {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if l := a.cfg.location(loc); l != nil {
		return l.Name
	}
	return ""
}

func bases(l []string) (out []string) {
	for _, p := range l {
		out = append(out, path.Base(p))
	}
	return
}

// relocate moves or copies, inside a location or from one to another.
func (a *App) relocate(ctx context.Context, s, d Store, paths []string, dir string, keep bool, t *Transfer) error {
	here := func(p string) bool { _, err := d.Stat(ctx, p); return err == nil }
	for _, p := range paths {
		to := path.Join(dir, path.Base(p))
		if s == d && !keep {
			if path.Dir(p) == dir {
				continue // it's there already
			}
			if _, cloudy := s.(remote); cloudy { // those only rename where a thing is
				if err := a.copy(ctx, s, d, p, freeName(to, here), t); err != nil {
					return err
				}
				if err := s.Delete(ctx, p); err != nil {
					return err
				}
				continue
			}
			if err := s.Rename(ctx, p, freeName(to, here)); err != nil {
				return err
			}
			continue
		}
		to = freeName(to, here)
		if err := a.copy(ctx, s, d, p, to, t); err != nil {
			return err
		}
		if !keep {
			if err := s.Delete(ctx, p); err != nil {
				return err
			}
		}
	}
	return nil
}

func (a *App) copy(ctx context.Context, s, d Store, from, to string, t *Transfer) error {
	e, err := s.Stat(ctx, from)
	if err != nil {
		return err
	}
	if e.Dir {
		if err := d.Mkdir(ctx, to); err != nil && !errors.Is(err, fs.ErrExist) {
			return err
		}
		l, err := s.List(ctx, from)
		if err != nil {
			return err
		}
		for _, x := range l {
			if err := a.copy(ctx, s, d, path.Join(from, x.Name), path.Join(to, x.Name), t); err != nil {
				return err
			}
		}
		return nil
	}
	in, err := s.Read(ctx, from)
	if err != nil {
		return err
	}
	defer in.Close()
	return d.Put(ctx, to, e.Size, &meter{&stopper{ctx, in}, func(n int64) {
		a.mu.RLock()
		m := t.Moved
		a.mu.RUnlock()
		a.progress(t, m+n)
	}})
}

// serveFile sends a file: to look at if it's a safe kind, otherwise to save. Files are other people's work, so none of
// them may run as part of this site.
func serveFile(w http.ResponseWriter, r *http.Request, s Store, p string, view bool) error {
	name := path.Base(p)
	ct := "application/octet-stream"
	h := w.Header()
	how := "attachment"
	policy := "sandbox; default-src 'none'; img-src 'self' data:; media-src 'self'; style-src 'unsafe-inline'; frame-ancestors 'self'"
	if view {
		ext := strings.ToLower(path.Ext(name))
		t := mime.TypeByExtension(ext)
		switch k := typeOf(name, false); {
		case ext == ".pdf":
			ct, how = "application/pdf", "inline"
			policy = "default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'self'" // a sandbox stops the browser's PDF viewer
		case k == "text":
			ct, how = "text/plain; charset=utf-8", "inline"
		case k == "image" || k == "video" || k == "audio":
			if x := media[ext]; x != "" {
				t = x
			}
			if strings.HasPrefix(t, k+"/") {
				ct, how = t, "inline"
			}
		}
	}
	h.Set("Content-Security-Policy", policy)
	h.Set("Content-Type", ct)
	h.Set("Cache-Control", "private, no-cache")
	h.Set("Content-Disposition", mime.FormatMediaType(how, map[string]string{"filename": name}))
	err := s.Serve(w, r, p)
	if err != nil {
		h.Del("Content-Disposition")
	}
	return err
}

// media is spelt out because systems without a list of types leave Go guessing.
var media = map[string]string{".mp4": "video/mp4", ".m4v": "video/mp4", ".mov": "video/quicktime", ".webm": "video/webm", ".mkv": "video/x-matroska", ".ogv": "video/ogg",
	".mp3": "audio/mpeg", ".m4a": "audio/mp4", ".aac": "audio/aac", ".wav": "audio/wav", ".flac": "audio/flac", ".ogg": "audio/ogg", ".opus": "audio/ogg",
	".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".png": "image/png", ".gif": "image/gif", ".webp": "image/webp", ".avif": "image/avif", ".bmp": "image/bmp", ".svg": "image/svg+xml", ".ico": "image/x-icon"}

func (a *App) serveThumb(w http.ResponseWriter, r *http.Request, loc string, s Store, p string) error {
	file, err := a.thumb(r.Context(), loc, s, p)
	if err != nil {
		if errors.Is(err, errNoThumb) {
			fail(w, 404, err.Error())
			return nil
		}
		return err
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "private, max-age=86400")
	http.ServeFile(w, r, file)
	return nil
}

// packed kinds gain nothing from being squeezed again.
func packed(name string) bool {
	switch typeOf(name, false) {
	case "image", "video", "audio", "archive":
		return true
	}
	return false
}

func serveZip(w http.ResponseWriter, r *http.Request, s Store, paths []string, name string) error {
	var files []Offered
	if len(paths) == 1 && paths[0] == "." {
		l, err := s.List(r.Context(), ".")
		if err != nil {
			return err
		}
		paths = nil
		for _, e := range l {
			paths = append(paths, e.Name)
		}
	}
	files, err := gather(r.Context(), s, paths)
	if err != nil {
		return err
	}
	if name == "" {
		name = "files"
		if len(paths) == 1 {
			name = path.Base(paths[0])
		}
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": nearby.Clean(path.Base(name)) + ".zip"}))
	z := zip.NewWriter(w)
	used := map[string]bool{}
	for _, f := range files {
		h := &zip.FileHeader{Name: freeName(f.Name, func(p string) bool { return used[p] }), Method: zip.Deflate, Modified: time.Now()}
		used[h.Name] = true
		if packed(f.Name) {
			h.Method = zip.Store
		}
		x, err := z.CreateHeader(h)
		if err != nil {
			panic(http.ErrAbortHandler) // it's too late to say so: break off, rather than end a broken zip as if it were whole
		}
		in, err := f.open(r.Context())
		if err != nil {
			panic(http.ErrAbortHandler)
		}
		_, err = io.Copy(x, in)
		in.Close()
		if err != nil {
			panic(http.ErrAbortHandler)
		}
	}
	z.Close()
	return nil
}

// ---------------------------------------------------------------------------------------------- uploads

// uploadID keeps one person's unfinished uploads apart from everyone else's.
func uploadID(user, loc, id string) string {
	return "up-" + hashed(user + "\x00" + loc + "\x00" + id)[:40]
}

// partsIn is where a location's unfinished uploads wait. A cloud account's wait on this computer.
func (a *App) partsIn(s Store) *folder {
	if f, ok := s.(*folder); ok {
		return f
	}
	return a.staging
}

func (a *App) uploaded(s Store, id string) int64 {
	i, err := a.partsIn(s).root.Stat(hidden + "/uploads/" + id)
	if err != nil {
		return 0
	}
	return i.Size()
}

// upload takes the next piece of a file. The last piece puts it in place. A lost connection costs only the piece it
// was in the middle of: ask how much arrived, and go on from there.
func (a *App) upload(w http.ResponseWriter, r *http.Request, s Store, id, p, exists string) error {
	offset, e1 := strconv.ParseInt(r.FormValue("offset"), 10, 64)
	total, e2 := strconv.ParseInt(r.FormValue("total"), 10, 64)
	if e1 != nil || e2 != nil || offset < 0 || total < offset || p == "." {
		return errors.New("that upload makes no sense")
	}
	if err := goodName(path.Base(p)); err != nil {
		return err
	}
	f := a.partsIn(s)
	if free, _ := space(f.path); free > 0 && uint64(total-offset) > free {
		return errors.New("there isn't enough room")
	}
	if exists == "fail" {
		if _, err := s.Stat(r.Context(), p); err == nil {
			return fs.ErrExist
		}
	}
	x, tmp, err := f.part(id, os.O_CREATE|os.O_WRONLY)
	if err != nil {
		return err
	}
	defer x.Close()
	i, err := x.Stat()
	if err != nil {
		return err
	}
	if offset > i.Size() {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(409)
		json.NewEncoder(w).Encode(map[string]any{"error": "a piece is missing", "have": i.Size()})
		return nil
	}
	if err := x.Truncate(offset); err != nil {
		return err
	}
	if _, err := x.Seek(offset, io.SeekStart); err != nil {
		return err
	}
	n, err := io.Copy(x, io.LimitReader(r.Body, total-offset))
	if e := x.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	if offset+n < total {
		answer(w, map[string]any{"have": offset + n})
		return nil
	}
	if exists != "replace" {
		p = freeName(p, func(q string) bool { _, err := s.Stat(r.Context(), q); return err == nil })
	}
	if f == s {
		err = f.finish(tmp, p)
	} else {
		var in *os.File
		if in, err = f.root.Open(tmp); err == nil {
			err = s.Put(r.Context(), p, total, in)
			in.Close()
			f.root.Remove(tmp)
		}
	}
	if err != nil {
		return err
	}
	a.tell("files")
	answer(w, map[string]any{"have": total, "path": p})
	return nil
}

// ------------------------------------------------------------------------------- devices, people, settings

func (a *App) adminRoutes(in func(string, bool, handler), here bool) {
	in("GET /api/devices", true, func(w http.ResponseWriter, r *http.Request, u *User) error {
		answer(w, a.devices())
		return nil
	})
	in("POST /api/devices/scan", true, func(w http.ResponseWriter, r *http.Request, u *User) error {
		a.nearby.Announce()
		if a.bridged() {
			a.localsend.Announce()
		}
		ctx, stop := context.WithTimeout(r.Context(), 12*time.Second)
		defer stop()
		time.Sleep(700 * time.Millisecond)
		if len(a.devices()) == 0 {
			a.nearby.Scan(ctx)
		}
		answer(w, a.devices())
		return nil
	})
	in("POST /api/devices/knock", true, func(w http.ResponseWriter, r *http.Request, u *User) error {
		var q struct{ IP string }
		if !read(w, r, &q) {
			return nil
		}
		host, port := strings.TrimSpace(q.IP), nearby.Port
		if h, p, err := net.SplitHostPort(host); err == nil {
			host = h
			port, _ = strconv.Atoi(p)
		}
		if ip := net.ParseIP(host); ip == nil || !(ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLoopback()) {
			return errors.New("give an address on your own network, like 192.168.1.20")
		}
		ctx, stop := context.WithTimeout(r.Context(), 6*time.Second)
		defer stop()
		if err := a.nearby.Knock(ctx, host, port); err != nil {
			if !a.bridged() || a.localsend.Knock(ctx, host) != nil {
				return errors.New("nothing answered there")
			}
		}
		answer(w, a.devices())
		return nil
	})
	in("POST /api/devices/send", true, func(w http.ResponseWriter, r *http.Request, u *User) error {
		var q struct {
			To, Loc, Text, PIN string
			Paths              []string
		}
		if !read(w, r, &q) {
			return nil
		}
		p, ok := a.nearby.Device(q.To)
		app := localsend.Is(q.To)
		for _, d := range a.devices() {
			if app && d.ID == q.To {
				p, ok = d, true
			}
		}
		if !ok {
			return errors.New("that device has gone: look again")
		}
		var files []Offered
		if q.Text == "" {
			var err error
			if files, err = a.chosen(r.Context(), u, q.Loc, q.Paths); err != nil {
				return err
			}
		}
		n, total := names(files)
		ctx, stop := context.WithCancel(a.background)
		t := a.begin(&Transfer{Way: "out", Who: p.Name, Files: n, Count: len(n), Total: total, Text: q.Text, State: "running", cancel: stop, by: u.Name})
		var out []nearby.Out
		for _, f := range files {
			out = append(out, nearby.Out{Name: f.Name, Size: f.Size, Open: func() (io.ReadCloser, error) { return f.open(ctx) }})
		}
		done := make(chan error, 1)
		go func() {
			defer stop()
			var err error
			if app {
				err = a.localsend.Send(ctx, p.ID, out, q.Text, q.PIN, func(n int64) { a.progress(t, n) })
			} else {
				err = a.nearby.Send(ctx, p, out, q.Text, q.PIN, func(n int64) { a.progress(t, n) })
			}
			a.finish(t, err)
			done <- err
		}()
		select { // long enough to hear that a PIN is wanted
		case err := <-done:
			if errors.Is(err, nearby.ErrPIN) {
				a.change(t, func() { a.drop(t.ID) })
				fail(w, 428, err.Error())
				return nil
			}
		case <-time.After(1200 * time.Millisecond):
		}
		answer(w, t.ID)
		return nil
	})
	in("POST /api/transfer", false, func(w http.ResponseWriter, r *http.Request, u *User) error {
		var q struct{ ID, Do string }
		if !read(w, r, &q) {
			return nil
		}
		a.mu.Lock()
		var t *Transfer
		for _, x := range a.transfers {
			if x.ID == q.ID && (u.Admin || x.by != "" && strings.EqualFold(x.by, u.Name)) {
				t = x
			}
		}
		if t == nil && q.Do != "clear" {
			a.mu.Unlock()
			return errors.New("that's over")
		}
		code, ticket := "", ""
		switch q.Do {
		case "accept", "decline", "trust":
			if t.answer != nil {
				if q.Do == "trust" && u.Admin && t.from.ID != "" && !a.trusts(t.from.ID) {
					a.cfg.Trusted = append(a.cfg.Trusted, Trusted{t.from.ID, t.from.Name})
					a.cfg.save(a.dir)
				}
				select {
				case t.answer <- q.Do != "decline":
				default:
				}
			}
		case "stop":
			code, ticket = t.Code, t.ticket
			if t.cancel != nil {
				t.cancel()
			}
		case "clear":
			a.transfers = slices.DeleteFunc(a.transfers, func(x *Transfer) bool {
				return (x.State == "done" || x.State == "failed") && (u.Admin || strings.EqualFold(x.by, u.Name)) && (q.ID == "" || q.ID == x.ID)
			})
		}
		a.mu.Unlock()
		if code != "" {
			a.codes.Withdraw(code)
		}
		if ticket != "" {
			a.nearby.Stop(ticket)
			a.localsend.Stop(ticket)
		}
		a.tell("transfers")
		answer(w, true)
		return nil
	})
	in("POST /api/code/send", true, func(w http.ResponseWriter, r *http.Request, u *User) error {
		var q struct {
			Loc   string
			Paths []string
		}
		if !read(w, r, &q) {
			return nil
		}
		files, err := a.chosen(r.Context(), u, q.Loc, q.Paths)
		if err != nil {
			return err
		}
		n, total := names(files)
		t := &Transfer{Way: "out", Who: "someone with the code", Files: n, Count: len(n), Total: total, State: "running", by: u.Name}
		code, err := a.codes.Offer(files, func(n int64) { a.progress(t, n) }, func(ok bool) {
			if ok {
				a.finish(t, nil)
			} else {
				a.finish(t, errors.New("taken back"))
			}
		})
		if err != nil {
			return err
		}
		t.Code = code
		a.begin(t)
		time.AfterFunc(codeLife, func() {
			a.mu.RLock()
			going := t.Moved > 0
			a.mu.RUnlock()
			if !going {
				a.codes.Withdraw(code)
			}
		})
		answer(w, map[string]string{"code": code, "id": t.ID})
		return nil
	})
	in("POST /api/code/receive", true, func(w http.ResponseWriter, r *http.Request, u *User) error {
		var q struct{ Code, Host string }
		if !read(w, r, &q) {
			return nil
		}
		ctx, stop := context.WithTimeout(r.Context(), 20*time.Second)
		defer stop()
		var others []string // phones may not be allowed to ask the whole network at once
		for _, d := range a.nearby.Devices() {
			others = append(others, net.JoinHostPort(d.IP, strconv.Itoa(d.Port)))
		}
		inc, err := Meet(ctx, q.Code, q.Host, others...)
		if err != nil {
			return err
		}
		n, total := names(inc.Files)
		run, end := context.WithCancel(a.background)
		t := a.begin(&Transfer{Way: "in", Who: "someone with the code", Files: n, Count: len(n), Total: total, State: "running", cancel: end, by: u.Name})
		go func() {
			defer end()
			err := inc.Fetch(run, func(name string, size int64, r io.Reader) error { return a.keep(run, name, size, r) }, func(n int64) { a.progress(t, n) })
			a.finish(t, err)
			a.tell("files")
		}()
		answer(w, t.ID)
		return nil
	})
	in("GET /api/qr", false, func(w http.ResponseWriter, r *http.Request, u *User) error {
		s, err := qr.SVG(r.FormValue("text"))
		if err != nil {
			return err
		}
		w.Header().Set("Content-Type", "image/svg+xml")
		io.WriteString(w, s)
		return nil
	})

	in("POST /api/settings", true, func(w http.ResponseWriter, r *http.Request, u *User) error {
		var q struct {
			Name, Address, Cert, Key, PIN, Inbox *string
			Port, FTPPort                        *int
			Anywhere, Nearby, AutoTake           *bool
			LocalSend, FTP, FTPPlain, NeedTOTP   *bool
			Mount                                *bool
			MountLetter, Updates                 *string
			Forget                               *string
		}
		if !read(w, r, &q) {
			return nil
		}
		if q.Cert != nil && *q.Cert != "" {
			key := ""
			if q.Key != nil {
				key = *q.Key
			}
			if _, err := tls.LoadX509KeyPair(*q.Cert, key); err != nil {
				return errors.New("that certificate and key can't be used together: " + err.Error())
			}
		}
		err := a.edit(func(c *Config) error {
			if q.Anywhere != nil && *q.Anywhere && !a.hasAdmin() {
				return errors.New("make yourself a password first: without one, anyone could walk in")
			}
			set := func(to *string, v *string, most int) {
				if v != nil {
					s := strings.TrimSpace(*v)
					*to = string([]rune(s)[:min(most, len([]rune(s)))])
				}
			}
			if q.NeedTOTP != nil && *q.NeedTOTP && u.Name != "" && u.TOTP == "" {
				return errors.New("turn on your own two-step sign-in first")
			}
			if q.Name != nil && strings.TrimSpace(*q.Name) == "" {
				return errors.New("this device needs a name")
			}
			if q.Address != nil {
				h := strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(*q.Address), "https://"), "/")
				if strings.ContainsAny(h, "/:@? ") {
					return errors.New("give just the name, like drive.example.com")
				}
				c.Address = h
			}
			if q.Port != nil {
				if *q.Port < 1 || *q.Port > 65535 {
					return errors.New("a port is a number from 1 to 65535")
				}
				c.Port = *q.Port
			}
			if q.FTPPort != nil {
				if *q.FTPPort < 1 || *q.FTPPort > 65535 {
					return errors.New("a port is a number from 1 to 65535")
				}
				c.FTPPort = *q.FTPPort
			}
			if q.Inbox != nil && c.location(*q.Inbox) == nil {
				return errNotYours
			}
			if q.Forget != nil {
				c.Trusted = slices.DeleteFunc(c.Trusted, func(t Trusted) bool { return t.ID == *q.Forget })
			}
			if q.MountLetter != nil {
				l := strings.ToUpper(strings.TrimSpace(*q.MountLetter))
				if l != "" && (len(l) != 2 || l[0] < 'D' || l[0] > 'Z' || l[1] != ':') {
					return errors.New("choose a letter from D: to Z:")
				}
				c.MountLetter = l
			}
			if q.Updates != nil {
				if !slices.Contains([]string{"", "auto", "off"}, *q.Updates) {
					return errors.New("that isn't a choice")
				}
				c.Updates = *q.Updates
			}
			set(&c.Name, q.Name, 60)
			set(&c.Cert, q.Cert, 1000)
			set(&c.Key, q.Key, 1000)
			set(&c.PIN, q.PIN, 32)
			set(&c.Inbox, q.Inbox, 64)
			for to, v := range map[*bool]*bool{&c.Anywhere: q.Anywhere, &c.Nearby: q.Nearby, &c.AutoTake: q.AutoTake, &c.LocalSend: q.LocalSend, &c.FTP: q.FTP, &c.FTPPlain: q.FTPPlain, &c.NeedTOTP: q.NeedTOTP, &c.Mount: q.Mount} {
				if v != nil {
					*to = *v
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
		if q.Cert != nil {
			a.mu.RLock()
			c, k := a.cfg.Cert, a.cfg.Key
			a.mu.RUnlock()
			a.certs.set(c, k)
		}
		a.pokeReach()
		a.nearby.Announce()
		answer(w, true)
		return nil
	})
	in("POST /api/users", true, func(w http.ResponseWriter, r *http.Request, u *User) error {
		var q struct {
			Was, Name, Password string
			Admin, ResetTOTP    bool
			Access              map[string]string
		}
		if !read(w, r, &q) {
			return nil
		}
		q.Name = strings.TrimSpace(q.Name)
		if q.Name == "" || len(q.Name) > 60 || strings.ContainsAny(q.Name, ":\x00\r\n") {
			return errors.New("that name can't be used")
		}
		hash := ""
		if q.Password != "" || q.Was == "" {
			if err := goodPassword(q.Password); err != nil {
				return err
			}
			hash = hashPassword(q.Password)
		}
		first := false
		err := a.edit(func(c *Config) error {
			first = len(c.Users) == 0
			if first && !q.Admin {
				return errors.New("the first person has to be an admin")
			}
			x := c.user(q.Name)
			if x != nil && !strings.EqualFold(q.Was, q.Name) {
				return errors.New("there's somebody with that name already")
			}
			if q.Was == "" {
				c.Users = append(c.Users, User{})
				x = &c.Users[len(c.Users)-1]
			} else if x = c.user(q.Was); x == nil {
				return errors.New("there's nobody called that")
			}
			for i := range c.Shares {
				if q.Was != "" && strings.EqualFold(c.Shares[i].By, q.Was) {
					c.Shares[i].By = q.Name
				}
			}
			if q.ResetTOTP {
				x.TOTP, x.Spare = "", nil
			}
			x.Name, x.Admin, x.Access = q.Name, q.Admin, map[string]string{}
			if hash != "" {
				x.Password = hash
			}
			for k, v := range q.Access {
				if c.location(k) != nil && (v == "read" || v == "write") {
					x.Access[k] = v
				}
			}
			if !a.hasAdmin() {
				return errors.New("somebody has to be an admin")
			}
			return nil
		})
		if err != nil {
			return err
		}
		if hash != "" && u.Name != "" && strings.EqualFold(q.Was, u.Name) {
			a.signIn(w, r, session{User: q.Name, Proof: hashed(hash)}) // changing your own password signs out everywhere but here
		}
		a.pokeReach()
		answer(w, true)
		return nil
	})
	in("POST /api/users/remove", true, func(w http.ResponseWriter, r *http.Request, u *User) error {
		var q struct{ Name string }
		if !read(w, r, &q) {
			return nil
		}
		err := a.edit(func(c *Config) error {
			c.Users = slices.DeleteFunc(c.Users, func(x User) bool { return strings.EqualFold(x.Name, q.Name) })
			c.Shares = slices.DeleteFunc(c.Shares, func(s Share) bool { return s.By != "" && strings.EqualFold(s.By, q.Name) })
			if len(c.Users) > 0 && !a.hasAdmin() {
				return errors.New("somebody has to be an admin")
			}
			if len(c.Users) == 0 {
				c.Anywhere = false
			}
			return nil
		})
		if err != nil {
			return err
		}
		a.pokeReach()
		answer(w, true)
		return nil
	})

	in("GET /api/folders", true, func(w http.ResponseWriter, r *http.Request, u *User) error {
		return folders(w, r.FormValue("path"))
	})
	in("GET /api/clouds", true, func(w http.ResponseWriter, r *http.Request, u *User) error {
		l := cloud.Find()
		if l == nil {
			l = []cloud.Synced{}
		}
		answer(w, l)
		return nil
	})
	in("POST /api/locations", true, func(w http.ResponseWriter, r *http.Request, u *User) error {
		var q struct{ ID, Name, Path, Icon string }
		if !read(w, r, &q) {
			return nil
		}
		q.Name = strings.TrimSpace(q.Name)
		if len(q.Name) > 80 {
			return errors.New("that name is too long")
		}
		if q.ID != "" {
			if q.Name == "" {
				return errors.New("a location needs a name")
			}
			err := a.edit(func(c *Config) error {
				l := c.location(q.ID)
				if l == nil {
					return errNotYours
				}
				l.Name = q.Name
				return nil
			})
			if err == nil {
				answer(w, q.ID)
			}
			return err
		}
		p := filepath.Clean(strings.TrimSpace(q.Path))
		if !filepath.IsAbs(p) {
			return errors.New("choose a folder")
		}
		i, err := os.Stat(p)
		if err != nil {
			return errors.New("that folder can't be opened")
		}
		if !i.IsDir() {
			return errors.New("that's a file, not a folder")
		}
		// this program's own settings hold password hashes and keys
		if own, err := filepath.EvalSymlinks(a.dir); err == nil {
			real, err := filepath.EvalSymlinks(p)
			if err != nil {
				return errors.New("that folder can't be opened")
			}
			if rel, err := filepath.Rel(own, real); err == nil && filepath.IsLocal(rel) {
				return errors.New("that's where EDX Drive keeps its own settings")
			}
		}
		if q.Name == "" {
			q.Name = filepath.Base(p)
		}
		id := ""
		err = a.edit(func(c *Config) error {
			l := c.addLocation(Location{Name: q.Name, Kind: "folder", Path: p, Icon: q.Icon})
			id = l.ID
			if a.stores[id] == nil {
				a.open(*l)
			}
			if c.Inbox == "" {
				c.Inbox = id
			}
			return nil
		})
		if err != nil {
			return err
		}
		answer(w, id)
		return nil
	})
	in("POST /api/locations/remove", true, func(w http.ResponseWriter, r *http.Request, u *User) error {
		var q struct{ ID string }
		if !read(w, r, &q) {
			return nil
		}
		err := a.edit(func(c *Config) error {
			c.removeLocation(q.ID)
			delete(a.stores, q.ID) // whoever is in the middle of using it finishes first
			delete(a.broken, q.ID)
			if c.Inbox == q.ID {
				c.Inbox = ""
				for _, l := range c.Locations {
					if l.Kind == "folder" {
						c.Inbox = l.ID
						break
					}
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
		answer(w, true)
		return nil
	})
	in("POST /api/clouds/connect", true, func(w http.ResponseWriter, r *http.Request, u *User) error {
		if !here {
			return errors.New("connect cloud accounts on the computer EDX Drive runs on: the service sends its answer there")
		}
		var q struct{ Kind, ID, Secret string }
		if !read(w, r, &q) {
			return nil
		}
		title := map[string]string{"google": "Google Drive", "onedrive": "OneDrive", "dropbox": "Dropbox"}[q.Kind]
		if title == "" {
			return errors.New("that service can't be connected directly: add its folder instead")
		}
		key := cloud.Key{ID: strings.TrimSpace(q.ID), Secret: strings.TrimSpace(q.Secret)}
		if key.ID == "" {
			a.mu.RLock()
			key = a.cfg.Keys[q.Kind]
			a.mu.RUnlock()
		}
		if key.ID == "" {
			return errors.New("this needs an app ID from the service: the wiki shows how to get one")
		}
		page, done := make(chan string, 1), make(chan error, 1)
		ctx, stop := context.WithTimeout(a.background, 10*time.Minute)
		go func() {
			defer stop()
			acc, err := cloud.Connect(ctx, q.Kind, key, func(u string) { page <- u })
			if err == nil {
				err = a.edit(func(c *Config) error {
					c.Keys[q.Kind] = key
					l := Location{ID: token(6), Name: title, Kind: q.Kind, Icon: q.Kind}
					c.Accounts[l.ID] = acc
					a.open(*c.addLocation(l))
					return nil
				})
			}
			if err != nil {
				a.finish(a.begin(&Transfer{Way: "note", Who: title, State: "running", by: u.Name}), err)
			}
			done <- err
		}()
		select {
		case x := <-page:
			answer(w, map[string]string{"url": x})
			return nil
		case err := <-done:
			return err
		}
	})
}

// drop forgets a transfer. Call it with mu held.
func (a *App) drop(id string) {
	a.transfers = slices.DeleteFunc(a.transfers, func(x *Transfer) bool { return x.ID == id })
}

func (a *App) pokeReach() {
	select {
	case a.reachChanged <- struct{}{}:
	default:
	}
}

func (a *App) chosen(ctx context.Context, u *User, loc string, paths []string) ([]Offered, error) {
	s, err := a.store(u, loc, false)
	if err != nil {
		return nil, err
	}
	l, err := cleanAll(paths)
	if err != nil {
		return nil, err
	}
	return gather(ctx, s, l)
}

// folders lists the folders in a place on this computer, for choosing a location.
func folders(w http.ResponseWriter, p string) error {
	type place struct {
		Name string `json:"name"`
		Path string `json:"path"`
	}
	out := struct {
		Path    string  `json:"path"`
		Up      string  `json:"up"`
		Folders []place `json:"folders"`
	}{Folders: []place{}}
	if p == "" {
		if h, err := os.UserHomeDir(); err == nil {
			p = h
		} else {
			p = string(filepath.Separator)
		}
	}
	if p == "disks" { // Windows has no one place above them all
		for c := 'A'; c <= 'Z'; c++ {
			d := string(c) + `:\`
			if _, err := os.Stat(d); err == nil {
				out.Folders = append(out.Folders, place{d, d})
			}
		}
		answer(w, out)
		return nil
	}
	p = filepath.Clean(p)
	if !filepath.IsAbs(p) {
		return errors.New("that isn't a whole path")
	}
	l, err := os.ReadDir(p)
	if err != nil {
		return err
	}
	out.Path = p
	if up := filepath.Dir(p); up != p {
		out.Up = up
	} else if runtime.GOOS == "windows" {
		out.Up = "disks"
	}
	for _, e := range l {
		if strings.HasPrefix(e.Name(), ".") || strings.HasPrefix(e.Name(), "$") {
			continue
		}
		q := filepath.Join(p, e.Name())
		if i, err := os.Stat(q); err == nil && i.IsDir() {
			out.Folders = append(out.Folders, place{e.Name(), q})
		}
	}
	answer(w, out)
	return nil
}

// --------------------------------------------------------------------------------------------- shares

// shared finds a share that still works, and the store it's in.
func (a *App) shared(id string) (*Share, Store, error) {
	gone := errors.New("this link has ended, or never was")
	a.mu.RLock()
	defer a.mu.RUnlock()
	s := a.cfg.share(id)
	if s == nil || !s.Expires.IsZero() && time.Now().After(s.Expires) {
		return nil, nil, gone
	}
	if s.By != "" { // it can do no more than whoever made it still can
		if u := a.cfg.user(s.By); u == nil || u.can(s.Location) != "write" {
			return nil, nil, gone
		}
	}
	st := a.stores[s.Location]
	if st == nil {
		return nil, nil, errors.New("this isn't available just now")
	}
	c := *s
	return &c, st, nil
}

func (a *App) shareRoutes(m *http.ServeMux, in func(string, bool, handler)) {
	in("POST /api/shares", false, func(w http.ResponseWriter, r *http.Request, u *User) error {
		var q struct {
			Loc, Path, Password string
			Hours, Limit        int
			Upload              bool
		}
		if !read(w, r, &q) {
			return nil
		}
		s, err := a.store(u, q.Loc, true)
		if err != nil {
			return err
		}
		p, err := clean(q.Path)
		if err != nil {
			return err
		}
		e, err := s.Stat(r.Context(), p)
		if p == "." {
			e, err = Entry{Name: a.nameOf(q.Loc), Dir: true}, nil
		}
		if err != nil {
			return err
		}
		if q.Upload && !e.Dir {
			return errors.New("people can only add files to a folder")
		}
		if q.Hours < 0 || q.Limit < 0 || q.Hours > 24*3650 {
			return errors.New("that makes no sense")
		}
		x := Share{ID: token(16), Location: q.Loc, Path: p, Name: e.Name, By: u.Name, Made: time.Now().UTC(), Limit: q.Limit, Upload: q.Upload}
		if q.Hours > 0 {
			x.Expires = x.Made.Add(time.Duration(q.Hours) * time.Hour)
		}
		if q.Password != "" {
			if len(q.Password) > 1000 {
				return errors.New("that password is too long")
			}
			x.Password = hashPassword(q.Password)
		}
		if err := a.edit(func(c *Config) error { c.Shares = append(c.Shares, x); return nil }); err != nil {
			return err
		}
		a.note(r, u, "made a link to "+e.Name)
		answer(w, map[string]string{"id": x.ID})
		return nil
	})
	in("POST /api/shares/remove", false, func(w http.ResponseWriter, r *http.Request, u *User) error {
		var q struct{ ID string }
		if !read(w, r, &q) {
			return nil
		}
		err := a.edit(func(c *Config) error {
			s := c.share(q.ID)
			if s == nil || !u.Admin && !strings.EqualFold(s.By, u.Name) {
				return errors.New("that link has gone already")
			}
			c.Shares = slices.DeleteFunc(c.Shares, func(x Share) bool { return x.ID == q.ID })
			return nil
		})
		if err != nil {
			return err
		}
		answer(w, true)
		return nil
	})

	cookie := func(id string) string { return "edx_s_" + id[:min(12, len(id))] }
	// open lets in anyone with the link, and its password if it has one
	open := func(f func(w http.ResponseWriter, r *http.Request, s *Share, st Store) error) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			s, st, err := a.shared(r.PathValue("id"))
			if err != nil {
				fail(w, 404, err.Error())
				return
			}
			if s.Password != "" {
				c, err := r.Cookie(cookie(s.ID))
				if err != nil || !same(c.Value, a.pass(s)) {
					fail(w, 401, "this link needs its password")
					return
				}
			}
			if err := f(w, r, s, st); err != nil {
				refuse(w, err)
			}
		}
	}
	// inside turns a path in a share into one in its location
	inside := func(s *Share, p string) (string, error) {
		p, err := clean(p)
		if err != nil {
			return "", err
		}
		return clean(path.Join(s.Path, p))
	}
	// count takes one from a link's downloads. Asking for parts is off for those: every part would be a download.
	count := func(r *http.Request, s *Share) error {
		if s.Limit == 0 {
			if g := r.Header.Get("Range"); g != "" && !strings.HasPrefix(g, "bytes=0-") {
				return nil
			}
		} else {
			r.Header.Del("Range")
			r.Header.Del("If-Range")
			r.Header.Del("If-None-Match")
			r.Header.Del("If-Modified-Since")
		}
		return a.edit(func(c *Config) error {
			x := c.share(s.ID)
			if x == nil || x.Limit > 0 && x.Used >= x.Limit {
				return errors.New("this link has been used as many times as it may be")
			}
			x.Used++
			return nil
		})
	}
	m.HandleFunc("GET /s/{id}", func(w http.ResponseWriter, r *http.Request) {
		b, _ := webFiles.ReadFile("web/share.html")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("X-Robots-Tag", "noindex")
		w.Write(b)
	})
	m.HandleFunc("POST /s/{id}/unlock", func(w http.ResponseWriter, r *http.Request) {
		var q struct{ Password string }
		if !read(w, r, &q) {
			return
		}
		s, _, err := a.shared(r.PathValue("id"))
		if err != nil {
			fail(w, 404, err.Error())
			return
		}
		if s.Password != "" {
			if err := a.guard.try(r.Context(), from(r), s.Password, q.Password); err != nil {
				if !errors.Is(err, errWait) {
					err = errors.New("wrong password")
				}
				fail(w, 403, err.Error())
				return
			}
			http.SetCookie(w, &http.Cookie{Name: cookie(s.ID), Value: a.pass(s), Path: "/s/" + s.ID, HttpOnly: true, Secure: r.TLS != nil, SameSite: http.SameSiteStrictMode})
		}
		answer(w, true)
	})
	m.HandleFunc("GET /s/{id}/info", open(func(w http.ResponseWriter, r *http.Request, s *Share, st Store) error {
		out := map[string]any{"name": s.Name, "upload": s.Upload, "expires": s.Expires, "limited": s.Limit > 0, "left": s.Limit - s.Used}
		if !s.Upload && s.Path != "." {
			e, err := st.Stat(r.Context(), s.Path)
			if err != nil {
				return err
			}
			out["file"] = e
		} else {
			out["file"] = Entry{Name: s.Name, Dir: true, Type: "folder"}
		}
		answer(w, out)
		return nil
	}))
	noBox := func(s *Share) error {
		if s.Upload {
			return errors.New("this link is for sending files in: nobody can look at them with it")
		}
		return nil
	}
	m.HandleFunc("GET /s/{id}/list", open(func(w http.ResponseWriter, r *http.Request, s *Share, st Store) error {
		if err := noBox(s); err != nil {
			return err
		}
		p, err := inside(s, r.FormValue("path"))
		if err != nil {
			return err
		}
		l, err := st.List(r.Context(), p)
		if err != nil {
			return err
		}
		answer(w, l)
		return nil
	}))
	m.HandleFunc("GET /s/{id}/thumb", open(func(w http.ResponseWriter, r *http.Request, s *Share, st Store) error {
		if err := noBox(s); err != nil {
			return err
		}
		p, err := inside(s, r.FormValue("path"))
		if err != nil {
			return err
		}
		return a.serveThumb(w, r, s.Location, st, p)
	}))
	m.HandleFunc("GET /s/{id}/file", open(func(w http.ResponseWriter, r *http.Request, s *Share, st Store) error {
		if err := noBox(s); err != nil {
			return err
		}
		p, err := inside(s, r.FormValue("path"))
		if err != nil {
			return err
		}
		if e, err := st.Stat(r.Context(), p); err != nil || e.Dir {
			return fs.ErrNotExist
		}
		if err := count(r, s); err != nil {
			return err
		}
		return serveFile(w, r, st, p, r.FormValue("view") != "")
	}))
	m.HandleFunc("GET /s/{id}/zip", open(func(w http.ResponseWriter, r *http.Request, s *Share, st Store) error {
		if err := noBox(s); err != nil {
			return err
		}
		p, err := inside(s, r.FormValue("path"))
		if err != nil {
			return err
		}
		if err := count(r, s); err != nil {
			return err
		}
		return serveZip(w, r, st, []string{p}, s.Name)
	}))
	m.HandleFunc("GET /s/{id}/upload", open(func(w http.ResponseWriter, r *http.Request, s *Share, st Store) error {
		answer(w, map[string]int64{"have": a.uploaded(st, uploadID("share "+s.ID, s.Location, r.FormValue("id")))})
		return nil
	}))
	m.HandleFunc("PUT /s/{id}/upload", open(func(w http.ResponseWriter, r *http.Request, s *Share, st Store) error {
		if !s.Upload {
			return errors.New("this link is for looking only")
		}
		if r.Header.Get("X-EDX") == "" || len(r.FormValue("id")) < 16 {
			return errors.New("that didn't come from EDX Drive's page")
		}
		name := nearby.Clean(r.FormValue("path"))
		p, err := inside(s, name)
		if err != nil {
			return err
		}
		return a.upload(w, r, st, uploadID("share "+s.ID, s.Location, r.FormValue("id")), p, "keep")
	}))
}

// ShareURL is where a share is opened.
func ShareURL(base, id string) string {
	return strings.TrimSuffix(base, "/") + "/s/" + url.PathEscape(id)
}
