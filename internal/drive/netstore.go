package drive

import (
	"context"
	"errors"
	"io"
	"net/http"
	"path"
	"strconv"
	"strings"

	"github.com/Edx-X11/edx-cloud/internal/netdrive"
)

// network is a drive on another computer.
type network struct{ netdrive.Drive }

func fromNet(e netdrive.Entry) Entry {
	return Entry{e.Name, e.Dir, e.Size, e.Mod.UTC(), typeOf(e.Name, e.Dir)}
}

func (n network) List(ctx context.Context, p string) ([]Entry, error) {
	l, err := n.Drive.List(ctx, p)
	if err != nil {
		return nil, err
	}
	out := make([]Entry, 0, len(l))
	for _, e := range l {
		if !strings.EqualFold(e.Name, hidden) {
			out = append(out, fromNet(e))
		}
	}
	order(out)
	return out, nil
}

func (n network) Stat(ctx context.Context, p string) (Entry, error) {
	e, err := n.Drive.Stat(ctx, p)
	return fromNet(e), err
}

func (n network) Read(ctx context.Context, p string) (io.ReadCloser, error) {
	r, _, err := n.Open(ctx, p, 0)
	return r, err
}

func (n network) Serve(w http.ResponseWriter, r *http.Request, p string) error {
	e, err := n.Stat(r.Context(), p)
	if err != nil {
		return err
	}
	if e.Dir {
		return errors.New("not a file")
	}
	from, to, part := oneRange(r.Header.Get("Range"), e.Size)
	in, _, err := n.Open(r.Context(), p, from)
	if err != nil {
		return err
	}
	defer in.Close()
	h := w.Header()
	h.Set("Accept-Ranges", "bytes")
	h.Set("Content-Length", strconv.FormatInt(to-from, 10))
	code := 200
	if part {
		h.Set("Content-Range", "bytes "+strconv.FormatInt(from, 10)+"-"+strconv.FormatInt(to-1, 10)+"/"+strconv.FormatInt(e.Size, 10))
		code = 206
	}
	w.WriteHeader(code)
	io.CopyN(w, in, to-from)
	return nil
}

// oneRange reads a request for one part of a file. Anything stranger gets the whole of it, which is allowed.
func oneRange(s string, size int64) (from, to int64, part bool) {
	a, b, ok := strings.Cut(strings.TrimPrefix(s, "bytes="), "-")
	if !strings.HasPrefix(s, "bytes=") || !ok || strings.Contains(b, ",") || size == 0 {
		return 0, size, false
	}
	x, e1 := strconv.ParseInt(a, 10, 64)
	y, e2 := strconv.ParseInt(b, 10, 64)
	switch {
	case a == "" && e2 == nil && y > 0:
		return max(0, size-y), size, true
	case e1 == nil && x >= 0 && x < size && b == "":
		return x, size, true
	case e1 == nil && e2 == nil && x >= 0 && x <= y && x < size:
		return x, min(size, y+1), true
	}
	return 0, size, false
}

// putAny saves a file whose length isn't known yet. Places that have to be told get it by way of this computer.
func (a *App) putAny(ctx context.Context, s Store, p string, size int64, r io.Reader) error {
	if _, ok := s.(*folder); ok || size >= 0 {
		return s.Put(ctx, p, size, r)
	}
	name := "in-" + token(10)
	if err := a.staging.Put(ctx, name, -1, r); err != nil {
		return err
	}
	defer a.staging.root.Remove(name)
	e, err := a.staging.Stat(ctx, name)
	if err != nil {
		return err
	}
	in, err := a.staging.Read(ctx, name)
	if err != nil {
		return err
	}
	defer in.Close()
	return s.Put(ctx, p, e.Size, in)
}

func isTop(p string) bool { return p == "." || path.Clean(p) == "." }
