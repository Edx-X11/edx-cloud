package drive

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/Edx-X11/edx-cloud/internal/nearby"
)

// Transfer is something being sent or received, for the page to show.
type Transfer struct {
	ID    string    `json:"id"`
	Way   string    `json:"way"` // "in" or "out"
	Who   string    `json:"who"`
	Files []string  `json:"files"`
	Count int       `json:"count"`
	Total int64     `json:"total"`
	Moved int64     `json:"moved"`
	State string    `json:"state"` // asking, running, done, failed
	Text  string    `json:"text,omitempty"`
	Code  string    `json:"code,omitempty"`
	Error string    `json:"error,omitempty"`
	Known bool      `json:"known,omitempty"` // the sender proved which device it is
	When  time.Time `json:"when"`

	by      string // who started it, if they signed in
	answer  chan bool
	from    nearby.Card // the device that's sending
	ticket  string
	settled int64 // bytes in files that are safely here
	cancel  context.CancelFunc
	told    time.Time
}

func (a *App) begin(t *Transfer) *Transfer {
	t.ID, t.When = token(8), time.Now()
	if len(t.Files) > 20 {
		t.Files = t.Files[:20]
	}
	a.mu.Lock()
	a.transfers = append([]*Transfer{t}, a.transfers...)
	// remember the last fifty that are over
	over := 0
	a.transfers = slices.DeleteFunc(a.transfers, func(x *Transfer) bool {
		if x.State == "done" || x.State == "failed" {
			over++
		}
		return over > 50 && (x.State == "done" || x.State == "failed")
	})
	a.mu.Unlock()
	a.tell("transfers")
	return t
}

func (a *App) change(t *Transfer, f func()) {
	a.mu.Lock()
	f()
	a.mu.Unlock()
	a.tell("transfers")
}

// progress notes bytes moved, telling the page a few times a second at most.
func (a *App) progress(t *Transfer, moved int64) {
	a.mu.Lock()
	t.Moved = moved
	tell := time.Since(t.told) > 300*time.Millisecond
	if tell {
		t.told = time.Now()
	}
	a.mu.Unlock()
	if tell {
		a.tell("transfers")
	}
}

func (a *App) finish(t *Transfer, err error) {
	a.change(t, func() {
		if t.State == "done" || t.State == "failed" {
			return
		}
		t.State = "done"
		if err != nil {
			t.State, t.Error = "failed", err.Error()
			if errors.Is(err, context.Canceled) {
				t.Error = "stopped"
			}
		}
	})
}

// inbox is where received files go.
func (a *App) inbox() (Store, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if s := a.stores[a.cfg.Inbox]; s != nil {
		return s, nil
	}
	for _, l := range a.cfg.Locations {
		if s := a.stores[l.ID]; s != nil && l.Kind == "folder" {
			return s, nil
		}
	}
	return nil, errors.New("there's nowhere to put received files: add a location first")
}

const received = "Received"

// keep stores one received file, beside anything that already has its name.
func (a *App) keep(ctx context.Context, name string, size int64, r io.Reader) error {
	s, err := a.inbox()
	if err != nil {
		return err
	}
	p, err := clean(received + "/" + name)
	if err != nil {
		return err
	}
	if f, ok := s.(*folder); ok {
		if free, _ := space(f.path); free > 0 && uint64(size) > free {
			return errors.New("there isn't enough room")
		}
		p = f.free(p)
	} else {
		p = freeName(p, func(q string) bool { _, err := s.Stat(ctx, q); return err == nil })
	}
	return a.putAny(ctx, s, p, size, r)
}

// trusts says whether a device's files are always accepted. Call it with mu held.
func (a *App) trusts(id string) bool {
	return slices.ContainsFunc(a.cfg.Trusted, func(t Trusted) bool { return t.ID == id })
}

