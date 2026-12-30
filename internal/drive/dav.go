package drive

import (
	"encoding/xml"
	"errors"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"
)

// WebDAV, so locations can be opened as a drive in Finder, Windows Explorer, file managers and phone apps. Each
// location is a folder in /dav/.

type davProp struct {
	Href string `xml:"D:href"`
	Stat struct {
		Prop struct {
			Name string `xml:"D:displayname"`
			Type *struct {
				Folder *struct{} `xml:"D:collection"`
			} `xml:"D:resourcetype"`
			Size string `xml:"D:getcontentlength,omitempty"`
			Mod  string `xml:"D:getlastmodified,omitempty"`
			Kind string `xml:"D:getcontenttype,omitempty"`
			Lock *struct {
				Entry struct {
					Scope struct {
						X struct{} `xml:"D:exclusive"`
					} `xml:"D:lockscope"`
					Type struct {
						X struct{} `xml:"D:write"`
					} `xml:"D:locktype"`
				} `xml:"D:lockentry"`
			} `xml:"D:supportedlock,omitempty"`
		} `xml:"D:prop"`
		Status string `xml:"D:status"`
	} `xml:"D:propstat"`
}

type davAnswer struct {
	XMLName xml.Name  `xml:"D:multistatus"`
	NS      string    `xml:"xmlns:D,attr"`
	List    []davProp `xml:"D:response"`
}

func davEntry(href string, e Entry) davProp {
	p := davProp{Href: (&url.URL{Path: href}).EscapedPath()}
	p.Stat.Status = "HTTP/1.1 200 OK"
	q := &p.Stat.Prop
	q.Name = e.Name
	q.Type = &struct {
		Folder *struct{} `xml:"D:collection"`
	}{}
	if e.Dir {
		q.Type.Folder = &struct{}{}
	} else {
		q.Size, q.Kind = strconv.FormatInt(e.Size, 10), "application/octet-stream"
	}
	if !e.Mod.IsZero() {
		q.Mod = e.Mod.UTC().Format(http.TimeFormat)
	}
	return p
}

// davPlaces are the locations a person can use, by the name each has as a folder.
func (a *App) davPlaces(u *User) map[string]string {
	a.mu.RLock()
	defer a.mu.RUnlock()
	out := map[string]string{}
	for _, l := range a.cfg.Locations {
		if u.can(l.ID) == "" {
			continue
		}
		n := strings.Map(func(r rune) rune {
			if r == '/' || r == '\\' || r < 32 {
				return '-'
			}
			return r
		}, l.Name)
		if n == "" || n == "." || n == ".." {
			n = l.ID
		}
		n = freeName(n, func(s string) bool { _, ok := out[s]; return ok })
		out[n] = l.ID
	}
	return out
}

func davStatus(err error) int {
	code, _ := explain(err)
	if errors.Is(err, errReadOnly) || errors.Is(err, errNotYours) {
		return 403
	}
	if code == 409 {
		return 405
	}
	return code
}

func (a *App) dav(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	if r.Method != "OPTIONS" {
		u, err := a.basic(r)
		if err != nil {
			if errors.Is(err, errWait) {
				http.Error(w, err.Error(), 429)
				return
			}
			h.Set("WWW-Authenticate", `Basic realm="EDX Drive", charset="UTF-8"`)
			http.Error(w, err.Error(), 401)
			return
		}
		a.davServe(w, r, u, "/dav")
		return
	}
	a.davServe(w, r, nil, "/dav")
}

