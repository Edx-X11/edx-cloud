package cloud

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"
)

// Entry is a file or folder in a cloud account.
type Entry struct {
	Name string
	Dir  bool
	Size int64
	Mod  time.Time
	id   string
	mime string
}

func (a *Account) api(name, normal string) string {
	if h := a.hosts[name]; h != "" {
		return h
	}
	return normal
}

const (
	googleFolder = "application/vnd.google-apps.folder"
	chunk        = 10 << 20 // a multiple of both 256 KB (Google) and 320 KB (OneDrive)
)

// Google's own documents have no bytes to download: they come as the nearest Office file.
var export = map[string][2]string{
	"application/vnd.google-apps.document":     {"application/vnd.openxmlformats-officedocument.wordprocessingml.document", ".docx"},
	"application/vnd.google-apps.spreadsheet":  {"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", ".xlsx"},
	"application/vnd.google-apps.presentation": {"application/vnd.openxmlformats-officedocument.presentationml.presentation", ".pptx"},
	"application/vnd.google-apps.drawing":      {"image/png", ".png"},
}

func parts(p string) []string {
	return strings.FieldsFunc(p, func(r rune) bool { return r == '/' })
}

func escape(p string) string {
	var b strings.Builder
	for _, s := range parts(p) {
		b.WriteString("/" + url.PathEscape(s))
	}
	return b.String()
}

func (a *Account) google() string   { return a.api("google", "https://www.googleapis.com") }
func (a *Account) onedrive() string { return a.api("onedrive", "https://graph.microsoft.com/v1.0") }
func (a *Account) dropbox() string  { return a.api("dropbox", "https://api.dropboxapi.com") }

// ------------------------------------------------------------------------------------- finding things

func (a *Account) googleList(ctx context.Context, id string) ([]Entry, error) {
	var out []Entry
	for page := ""; ; {
		q := url.Values{"q": {"'" + id + "' in parents and trashed = false"}, "pageSize": {"1000"}, "fields": {"nextPageToken,files(id,name,mimeType,size,modifiedTime)"}, "orderBy": {"name"}}
		if page != "" {
			q.Set("pageToken", page)
		}
		var r struct {
			Next  string `json:"nextPageToken"`
			Files []struct {
				ID, Name, MimeType string
				Size               int64 `json:"size,string"`
				ModifiedTime       time.Time
			}
		}
		if err := a.json(ctx, "GET", a.google()+"/drive/v3/files?"+q.Encode(), nil, &r); err != nil {
			return nil, err
		}
		for _, f := range r.Files {
			e := Entry{Name: strings.ReplaceAll(f.Name, "/", "_"), Dir: f.MimeType == googleFolder, Size: f.Size, Mod: f.ModifiedTime, id: f.ID, mime: f.MimeType}
			if x, ok := export[f.MimeType]; ok {
				e.Name += x[1]
			} else if strings.HasPrefix(f.MimeType, "application/vnd.google-apps.") && !e.Dir {
				continue // forms and shortcuts: nothing to open
			}
			out = append(out, e)
		}
		if page = r.Next; page == "" {
			return out, nil
		}
	}
}

// googleFind walks a path down from the top: Google knows files by id, not by where they are.
func (a *Account) googleFind(ctx context.Context, p string) (Entry, error) {
	at := Entry{Dir: true, id: "root"}
	for _, name := range parts(p) {
		list, err := a.googleList(ctx, at.id)
		if err != nil {
			return at, err
		}
		found := false
		for _, e := range list {
			if e.Name == name {
				at, found = e, true
				break
			}
		}
		if !found {
			return at, fs.ErrNotExist
		}
	}
	return at, nil
}

func missing(err error) error {
	var e Error
	if errors.As(err, &e) && (e.Code == 404 || e.Code == 409 && strings.Contains(e.Text, "not_found")) {
		return fs.ErrNotExist
	}
	return err
}

func (a *Account) oneItem(p string) string {
	if len(parts(p)) == 0 {
		return a.onedrive() + "/me/drive/root"
	}
	return a.onedrive() + "/me/drive/root:" + escape(p) + ":"
}

type oneFile struct {
	ID       string
	Name     string
	Size     int64
	Modified time.Time       `json:"lastModifiedDateTime"`
	Folder   json.RawMessage `json:"folder"`
}

