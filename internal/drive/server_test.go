package drive

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func init() { rounds = 1000 }

type client struct {
	t *testing.T
	*http.Client
	base string
}

func (c *client) raw(method, p string, body io.Reader, head ...string) *http.Response {
	c.t.Helper()
	r, err := http.NewRequest(method, c.base+p, body)
	if err != nil {
		c.t.Fatal(err)
	}
	r.Header.Set("X-EDX", "1")
	for i := 0; i+1 < len(head); i += 2 {
		if head[i+1] == "" {
			r.Header.Del(head[i])
		} else {
			r.Header.Set(head[i], head[i+1])
		}
	}
	res, err := c.Do(r)
	if err != nil {
		c.t.Fatal(err)
	}
	c.t.Cleanup(func() { res.Body.Close() })
	return res
}

// must makes a call, wants a status, and gives back the answer.
func (c *client) must(code int, method, p string, body any) string {
	c.t.Helper()
	var r io.Reader
	switch b := body.(type) {
	case nil:
	case string:
		r = strings.NewReader(b)
	default:
		j, _ := json.Marshal(b)
		r = bytes.NewReader(j)
	}
	res := c.raw(method, p, r)
	b, _ := io.ReadAll(res.Body)
	if res.StatusCode != code {
		c.t.Fatalf("%s %s: %d %s, wanted %d", method, p, res.StatusCode, b, code)
	}
	return string(b)
}

type m = map[string]any

func newClient(t *testing.T, s *httptest.Server) *client {
	jar, _ := cookiejar.New(nil)
	c := *s.Client()
	c.Jar = jar
	return &client{t, &c, s.URL}
}

type world struct {
	*App
	t      *testing.T
	files  string
	loc    string
	here   *client
	remote *httptest.Server
	local  *httptest.Server
}

func start(t *testing.T) *world {
	t.Helper()
	d := t.TempDir()
	files := filepath.Join(d, "files")
	a, err := New(Options{Dir: filepath.Join(d, "data"), Files: files, NoLAN: true})
	if err != nil {
		t.Fatal(err)
	}
	w := &world{App: a, t: t, files: files, loc: a.cfg.Locations[0].ID}
	w.local = httptest.NewServer(a.handler(true))
	w.remote = httptest.NewTLSServer(a.handler(false))
	t.Cleanup(func() {
		a.events.close()
		w.local.Close()
		w.remote.Close()
		for _, s := range a.stores { // Windows won't delete an open folder
			if f, ok := s.(*folder); ok {
				f.root.Close()
			}
		}
		a.staging.root.Close()
	})
	w.here = newClient(t, w.local)
	w.here.must(200, "GET", "/open?token="+a.openToken, nil)
	return w
}

func (w *world) write(name, text string) {
	p := filepath.Join(w.files, filepath.FromSlash(name))
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		w.t.Fatal(err)
	}
}
func (w *world) read(name string) string {
	b, _ := os.ReadFile(filepath.Join(w.files, filepath.FromSlash(name)))
	return string(b)
}
func (w *world) user(name, pass string, admin bool, access m) *client {
	w.t.Helper()
	w.here.must(200, "POST", "/api/users", m{"name": name, "password": pass, "admin": admin, "access": access})
	c := newClient(w.t, w.remote)
	c.must(200, "POST", "/api/login", m{"name": name, "password": pass})
	return c
}
func (w *world) at(p string, more ...string) string {
	v := url.Values{"loc": {w.loc}, "path": {p}}
	for i := 0; i+1 < len(more); i += 2 {
		v.Add(more[i], more[i+1])
	}
	return "?" + v.Encode()
}