// davServe answers for somebody who has been let in, with everything under top.
func (a *App) davServe(w http.ResponseWriter, r *http.Request, u *User, top string) {
	h := w.Header()
	h.Set("DAV", "1, 2")
	h.Set("MS-Author-Via", "DAV")
	h.Set("Content-Security-Policy", "sandbox; default-src 'none'; frame-ancestors 'none'")
	if r.Method == "OPTIONS" {
		h.Set("Allow", "OPTIONS, GET, HEAD, PUT, DELETE, MKCOL, MOVE, COPY, PROPFIND, PROPPATCH, LOCK, UNLOCK")
		return
	}
	places := a.davPlaces(u)
	find := func(full string) (loc, p string, err error) {
		full = strings.TrimPrefix(strings.TrimPrefix(full, top), "/")
		n, rest, _ := strings.Cut(full, "/")
		if n == "" {
			return "", "", nil
		}
		id, ok := places[n]
		if !ok {
			return "", "", errNotYours
		}
		p, err = clean(rest)
		return id, p, err
	}
	loc, p, err := find(r.URL.Path)
	if err != nil {
		http.Error(w, "not found", 404)
		return
	}
	if loc == "" { // the list of locations
		if r.Method != "PROPFIND" {
			http.Error(w, "open this address with a WebDAV program, such as your file manager", 405)
			return
		}
		list := []davProp{davEntry(top+"/", Entry{Name: "EDX Drive", Dir: true})}
		if r.Header.Get("Depth") != "0" {
			for n := range places {
				list = append(list, davEntry(top+"/"+n+"/", Entry{Name: n, Dir: true}))
			}
		}
		davSend(w, 207, davAnswer{NS: "DAV:", List: list})
		return
	}
	writes := map[string]bool{"PUT": true, "DELETE": true, "MKCOL": true, "MOVE": true, "LOCK": true, "UNLOCK": true, "PROPPATCH": true}[r.Method]
	s, err := a.store(u, loc, writes)
	if err != nil {
		http.Error(w, err.Error(), davStatus(err))
		return
	}
	ctx := r.Context()
	bad := func(err error) bool {
		if err != nil {
			http.Error(w, func() string { _, t := explain(err); return t }(), davStatus(err))
		}
		return err != nil
	}
	stat := func(p string) (Entry, error) {
		if p == "." {
			return Entry{Name: a.nameOf(loc), Dir: true}, nil
		}
		return s.Stat(ctx, p)
	}
	switch r.Method {
	case "PROPFIND":
		e, err := stat(p)
		if bad(err) {
			return
		}
		self := strings.TrimSuffix(r.URL.Path, "/")
		if e.Dir {
			self += "/"
		}
		list := []davProp{davEntry(self, e)}
		if e.Dir && r.Header.Get("Depth") != "0" {
			l, err := s.List(ctx, p)
			if bad(err) {
				return
			}
			for _, x := range l {
				q := self + x.Name
				if x.Dir {
					q += "/"
				}
				list = append(list, davEntry(q, x))
			}
		}
		davSend(w, 207, davAnswer{NS: "DAV:", List: list})
	case "GET", "HEAD":
		e, err := stat(p)
		if bad(err) {
			return
		}
		if e.Dir {
			http.Error(w, "that's a folder", 405)
			return
		}
		h.Set("Content-Type", "application/octet-stream")
		h.Set("Content-Disposition", "attachment")
		if r.Method == "HEAD" {
			h.Set("Content-Length", strconv.FormatInt(e.Size, 10))
			h.Set("Last-Modified", e.Mod.UTC().Format(http.TimeFormat))
			return
		}
		bad(s.Serve(w, r, p))
	case "PUT":
		_, had := s.Stat(ctx, p)
		if _, err := stat(path.Dir(p)); err != nil {
			http.Error(w, "there's no such folder", 409)
			return
		}
		size := r.ContentLength
		if f, ok := s.(*folder); ok && size > 0 {
			if free, _ := space(f.path); free > 0 && uint64(size) > free {
				http.Error(w, "there isn't enough room", 507)
				return
			}
		}
		if bad(a.putAny(ctx, s, p, size, r.Body)) {
			return
		}
		// the date of the file this is a copy of, the way Nextcloud and rclone say it
		if n, err := strconv.ParseInt(r.Header.Get("X-OC-Mtime"), 10, 64); err == nil && n > 0 && n < 1<<36 {
			if f, ok := s.(*folder); ok {
				f.setTime(p, time.Unix(n, 0))
				w.Header().Set("X-OC-Mtime", "accepted")
			}
		}
		a.tell("files")
		w.WriteHeader(map[bool]int{true: 204, false: 201}[had == nil])
	case "DELETE":
		if bad(s.Delete(ctx, p)) {
			return
		}
		a.tell("files")
		w.WriteHeader(204)
	case "MKCOL":
		if _, err := stat(path.Dir(p)); err != nil {
			http.Error(w, "there's no such folder", 409)
			return
		}
		if bad(s.Mkdir(ctx, p)) {
			return
		}
		a.tell("files")
		w.WriteHeader(201)
	case "MOVE", "COPY":
		d, err := url.Parse(r.Header.Get("Destination"))
		if err != nil || !strings.HasPrefix(d.Path, top+"/") {
			http.Error(w, "that isn't here", 502)
			return
		}
		toLoc, to, err := find(d.Path)
		if err != nil || toLoc == "" || to == "." || p == "." {
			http.Error(w, "that can't go there", 403)
			return
		}
		t, err := a.store(u, toLoc, true)
		if bad(err) {
			return
		}
		if s == t && (to == p || strings.HasPrefix(to, p+"/")) {
			http.Error(w, "a folder can't go inside itself", 403)
			return
		}
		_, had := t.Stat(ctx, to)
		if had == nil && !(s == t && strings.EqualFold(p, to)) {
			if r.Header.Get("Overwrite") == "F" {
				http.Error(w, "something is there already", 412)
				return
			}
			if bad(t.Delete(ctx, to)) { // to the bin, so it can be got back
				return
			}
		}
		if s == t && r.Method == "MOVE" {
			err = s.Rename(ctx, p, to)
		} else if err = a.copy(ctx, s, t, p, to, &Transfer{}); err == nil && r.Method == "MOVE" {
			err = s.Delete(ctx, p)
		}
		if bad(err) {
			return
		}
		a.tell("files")
		w.WriteHeader(map[bool]int{true: 204, false: 201}[had == nil])
	case "PROPPATCH": // Explorer sets dates this way, and gives up if it's told no
		io.Copy(io.Discard, io.LimitReader(r.Body, 1<<20))
		davSend(w, 207, davAnswer{NS: "DAV:", List: []davProp{{Href: (&url.URL{Path: r.URL.Path}).EscapedPath()}}})
	case "LOCK":
		// Finder and Office won't write without a lock. One is given to anyone who asks: files are replaced whole, and
		// what was there goes to the bin.
		io.Copy(io.Discard, io.LimitReader(r.Body, 1<<20))
		id := "urn:uuid:" + uuid()
		h.Set("Lock-Token", "<"+id+">")
		h.Set("Content-Type", "application/xml; charset=utf-8")
		io.WriteString(w, `<?xml version="1.0" encoding="utf-8"?><D:prop xmlns:D="DAV:"><D:lockdiscovery><D:activelock><D:locktype><D:write/></D:locktype><D:lockscope><D:exclusive/></D:lockscope><D:depth>infinity</D:depth><D:timeout>Second-`+
			strconv.Itoa(int((10*time.Minute).Seconds()))+`</D:timeout><D:locktoken><D:href>`+id+`</D:href></D:locktoken></D:activelock></D:lockdiscovery></D:prop>`)
	case "UNLOCK":
		w.WriteHeader(204)
	default:
		http.Error(w, "not that", 405)
	}
}

func uuid() string {
	t := token(16)
	return t[:8] + "-" + t[8:12] + "-4" + t[13:16] + "-a" + t[17:20] + "-" + t[20:]
}

func davSend(w http.ResponseWriter, code int, v any) {
	b, err := xml.Marshal(v)
	if err != nil {
		http.Error(w, "that went wrong", 500)
		return
	}
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	w.WriteHeader(code)
	io.WriteString(w, xml.Header)
	w.Write(b)
}