// hooks connect nearby devices to the person and places here.
func (a *App) hooks() nearby.Hooks {
	byTicket := func(ticket string) *Transfer { // with mu held
		for _, t := range a.transfers {
			if t.ticket == ticket {
				return t
			}
		}
		return nil
	}
	return nearby.Hooks{
		Card:    func() nearby.Card { a.mu.RLock(); defer a.mu.RUnlock(); return nearby.Here(a.cfg.Name, a.port) },
		PIN:     func() string { a.mu.RLock(); defer a.mu.RUnlock(); return a.cfg.PIN },
		On:      func() bool { a.mu.RLock(); defer a.mu.RUnlock(); return a.cfg.Nearby },
		Trusted: func(id string) bool { a.mu.RLock(); defer a.mu.RUnlock(); return a.trusts(id) },
		Ask: func(ctx context.Context, ticket string, o nearby.Offer) bool {
			t := &Transfer{Way: "in", Who: o.From.Name, Count: len(o.Files), State: "asking", Text: o.Text, answer: make(chan bool, 1), from: o.From, ticket: ticket, Known: o.From.ID != ""}
			for _, f := range o.Files {
				t.Files = append(t.Files, f.Name)
				t.Total += f.Size
			}
			a.mu.RLock()
			ok := (a.cfg.AutoTake || a.trusts(o.From.ID)) && o.Text == ""
			a.mu.RUnlock()
			if ok {
				t.State = "running"
			}
			a.begin(t)
			if !ok {
				select {
				case ok = <-t.answer:
				case <-ctx.Done():
				case <-time.After(3 * time.Minute):
				}
			}
			if !ok {
				a.finish(t, errors.New("declined"))
				return false
			}
			a.change(t, func() { t.State = "running" })
			return true
		},
		Save: func(ticket, name string, size int64, r io.Reader) error {
			a.mu.RLock()
			t := byTicket(ticket)
			var before int64
			if t != nil {
				before = t.settled
			}
			a.mu.RUnlock()
			if t == nil {
				return errors.New("it's over")
			}
			var n int64
			err := a.keep(a.background, name, size, &meter{r, func(k int64) { n += k; a.progress(t, before+n) }})
			if err == nil {
				a.mu.Lock()
				t.settled += size
				a.mu.Unlock()
			}
			return err
		},
		Done: func(ticket string, err error) {
			a.mu.RLock()
			t := byTicket(ticket)
			a.mu.RUnlock()
			if t != nil {
				a.finish(t, err)
				a.tell("files")
			}
		},
	}
}

// gather lists every file in the chosen files and folders, ready to send.
func gather(ctx context.Context, s Store, paths []string) ([]Offered, error) {
	var out []Offered
	add := func(p, name string, size int64) {
		out = append(out, Offered{name, size, func(ctx context.Context) (io.ReadCloser, error) { return s.Read(ctx, p) }})
	}
	var down func(p, name string) error
	down = func(p, name string) error {
		if f, ok := s.(*folder); ok {
			return f.walk(ctx, p, func(at string, i fs.FileInfo) error {
				if !i.IsDir() {
					add(at, name+strings.TrimPrefix(at, p), i.Size())
				}
				if len(out) > 100_000 {
					return errors.New("that's too many files at once: zip them first")
				}
				return nil
			})
		}
		l, err := s.List(ctx, p)
		if err != nil {
			return err
		}
		for _, e := range l {
			if e.Dir {
				if err := down(path.Join(p, e.Name), name+"/"+e.Name); err != nil {
					return err
				}
			} else {
				add(path.Join(p, e.Name), name+"/"+e.Name, e.Size)
			}
		}
		return nil
	}
	for _, p := range paths {
		e, err := s.Stat(ctx, p)
		if err != nil {
			return nil, err
		}
		if e.Dir {
			err = down(p, path.Base(p))
		} else {
			add(p, path.Base(p), e.Size)
		}
		if err != nil {
			return nil, err
		}
	}
	if len(out) == 0 {
		return nil, errors.New("there are no files in there")
	}
	return out, nil
}

func names(l []Offered) (n []string, total int64) {
	for _, f := range l {
		n = append(n, f.Name)
		total += f.Size
	}
	return
}
