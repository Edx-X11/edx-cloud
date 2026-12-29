package cloud

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

// fake is a cloud service in memory: files by path, with nil for a folder.
type fake struct {
	t         *testing.T
	files     map[string][]byte
	challenge string
	token     int
	busy      int
	uploads   map[string]*struct {
		path string
		data []byte
	}
	url string
}

func start(t *testing.T, kind string, api func(f *fake, w http.ResponseWriter, r *http.Request)) (*fake, *Account) {
	f := &fake{t: t, files: map[string][]byte{}, uploads: map[string]*struct {
		path string
		data []byte
	}{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			sum := sha256.Sum256([]byte(r.FormValue("code_verifier")))
			ok := r.FormValue("refresh_token") == "keep" || r.FormValue("code") == "yes" && base64.RawURLEncoding.EncodeToString(sum[:]) == f.challenge
			if !ok {
				w.WriteHeader(400)
				io.WriteString(w, `{"error":"invalid_grant"}`)
				return
			}
			f.token++
			fmt.Fprintf(w, `{"access_token":"t%d","refresh_token":"keep","expires_in":3600}`, f.token)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/elsewhere/") {
			if r.Header.Get("Authorization") != "" {
				t.Error("the token went somewhere else")
			}
			f.elsewhere(w, r)
			return
		}
		if r.Header.Get("Authorization") != fmt.Sprintf("Bearer t%d", f.token) {
			w.WriteHeader(401)
			return
		}
		if f.busy > 0 {
			f.busy--
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(429)
			return
		}
		api(f, w, r)
	}))
	t.Cleanup(srv.Close)
	f.url = srv.URL
	acc, err := connect(context.Background(), kind, Key{ID: "app"}, func(page string) {
		u, _ := url.Parse(page)
		q := u.Query()
		f.challenge = q.Get("code_challenge")
		go func() {
			back := strings.Replace(q.Get("redirect_uri"), "localhost", "127.0.0.1", 1)
			for _, bad := range []string{"favicon.ico", "?code=evil&state=guess"} {
				if res, err := http.Get(back + bad); err != nil || res.StatusCode != 404 {
					t.Error("a stray request counted", err)
				}
			}
			http.Get(back + "?code=yes&state=" + q.Get("state"))
		}()
	}, map[string]string{"auth": srv.URL, "google": srv.URL, "onedrive": srv.URL, "dropbox": srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	return f, acc
}

// elsewhere is an address made for one upload or download.
func (f *fake) elsewhere(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/elsewhere/")
	if r.Method == "GET" {
		http.ServeContent(w, r, "", f.now(), strings.NewReader(string(f.files[id])))
		return
	}
	u := f.uploads[id]
	b, _ := io.ReadAll(r.Body)
	var from, to, size int
	fmt.Sscanf(r.Header.Get("Content-Range"), "bytes %d-%d/%d", &from, &to, &size)
	if r.Header.Get("Content-Range") == "bytes */0" {
		f.files[u.path] = []byte{}
		return
	}
	if from != len(u.data) || to-from+1 != len(b) {
		f.t.Errorf("piece %s, have %d", r.Header.Get("Content-Range"), len(u.data))
	}
	u.data = append(u.data, b...)
	if len(u.data) < size {
		w.WriteHeader(308)
		return
	}
	f.files[u.path] = u.data
	io.WriteString(w, "{}")
}

func (f *fake) now() (t time.Time) { return }

func (f *fake) upload(p string) string {
	id := fmt.Sprint("u", len(f.uploads))
	f.uploads[id] = &struct {
		path string
		data []byte
	}{path: p}
	return f.url + "/elsewhere/" + id
}

func (f *fake) in(dir string) []string {
	var out []string
	for p := range f.files {
		if path.Dir(p) == path.Clean("/"+dir) {
			out = append(out, p)
		}
	}
	sort.Strings(out)
	return out
}

func (f *fake) move(from, to string) {
	for p, d := range f.files {
		if p == from || strings.HasPrefix(p, from+"/") {
			delete(f.files, p)
			if to != "" {
				f.files[to+strings.TrimPrefix(p, from)] = d
			}
		}
	}
}

func say(w http.ResponseWriter, v any) { json.NewEncoder(w).Encode(v) }

func google(f *fake, w http.ResponseWriter, r *http.Request) {
	id := func(p string) string { return base64.RawURLEncoding.EncodeToString([]byte(p)) }
	un := func(i string) string {
		if i == "root" {
			return "/"
		}
		b, _ := base64.RawURLEncoding.DecodeString(i)
		return string(b)
	}
	var in struct {
		Name     string
		MimeType string
		Parents  []string
		Trashed  bool
	}
	if r.Method != "GET" {
		json.NewDecoder(r.Body).Decode(&in)
	}
	last := path.Base(r.URL.Path)
	switch {
	case r.Method == "GET" && last == "files":
		dir := un(strings.Split(r.FormValue("q"), "'")[1])
		var out []any
		for _, p := range f.in(dir) {
			m := map[string]any{"id": id(p), "name": path.Base(p), "mimeType": "x/y", "size": fmt.Sprint(len(f.files[p])), "modifiedTime": "2026-12-29T20:00:00Z"}
			if f.files[p] == nil {
				m["mimeType"] = googleFolder
				delete(m, "size")
			}
			out = append(out, m)
		}
		say(w, map[string]any{"files": out})
	case r.Method == "GET":
		http.ServeContent(w, r, "", f.now(), strings.NewReader(string(f.files[un(last)])))
	case strings.HasPrefix(r.URL.Path, "/upload/"):
		p := un(last)
		if r.Method == "POST" {
			p = path.Join(un(in.Parents[0]), in.Name)
		}
		w.Header().Set("Location", f.upload(p))
	case r.Method == "POST":
		f.files[path.Join(un(in.Parents[0]), in.Name)] = nil
		say(w, map[string]string{})
	case in.Trashed:
		f.move(un(last), "")
		say(w, map[string]string{})
	default:
		f.move(un(last), path.Join(path.Dir(un(last)), in.Name))
		say(w, map[string]string{})
	}
}

func onedrive(f *fake, w http.ResponseWriter, r *http.Request) {
	p := strings.TrimPrefix(r.URL.Path, "/me/drive/root")
	p, call, _ := strings.Cut(strings.TrimPrefix(p, ":"), ":")
	if !strings.HasPrefix(r.URL.Path, "/me/drive/root:") {
		p, call = "/", p
	}
	item := func(p string) map[string]any {
		m := map[string]any{"id": p, "name": path.Base(p), "size": len(f.files[p]), "lastModifiedDateTime": "2026-12-29T20:00:00Z"}
		if f.files[p] == nil {
			m["folder"] = map[string]any{}
		}
		return m
	}
	if _, ok := f.files[p]; !ok && p != "/" && r.Method != "PUT" && call != "/createUploadSession" {
		w.WriteHeader(404)
		return
	}
	switch {
	case r.Method == "GET" && call == "/children":
		var out []any
		for _, c := range f.in(p) {
			out = append(out, item(c))
		}
		say(w, map[string]any{"value": out, "@odata.nextLink": "https://evil.example/next"})
	case call == "/children":
		var in struct{ Name string }
		json.NewDecoder(r.Body).Decode(&in)
		f.files[path.Join(p, in.Name)] = nil
		say(w, item(p))
	case r.Method == "GET" && call == "/content":
		w.Header().Set("Location", f.url+"/elsewhere/"+strings.TrimPrefix(url.PathEscape(p), ""))
		w.WriteHeader(302)
	case r.Method == "PUT":
		b, _ := io.ReadAll(r.Body)
		if b == nil {
			b = []byte{}
		}
		f.files[p] = b
		say(w, item(p))
	case call == "/createUploadSession":
		say(w, map[string]string{"uploadUrl": f.upload(p)})
	case r.Method == "PATCH":
		var in struct{ Name string }
		json.NewDecoder(r.Body).Decode(&in)
		f.move(p, path.Join(path.Dir(p), in.Name))
		say(w, map[string]any{})
	case r.Method == "DELETE":
		f.move(p, "")
		w.WriteHeader(204)
	default:
		say(w, item(p))
	}
}

func dropboxAPI(f *fake, w http.ResponseWriter, r *http.Request) {
	call := strings.TrimPrefix(r.URL.Path, "/2/files/")
	body, _ := io.ReadAll(r.Body)
	var in struct {
		Path   string
		From   string `json:"from_path"`
		To     string `json:"to_path"`
		Cursor json.RawMessage
		Commit struct{ Path string }
	}
	arg := []byte(r.Header.Get("Dropbox-API-Arg"))
	if len(arg) == 0 {
		arg = body
	}
	for _, c := range arg {
		if c > 126 && r.Header.Get("Dropbox-API-Arg") != "" {
			f.t.Error("header isn't ASCII")
		}
	}
	json.Unmarshal(arg, &in)
	item := func(p string) map[string]any {
		m := map[string]any{".tag": "file", "name": path.Base(p), "size": len(f.files[p]), "server_modified": "2026-12-29T20:00:00Z"}
		if f.files[p] == nil {
			m = map[string]any{".tag": "folder", "name": path.Base(p)}
		}
		return m
	}
	if _, ok := f.files[in.Path]; !ok && in.Path != "" && call != "upload" && call != "create_folder_v2" {
		w.WriteHeader(409)
		io.WriteString(w, `{"error_summary":"path/not_found/"}`)
		return
	}
	var cur struct {
		Offset int
		ID     string `json:"session_id"`
	}
	json.Unmarshal(in.Cursor, &cur)
	switch call {
	case "list_folder":
		var out []any
		for _, c := range f.in(in.Path) {
			out = append(out, item(c))
		}
		say(w, map[string]any{"entries": out, "has_more": false})
	case "get_metadata":
		say(w, item(in.Path))
	case "upload":
		f.files[in.Path] = append([]byte{}, body...)
		say(w, map[string]any{})
	case "upload_session/start":
		f.upload("")
		say(w, map[string]any{"session_id": "u0"})
	case "upload_session/append_v2", "upload_session/finish":
		u := f.uploads[cur.ID]
		if cur.Offset != len(u.data) {
			f.t.Error("offset", cur.Offset, len(u.data))
		}
		u.data = append(u.data, body...)
		if in.Commit.Path != "" {
			f.files[in.Commit.Path] = u.data
		}
		say(w, map[string]any{})
	case "download":
		http.ServeContent(w, r, "", f.now(), strings.NewReader(string(f.files[in.Path])))
	case "create_folder_v2":
		f.files[in.Path] = nil
		say(w, map[string]any{})
	case "move_v2":
		f.move(in.From, in.To)
		say(w, map[string]any{})
	case "delete_v2":
		f.move(in.Path, "")
		say(w, map[string]any{})
	default:
		f.t.Error(call)
	}
}

func TestAccounts(t *testing.T) {
	for kind, api := range map[string]func(*fake, http.ResponseWriter, *http.Request){"google": google, "onedrive": onedrive, "dropbox": dropboxAPI} {
		t.Run(kind, func(t *testing.T) {
			ctx := context.Background()
			f, a := start(t, kind, api)
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			must(a.Mkdir(ctx, "Work & café 🐑"))
			f.token++ // the service forgets the access: it has to renew
			must(a.Put(ctx, "Work & café 🐑/a b#1.txt", 5, strings.NewReader("hello")))
			f.busy = 1
			must(a.Put(ctx, "Work & café 🐑/empty", 0, strings.NewReader("")))
			big := strings.Repeat("0123456789abcdef", (chunk+chunk/2)/16)
			must(a.Put(ctx, "big.bin", int64(len(big)), strings.NewReader(big)))
			l, err := a.List(ctx, "/")
			must(err)
			if len(l) != 2 {
				t.Fatal(l)
			}
			l, err = a.List(ctx, "Work & café 🐑")
			must(err)
			if len(l) != 2 || l[0].Name != "a b#1.txt" || l[0].Size != 5 || l[0].Dir || l[0].Mod.Year() != 2026 {
				t.Fatalf("%+v", l)
			}
			res, err := a.Open(ctx, "big.bin", "")
			must(err)
			b, _ := io.ReadAll(res.Body)
			if string(b) != big {
				t.Fatal("came back different", len(b))
			}
			res, err = a.Open(ctx, "Work & café 🐑/a b#1.txt", "bytes=1-3")
			must(err)
			if b, _ = io.ReadAll(res.Body); string(b) != "ell" || res.StatusCode != 206 {
				t.Fatal(string(b), res.Status)
			}
			must(a.Rename(ctx, "Work & café 🐑", "Play"))
			e, err := a.Stat(ctx, "Play/a b#1.txt")
			must(err)
			if e.Size != 5 {
				t.Fatal(e)
			}
			must(a.Delete(ctx, "Play"))
			if _, err := a.Stat(ctx, "Play"); !errors.Is(err, fs.ErrNotExist) {
				t.Fatal(err)
			}
			if _, err := a.List(ctx, "nowhere"); !errors.Is(err, fs.ErrNotExist) {
				t.Fatal(err)
			}
			if a.Delete(ctx, "/") == nil {
				t.Fatal("deleted everything")
			}
			a.Refresh, a.access = "old", ""
			if _, err := a.List(ctx, "/"); !errors.Is(err, ErrEnded) {
				t.Fatal(err)
			}
		})
	}
}

func TestFind(t *testing.T) {
	home := t.TempDir()
	home, _ = filepath.EvalSymlinks(home)
	mk := func(p ...string) string {
		d := filepath.Join(append([]string{home}, p...)...)
		os.MkdirAll(d, 0o755)
		return d
	}
	one := mk("OneDrive")
	mk("iCloudDrive")
	box := mk("Stuff", "Dropbox")
	mk("G", "My Drive")
	b, _ := json.Marshal(map[string]any{"personal": map[string]string{"path": box}})
	os.WriteFile(filepath.Join(mk("app", "Dropbox"), "info.json"), b, 0o600)
	env := map[string]string{"OneDrive": one, "APPDATA": filepath.Join(home, "app")}
	got := find(home, func(k string) string { return env[k] }, "windows", []string{filepath.Join(home, "G")})
	var kinds []string
	for _, s := range got {
		kinds = append(kinds, s.Kind)
	}
	if strings.Join(kinds, " ") != "onedrive dropbox icloud google" {
		t.Fatal(got)
	}
}
