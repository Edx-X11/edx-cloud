package drive

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Edx-X11/edx-cloud/internal/cloud"
)

// Entry is a file or folder as the web page is told about it.
type Entry struct {
	Name string    `json:"name"`
	Dir  bool      `json:"dir"`
	Size int64     `json:"size"`
	Mod  time.Time `json:"mod"`
	Type string    `json:"type"`
}

// hidden is where a location keeps its bin and unfinished uploads. It never shows.
const hidden = ".edx-drive"

// clean turns a path from outside into one inside a location: slashes, no "..", never the hidden folder.
func clean(p string) (string, error) {
	if strings.ContainsAny(p, "\x00\\") {
		return "", errors.New("that name has characters file names can't have")
	}
	p = path.Clean("/" + p)[1:]
	if p == "" {
		return ".", nil
	}
	for _, s := range strings.Split(p, "/") {
		if strings.EqualFold(s, hidden) {
			return "", fs.ErrNotExist
		}
	}
	if !filepath.IsLocal(filepath.FromSlash(p)) { // Windows' device names, and the like
		return "", errors.New("that name can't be used here")
	}
	return p, nil
}

func goodName(n string) error {
	if n == "" || n == "." || n == ".." || strings.ContainsAny(n, "/\\\x00") || len(n) > 255 || strings.EqualFold(n, hidden) {
		return errors.New("that name can't be used")
	}
	return nil
}

func typeOf(name string, dir bool) string {
	if dir {
		return "folder"
	}
	ext := strings.ToLower(path.Ext(name))
	if t := kinds[ext]; t != "" {
		return t
	}
	t, _, _ := strings.Cut(mime.TypeByExtension(ext), ";")
	switch top, _, _ := strings.Cut(t, "/"); top {
	case "image", "video", "audio", "text":
		return top
	}
	return "file"
}

// kinds covers what systems disagree about, or don't know.
var kinds = func() map[string]string {
	m := map[string]string{}
	for k, exts := range map[string]string{
		"image":    ".jpg .jpeg .png .gif .webp .bmp .svg .heic .heif .avif .tif .tiff .ico .raw .cr2 .nef .arw .dng .psd",
		"video":    ".mp4 .m4v .mov .mkv .webm .avi .wmv .flv .mpg .mpeg .3gp .ts .ogv",
		"audio":    ".mp3 .m4a .aac .wav .flac .ogg .opus .wma .aiff .mid",
		"archive":  ".zip .7z .rar .tar .gz .tgz .bz2 .xz .zst .jar .rbicrate .iso .dmg .cab .deb .rpm .apk .ipa .unitypackage",
		"document": ".pdf .doc .docx .odt .rtf .xls .xlsx .ods .ppt .pptx .odp .epub .mobi .pages .numbers .key",
		"text":     ".txt .md .log .csv .tsv .json .xml .yml .yaml .toml .ini .conf .cfg .html .htm .css .js .mjs .ts .tsx .jsx .go .rs .py .java .kt .c .h .cpp .hpp .cs .rb .php .sh .bash .zsh .fish .ps1 .bat .cmd .sql .lua .swift .gradle .properties .env .gitignore .rbis .srt .vtt .tex .diff .patch",
	} {
		for _, e := range strings.Fields(exts) {
			if k == "video" && e == ".ts" {
				continue // TypeScript is likelier than a television recording
			}
			m[e] = k
		}
	}
	return m
}()

func entry(i fs.FileInfo) Entry {
	e := Entry{Name: i.Name(), Dir: i.IsDir(), Mod: i.ModTime().UTC(), Type: typeOf(i.Name(), i.IsDir())}
	if !e.Dir {
		e.Size = i.Size()
	}
	return e
}

func order(l []Entry) {
	slices.SortFunc(l, func(a, b Entry) int {
		if a.Dir != b.Dir {
			if a.Dir {
				return -1
			}
			return 1
		}
		if c := strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); c != 0 {
			return c
		}
		return strings.Compare(a.Name, b.Name)
	})
}