func TestSignIn(t *testing.T) {
	w := start(t)
	w.write("a.txt", "hello")
	out := newClient(t, w.remote)
	out.must(401, "GET", "/api/state", nil)
	out.must(401, "POST", "/api/users", m{"name": "x", "password": "password1", "admin": true})
	out.must(404, "GET", "/open?token="+w.openToken, nil) // the owner's way in is for this computer only
	// this computer's cookie is worth nothing outside
	u, _ := url.Parse(w.local.URL)
	for _, c := range w.here.Jar.Cookies(u) {
		if r := out.raw("GET", "/api/state", nil, "Cookie", c.Name+"="+c.Value); r.StatusCode != 401 {
			t.Error("the owner's cookie works from outside")
		}
	}
	bad := newClient(t, w.local)
	bad.must(200, "GET", "/open?token=wrong", nil)
	bad.must(401, "GET", "/api/state", nil)
	// a page elsewhere that points its own name at 127.0.0.1
	r, _ := http.NewRequest("GET", w.local.URL+"/api/hello", nil)
	r.Host = "evil.example"
	if res, err := http.DefaultClient.Do(r); err != nil || res.StatusCode != 421 {
		t.Error("answers to another name", err)
	}
	w.here.must(400, "POST", "/api/users", m{"name": "Rose", "password": "short", "admin": true})
	w.here.must(400, "POST", "/api/users", m{"name": "Rose", "password": "long enough", "admin": false})
	w.here.must(400, "POST", "/api/settings", m{"anywhere": true}) // no password yet
	rose := w.user("Rose", "long enough", true, nil)
	rose.must(200, "GET", "/api/list"+w.at(""), nil)
	// other sites can't act as her
	if r := rose.raw("POST", "/api/delete", strings.NewReader("{}"), "X-EDX", ""); r.StatusCode != 403 {
		t.Error("no header, but", r.Status)
	}
	// a new password signs everyone out
	w.here.must(200, "POST", "/api/users", m{"was": "Rose", "name": "Rose", "password": "another one", "admin": true})
	rose.must(401, "GET", "/api/state", nil)
	w.here.must(400, "POST", "/api/users", m{"was": "Rose", "name": "Rose", "admin": false}) // somebody has to be an admin
	// guessing gets slow
	for range 5 {
		out.must(401, "POST", "/api/login", m{"name": "Rose", "password": "guess"})
	}
	out.must(429, "POST", "/api/login", m{"name": "Rose", "password": "another one"})
	b, _ := os.ReadFile(filepath.Join(w.dir, "config.json"))
	if bytes.Contains(b, []byte("another one")) {
		t.Error("a password is stored as it is")
	}
	if i, _ := os.Stat(filepath.Join(w.dir, "config.json")); runtime.GOOS != "windows" && i.Mode().Perm() != 0o600 {
		t.Error("others can read the settings:", i.Mode())
	}
}