func (f oneFile) entry() Entry {
	return Entry{Name: f.Name, Dir: f.Folder != nil, Size: f.Size, Mod: f.Modified, id: f.ID}
}

type boxFile struct {
	Tag      string `json:".tag"`
	Name     string
	Size     int64
	Modified time.Time `json:"server_modified"`
}

func (f boxFile) entry() Entry {
	return Entry{Name: f.Name, Dir: f.Tag == "folder", Size: f.Size, Mod: f.Modified}
}

func boxPath(p string) string {
	if s := parts(p); len(s) > 0 {
		return "/" + strings.Join(s, "/")
	}
	return ""
}

// List is what's in a folder.
func (a *Account) List(ctx context.Context, p string) ([]Entry, error) {
	switch a.Kind {
	case "google":
		d, err := a.googleFind(ctx, p)
		if err != nil {
			return nil, err
		}
		if !d.Dir {
			return nil, errors.New("not a folder")
		}
		return a.googleList(ctx, d.id)
	case "onedrive":
		out := []Entry{}
		for at := a.oneItem(p) + "/children?$top=200"; at != ""; {
			var r struct {
				Value []oneFile
				Next  string `json:"@odata.nextLink"`
			}
			if err := a.json(ctx, "GET", at, nil, &r); err != nil {
				return nil, missing(err)
			}
			for _, f := range r.Value {
				out = append(out, f.entry())
			}
			at = ""
			if strings.HasPrefix(r.Next, a.onedrive()+"/") { // the token goes to Microsoft only
				at = r.Next
			}
		}
		return out, nil
	default:
		out := []Entry{}
		var in any = map[string]any{"path": boxPath(p)}
		for call := "/2/files/list_folder"; ; call = "/2/files/list_folder/continue" {
			var r struct {
				Entries []boxFile
				More    bool `json:"has_more"`
				Cursor  string
			}
			if err := a.json(ctx, "POST", a.dropbox()+call, in, &r); err != nil {
				return nil, missing(err)
			}
			for _, f := range r.Entries {
				out = append(out, f.entry())
			}
			if !r.More {
				return out, nil
			}
			in = map[string]any{"cursor": r.Cursor}
		}
	}
}

// Stat is one file or folder.
func (a *Account) Stat(ctx context.Context, p string) (Entry, error) {
	if len(parts(p)) == 0 {
		return Entry{Dir: true, id: "root"}, nil
	}
	switch a.Kind {
	case "google":
		return a.googleFind(ctx, p)
	case "onedrive":
		var f oneFile
		err := a.json(ctx, "GET", a.oneItem(p), nil, &f)
		return f.entry(), missing(err)
	default:
		var f boxFile
		err := a.json(ctx, "POST", a.dropbox()+"/2/files/get_metadata", map[string]any{"path": boxPath(p)}, &f)
		return f.entry(), missing(err)
	}
}

// ---------------------------------------------------------------------------------------- reading

// headerJSON is JSON fit for an HTTP header: ASCII only.
func headerJSON(v any) string {
	b, _ := json.Marshal(v)
	var out strings.Builder
	for _, r := range string(b) {
		switch {
		case r < 127:
			out.WriteRune(r)
		case r > 0xFFFF:
			r -= 0x10000
			fmt.Fprintf(&out, `\u%04x\u%04x`, 0xD800+r>>10, 0xDC00+r&0x3FF)
		default:
			fmt.Fprintf(&out, `\u%04x`, r)
		}
	}
	return out.String()
}

