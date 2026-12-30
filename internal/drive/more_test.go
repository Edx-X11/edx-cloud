package drive

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Edx-X11/edx-cloud/internal/netdrive"
)

func (w *world) add(name string) (id, dir string) {
	w.t.Helper()
	dir = w.t.TempDir()
	json.Unmarshal([]byte(w.here.must(200, "POST", "/api/locations", m{"path": dir, "name": name})), &id)
	w.t.Cleanup(func() { w.stores[id].(*folder).root.Close() })
	return
}

// every kind of network drive has to do the same things, with odd names too
func tryDrive(t *testing.T, w *world, c netdrive.Config) {
	d, err := netdrive.New(c)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	_, err = d.List(ctx, ".")
	s, ok := err.(netdrive.Stranger)
	if !ok {
		t.Fatal("went along with a certificate nobody vouches for:", err)
	}
	c.Trust = s.Fingerprint
	if d, err = netdrive.New(c); err != nil {
		t.Fatal(err)
	}
	is := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	big := strings.Repeat("0123456789", 30_000)
	is(d.Mkdir(ctx, "ä b/c#d%20"))
	if d.Mkdir(ctx, "ä b") == nil {
		t.Error("made a folder that's there")
	}
	is(d.Put(ctx, "ä b/c#d%20/big &+.bin", int64(len(big)), strings.NewReader(big)))
	is(d.Put(ctx, "empty", 0, strings.NewReader("")))
	is(d.Put(ctx, "empty", 3, strings.NewReader("now")))
	if w.read("ä b/c#d%20/big &+.bin") != big || w.read("empty") != "now" {
		t.Fatal("not what was sent")
	}
	l, err := d.List(ctx, "ä b/c#d%20")
	is(err)
	if len(l) != 1 || l[0].Name != "big &+.bin" || l[0].Size != int64(len(big)) || time.Since(l[0].Mod) > time.Hour || l[0].Dir {
		t.Error(l)
	}
	n := network{d}
	for from, want := range map[int64]string{0: big, 299_990: "0123456789"} {
		r, size, err := d.Open(ctx, "ä b/c#d%20/big &+.bin", from)
		is(err)
		b := make([]byte, 0, len(big))
		buf := make([]byte, 4096)
		for {
			k, err := r.Read(buf)
			b = append(b, buf[:k]...)
			if err != nil {
				break
			}
		}
		r.Close()
		if string(b) != want || size != int64(len(want)) {
			t.Error("read", len(b), size, "from", from)
		}
	}
	is(d.Rename(ctx, "empty", "ä b/moved"))
	if d.Rename(ctx, "ä b/moved", "ä b/c#d%20") == nil {
		t.Error("replaced a folder")
	}
	if _, err := n.Stat(ctx, "empty"); err == nil {
		t.Error("still there")
	}
	if e, err := n.Stat(ctx, "ä b"); err != nil || !e.Dir {
		t.Error(e, err)
	}
	is(d.Delete(ctx, "ä b"))
	if l, err := d.List(ctx, "."); err != nil || len(l) != 0 {
		t.Error(l, err)
	}
	c.Password = "wrong"
	d, _ = netdrive.New(c)
	if _, err := d.List(ctx, "."); err == nil {
		t.Error("in with the wrong password")
	}
}

func TestWebDAVDrive(t *testing.T) {
	w := start(t)
	w.user("Rose", "password", true, nil)
	tryDrive(t, w, netdrive.Config{URL: w.remote.URL + "/dav/Files", User: "Rose", Password: "password"})
}