// Store is one opened location.
type Store interface {
	List(ctx context.Context, p string) ([]Entry, error)
	Stat(ctx context.Context, p string) (Entry, error)
	// Read opens a file from the start.
	Read(ctx context.Context, p string) (io.ReadCloser, error)
	// Serve answers a request for a file, with parts of it if asked.
	Serve(w http.ResponseWriter, r *http.Request, p string) error
	Put(ctx context.Context, p string, size int64, r io.Reader) error
	Mkdir(ctx context.Context, p string) error
	Rename(ctx context.Context, from, to string) error
	Delete(ctx context.Context, p string) error
}

// ------------------------------------------------------------------------------- folders on this computer

// folder is a location on this computer. Everything goes through os.Root, so no path and no symbolic link can lead
// outside it.
type folder struct {
	root *os.Root
	path string
	// bar is EDX Drive's own settings folder, if this location has it inside: it holds password hashes and keys, and
	// stays out of sight and out of reach.
	bar string
}

func (f *folder) keepOut(own string) {
	real, e1 := filepath.EvalSymlinks(f.path)
	bar, e2 := filepath.EvalSymlinks(own)
	if e1 == nil && e2 == nil && within(real, bar) {
		f.bar = bar
	}
}

func within(dir, p string) bool {
	rel, err := filepath.Rel(dir, p)
	return err == nil && filepath.IsLocal(rel)
}

// barred says whether a path is the settings folder or in it, or if around is set, whether it has it inside.
func (f *folder) barred(p string, around bool) bool {
	if f.bar == "" {
		return false
	}
	full := filepath.Join(f.path, filepath.FromSlash(p))
	for at, rest := full, ""; ; {
		if real, err := filepath.EvalSymlinks(at); err == nil {
			real = filepath.Join(real, rest)
			return within(f.bar, real) || around && within(real, f.bar)
		}
		up := filepath.Dir(at)
		if up == at {
			return true
		}
		at, rest = up, filepath.Join(filepath.Base(at), rest)
	}
}

func openFolder(p string) (*folder, error) {
	r, err := os.OpenRoot(p)
	if err != nil {
		return nil, err
	}
	return &folder{root: r, path: p}, nil
}

func (f *folder) List(_ context.Context, p string) ([]Entry, error) {
	if f.barred(p, false) {
		return nil, fs.ErrNotExist
	}
	d, err := f.root.Open(p)
	if err != nil {
		return nil, err
	}
	defer d.Close()
	list, err := d.ReadDir(-1)
	if err != nil {
		return nil, err
	}
	out := make([]Entry, 0, len(list))
	for _, e := range list {
		if strings.EqualFold(e.Name(), hidden) || f.barred(path.Join(p, e.Name()), false) {
			continue
		}
		i, err := f.root.Stat(path.Join(p, e.Name())) // follows links that stay inside
		if err != nil {
			continue // a broken link, or one that leads outside
		}
		x := entry(i)
		x.Name = e.Name()
		x.Type = typeOf(x.Name, x.Dir)
		out = append(out, x)
	}
	order(out)
	return out, nil
}

func (f *folder) Stat(_ context.Context, p string) (Entry, error) {
	if f.barred(p, false) {
		return Entry{}, fs.ErrNotExist
	}
	i, err := f.root.Stat(p)
	if err != nil {
		return Entry{}, err
	}
	return entry(i), nil
}

func (f *folder) Read(_ context.Context, p string) (io.ReadCloser, error) {
	if f.barred(p, false) {
		return nil, fs.ErrNotExist
	}
	x, err := f.root.Open(p)
	if err != nil {
		return nil, err
	}
	if i, err := x.Stat(); err != nil || !i.Mode().IsRegular() {
		x.Close()
		return nil, errors.New("not a file")
	}
	return x, nil
}