// Open reads a file, or the part of it a Range header asks for.
func (a *Account) Open(ctx context.Context, p, ranges string) (*http.Response, error) {
	head := map[string]string{}
	if ranges != "" {
		head["Range"] = ranges
	}
	switch a.Kind {
	case "google":
		e, err := a.googleFind(ctx, p)
		if err != nil {
			return nil, err
		}
		if x, ok := export[e.mime]; ok {
			return a.call(ctx, "GET", a.google()+"/drive/v3/files/"+url.PathEscape(e.id)+"/export?mimeType="+url.QueryEscape(x[0]), nil, nil, 0)
		}
		return a.call(ctx, "GET", a.google()+"/drive/v3/files/"+url.PathEscape(e.id)+"?alt=media", head, nil, 0)
	case "onedrive":
		res, err := a.call(ctx, "GET", a.oneItem(p)+"/content", nil, nil, 0)
		if err != nil {
			return nil, missing(err)
		}
		if res.StatusCode/100 != 3 {
			return res, nil
		}
		res.Body.Close()
		// the file is at a one-time address elsewhere, which must not see the account's token
		req, err := http.NewRequestWithContext(ctx, "GET", res.Header.Get("Location"), nil)
		if err != nil {
			return nil, err
		}
		if ranges != "" {
			req.Header.Set("Range", ranges)
		}
		res, err = web.Do(req)
		if err == nil && res.StatusCode >= 300 {
			res.Body.Close()
			err = Error{res.StatusCode, "the file couldn't be fetched"}
		}
		return res, err
	default:
		head["Dropbox-API-Arg"] = headerJSON(map[string]any{"path": boxPath(p)})
		res, err := a.call(ctx, "POST", a.api("dropbox", "https://content.dropboxapi.com")+"/2/files/download", head, nil, 0)
		return res, missing(err)
	}
}

// ---------------------------------------------------------------------------------------- writing

// Put saves a file, in pieces if it's big. It replaces one of the same name.
func (a *Account) Put(ctx context.Context, p string, size int64, r io.Reader) error {
	dir, name := path.Split("/" + strings.Trim(p, "/"))
	if name == "" {
		return errors.New("a file needs a name")
	}
	buf := make([]byte, min(size, chunk))
	next := func(left int64) ([]byte, error) {
		b := buf[:min(left, chunk)]
		_, err := io.ReadFull(r, b)
		return b, err
	}
	switch a.Kind {
	case "google":
		d, err := a.googleFind(ctx, dir)
		if err != nil {
			return err
		}
		method, at, meta := "POST", a.google()+"/upload/drive/v3/files?uploadType=resumable", map[string]any{"name": name, "parents": []string{d.id}}
		if old, err := a.googleFind(ctx, p); err == nil && !old.Dir {
			method, at, meta = "PATCH", a.google()+"/upload/drive/v3/files/"+url.PathEscape(old.id)+"?uploadType=resumable", map[string]any{"name": name}
		}
		b, _ := json.Marshal(meta)
		res, err := a.call(ctx, method, at, map[string]string{"Content-Type": "application/json", "X-Upload-Content-Length": fmt.Sprint(size)}, bytes.NewReader(b), int64(len(b)))
		if err != nil {
			return err
		}
		res.Body.Close()
		return a.pieces(ctx, res.Header.Get("Location"), size, next)
	case "onedrive":
		if size < 4<<20 {
			b, err := next(size)
			if err != nil {
				return err
			}
			res, err := a.call(ctx, "PUT", a.oneItem(p)+"/content", map[string]string{"Content-Type": "application/octet-stream"}, bytes.NewReader(b), size)
			if err == nil {
				res.Body.Close()
			}
			return err
		}
		var s struct{ UploadURL string }
		if err := a.json(ctx, "POST", a.oneItem(p)+"/createUploadSession", map[string]any{"item": map[string]any{"@microsoft.graph.conflictBehavior": "replace"}}, &s); err != nil {
			return err
		}
		return a.pieces(ctx, s.UploadURL, size, next)
	default:
		content := a.api("dropbox", "https://content.dropboxapi.com") + "/2/files/"
		send := func(call string, arg any, b []byte) (*http.Response, error) {
			return a.call(ctx, "POST", content+call, map[string]string{"Dropbox-API-Arg": headerJSON(arg), "Content-Type": "application/octet-stream"}, bytes.NewReader(b), int64(len(b)))
		}
		commit := map[string]any{"path": boxPath(p), "mode": "overwrite", "mute": true}
		if size <= chunk {
			b, err := next(size)
			if err != nil {
				return err
			}
			res, err := send("upload", commit, b)
			if err == nil {
				res.Body.Close()
			}
			return err
		}
		res, err := send("upload_session/start", map[string]any{}, nil)
		if err != nil {
			return err
		}
		var s struct {
			ID string `json:"session_id"`
		}
		err = json.NewDecoder(res.Body).Decode(&s)
		res.Body.Close()
		if err != nil {
			return err
		}
		for at := int64(0); at < size; {
			b, err := next(size - at)
			if err != nil {
				return err
			}
			res, err := send("upload_session/append_v2", map[string]any{"cursor": map[string]any{"session_id": s.ID, "offset": at}}, b)
			if err != nil {
				return err
			}
			res.Body.Close()
			at += int64(len(b))
		}
		res, err = send("upload_session/finish", map[string]any{"cursor": map[string]any{"session_id": s.ID, "offset": size}, "commit": commit}, nil)
		if err == nil {
			res.Body.Close()
		}
		return err
	}
}

