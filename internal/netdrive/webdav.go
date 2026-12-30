package netdrive

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/netip"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/Edx-X11/edx-cloud/internal/nearby"
)

type dav struct {
	c    Config
	base *url.URL
	web  *http.Client
}

func newDAV(c Config, u *url.URL) *dav {
	u.Path = strings.TrimSuffix(u.Path, "/") + "/"
	u.RawPath, u.RawQuery, u.Fragment = "", "", ""
	return &dav{c, u, &http.Client{Transport: &http.Transport{DialContext: dialer.DialContext, TLSClientConfig: c.verify(u.Hostname()), TLSHandshakeTimeout: 10 * time.Second,
		ResponseHeaderTimeout: 2 * time.Minute, IdleConnTimeout: time.Minute, MaxIdleConnsPerHost: 4, DisableCompression: true,
		Proxy: func(r *http.Request) (*url.URL, error) {
			h := r.URL.Hostname()
			if ip, err := netip.ParseAddr(h); err == nil && nearby.Local(ip) || h == "localhost" || strings.HasSuffix(h, ".local") || !strings.Contains(h, ".") {
				return nil, nil // a proxy couldn't reach it
			}
			return http.ProxyFromEnvironment(r)
		}},
		// a redirect would take the password somewhere nobody agreed to
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

func (d *dav) url(p string, dir bool) string {
	s := d.base.String() + escape(p)
	if dir && !strings.HasSuffix(s, "/") {
		s += "/"
	}
	return s
}

func (d *dav) do(ctx context.Context, method, u string, body io.Reader, size int64, head ...string) (*http.Response, error) {
	r, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return nil, err
	}
	if body != nil {
		r.ContentLength = size
		if size == 0 {
			r.Body = http.NoBody
		}
	}
	for i := 0; i+1 < len(head); i += 2 {
		r.Header.Set(head[i], head[i+1])
	}
	if d.c.User != "" {
		r.SetBasicAuth(d.c.User, d.c.Password)
	}
	res, err := d.web.Do(r)
	if err != nil {
		var s Stranger
		if errors.As(err, &s) {
			return nil, s
		}
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return nil, fmt.Errorf("the drive can't be reached: %w", err)
	}
	if res.StatusCode < 300 {
		return res, nil
	}
	res.Body.Close()
	switch c := res.StatusCode; {
	case c == 401:
		err = errors.New("the drive didn't accept that name and password")
	case c == 403:
		err = fs.ErrPermission
	case c == 404 || c == 409:
		err = fs.ErrNotExist
	case c == 405 && method == "MKCOL" || c == 412:
		err = fs.ErrExist
	case c == 507 || c == 413:
		err = errors.New("the drive has no room for that")
	case c < 400:
		err = errors.New("the drive has moved: check its address" + map[bool]string{true: ", which it says is now " + res.Header.Get("Location")}[res.Header.Get("Location") != ""])
	default:
		err = errors.New("the drive said " + res.Status)
	}
	return nil, err
}

func (d *dav) close(res *http.Response, err error) error {
	if err == nil {
		io.Copy(io.Discard, io.LimitReader(res.Body, 1<<16))
		res.Body.Close()
	}
	return err
}

type multistatus struct {
	List []struct {
		Href string `xml:"href"`
		Stat []struct {
			Status string `xml:"status"`
			Prop   struct {
				Size int64  `xml:"getcontentlength"`
				Mod  string `xml:"getlastmodified"`
				Type struct {
					Folder *struct{} `xml:"collection"`
				} `xml:"resourcetype"`
			} `xml:"prop"`
		} `xml:"propstat"`
	} `xml:"response"`
}

const wanted = `<?xml version="1.0" encoding="utf-8"?><propfind xmlns="DAV:"><prop><resourcetype/><getcontentlength/><getlastmodified/></prop></propfind>`

func (d *dav) find(ctx context.Context, u, depth string) (self *Entry, kids []Entry, err error) {
	res, err := d.do(ctx, "PROPFIND", u, strings.NewReader(wanted), int64(len(wanted)), "Depth", depth, "Content-Type", "application/xml")
	if err != nil {
		return nil, nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != 207 {
		return nil, nil, errors.New("there's no WebDAV drive at that address")
	}
	var m multistatus
	if err := xml.NewDecoder(io.LimitReader(res.Body, 256<<20)).Decode(&m); err != nil {
		return nil, nil, errors.New("the drive's answer can't be read")
	}
	asked, _ := url.Parse(u)
	top := path.Clean("/" + asked.Path)
	for _, r := range m.List {
		h, err := url.Parse(r.Href)
		if err != nil {
			continue
		}
		at := path.Clean("/" + h.Path)
		e := Entry{Name: path.Base(at)}
		for _, s := range r.Stat {
			if s.Status != "" && !strings.Contains(s.Status, " 200") {
				continue
			}
			e.Dir = e.Dir || s.Prop.Type.Folder != nil
			if s.Prop.Size > 0 {
				e.Size = s.Prop.Size
			}
			if t, err := http.ParseTime(s.Prop.Mod); err == nil {
				e.Mod = t
			}
		}
		if e.Dir {
			e.Size = 0
		}
		if at == top {
			self = &e
		} else if path.Dir(at) == top && e.Name != "/" && !strings.ContainsAny(e.Name, "/\\\x00") {
			kids = append(kids, e) // and nothing from anywhere else, whatever the server says
		}
	}
	return self, kids, nil
}

func (d *dav) List(ctx context.Context, p string) ([]Entry, error) {
	_, l, err := d.find(ctx, d.url(p, true), "1")
	return l, err
}

func (d *dav) Stat(ctx context.Context, p string) (Entry, error) {
	e, _, err := d.find(ctx, d.url(p, p == "."), "0")
	if err != nil {
		return Entry{}, err
	}
	if e == nil {
		return Entry{}, fs.ErrNotExist
	}
	return *e, nil
}

func (d *dav) Open(ctx context.Context, p string, from int64) (io.ReadCloser, int64, error) {
	var head []string
	if from > 0 {
		head = []string{"Range", fmt.Sprintf("bytes=%d-", from)}
	}
	res, err := d.do(ctx, "GET", d.url(p, false), nil, 0, head...)
	if err != nil {
		return nil, 0, err
	}
	size := res.ContentLength
	if from > 0 && res.StatusCode != 206 { // it sent the whole thing
		if _, err := io.CopyN(io.Discard, res.Body, from); err != nil {
			res.Body.Close()
			return nil, 0, err
		}
		if size >= 0 {
			size -= from
		}
	}
	return res.Body, size, nil
}

func (d *dav) Put(ctx context.Context, p string, size int64, r io.Reader) error {
	head := []string{"Content-Type", "application/octet-stream"}
	if t, ok := ctx.Value(dated{}).(time.Time); ok && t.Unix() > 0 {
		head = append(head, "X-OC-Mtime", strconv.FormatInt(t.Unix(), 10))
	}
	return d.close(d.do(ctx, "PUT", d.url(p, false), io.NopCloser(r), size, head...))
}

type dated struct{}

// Dated says how old the file being put is, for drives that can remember it.
func Dated(ctx context.Context, t time.Time) context.Context {
	return context.WithValue(ctx, dated{}, t)
}

func (d *dav) Mkdir(ctx context.Context, p string) error {
	err := d.close(d.do(ctx, "MKCOL", d.url(p, true), nil, 0))
	if errors.Is(err, fs.ErrNotExist) && path.Dir(p) != "." { // the folder it goes in isn't there either
		if err := d.Mkdir(ctx, path.Dir(p)); err != nil {
			return err
		}
		return d.close(d.do(ctx, "MKCOL", d.url(p, true), nil, 0))
	}
	return err
}

func (d *dav) Rename(ctx context.Context, from, to string) error {
	e, err := d.Stat(ctx, from)
	if err != nil {
		return err
	}
	return d.close(d.do(ctx, "MOVE", d.url(from, e.Dir), nil, 0, "Destination", d.url(to, e.Dir), "Overwrite", "F"))
}

func (d *dav) Delete(ctx context.Context, p string) error {
	return d.close(d.do(ctx, "DELETE", d.url(p, false), nil, 0))
}