func (f *folder) Serve(w http.ResponseWriter, r *http.Request, p string) error {
	in, err := f.Read(r.Context(), p)
	if err != nil {
		return err
	}
	defer in.Close()
	x := in.(*os.File)
	i, err := x.Stat()
	if err != nil {
		return err
	}
	w.Header().Set("ETag", fmt.Sprintf(`"%x-%x"`, i.ModTime().UnixNano(), i.Size()))
	http.ServeContent(w, r, i.Name(), i.ModTime(), x)
	return nil
}

// part makes a file for something on its way in, in the hidden folder so it's on the same disk.
func (f *folder) part(name string, flag int) (*os.File, string, error) {
	dir := hidden + "/uploads"
	if err := f.root.MkdirAll(dir, 0o700); err != nil {
		return nil, "", err
	}
	hide(filepath.Join(f.path, hidden))
	p := dir + "/" + name
	// other programs may read it once it's in place; until then the folder keeps them out. It isn't changed
	// afterwards with Chmod: Android stops a program that does that by way of os.Root.
	x, err := f.root.OpenFile(p, flag, 0o644)
	return x, p, err
}

func (f *folder) Put(_ context.Context, p string, size int64, r io.Reader) error {
	x, tmp, err := f.part(token(12), os.O_CREATE|os.O_EXCL|os.O_WRONLY)
	if err != nil {
		return err
	}
	defer f.root.Remove(tmp)
	n, err := io.Copy(x, r)
	if err == nil && size >= 0 && n != size {
		err = io.ErrUnexpectedEOF
	}
	if e := x.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return f.finish(tmp, p)
}

// finish moves a complete upload into place. Whatever it replaces goes to the bin first.
func (f *folder) finish(tmp, p string) error {
	if f.barred(p, false) {
		return fs.ErrPermission
	}
	if i, err := f.root.Lstat(p); err == nil {
		if i.IsDir() {
			return errors.New("there's a folder with that name")
		}
		if err := f.bin(p); err != nil {
			return err
		}
	}
	if err := f.root.MkdirAll(path.Dir(p), 0o755); err != nil {
		return err
	}
	return f.root.Rename(tmp, p)
}

// setTime gives a copied file the date of the one it was made from.
func (f *folder) setTime(p string, t time.Time) {
	if !t.IsZero() && !f.barred(p, false) {
		f.root.Chtimes(p, t, t)
	}
}

func (f *folder) Mkdir(_ context.Context, p string) error {
	if f.barred(p, false) {
		return fs.ErrPermission
	}
	if _, err := f.root.Stat(p); err == nil {
		return fs.ErrExist
	}
	return f.root.MkdirAll(p, 0o755)
}

func (f *folder) Rename(_ context.Context, from, to string) error {
	if f.barred(from, true) || f.barred(to, false) {
		return fs.ErrPermission
	}
	if from == "." || to == "." {
		return errors.New("that's the whole location")
	}
	if to == from {
		return nil
	}
	if strings.HasPrefix(to, from+"/") {
		return errors.New("a folder can't go inside itself")
	}
	// changing only the capitals finds the same file on Windows and Macs
	if _, err := f.root.Lstat(to); err == nil && !strings.EqualFold(from, to) {
		return fs.ErrExist
	}
	return f.root.Rename(from, to)
}

// ---------------------------------------------------------------------------------------------- the bin

// Binned is something deleted, and where it was.
type Binned struct {
	ID   string    `json:"id"`
	From string    `json:"from"`
	When time.Time `json:"when"`
	Dir  bool      `json:"dir"`
	Size int64     `json:"size"`
}

// Delete moves a file or folder to the location's bin.
func (f *folder) Delete(_ context.Context, p string) error { return f.bin(p) }