func ftpOn(t *testing.T, w *world, plain bool) string {
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	go w.serveFTP(t.Context(), port, plain)
	at := l.Addr().String()
	for range 50 {
		if c, err := net.Dial("tcp", at); err == nil {
			c.Close()
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	return at
}

func TestFTPDrive(t *testing.T) {
	w := start(t)
	w.user("Rose", "password", true, nil)
	at := ftpOn(t, w, false)
	tryDrive(t, w, netdrive.Config{URL: "ftp://" + at + "/Files", User: "Rose", Password: "password"})
	// nothing goes unencrypted unless it's allowed
	c, _ := net.Dial("tcp", at)
	defer c.Close()
	c.Write([]byte("USER Rose\r\nPASS password\r\nPWD\r\n"))
	time.Sleep(300 * time.Millisecond)
	b := make([]byte, 1000)
	n, _ := c.Read(b)
	if s := string(b[:n]); strings.Contains(s, "230") || strings.Contains(s, "257") {
		t.Error(s)
	}
}

func TestFTPAccess(t *testing.T) {
	w := start(t)
	w.write("a.txt", "a")
	w.user("Admin", "password", true, nil)
	w.user("Reader", "password", false, m{w.loc: "read"})
	at := ftpOn(t, w, false)
	c := netdrive.Config{URL: "ftp://" + at, User: "Reader", Password: "password", Trust: netdrive.Fingerprint(w.certs.own.Certificate[0])}
	d, _ := netdrive.New(c)
	ctx := t.Context()
	if l, err := d.List(ctx, "."); err != nil || len(l) != 1 || l[0].Name != "Files" {
		t.Fatal(l, err)
	}
	if d.Put(ctx, "Files/b", 1, strings.NewReader("b")) == nil || d.Delete(ctx, "Files/a.txt") == nil || d.Rename(ctx, "Files/a.txt", "Files/c") == nil || d.Mkdir(ctx, "Files/d") == nil || d.Mkdir(ctx, "e") == nil {
		t.Error("a reader changed something")
	}
	if w.read("a.txt") != "a" {
		t.Error("changed")
	}
	if _, _, err := d.Open(ctx, "../../data/config.json", 0); err == nil {
		t.Error("got out")
	}
}

func TestTwoSteps(t *testing.T) {
	// from RFC 6238, the last six digits
	if s := totp("GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ", 1111111109/30); s != "081804" {
		t.Error(s)
	}
	w := start(t)
	c := w.user("Rose", "password", true, nil)
	var q struct{ Secret string }
	json.Unmarshal([]byte(c.must(200, "POST", "/api/me/totp", m{"do": "start"})), &q)
	c.must(400, "POST", "/api/me/totp", m{"do": "on", "secret": q.Secret, "code": "000000"})
	step := time.Now().Unix() / 30
	var spare []string
	json.Unmarshal([]byte(c.must(200, "POST", "/api/me/totp", m{"do": "on", "secret": q.Secret, "code": totp(q.Secret, step)})), &spare)
	in := newClient(t, w.remote)
	try := func(want int, code string) {
		t.Helper()
		in.must(want, "POST", "/api/login", m{"name": "Rose", "password": "password", "code": code})
	}
	try(428, "")
	try(401, "123")
	now := time.Now().Unix() / 30
	try(200, totp(q.Secret, now))
	try(401, totp(q.Secret, now)) // once each
	try(200, spare[0])
	try(401, spare[0])
	// programs need a password of their own
	dav := func(want int, pass string) {
		t.Helper()
		r := in.raw("PROPFIND", "/dav/", nil, "Authorization", "")
		r.Request.SetBasicAuth("Rose", pass)
		r2, err := in.Do(r.Request)
		if err != nil || r2.StatusCode != want {
			t.Error(err, r2.StatusCode, "wanted", want)
		}
	}
	dav(401, "password")
	var app string
	json.Unmarshal([]byte(c.must(200, "POST", "/api/me/apps", m{"name": "Finder"})), &app)
	dav(207, app)
	in.must(401, "POST", "/api/login", m{"name": "Rose", "password": app}) // and it's no use on the page
	s := c.must(200, "GET", "/api/state", nil)
	if strings.Contains(s, q.Secret) || strings.Contains(s, "hash") {
		t.Error("told too much:", s)
	}
	c.must(400, "POST", "/api/me/totp", m{"do": "off", "password": "wrong"})
	c.must(200, "POST", "/api/me/totp", m{"do": "off", "password": "password"})
	if s := w.here.must(200, "GET", "/api/activity", nil); !strings.Contains(s, "couldn't sign in") || !strings.Contains(s, "app password for Finder") {
		t.Error(s)
	}
}

func TestSync(t *testing.T) {
	w := start(t)
	a, da := w.add("Left")
	b, db := w.add("Right")
	put := func(dir, name, text string, ago time.Duration) {
		p := filepath.Join(dir, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(text), 0o644)
		at := time.Now().Add(-ago)
		os.Chtimes(p, at, at)
	}
	get := func(dir, name string) string { x, _ := os.ReadFile(filepath.Join(dir, name)); return string(x) }
	count := func(dir string) int {
		n := 0
		filepath.WalkDir(dir, func(p string, d os.DirEntry, _ error) error {
			if d.IsDir() && d.Name() == hidden {
				return filepath.SkipDir
			}
			if !d.IsDir() {
				n++
			}
			return nil
		})
		return n
	}
	w.cfg.Jobs = []Job{{ID: "j", Name: "Both", A: Place{a, ""}, B: Place{b, "in"}, Mode: "both"}}
	db = filepath.Join(db, "in")
	run := func(force bool) error { t.Helper(); return w.runJob(context.Background(), "j", force) }
	said := func() string { return w.cfg.Jobs[0].Said }
	must := func() {
		t.Helper()
		if err := run(false); err != nil || w.cfg.Jobs[0].Bad {
			t.Fatal(err, said())
		}
	}
	put(da, "one", "1", time.Hour)
	put(da, "deep/two", "2", time.Hour)
	put(da, "same", "same", time.Hour)
	put(db, "same", "same", 2*time.Hour)
	put(db, "three", "3", time.Hour)
	must()
	if get(db, "one") != "1" || get(db, "deep/two") != "2" || get(da, "three") != "3" || count(da) != 4 || count(db) != 4 {
		t.Fatal("not in step:", said())
	}
	must()
	if said() != "everything matches" {
		t.Error("busy with nothing:", said())
	}
	// a change each way, one deleted on each side
	put(da, "one", "1 new", 0)
	put(db, "deep/two", "2 new", 0)
	os.Remove(filepath.Join(da, "same"))
	os.Remove(filepath.Join(db, "three"))
	must()
	if get(db, "one") != "1 new" || get(da, "deep/two") != "2 new" || count(da) != 2 || count(db) != 2 {
		t.Error(said())
	}
	// both changed: both kept, the newer by name
	put(da, "one", "left", time.Minute)
	put(db, "one", "right!", 0)
	must()
	if get(da, "one") != "right!" || get(db, "one") != "right!" || count(da) != 3 || count(db) != 3 {
		t.Error(said(), get(da, "one"), count(da), count(db))
	}
	l, _ := filepath.Glob(filepath.Join(db, "one (older*"))
	if len(l) != 1 || get("", l[0]) != "left" {
		t.Error(l)
	}
	// deleted here, changed there: the change wins
	os.Remove(filepath.Join(da, "one"))
	put(db, "one", "still wanted", 0)
	must()
	if get(da, "one") != "still wanted" {
		t.Error("a change was lost")
	}
	// a side that has emptied itself doesn't empty the other
	for _, n := range []string{"p", "q", "r", "s"} {
		put(da, n, n, time.Hour)
	}
	must()
	es, _ := os.ReadDir(da)
	for _, e := range es {
		if e.Name() != hidden {
			os.RemoveAll(filepath.Join(da, e.Name()))
		}
	}
	if err := run(false); err == nil || count(db) != 7 || !w.cfg.Jobs[0].Hold {
		t.Error("deleted everything:", err, count(db))
	}
	if err := run(true); err != nil || count(db) != 0 {
		t.Error(err, count(db))
	}
	if len(w.stores[b].(*folder).binned()) < 7 {
		t.Error("it should all be in the bin")
	}
	// a backup only ever adds
	w.cfg.Jobs[0] = Job{ID: "j", A: Place{a, ""}, B: Place{b, "in"}, Mode: "backup"}
	os.Remove(w.syncFile("j"))
	put(da, "x", "x", time.Hour)
	put(db, "extra", "e", time.Hour)
	must()
	os.Remove(filepath.Join(da, "x"))
	must()
	if get(db, "x") != "x" || get(db, "extra") != "e" || count(da) != 0 {
		t.Error("a backup deleted something, or came back")
	}
	w.here.must(400, "POST", "/api/sync", m{"a": m{"loc": a}, "b": m{"loc": a, "path": "in"}, "mode": "both"})
	w.here.must(400, "POST", "/api/sync", m{"a": m{"loc": a}, "b": m{"loc": a}, "mode": "backup"})
}

func TestNetworkLocation(t *testing.T) {
	far, near := start(t), start(t)
	far.write("song.mp3", "0123456789")
	far.user("Rose", "password", true, nil)
	q := m{"name": "Attic", "url": far.remote.URL + "/dav/Files/", "user": "Rose", "password": "password"}
	var s struct{ Fingerprint string }
	json.Unmarshal([]byte(near.here.must(428, "POST", "/api/net", q)), &s)
	q["trust"] = s.Fingerprint
	var id string
	json.Unmarshal([]byte(near.here.must(200, "POST", "/api/net", q)), &id)
	if s := near.here.must(200, "GET", "/api/list?loc="+id, nil); !strings.Contains(s, "song.mp3") {
		t.Error(s)
	}
	if r := near.here.raw("GET", "/api/file?view=1&path=song.mp3&loc="+id, nil, "Range", "bytes=2-4"); r.StatusCode != 206 || r.ContentLength != 3 || r.Header.Get("Content-Range") != "bytes 2-4/10" {
		t.Error(r.Status, r.Header)
	}
	near.here.must(200, "PUT", "/api/upload?path=up.txt&id=1&offset=0&total=2&loc="+id, "hi")
	near.here.must(200, "POST", "/api/move", m{"loc": id, "paths": []string{"song.mp3"}, "to": near.loc, "dir": ""})
	if far.read("up.txt") != "hi" || near.read("song.mp3") != "0123456789" || far.read("song.mp3") != "" {
		t.Error("files went astray")
	}
	if s := near.here.must(200, "GET", "/api/state", nil); strings.Contains(s, `"password":"password"`) {
		t.Error("the page is told the password")
	}
	// the saved password doesn't go to a new address
	near.here.must(400, "POST", "/api/net", m{"id": id, "url": "https://127.0.0.1:1/", "user": "Rose"})
	near.here.must(428, "POST", "/api/net", m{"url": "http://127.0.0.1:1/"})
	near.here.must(400, "POST", "/api/net", m{"url": "file:///etc"})
}

func TestInvites(t *testing.T) {
	w := start(t)
	w.write("a.txt", "hello")
	w.here.must(400, "POST", "/api/users/invite", m{"name": "Sam"}) // somebody has to be in charge first
	rose := w.user("Rose", "password", true, nil)
	inv := func(q m) (s string) {
		json.Unmarshal([]byte(rose.must(200, "POST", "/api/users/invite", q)), &s)
		return
	}
	link := inv(m{"name": "Sam", "access": m{w.loc: "read"}})
	sam := newClient(t, w.remote)
	sam.must(401, "POST", "/api/login", m{"name": "Sam", "password": ""})
	if s := sam.must(200, "POST", "/api/join", m{"token": link}); !strings.Contains(s, "Sam") {
		t.Error(s)
	}
	sam.must(400, "POST", "/api/join", m{"token": link, "password": "short"})
	sam.must(200, "POST", "/api/join", m{"token": link, "password": "my own words"})
	sam.must(200, "GET", "/api/list"+w.at(""), nil)
	sam.must(403, "POST", "/api/users/invite", m{"name": "Pat"})
	sam.must(404, "POST", "/api/join", m{"token": link, "password": "another go"})
	sam.must(404, "POST", "/api/join", m{"token": ""})
	rose.must(400, "POST", "/api/users/invite", m{"name": "sam"})
	// a link for a new password: the old one works until it's used, and then nothing does but the new
	again := inv(m{"name": "Sam", "again": true})
	sam.must(200, "GET", "/api/state", nil)
	other := newClient(t, w.remote)
	other.must(200, "POST", "/api/join", m{"token": again, "password": "brand new words"})
	sam.must(401, "GET", "/api/state", nil)
	// an old one is no good
	late := inv(m{"name": "Sam", "again": true})
	w.mu.Lock()
	w.cfg.user("Sam").Until = time.Now().Add(-time.Minute)
	w.mu.Unlock()
	other.must(404, "POST", "/api/join", m{"token": late, "password": "brand new words"})
	b, _ := os.ReadFile(filepath.Join(w.dir, "config.json"))
	if strings.Contains(string(b), late) {
		t.Error("the link itself is kept")
	}
}

func TestEveryoneNeedsTwoSteps(t *testing.T) {
	w := start(t)
	rose := w.user("Rose", "password", true, nil)
	sam := w.user("Sam", "password", false, m{w.loc: "write"})
	rose.must(400, "POST", "/api/settings", m{"needTOTP": true}) // or she'd shut herself out
	turnOn := func(c *client, who string) {
		t.Helper()
		var q struct{ Secret string }
		json.Unmarshal([]byte(c.must(200, "POST", "/api/me/totp", m{"do": "start", "for": who})), &q)
		c.must(200, "POST", "/api/me/totp", m{"do": "on", "for": who, "secret": q.Secret, "code": totp(q.Secret, time.Now().Unix()/30)})
	}
	turnOn(w.here, "Rose") // the owner at the computer can, for anyone
	rose.must(200, "POST", "/api/settings", m{"needTOTP": true})
	sam.must(403, "GET", "/api/list"+w.at(""), nil)
	sam.must(403, "PUT", "/api/upload"+w.at("x", "id", "1", "offset", "0", "total", "1"), "x")
	if s := sam.must(200, "GET", "/api/state", nil); !strings.Contains(s, `"held":true`) || strings.Contains(s, "locations") {
		t.Error(s)
	}
	if _, err := w.appSignIn(t.Context(), "test", "Sam", "password"); err == nil {
		t.Error("programs get in without")
	}
	turnOn(sam, "Rose") // naming somebody else changes only his own
	if w.cfg.user("Sam").TOTP == "" {
		t.Error("it went to the wrong person")
	}
	sam.must(200, "GET", "/api/list"+w.at(""), nil)
	sam.must(400, "POST", "/api/me/totp", m{"do": "off", "password": "password"})
}

func TestSignedInDevices(t *testing.T) {
	w := start(t)
	one := w.user("Rose", "password", true, nil)
	pat := w.user("Pat", "password", true, nil)
	two := newClient(t, w.remote)
	two.must(200, "POST", "/api/login", m{"name": "rose", "password": "password"})
	var l []struct {
		ID   string
		This bool
	}
	json.Unmarshal([]byte(one.must(200, "GET", "/api/me/sessions", nil)), &l)
	if len(l) != 2 || l[0].This == l[1].This {
		t.Fatal(l)
	}
	for _, s := range l {
		pat.must(200, "POST", "/api/me/sessions", m{"id": s.ID}) // not his to end
	}
	two.must(200, "GET", "/api/state", nil)
	one.must(200, "POST", "/api/me/sessions", m{"others": true})
	two.must(401, "GET", "/api/state", nil)
	one.must(200, "GET", "/api/state", nil)
	pat.must(200, "GET", "/api/state", nil)
}

// What Explorer and Finder are given: everything, for whoever has the secret, on this computer only.
func TestAsADisk(t *testing.T) {
	w := start(t)
	w.write("a.txt", "hello")
	w.mu.Lock()
	w.cfg.Mount, w.cfg.MountKey = true, "0123456789abcdef"
	w.mu.Unlock()
	d, err := netdrive.New(netdrive.Config{URL: w.local.URL + w.mountPath(), Plain: true})
	if err != nil {
		t.Fatal(err)
	}
	if l, err := d.List(t.Context(), "."); err != nil || len(l) != 1 || l[0].Name != "Files" {
		t.Fatal(l, err)
	}
	if err := d.Put(t.Context(), "Files/b c.txt", 2, strings.NewReader("hi")); err != nil {
		t.Fatal(err)
	}
	if err := d.Rename(t.Context(), "Files/b c.txt", "Files/d.txt"); err != nil || w.read("d.txt") != "hi" {
		t.Error(err)
	}
	c := newClient(t, w.local)
	for _, p := range []string{"/mnt/wrong/EDX-Drive/", "/mnt//EDX-Drive/", "/mnt/", "/mnt/0123456789abcdef/"} {
		if r := c.raw("PROPFIND", p, nil); r.StatusCode != 404 {
			t.Error(p, r.Status)
		}
	}
	if r := newClient(t, w.remote).raw("PROPFIND", w.mountPath(), nil); r.StatusCode == 207 {
		t.Error("open to other devices")
	}
	w.mu.Lock()
	w.cfg.Mount = false
	w.mu.Unlock()
	if _, err := d.List(t.Context(), "."); err == nil {
		t.Error("still there when it's switched off")
	}
	if s := w.here.must(200, "GET", "/api/state", nil); strings.Contains(s, "0123456789abcdef") {
		t.Error("the page is told the secret")
	}
}

func TestVersions(t *testing.T) {
	for _, x := range []struct {
		a, b string
		want bool
	}{{"v2.0.1", "2.0.0", true}, {"2.0.10", "2.0.9", true}, {"2.1.0", "2.0.99", true}, {"3.0.0", "2.9.9", true}, {"2.0.0", "2.0.0", false}, {"1.9.9", "2.0.0", false}, {"2.0.1", "dev", false}, {"2.0.1", "0.0.7", false}, {"2.0", "1.0.0", false}, {"2.0.-1", "1.0.0", false}, {"", "1.0.0", false}} {
		if newer(x.a, x.b) != x.want {
			t.Error(x)
		}
	}
	for _, x := range [][2]string{{"windows", "amd64"}, {"windows", "arm64"}, {"darwin", "arm64"}, {"linux", "arm"}, {"freebsd", "amd64"}} {
		if assetName(x[0], x[1], false) == "" {
			t.Error(x)
		}
	}
}

func TestSharedFolders(t *testing.T) {
	for in, want := range map[string]string{`\\nas\photos`: "nas photos", "//nas.local/my photos/2024/": "nas.local my photos/2024", "smb://192.168.1.9/x": "192.168.1.9 x", `nas\a$`: "nas a$"} {
		if h, s, err := shareOf(in); err != nil || h+" "+s != want {
			t.Error(in, h, s, err)
		}
	}
	for _, in := range []string{"", "nas", `\\nas`, `\\-x\y`, `\\nas\..`, `\\nas\a\..\b`, "\\\\nas\\a\nb", `\\n as\x`, `\\nas\a"b`} {
		if h, s, err := shareOf(in); err == nil {
			t.Error(in, "was taken as", h, s)
		}
	}
}

func TestFindingNAS(t *testing.T) {
	l := func(s string) string {
		out := ""
		for _, p := range strings.Split(s, ".") {
			out += string(rune(len(p))) + p
		}
		return out + "\x00"
	}
	// an answer as a NAS sends it: PTR with a pointer back, SRV, and TXT with a path
	head := "\x00\x00\x84\x00\x00\x00\x00\x02\x00\x00\x00\x02"
	b := head + l("_smb._tcp.local") + "\x00\x0c\x00\x01\x00\x00\x00\x78\x00\x08\x05Attic\xc0\x0c"
	b += l("_webdavs._tcp.local") + "\x00\x0c\x00\x01\x00\x00\x00\x78" + "\x00\x19" + l("Dav._webdavs._tcp.local")
	b += l("Dav._webdavs._tcp.local") + "\x00\x21\x80\x01\x00\x00\x00\x78\x00\x0a\x00\x00\x00\x00\x13\x8e" + "\x02hi\x00"
	b += l("Dav._webdavs._tcp.local") + "\x00\x10\x80\x01\x00\x00\x00\x78\x00\x0a\x09path=/dav"
	got := parseShared([]byte(b), "192.168.1.9")
	want := []Shared{{"smb", "Attic", "192.168.1.9", 445, ""}, {"https", "Dav", "192.168.1.9", 5006, "/dav"}}
	if len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("%+v", got)
	}
	for i := range len(b) { // whatever arrives, it mustn't fall over
		parseShared([]byte(b[:i]), "x")
		c := []byte(b)
		c[i] ^= 0xff
		parseShared(c, "x")
	}
	if q := question(); len(q) < 60 {
		t.Error(q)
	}
}

// what a phone's files are like: folders nobody may open, dates that matter, and names that differ only in capitals
func TestPhoneSync(t *testing.T) {
	w := start(t)
	a, da := w.add("Phone")
	b, db := w.add("Computer")
	at := time.Now().Add(-1000 * time.Hour).Truncate(time.Second)
	put := func(dir, name, text string) {
		p := filepath.Join(dir, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(text), 0o644)
		os.Chtimes(p, at, at)
	}
	put(da, "DCIM/Camera/1.jpg", "one")
	put(da, "DCIM/Camera/.pending-2.jpg", "half")
	put(da, "DCIM/.thumbnails/1.jpg", "small")
	put(da, "Android/data/app/secret", "s")
	put(da, "Android/media/app/voice", "v")
	w.cfg.Jobs = []Job{{ID: "p", Name: "Phone", A: Place{a, ""}, B: Place{b, "My phone"}, Mode: "both"}}
	real := w.stores[a]
	defer func() { w.stores[a] = real }()
	w.stores[a] = shy{real}
	go1 := func() string {
		w.runJob(context.Background(), "p", false)
		return w.cfg.Jobs[0].Said
	}
	if s := go1(); s != "2 copied across" {
		t.Fatal(s)
	}
	i, err := os.Stat(filepath.Join(db, "My phone/DCIM/Camera/1.jpg"))
	if err != nil || !i.ModTime().Equal(at) {
		t.Error("the photo's date was lost:", err)
	}
	// a folder that closes isn't a folder that was emptied
	w.stores[a] = real
	go1()
	w.stores[a] = shy{real}
	if s := go1(); s != "everything matches" {
		t.Error(s)
	}
	if _, err := os.Stat(filepath.Join(db, "My phone/Android/data/app/secret")); err != nil {
		t.Error("deleted what it couldn't see")
	}
	// stopped before it finished: what's there with the same date isn't read again
	os.Remove(w.syncFile("p"))
	os.WriteFile(filepath.Join(da, "DCIM/Camera/1.jpg"), []byte("two"), 0o644)
	os.Chtimes(filepath.Join(da, "DCIM/Camera/1.jpg"), at, at)
	if s := go1(); s != "everything matches" {
		t.Error(s)
	}
	// one side can't tell capitals apart
	if _, err := os.Stat(filepath.Join(db, "My phone/dcim")); err == nil {
		return // nor can this computer, so there's no trying it
	}
	put(db, "My phone/DCIM/Camera/1.JPG", "other")
	w.stores[a] = blur{real}
	if s := go1(); !strings.Contains(s, "capitals") {
		t.Error(s)
	}
	if x, _ := os.ReadFile(filepath.Join(da, "DCIM/Camera/1.jpg")); string(x) != "two" {
		t.Error("one photo replaced another")
	}
}

type shy struct{ Store }

func (s shy) List(ctx context.Context, p string) ([]Entry, error) {
	if p == "Android/data" {
		return nil, os.ErrPermission
	}
	return s.Store.List(ctx, p)
}

type blur struct{ Store }

func (s blur) Stat(ctx context.Context, p string) (Entry, error) {
	if e, err := s.Store.Stat(ctx, p); err == nil {
		return e, nil
	}
	return s.Store.Stat(ctx, strings.Replace(p, "JPG", "jpg", 1))
}

func TestPhoneLocation(t *testing.T) {
	phone, dir := t.TempDir(), t.TempDir()
	o := Options{Dir: dir, Files: t.TempDir(), Mobile: true, Phone: phone, Name: "Pixel 8"}
	a, err := New(o)
	if err != nil {
		t.Fatal(err)
	}
	if a.cfg.Name != "Pixel 8" || len(a.cfg.Locations) != 2 || a.cfg.location(a.cfg.PhoneLoc).Path != phone {
		t.Error(a.cfg.Name, a.cfg.Locations)
	}
	shut := func(a *App) {
		for _, s := range a.stores {
			s.(*folder).root.Close()
		}
		a.staging.root.Close()
	}
	a.edit(func(c *Config) error { c.removeLocation(c.PhoneLoc); return nil })
	shut(a)
	if a, err = New(o); err != nil || len(a.cfg.Locations) != 1 {
		t.Error("it came back after being taken out", err)
	}
	shut(a)
}

func TestDavKeepsDates(t *testing.T) {
	w := start(t)
	id, dir := w.add("Dates")
	at := time.Unix(1_600_000_000, 0)
	s := w.stores[id].(*folder)
	s.Put(t.Context(), "x", 1, strings.NewReader("x"))
	s.setTime("x", at)
	if i, err := os.Stat(filepath.Join(dir, "x")); err != nil || !i.ModTime().Equal(at) || i.Mode().Perm()&0o600 != 0o600 {
		t.Error(i, err)
	}
}