// pieces sends a file to an address made for it, which needs no token.
func (a *Account) pieces(ctx context.Context, to string, size int64, next func(int64) ([]byte, error)) error {
	if to == "" {
		return errors.New("the service didn't say where to put the file")
	}
	for at := int64(0); ; {
		b, err := next(size - at)
		if err != nil {
			return err
		}
		for try := 0; ; try++ {
			req, err := http.NewRequestWithContext(ctx, "PUT", to, bytes.NewReader(b))
			if err != nil {
				return err
			}
			if size > 0 {
				req.Header.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", at, at+int64(len(b))-1, size))
			} else {
				req.Header.Set("Content-Range", "bytes */0")
			}
			res, err := web.Do(req)
			if err == nil {
				io.Copy(io.Discard, io.LimitReader(res.Body, 1<<16))
				res.Body.Close()
				if res.StatusCode < 400 { // 308 and 202 mean "go on"
					break
				}
				err = Error{res.StatusCode, "a piece of the file was refused"}
				if res.StatusCode < 500 && res.StatusCode != 429 {
					return err
				}
			}
			if try == 3 || ctx.Err() != nil {
				return err
			}
			time.Sleep(time.Duration(1<<try) * time.Second)
		}
		if at += int64(len(b)); at >= size {
			return nil
		}
	}
}

// Mkdir makes a folder.
func (a *Account) Mkdir(ctx context.Context, p string) error {
	dir, name := path.Split("/" + strings.Trim(p, "/"))
	switch a.Kind {
	case "google":
		d, err := a.googleFind(ctx, dir)
		if err != nil {
			return err
		}
		return a.json(ctx, "POST", a.google()+"/drive/v3/files?fields=id", map[string]any{"name": name, "mimeType": googleFolder, "parents": []string{d.id}}, nil)
	case "onedrive":
		return a.json(ctx, "POST", a.oneItem(dir)+"/children", map[string]any{"name": name, "folder": map[string]any{}, "@microsoft.graph.conflictBehavior": "fail"}, nil)
	default:
		return a.json(ctx, "POST", a.dropbox()+"/2/files/create_folder_v2", map[string]any{"path": boxPath(p)}, nil)
	}
}

// Rename gives a file or folder another name in the same folder.
func (a *Account) Rename(ctx context.Context, p, name string) error {
	switch a.Kind {
	case "google":
		e, err := a.googleFind(ctx, p)
		if err != nil {
			return err
		}
		if x, ok := export[e.mime]; ok {
			name = strings.TrimSuffix(name, x[1])
		}
		return a.json(ctx, "PATCH", a.google()+"/drive/v3/files/"+url.PathEscape(e.id), map[string]any{"name": name}, nil)
	case "onedrive":
		return missing(a.json(ctx, "PATCH", a.oneItem(p), map[string]any{"name": name}, nil))
	default:
		return missing(a.json(ctx, "POST", a.dropbox()+"/2/files/move_v2", map[string]any{"from_path": boxPath(p), "to_path": path.Join(path.Dir(boxPath(p)), name)}, nil))
	}
}

// Delete puts a file or folder in the service's own bin, where it can be got back for a while.
func (a *Account) Delete(ctx context.Context, p string) error {
	if len(parts(p)) == 0 {
		return errors.New("that's the whole account")
	}
	switch a.Kind {
	case "google":
		e, err := a.googleFind(ctx, p)
		if err != nil {
			return err
		}
		return a.json(ctx, "PATCH", a.google()+"/drive/v3/files/"+url.PathEscape(e.id), map[string]any{"trashed": true}, nil)
	case "onedrive":
		return missing(a.json(ctx, "DELETE", a.oneItem(p), nil, nil))
	default:
		return missing(a.json(ctx, "POST", a.dropbox()+"/2/files/delete_v2", map[string]any{"path": boxPath(p)}, nil))
	}
}