func (f *folder) bin(p string) error {
	if p == "." {
		return errors.New("that's the whole location")
	}
	if f.barred(p, true) {
		return fs.ErrPermission
	}
	i, err := f.root.Lstat(p)
	if err != nil {
		return err
	}
	b := Binned{ID: time.Now().UTC().Format("20060102-150405-") + token(4), From: p, When: time.Now().UTC(), Dir: i.IsDir(), Size: i.Size()}
	dir := hidden + "/bin/" + b.ID
	if err := f.root.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	hide(filepath.Join(f.path, hidden))
	note, _ := json.Marshal(b)
	if err := f.root.WriteFile(dir+"/about.json", note, 0o600); err != nil {
		return err
	}
	if err := f.root.Rename(p, dir+"/it"); err != nil {
		f.root.RemoveAll(dir)
		return err
	}
	return nil
}

func (f *folder) binned() []Binned {
	out := []Binned{}
	d, err := f.root.Open(hidden + "/bin")
	if err != nil {
		return out
	}
	defer d.Close()
	names, _ := d.Readdirnames(-1)
	for _, n := range names {
		var b Binned
		x, err := f.root.ReadFile(hidden + "/bin/" + n + "/about.json")
		if err == nil && json.Unmarshal(x, &b) == nil && b.ID == n {
			out = append(out, b)
		}
	}
	slices.SortFunc(out, func(a, b Binned) int { return b.When.Compare(a.When) })
	return out
}

func binID(id string) error {
	if id == "" || strings.ContainsAny(id, "/\\.") {
		return fs.ErrNotExist
	}
	return nil
}

// restore puts something back where it was, beside anything that has taken its name.
func (f *folder) restore(id string) (string, error) {
	if err := binID(id); err != nil {
		return "", err
	}
	dir := hidden + "/bin/" + id
	var b Binned
	x, err := f.root.ReadFile(dir + "/about.json")
	if err != nil {
		return "", err
	}
	if err := json.Unmarshal(x, &b); err != nil {
		return "", err
	}
	to, err := clean(b.From)
	if err != nil || to == "." {
		return "", errors.New("it isn't known where that was")
	}
	to = f.free(to)
	if f.barred(to, false) {
		return "", fs.ErrPermission
	}
	if err := f.root.MkdirAll(path.Dir(to), 0o755); err != nil {
		return "", err
	}
	if err := f.root.Rename(dir+"/it", to); err != nil {
		return "", err
	}
	return to, f.root.RemoveAll(dir)
}

func (f *folder) forget(id string) error {
	if err := binID(id); err != nil {
		return err
	}
	return f.root.RemoveAll(hidden + "/bin/" + id)
}

// tidy empties the bin of things older than a month, and drops uploads nobody came back to.
func (f *folder) tidy() {
	for _, b := range f.binned() {
		if time.Since(b.When) > 30*24*time.Hour {
			f.forget(b.ID)
		}
	}
	if d, err := f.root.Open(hidden + "/uploads"); err == nil {
		list, _ := d.Readdir(-1)
		d.Close()
		for _, i := range list {
			if time.Since(i.ModTime()) > 7*24*time.Hour {
				f.root.Remove(hidden + "/uploads/" + i.Name())
			}
		}
	}
}

// free gives a name nothing has yet: "a.txt", "a (2).txt", "a (3).txt".
func (f *folder) free(p string) string {
	return freeName(p, func(q string) bool { _, err := f.root.Lstat(q); return err == nil })
}

func freeName(p string, taken func(string) bool) string {
	if !taken(p) {
		return p
	}
	dir, name := path.Split(p)
	ext := path.Ext(name)
	if ext == name {
		ext = ""
	}
	stem := strings.TrimSuffix(name, ext)
	for i := 2; ; i++ {
		if q := fmt.Sprintf("%s%s (%d)%s", dir, stem, i, ext); !taken(q) {
			return q
		}
	}
}

// ------------------------------------------------------------------------------------- looking around