func TestAccess(t *testing.T) {
	w := start(t)
	w.write("a.txt", "hello")
	other := t.TempDir()
	os.WriteFile(filepath.Join(other, "secret.txt"), []byte("no"), 0o644)
	var id string
	json.Unmarshal([]byte(w.here.must(200, "POST", "/api/locations", m{"path": other, "name": "Private"})), &id)
	t.Cleanup(func() { w.stores[id].(*folder).root.Close() })
	w.user("Admin", "password", true, nil)
	c := w.user("Reader", "password", false, m{w.loc: "read"})
	c.must(200, "GET", "/api/file"+w.at("a.txt"), nil)
	if s := c.must(200, "GET", "/api/state", nil); strings.Contains(s, "Private") || strings.Contains(s, filepath.Base(other)) || strings.Contains(s, "fingerprint") {
		t.Error("told too much:", s)
	}
	for _, x := range []struct {
		method, p string
		body      any
	}{
		{"GET", "/api/list?loc=" + id, nil}, {"GET", "/api/file?path=secret.txt&loc=" + id, nil}, {"GET", "/api/zip?path=.&loc=" + id, nil}, {"GET", "/api/thumb?path=secret.txt&loc=" + id, nil},
		{"GET", "/api/usage?loc=" + id, nil}, {"GET", "/api/search?q=s&loc=" + id, nil}, {"GET", "/api/duplicates?loc=" + id, nil}, {"GET", "/api/bin?loc=" + id, nil},
		{"POST", "/api/mkdir" + w.at("new"), m{}}, {"PUT", "/api/upload" + w.at("b.txt", "id", "1", "offset", "0", "total", "1"), "x"}, {"POST", "/api/delete", m{"loc": w.loc, "paths": []string{"a.txt"}}},
		{"POST", "/api/rename", m{"loc": w.loc, "path": "a.txt", "name": "b.txt"}}, {"POST", "/api/move", m{"loc": w.loc, "paths": []string{"a.txt"}, "to": w.loc, "dir": "x"}},
		{"POST", "/api/move", m{"loc": id, "copy": true, "paths": []string{"secret.txt"}, "to": w.loc}}, {"POST", "/api/shares", m{"loc": w.loc, "path": "a.txt"}}, {"POST", "/api/bin" + w.at(""), m{"ids": []string{"x"}}},
		{"GET", "/api/devices", nil}, {"POST", "/api/devices/scan", m{}}, {"POST", "/api/code/send", m{}}, {"POST", "/api/code/receive", m{}}, {"POST", "/api/settings", m{"name": "x"}}, {"POST", "/api/users", m{}},
		{"POST", "/api/users/remove", m{"name": "Admin"}}, {"GET", "/api/folders", nil}, {"GET", "/api/clouds", nil}, {"POST", "/api/locations", m{"path": "/"}}, {"POST", "/api/locations/remove", m{"id": id}}, {"POST", "/api/clouds/connect", m{}},
	} {
		c.must(403, x.method, x.p, x.body)
	}
	if w.read("a.txt") != "hello" {
		t.Error("changed")
	}
}

func TestPaths(t *testing.T) {
	w := start(t)
	w.write("in/a.txt", "inside")
	os.WriteFile(filepath.Join(filepath.Dir(w.files), "out.txt"), []byte("outside"), 0o644)
	for _, p := range []string{"../out.txt", "in/../../out.txt", "/../out.txt", "..\\out.txt", "in/a.txt/../../../out.txt", hidden, hidden + "/bin", strings.ToUpper(hidden) + "/x", "a\x00b"} {
		if s := w.here.raw("GET", "/api/file"+w.at(p), nil); s.StatusCode == 200 {
			b, _ := io.ReadAll(s.Body)
			t.Errorf("%q opened: %s", p, b)
		}
	}
	if runtime.GOOS != "windows" {
		os.Symlink(filepath.Dir(w.files), filepath.Join(w.files, "way-out"))
		os.Symlink("in", filepath.Join(w.files, "way-in"))
		w.here.must(400, "GET", "/api/file"+w.at("way-out/nothing.txt"), nil)
		if r := w.here.raw("GET", "/api/file"+w.at("way-out/out.txt"), nil); r.StatusCode == 200 {
			t.Error("a link leads outside")
		}
		w.here.must(200, "GET", "/api/file"+w.at("way-in/a.txt"), nil)
		if s := w.here.must(200, "GET", "/api/list"+w.at(""), nil); strings.Contains(s, "way-out") || !strings.Contains(s, "way-in") {
			t.Error(s)
		}
	}
	for _, n := range []string{"", ".", "..", "a/b", "a\\b", hidden} {
		if r := w.here.raw("POST", "/api/rename", strings.NewReader(fmt.Sprintf(`{"loc":%q,"path":"in/a.txt","name":%q}`, w.loc, n))); r.StatusCode == 200 {
			t.Errorf("renamed to %q", n)
		}
	}
}