// walk visits every file and folder below p, leaving out the hidden folder. Links aren't followed, so nothing is
// counted twice and nothing goes round in circles.
func (f *folder) walk(ctx context.Context, p string, visit func(p string, i fs.FileInfo) error) error {
	return fs.WalkDir(f.root.FS(), p, func(q string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			if d != nil && d.IsDir() {
				return fs.SkipDir // not allowed in: carry on elsewhere
			}
			return nil
		}
		if d.IsDir() && (strings.EqualFold(d.Name(), hidden) || f.barred(q, false)) {
			return fs.SkipDir
		}
		if q == p && d.IsDir() || !d.IsDir() && !d.Type().IsRegular() {
			return nil
		}
		i, err := d.Info()
		if err != nil {
			return nil
		}
		return visit(q, i)
	})
}

// Found is an entry with where it is.
type Found struct {
	Entry
	Path string `json:"path"`
}

func (f *folder) search(ctx context.Context, p, q string, most int) ([]Found, error) {
	words := strings.Fields(strings.ToLower(q))
	out := []Found{}
	err := f.walk(ctx, p, func(at string, i fs.FileInfo) error {
		n := strings.ToLower(i.Name())
		for _, w := range words {
			if !strings.Contains(n, w) {
				return nil
			}
		}
		out = append(out, Found{entry(i), at})
		if len(out) >= most {
			return fs.SkipAll
		}
		return nil
	})
	return out, err
}

// Usage says what takes up the room.
type Usage struct {
	Total   int64            `json:"total"`
	Files   int              `json:"files"`
	Folders int              `json:"folders"`
	Inside  []Part           `json:"inside"`
	Types   map[string]int64 `json:"types"`
	Biggest []Found          `json:"biggest"`
	Bin     int64            `json:"bin"`
	Free    uint64           `json:"free"`
	Disk    uint64           `json:"disk"`
}

// Part is one thing in a folder with everything in it counted.
type Part struct {
	Name string `json:"name"`
	Dir  bool   `json:"dir"`
	Size int64  `json:"size"`
}

func (f *folder) usage(ctx context.Context, p string) (Usage, error) {
	u := Usage{Types: map[string]int64{}, Inside: []Part{}, Biggest: []Found{}}
	inside := map[string]*Part{}
	prefix := ""
	if p != "." {
		prefix = p + "/"
	}
	err := f.walk(ctx, p, func(at string, i fs.FileInfo) error {
		name, _, deeper := strings.Cut(strings.TrimPrefix(at, prefix), "/")
		part := inside[name]
		if part == nil {
			part = &Part{Name: name, Dir: deeper || i.IsDir()}
			inside[name] = part
		}
		if i.IsDir() {
			u.Folders++
			return nil
		}
		s := i.Size()
		part.Size += s
		u.Total += s
		u.Files++
		u.Types[typeOf(i.Name(), false)] += s
		if len(u.Biggest) < 20 || s > u.Biggest[len(u.Biggest)-1].Size {
			u.Biggest = append(u.Biggest, Found{entry(i), at})
			slices.SortStableFunc(u.Biggest, func(a, b Found) int { return int(min(1, max(-1, b.Size-a.Size))) })
			u.Biggest = u.Biggest[:min(20, len(u.Biggest))]
		}
		return nil
	})
	for _, x := range inside {
		u.Inside = append(u.Inside, *x)
	}
	slices.SortFunc(u.Inside, func(a, b Part) int {
		if a.Size != b.Size {
			return int(min(1, max(-1, b.Size-a.Size)))
		}
		return strings.Compare(a.Name, b.Name)
	})
	fs.WalkDir(f.root.FS(), hidden, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if i, err := d.Info(); err == nil {
				u.Bin += i.Size()
			}
		}
		return nil
	})
	u.Free, u.Disk = space(f.path)
	return u, err
}

// Same is a group of files with the same contents.
type Same struct {
	Size  int64   `json:"size"`
	Files []Found `json:"files"`
}

// duplicates finds files with the same contents: by size first, then by a taste of each, then all of it.
func (f *folder) duplicates(ctx context.Context, p string) ([]Same, error) {
	bySize := map[int64][]Found{}
	err := f.walk(ctx, p, func(at string, i fs.FileInfo) error {
		if !i.IsDir() && i.Size() >= 4096 {
			bySize[i.Size()] = append(bySize[i.Size()], Found{entry(i), at})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sum := func(p string, most int64) string {
		x, err := f.root.Open(p)
		if err != nil {
			return ""
		}
		defer x.Close()
		h := sha256.New()
		var r io.Reader = &stopper{ctx, x}
		if most > 0 {
			r = io.LimitReader(r, most)
		}
		if _, err := io.Copy(h, r); err != nil {
			return ""
		}
		return string(h.Sum(nil))
	}
	split := func(l []Found, most int64) [][]Found {
		m := map[string][]Found{}
		for _, x := range l {
			if s := sum(x.Path, most); s != "" {
				m[s] = append(m[s], x)
			}
		}
		var out [][]Found
		for _, g := range m {
			if len(g) > 1 {
				out = append(out, g)
			}
		}
		return out
	}
	out := []Same{}
	for size, l := range bySize {
		if len(l) < 2 {
			continue
		}
		for _, g := range split(l, 64<<10) {
			full := [][]Found{g}
			if size > 64<<10 {
				full = split(g, 0)
			}
			for _, same := range full {
				slices.SortFunc(same, func(a, b Found) int { return strings.Compare(a.Path, b.Path) })
				out = append(out, Same{size, same})
			}
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	slices.SortFunc(out, func(a, b Same) int {
		wa, wb := a.Size*int64(len(a.Files)-1), b.Size*int64(len(b.Files)-1)
		if wa != wb {
			return int(min(1, max(-1, wb-wa)))
		}
		return strings.Compare(a.Files[0].Path, b.Files[0].Path)
	})
	return out[:min(500, len(out))], nil
}

// stopper ends a read when nobody is waiting for it any more.
type stopper struct {
	ctx context.Context
	r   io.Reader
}

func (s *stopper) Read(b []byte) (int, error) {
	if err := s.ctx.Err(); err != nil {
		return 0, err
	}
	return s.r.Read(b)
}

// ------------------------------------------------------------------------------------- cloud accounts

type remote struct{ *cloud.Account }

func (c remote) List(ctx context.Context, p string) ([]Entry, error) {
	l, err := c.Account.List(ctx, p)
	if err != nil {
		return nil, err
	}
	out := make([]Entry, 0, len(l))
	for _, e := range l {
		out = append(out, Entry{e.Name, e.Dir, e.Size, e.Mod, typeOf(e.Name, e.Dir)})
	}
	order(out)
	return out, nil
}

func (c remote) Stat(ctx context.Context, p string) (Entry, error) {
	e, err := c.Account.Stat(ctx, p)
	return Entry{e.Name, e.Dir, e.Size, e.Mod, typeOf(e.Name, e.Dir)}, err
}

func (c remote) Read(ctx context.Context, p string) (io.ReadCloser, error) {
	res, err := c.Account.Open(ctx, p, "")
	if err != nil {
		return nil, err
	}
	return res.Body, nil
}

func (c remote) Serve(w http.ResponseWriter, r *http.Request, p string) error {
	res, err := c.Account.Open(r.Context(), p, r.Header.Get("Range"))
	if err != nil {
		return err
	}
	defer res.Body.Close()
	for _, h := range []string{"Content-Length", "Content-Range"} {
		if v := res.Header.Get(h); v != "" {
			w.Header().Set(h, v)
		}
	}
	w.Header().Set("Accept-Ranges", "bytes")
	w.WriteHeader(res.StatusCode)
	io.Copy(w, res.Body)
	return nil
}

func (c remote) Rename(ctx context.Context, from, to string) error {
	if path.Dir(from) != path.Dir(to) {
		return errors.New("moving inside a cloud account isn't possible yet: copy it, then delete the first one")
	}
	return c.Account.Rename(ctx, from, path.Base(to))
}