// The settings hold password hashes and keys: a location that has them inside mustn't give them away.
func TestOwnSettingsStayPrivate(t *testing.T) {
	w := start(t)
	w.write("x", "")
	home := filepath.Dir(w.dir)
	if runtime.GOOS != "windows" {
		os.Symlink("data", filepath.Join(home, "sneaky"))
	}
	w.here.must(400, "POST", "/api/locations", m{"path": w.dir})
	w.here.must(400, "POST", "/api/locations", m{"path": filepath.Join(w.dir, "staging")})
	var id string
	json.Unmarshal([]byte(w.here.must(200, "POST", "/api/locations", m{"path": home, "name": "Home"})), &id)
	t.Cleanup(func() { w.stores[id].(*folder).root.Close() })
	if s := w.here.must(200, "GET", "/api/list?loc="+id, nil); strings.Contains(s, `"data"`) || strings.Contains(s, "sneaky") {
		t.Error("shown:", s)
	}
	for _, p := range []string{"data/config.json", "data", "sneaky/config.json", "files/../data/config.json"} {
		if r := w.here.raw("GET", "/api/file?loc="+id+"&path="+p, nil); r.StatusCode == 200 {
			t.Error(p, "can be read")
		}
		if r := w.here.raw("GET", "/api/zip?loc="+id+"&path="+p, nil); r.StatusCode == 200 {
			t.Error(p, "can be zipped")
		}
	}
	w.here.must(403, "POST", "/api/rename", m{"loc": id, "path": "data", "name": "d"})
	w.here.must(403, "POST", "/api/delete", m{"loc": id, "paths": []string{"data"}})
	w.here.must(403, "PUT", "/api/upload?loc="+id+"&path=data/config.json&id=1&offset=0&total=2&exists=replace", "{}")
	if s := w.here.must(200, "GET", "/api/search?q=config&loc="+id, nil); s != "[]\n" {
		t.Error(s)
	}
	b, _ := io.ReadAll(w.here.raw("GET", "/api/zip?loc="+id+"&path=.", nil).Body)
	z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range z.File {
		if strings.Contains(f.Name, "config") {
			t.Error("zipped", f.Name)
		}
	}
}

func TestFiles(t *testing.T) {
	w := start(t)
	c := w.here
	up := func(p, text, exists string) string {
		return c.must(200, "PUT", "/api/upload"+w.at(p, "id", p, "offset", "0", "total", fmt.Sprint(len(text)), "exists", exists), text)
	}
	up("Fotos été/café ☕.txt", "one", "keep")
	if got := c.must(200, "GET", "/api/file"+w.at("Fotos été/café ☕.txt"), nil); got != "one" {
		t.Error(got)
	}
	if s := up("Fotos été/café ☕.txt", "two", "keep"); !strings.Contains(s, "(2)") {
		t.Error(s)
	}
	up("Fotos été/café ☕.txt", "three", "replace")
	if w.read("Fotos été/café ☕.txt") != "three" || w.read("Fotos été/café ☕ (2).txt") != "two" {
		t.Error("wrong contents")
	}
	up("empty", "", "keep")
	c.must(409, "PUT", "/api/upload"+w.at("empty", "id", "9", "offset", "0", "total", "0", "exists", "fail"), "")
	// what was replaced is in the bin, and comes back beside the new one
	var bin []Binned
	json.Unmarshal([]byte(c.must(200, "GET", "/api/bin"+w.at(""), nil)), &bin)
	if len(bin) != 1 {
		t.Fatal(bin)
	}
	c.must(200, "POST", "/api/bin"+w.at(""), m{"ids": []string{bin[0].ID}, "restore": true})
	if w.read("Fotos été/café ☕ (3).txt") != "one" {
		t.Error("not restored")
	}
	for _, id := range []string{"..", "../uploads", "", "a/b"} {
		c.must(404, "POST", "/api/bin"+w.at(""), m{"ids": []string{id}})
	}
	// in pieces, with a lost connection in the middle
	big := make([]byte, 300_000)
	rand.Read(big)
	at := func(off, end int) string {
		return c.must(200, "PUT", "/api/upload"+w.at("big.bin", "id", "b", "offset", fmt.Sprint(off), "total", fmt.Sprint(len(big))), string(big[off:end]))
	}
	at(0, 100_000)
	if s := c.must(200, "GET", "/api/upload"+w.at("", "id", "b"), nil); !strings.Contains(s, "100000") {
		t.Error(s)
	}
	if r := c.raw("PUT", "/api/upload"+w.at("big.bin", "id", "b", "offset", "200000", "total", "300000"), strings.NewReader("x")); r.StatusCode != 409 {
		t.Error("a gap was allowed")
	}
	at(50_000, 220_000)
	at(220_000, 300_000)
	if w.read("big.bin") != string(big) {
		t.Error("the pieces don't add up")
	}
	if r := c.raw("GET", "/api/file"+w.at("big.bin"), nil, "Range", "bytes=10-19"); r.StatusCode != 206 {
		t.Error(r.Status)
	} else if b, _ := io.ReadAll(r.Body); !bytes.Equal(b, big[10:20]) {
		t.Error("wrong part")
	}
	c.must(200, "POST", "/api/mkdir"+w.at("deep/er"), m{})
	c.must(409, "POST", "/api/mkdir"+w.at("deep"), m{})
	c.must(200, "POST", "/api/move", m{"loc": w.loc, "paths": []string{"big.bin", "Fotos été"}, "to": w.loc, "dir": "deep/er"})
	c.must(400, "POST", "/api/move", m{"loc": w.loc, "paths": []string{"deep"}, "to": w.loc, "dir": "deep/er"})
	c.must(200, "POST", "/api/move", m{"loc": w.loc, "paths": []string{"deep"}, "to": w.loc, "dir": "", "copy": true})
	if w.read("deep/er/big.bin") != string(big) || w.read("deep (2)/er/big.bin") != string(big) || w.read("big.bin") != "" {
		t.Error("moving or copying went wrong")
	}
	c.must(409, "POST", "/api/rename", m{"loc": w.loc, "path": "deep", "name": "deep (2)"})
	c.must(200, "POST", "/api/rename", m{"loc": w.loc, "path": "empty", "name": "Empty"})
	var dup []Same
	json.Unmarshal([]byte(c.must(200, "GET", "/api/duplicates"+w.at(""), nil)), &dup)
	if len(dup) != 1 || len(dup[0].Files) != 2 {
		t.Error("duplicates:", dup)
	}
	var u Usage
	json.Unmarshal([]byte(c.must(200, "GET", "/api/usage"+w.at(""), nil)), &u)
	if u.Files != 9 || u.Total < 600_000 || u.Disk == 0 || u.Inside[0].Size != 300_011 && u.Inside[0].Size < 300_000 {
		t.Errorf("%+v", u)
	}
	if s := c.must(200, "GET", "/api/search"+w.at("", "q", "CAFÉ (2)"), nil); strings.Count(s, "path") != 2 {
		t.Error(s)
	}
	b, _ := io.ReadAll(c.raw("GET", "/api/zip?loc="+w.loc+"&path=deep&path=Empty", nil).Body)
	z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil || len(z.File) != 5 {
		t.Fatal(err, len(z.File))
	}
	c.must(200, "POST", "/api/delete", m{"loc": w.loc, "paths": []string{"deep"}})
	c.must(400, "POST", "/api/delete", m{"loc": w.loc, "paths": []string{""}})
	c.must(404, "GET", "/api/list"+w.at("deep"), nil)
}

// Files are other people's work: none may run as part of the site.
func TestFilesCantRun(t *testing.T) {
	w := start(t)
	w.write("evil.html", "<script>alert(1)</script>")
	w.write("evil.svg", "<svg xmlns='http://www.w3.org/2000/svg'><script>alert(1)</script></svg>")
	for p, ct := range map[string]string{"evil.html": "text/plain; charset=utf-8", "evil.svg": "image/svg+xml"} {
		h := w.here.raw("GET", "/api/file"+w.at(p, "view", "1"), nil).Header
		if h.Get("Content-Type") != ct || !strings.HasPrefix(h.Get("Content-Security-Policy"), "sandbox;") || h.Get("X-Content-Type-Options") != "nosniff" {
			t.Error(p, h)
		}
		if h := w.here.raw("GET", "/api/file"+w.at(p), nil).Header; !strings.HasPrefix(h.Get("Content-Disposition"), "attachment") {
			t.Error(p, h)
		}
	}
}

func TestThumbs(t *testing.T) {
	w := start(t)
	pic := image.NewRGBA(image.Rect(0, 0, 1000, 500))
	for x := range 1000 {
		for y := range 500 {
			pic.Set(x, y, color.RGBA{uint8(x / 4), 0, 0, 255})
		}
	}
	var b bytes.Buffer
	jpeg.Encode(&b, pic, nil)
	exif := append([]byte("Exif\x00\x00II*\x00\x08\x00\x00\x00\x01\x00\x12\x01\x03\x00\x01\x00\x00\x00\x06\x00\x00\x00"), 0, 0, 0, 0)
	j := append([]byte{0xff, 0xd8, 0xff, 0xe1, 0, byte(len(exif) + 2)}, append(exif, b.Bytes()[2:]...)...)
	w.write("side.jpg", string(j))
	for range 2 { // made, then remembered
		small, err := jpeg.Decode(strings.NewReader(w.here.must(200, "GET", "/api/thumb"+w.at("side.jpg"), nil)))
		if err != nil || small.Bounds().Dx() != 180 || small.Bounds().Dy() != 360 {
			t.Fatal(err, small.Bounds())
		}
	}
	w.write("not.png", "nonsense")
	w.here.must(404, "GET", "/api/thumb"+w.at("not.png"), nil)
	for i := range len(j) { // cut anywhere, it mustn't fall over
		orientation(j[:min(i, 60)])
	}
}

func TestShares(t *testing.T) {
	w := start(t)
	w.write("album/one.txt", "1")
	w.write("album/sub/two.txt", "2")
	w.write("private.txt", "no")
	c := newClient(t, w.remote)
	share := func(q m) string {
		q["loc"] = w.loc
		var r struct{ ID string }
		json.Unmarshal([]byte(w.here.must(200, "POST", "/api/shares", q)), &r)
		return "/s/" + r.ID
	}
	a := share(m{"path": "album"})
	c.must(200, "GET", a, nil)
	if s := c.must(200, "GET", a+"/list", nil); !strings.Contains(s, "one.txt") {
		t.Error(s)
	}
	c.must(200, "GET", a+"/file?path=sub/two.txt", nil)
	c.must(200, "GET", a+"/zip", nil)
	for _, p := range []string{"../private.txt", "/../private.txt", "sub/../../private.txt"} {
		if r := c.raw("GET", a+"/file?path="+p, nil); r.StatusCode == 200 {
			t.Error(p, "got out of the share")
		}
	}
	c.must(400, "PUT", a+"/upload?path=x&id=0123456789abcdef&offset=0&total=1", "x")
	c.must(404, "GET", "/s/0000/info", nil)
	// with a password
	p := share(m{"path": "album/one.txt", "password": "sesame"})
	c.must(401, "GET", p+"/info", nil)
	c.must(401, "GET", p+"/file", nil)
	c.must(403, "POST", p+"/unlock", m{"password": "no"})
	c.must(200, "POST", p+"/unlock", m{"password": "sesame"})
	if s := c.must(200, "GET", p+"/file", nil); s != "1" {
		t.Error(s)
	}
	// a number of times, however it's asked for
	n := share(m{"path": "album/one.txt", "limit": 2})
	for range 2 {
		if r := c.raw("GET", n+"/file", nil, "Range", "bytes=0-0"); r.StatusCode != 200 {
			t.Error(r.Status)
		}
	}
	c.must(400, "GET", n+"/file", nil)
	c.must(400, "GET", n+"/zip", nil)
	// a drop box takes files and shows nothing
	d := share(m{"path": "album", "upload": true})
	for _, x := range []string{"/list", "/file?path=one.txt", "/zip", "/thumb?path=one.txt"} {
		c.must(400, "GET", d+x, nil)
	}
	for range 2 {
		c.must(200, "PUT", d+"/upload?path=../one.txt&exists=replace&id=0123456789abcdef&offset=0&total=3", "new")
	}
	if w.read("album/one.txt") != "1" || w.read("album/one (2).txt") != "new" || w.read("one.txt") != "" {
		t.Error("the drop box put things in the wrong place")
	}
	// over
	e := share(m{"path": "album", "hours": 1})
	w.mu.Lock()
	w.cfg.Shares[len(w.cfg.Shares)-1].Expires = time.Now().Add(-time.Minute)
	w.mu.Unlock()
	c.must(404, "GET", e+"/info", nil)
	// links stop with whoever made them
	w.user("Admin", "password", true, nil)
	sam := w.user("Sam", "password", false, m{w.loc: "write"})
	var r struct{ ID string }
	json.Unmarshal([]byte(sam.must(200, "POST", "/api/shares", m{"loc": w.loc, "path": "album"})), &r)
	c.must(200, "GET", "/s/"+r.ID+"/info", nil)
	sam.must(400, "POST", "/api/shares/remove", m{"id": strings.TrimPrefix(a, "/s/")})
	w.here.must(200, "POST", "/api/users", m{"was": "Sam", "name": "Sam", "access": m{w.loc: "read"}})
	c.must(404, "GET", "/s/"+r.ID+"/info", nil)
	w.here.must(200, "POST", "/api/shares/remove", m{"id": strings.TrimPrefix(a, "/s/")})
	c.must(404, "GET", a+"/info", nil)
}

func TestDAV(t *testing.T) {
	w := start(t)
	w.write("a b/ü.txt", "hello")
	w.user("Rose", "password", true, nil)
	w.user("Reader", "password", false, m{w.loc: "read"})
	c := newClient(t, w.remote)
	as := func(user, method, p, body string, head ...string) (int, string) {
		t.Helper()
		r := c.raw(method, p, strings.NewReader(body), append([]string{"Authorization", "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":password"))}, head...)...)
		b, _ := io.ReadAll(r.Body)
		return r.StatusCode, string(b)
	}
	if r := c.raw("PROPFIND", "/dav/", nil); r.StatusCode != 401 || r.Header.Get("WWW-Authenticate") == "" {
		t.Error(r.Status)
	}
	is := func(want int, user, method, p, body string, head ...string) string {
		t.Helper()
		n, b := as(user, method, p, body, head...)
		if n != want {
			t.Fatalf("%s %s: %d %s", method, p, n, b)
		}
		return b
	}
	if s := is(207, "Rose", "PROPFIND", "/dav/", "", "Depth", "1"); !strings.Contains(s, "/dav/Files/") {
		t.Error(s)
	}
	if s := is(207, "Rose", "PROPFIND", "/dav/Files/a%20b", "", "Depth", "1"); !strings.Contains(s, "/dav/Files/a%20b/%C3%BC.txt") || !strings.Contains(s, "<D:getcontentlength>5<") {
		t.Error(s)
	}
	if s := is(200, "Rose", "GET", "/dav/Files/a%20b/%C3%BC.txt", ""); s != "hello" {
		t.Error(s)
	}
	is(200, "Rose", "LOCK", "/dav/Files/n.txt", "<x/>")
	is(201, "Rose", "PUT", "/dav/Files/n.txt", "new")
	is(204, "Rose", "PUT", "/dav/Files/n.txt", "newer")
	is(409, "Rose", "PUT", "/dav/Files/none/n.txt", "new")
	is(201, "Rose", "MKCOL", "/dav/Files/dir", "")
	is(405, "Rose", "MKCOL", "/dav/Files/dir", "")
	is(201, "Rose", "MOVE", "/dav/Files/n.txt", "", "Destination", w.remote.URL+"/dav/Files/dir/m.txt")
	is(201, "Rose", "COPY", "/dav/Files/dir", "", "Destination", w.remote.URL+"/dav/Files/dir2")
	is(412, "Rose", "COPY", "/dav/Files/dir", "", "Destination", w.remote.URL+"/dav/Files/dir2", "Overwrite", "F")
	is(403, "Rose", "MOVE", "/dav/Files/dir", "", "Destination", w.remote.URL+"/dav/Files/dir/in")
	is(204, "Rose", "DELETE", "/dav/Files/dir", "")
	is(404, "Rose", "GET", "/dav/Files/dir/m.txt", "")
	if w.read("dir2/m.txt") != "newer" {
		t.Error("not copied")
	}
	is(403, "Reader", "PUT", "/dav/Files/z.txt", "x")
	is(403, "Reader", "DELETE", "/dav/Files/dir2", "")
	is(200, "Reader", "GET", "/dav/Files/dir2/m.txt", "")
	is(404, "Rose", "GET", "/dav/Files/../../out", "")
	// a changed password counts at once
	w.here.must(200, "POST", "/api/users", m{"was": "Reader", "name": "Reader", "password": "different", "access": m{w.loc: "read"}})
	is(401, "Reader", "GET", "/dav/Files/dir2/m.txt", "")
}

func TestCodes(t *testing.T) {
	w := start(t)
	w.write("trip/one.txt", "first")
	w.write("trip/deep/two.txt", "")
	// the certificate the code vouches for has to be the one the server shows
	cert := w.remote.Certificate().Raw
	h := hashBytes(cert)
	w.codes.cert = func() []byte { return h }
	var r struct{ Code string }
	ask := func() {
		json.Unmarshal([]byte(w.here.must(200, "POST", "/api/code/send", m{"loc": w.loc, "paths": []string{"trip"}})), &r)
	}
	ask()
	host := strings.TrimPrefix(w.remote.URL, "https://")
	ctx, stop := context.WithTimeout(context.Background(), 20*time.Second)
	defer stop()
	in, err := Meet(ctx, r.Code, host)
	if err != nil {
		t.Fatal(err)
	}
	to := t.TempDir()
	save, err := SaveInto(to)
	if err != nil {
		t.Fatal(err)
	}
	if err := in.Fetch(ctx, save, nil); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(to, "trip", "one.txt"))
	if string(b) != "first" {
		t.Error(string(b), err)
	}
	if _, err := os.Stat(filepath.Join(to, "trip", "deep", "two.txt")); err != nil {
		t.Error(err)
	}
	if _, err := Meet(ctx, r.Code, host); err == nil {
		t.Error("a code worked twice")
	}
	// wrong words, and only so many of them
	ask()
	n, _, _ := strings.Cut(r.Code, "-")
	for range codeTries {
		if _, err := Meet(ctx, n+"-amber-amber", host); err == nil {
			t.Error("let in with the wrong words")
		}
	}
	if _, err := Meet(ctx, r.Code, host); err == nil {
		t.Error("still answering after too many guesses")
	}
	// somebody in between shows a certificate of their own
	ask()
	w.codes.cert = func() []byte { return make([]byte, 32) }
	if _, err := Meet(ctx, r.Code, host); err == nil {
		t.Error("didn't notice somebody in between")
	}
	if r := newClient(t, w.remote).raw("GET", "/x/file?n=1&i=0&id=", nil); r.StatusCode != 403 {
		t.Error(r.Status)
	}
}

func TestPasswordCommand(t *testing.T) {
	d := t.TempDir()
	if err := SetPassword(Options{Dir: d}, "Rose", "password"); err != nil {
		t.Fatal(err)
	}
	c, err := loadConfig(d)
	if err != nil || !checkPassword(c.Users[0].Password, "password") || checkPassword(c.Users[0].Password, "passwore") || !c.Users[0].Admin {
		t.Error(err, c)
	}
}
