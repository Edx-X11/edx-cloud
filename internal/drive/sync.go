package drive

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Edx-X11/edx-cloud/internal/nearby"
	"github.com/Edx-X11/edx-cloud/internal/netdrive"
)

// Place is a folder in a location.
type Place struct {
	Loc  string `json:"loc"`
	Path string `json:"path"`
}

// Job keeps two places in step, by itself if it has a schedule.
type Job struct {
	ID    string    `json:"id"`
	Name  string    `json:"name"`
	A     Place     `json:"a"`
	B     Place     `json:"b"`
	Mode  string    `json:"mode"`  // "both": changes go both ways. "backup": from A to B, and nothing in B is ever deleted
	Every int       `json:"every"` // minutes, or 0 for only when asked
	Last  time.Time `json:"last,omitzero"`
	Said  string    `json:"said,omitempty"`
	Bad   bool      `json:"bad,omitempty"`
	Data  bool      `json:"data,omitempty"` // on a phone: also when it isn't on Wi-Fi
	Hold  bool      `json:"hold,omitempty"` // it wants the person to look before it goes on
}

// known is what a file was like in both places when they last agreed.
type known struct {
	Size int64     `json:"s"`
	A    time.Time `json:"a"`
	B    time.Time `json:"b"`
}

type syncer struct {
	app  *App
	a, b Store
	pa   string
	pb   string
	mode string
	was  map[string]known
	now  map[string]known
	t    *Transfer
	shut []string  // folders that one side wouldn't let us into: nothing is known about what's in them
	kept time.Time // when what's known was last written down
	keep func(map[string]known)

	sent, got, gone, both int
	wrong                 []string
}

// passing is for what phones keep for themselves: unfinished files, their own bin, and small pictures of pictures.
func passing(name string, dir bool) bool {
	if dir {
		return name == ".thumbnails"
	}
	return strings.HasPrefix(name, ".edx-") || strings.HasPrefix(name, ".pending-") || strings.HasPrefix(name, ".trashed-")
}

// tree lists every file below a folder, and the folders it wasn't let into. Android keeps some closed to every app.
func tree(ctx context.Context, s Store, top string) (map[string]Entry, []string, error) {
	var shut []string
	out := map[string]Entry{}
	var down func(rel string, deep int) error
	down = func(rel string, deep int) error {
		if deep > 100 || len(out) > 1_000_000 {
			return errors.New("there's too much in there to keep in step")
		}
		l, err := s.List(ctx, path.Join(top, rel))
		if deep > 0 && errors.Is(err, fs.ErrPermission) {
			shut = append(shut, rel)
			return nil
		}
		if err != nil {
			return err
		}
		for _, e := range l {
			p := path.Join(rel, e.Name)
			if passing(e.Name, e.Dir) {
				continue
			}
			if e.Dir {
				if err := down(p, deep+1); err != nil {
					return err
				}
			} else {
				out[p] = e
			}
		}
		return ctx.Err()
	}
	err := down("", 0)
	return out, shut, err
}

func (s *syncer) closed(p string) bool {
	return slices.ContainsFunc(s.shut, func(d string) bool { return strings.HasPrefix(p, d+"/") })
}

// remember writes down what's known so far now and then, so that being stopped doesn't mean starting afresh.
func (s *syncer) remember() {
	if s.keep == nil || time.Since(s.kept) < 20*time.Second {
		return
	}
	s.kept = time.Now()
	m := make(map[string]known, len(s.was)+len(s.now))
	maps.Copy(m, s.was)
	maps.Copy(m, s.now)
	s.keep(m)
}

func (s *syncer) problem(p string, err error) {
	_, t := explain(err)
	if len(s.wrong) < 1000 {
		s.wrong = append(s.wrong, p+": "+t)
	}
}

// move copies one file over, and remembers what it's like on both sides now.
func (s *syncer) move(ctx context.Context, p string, fromA bool) bool {
	from, to, pf, pt := s.a, s.b, path.Join(s.pa, p), path.Join(s.pb, p)
	if !fromA {
		from, to, pf, pt = to, from, pt, pf
	}
	err := func() error {
		was, err := from.Stat(ctx, pf)
		if err != nil {
			return err
		}
		in, err := from.Read(ctx, pf)
		if err != nil {
			return err
		}
		defer in.Close()
		if d := path.Dir(pt); d != "." {
			if _, err := to.Stat(ctx, d); err != nil {
				if err := to.Mkdir(ctx, d); err != nil && !errors.Is(err, fs.ErrExist) {
					return err
				}
			}
		}
		if err := to.Put(netdrive.Dated(ctx, was.Mod), pt, was.Size, &meter{&stopper{ctx, in}, func(n int64) {
			s.app.mu.RLock()
			m := s.t.Moved
			s.app.mu.RUnlock()
			s.app.progress(s.t, m+n)
		}}); err != nil {
			return err
		}
		if f, ok := to.(*folder); ok {
			f.setTime(pt, was.Mod)
		}
		after, err := from.Stat(ctx, pf)
		if err != nil {
			return err
		}
		if after.Size != was.Size || !after.Mod.Equal(was.Mod) {
			return errors.New("it changed while it was being copied: next time")
		}
		there, err := to.Stat(ctx, pt)
		if err != nil {
			return err
		}
		k := known{was.Size, was.Mod, there.Mod}
		if !fromA {
			k.A, k.B = k.B, k.A
		}
		s.now[p] = k
		return nil
	}()
	if err != nil {
		s.problem(p, err)
		if k, ok := s.was[p]; ok {
			s.now[p] = k
		}
		return false
	}
	return true
}

func digest(ctx context.Context, s Store, p string) ([]byte, error) {
	in, err := s.Read(ctx, p)
	if err != nil {
		return nil, err
	}
	defer in.Close()
	h := sha256.New()
	_, err = io.Copy(h, &stopper{ctx, in})
	return h.Sum(nil), err
}

func (s *syncer) alike(ctx context.Context, p string, a, b Entry) bool {
	if a.Size != b.Size {
		return false
	}
	if d := a.Mod.Sub(b.Mod).Abs(); !a.Mod.IsZero() && d < 2*time.Second { // copied with its date: some places only keep whole seconds, or every other one
		return true
	}
	x, e1 := digest(ctx, s.a, path.Join(s.pa, p))
	y, e2 := digest(ctx, s.b, path.Join(s.pb, p))
	return e1 == nil && e2 == nil && string(x) == string(y)
}

// clash is when both sides changed. The newer keeps the name, the other is kept beside it, on both sides.
func (s *syncer) clash(ctx context.Context, p string, a, b Entry) {
	aWins := !b.Mod.After(a.Mod)
	lose, st, pre := b, s.b, s.pb
	if !aWins {
		lose, st, pre = a, s.a, s.pa
	}
	ext := path.Ext(p)
	if ext == path.Base(p) {
		ext = ""
	}
	side := freeName(fmt.Sprintf("%s (older, %s)%s", strings.TrimSuffix(p, ext), lose.Mod.Local().Format("2006-01-02 15.04"), ext), func(q string) bool {
		_, e1 := s.a.Stat(ctx, path.Join(s.pa, q))
		_, e2 := s.b.Stat(ctx, path.Join(s.pb, q))
		return e1 == nil || e2 == nil
	})
	if err := s.app.copy(ctx, st, st, path.Join(pre, p), path.Join(pre, side), s.t); err != nil {
		s.problem(p, err)
		return
	}
	s.both++
	// the winner replaces it only once the other is safely on both sides
	if s.move(ctx, side, !aWins) {
		s.move(ctx, p, aWins)
	}
}

var errHold = errors.New("most of the files have gone from one side since last time, so nothing was changed. Is a disk missing? If you meant it, choose Go on anyway")

func (s *syncer) run(ctx context.Context, force bool) error {
	a, shut, err := tree(ctx, s.a, s.pa)
	if err != nil {
		return fmt.Errorf("the first side can't be read: %w", err)
	}
	b, shutB, err := tree(ctx, s.b, s.pb)
	s.shut = append(shut, shutB...)
	if errors.Is(err, fs.ErrNotExist) && len(s.was) == 0 && s.pb != "." { // it's made the first time
		if err = s.b.Mkdir(ctx, s.pb); err != nil {
			return fmt.Errorf("the folder %s isn't there and can't be made: %w", s.pb, err)
		}
		b = map[string]Entry{}
	}
	if err != nil {
		return fmt.Errorf("the second side can't be read: %w", err)
	}
	if n := len(s.was); s.mode == "both" && n >= 5 && !force {
		ga, gb := 0, 0
		for p := range s.was {
			if s.closed(p) {
				continue
			}
			if _, ok := a[p]; !ok {
				ga++
			}
			if _, ok := b[p]; !ok {
				gb++
			}
		}
		if ga*2 > n && gb*2 <= n || gb*2 > n && ga*2 <= n {
			return errHold
		}
	}
	all := make([]string, 0, len(a)+len(b))
	for p := range a {
		all = append(all, p)
	}
	for p := range b {
		if _, ok := a[p]; !ok {
			all = append(all, p)
		}
	}
	slices.Sort(all)
	same := map[string]int{} // names that are one and the same to a phone, a Mac or Windows
	for _, p := range all {
		same[strings.ToLower(p)]++
	}
	for _, p := range all {
		if ctx.Err() != nil {
			// what hasn't been looked at stays as it was known
			for q, k := range s.was {
				if _, ok := s.now[q]; !ok {
					s.now[q] = k
				}
			}
			return ctx.Err()
		}
		x, inA := a[p]
		y, inB := b[p]
		k, before := s.was[p]
		s.remember()
		if s.closed(p) {
			if before {
				s.now[p] = k
			}
			continue
		}
		if same[strings.ToLower(p)] > 1 && inA != inB {
			// copying it could land on its near namesake, and deleting it could delete that
			st, at := s.a, path.Join(s.pa, p)
			if inA {
				st, at = s.b, path.Join(s.pb, p)
			}
			if _, err := st.Stat(ctx, at); err == nil {
				s.problem(p, errors.New("another file has the same name but for capitals, and one side can't tell them apart: rename one"))
				if before {
					s.now[p] = k
				}
				continue
			}
		}
		newA := inA && (!before || x.Size != k.Size || !x.Mod.Equal(k.A))
		newB := inB && (!before || y.Size != k.Size || !y.Mod.Equal(k.B))
		if s.mode == "backup" {
			switch {
			case !inA:
			case !inB || newA && !(!before && s.alike(ctx, p, x, y)):
				if s.move(ctx, p, true) {
					s.sent++
				}
			default:
				s.now[p] = known{x.Size, x.Mod, y.Mod}
			}
			continue
		}
		switch {
		case inA && inB && !newA && !newB:
			s.now[p] = k
		case inA && inB && newA && newB:
			if s.alike(ctx, p, x, y) {
				s.now[p] = known{x.Size, x.Mod, y.Mod}
			} else {
				s.clash(ctx, p, x, y)
			}
		case newA:
			if s.move(ctx, p, true) {
				s.sent++
			}
		case newB:
			if s.move(ctx, p, false) {
				s.got++
			}
		case inA: // it was deleted from the other side, and hasn't changed here
			s.remove(ctx, s.a, s.pa, p, k)
		default:
			s.remove(ctx, s.b, s.pb, p, k)
		}
	}
	return nil
}

func (s *syncer) remove(ctx context.Context, st Store, pre, p string, k known) {
	if err := st.Delete(ctx, path.Join(pre, p)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		s.problem(p, err)
		s.now[p] = k
		return
	}
	s.gone++
}

func (a *App) syncFile(id string) string { return filepath.Join(a.dir, "sync", id+".json") }

// runJob does a job once. Only one goes at a time, so that two that share a folder don't trip over each other.
func (a *App) runJob(ctx context.Context, id string, force bool) error {
	a.syncMu.Lock()
	defer a.syncMu.Unlock()
	a.mu.RLock()
	var j *Job
	for _, x := range a.cfg.Jobs {
		if x.ID == id {
			c := x
			j = &c
		}
	}
	a.mu.RUnlock()
	if j == nil {
		return errors.New("that's gone")
	}
	s := &syncer{app: a, mode: j.Mode, was: map[string]known{}, now: map[string]known{}}
	var err, e2 error
	if s.a, err = a.store(&owner, j.A.Loc, j.Mode == "both"); err == nil {
		s.b, err = a.store(&owner, j.B.Loc, true)
	}
	if s.pa, e2 = clean(j.A.Path); err == nil {
		err = e2
	}
	if s.pb, e2 = clean(j.B.Path); err == nil {
		err = e2
	}
	if err == nil {
		b, e := os.ReadFile(a.syncFile(id))
		if e == nil {
			e = json.Unmarshal(b, &s.was)
		} else if errors.Is(e, fs.ErrNotExist) {
			e = nil
		}
		err = e
	}
	if err == nil {
		run, stop := context.WithCancel(ctx)
		s.t = a.begin(&Transfer{Way: "sync", Who: j.Name, State: "running", cancel: stop})
		s.kept, s.keep = time.Now(), func(m map[string]known) {
			b, _ := json.Marshal(m)
			if os.MkdirAll(filepath.Join(a.dir, "sync"), 0o700) == nil {
				writePrivate(a.syncFile(id), b)
			}
		}
		if a.opt.Mobile { // the app keeps the phone awake in between
			fmt.Println("edx-busy")
			defer fmt.Println("edx-idle")
		}
		err = s.run(run, force)
		stop()
		if len(s.now) > 0 || err == nil {
			b, _ := json.Marshal(s.now)
			e := os.MkdirAll(filepath.Join(a.dir, "sync"), 0o700)
			if e == nil {
				e = writePrivate(a.syncFile(id), b)
			}
			if err == nil {
				err = e
			}
		}
		a.finish(s.t, err)
		if err == nil && s.sent+s.got+s.gone+s.both == 0 { // nothing worth showing
			a.change(s.t, func() { a.drop(s.t.ID) })
		}
	}
	said, bad := "", false
	switch {
	case err != nil:
		if _, said = explain(err); errors.Is(err, context.Canceled) {
			said = "stopped part of the way"
		}
		bad = true
	case len(s.wrong) > 0:
		said, bad = fmt.Sprintf("%d didn't work: %s", len(s.wrong), s.wrong[0]), true
	default:
		var l []string
		for _, x := range []struct {
			n int
			s string
		}{{s.sent, "copied across"}, {s.got, "copied back"}, {s.gone, "deleted"}, {s.both, "changed on both sides, both kept"}} {
			if x.n > 0 {
				l = append(l, fmt.Sprintf("%d %s", x.n, x.s))
			}
		}
		if said = strings.Join(l, ", "); said == "" {
			said = "everything matches"
		}
	}
	a.edit(func(c *Config) error {
		for i := range c.Jobs {
			if c.Jobs[i].ID == id {
				c.Jobs[i].Last, c.Jobs[i].Said, c.Jobs[i].Bad, c.Jobs[i].Hold = time.Now().UTC(), said, bad, errors.Is(err, errHold)
			}
		}
		return nil
	})
	if bad && !(j.Bad && j.Said == said) { // not the same thing every few minutes
		a.record(Event{Who: "Sync", What: j.Name + ": " + said, Bad: true})
	}
	a.tell("files")
	return err
}

// keepSyncing runs jobs when they're due.
func (a *App) keepSyncing(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(20 * time.Second):
		}
		a.mu.RLock()
		var due []string
		away := a.opt.Mobile && len(nearby.Addresses()) == 0
		for _, j := range a.cfg.Jobs {
			if j.Every > 0 && !j.Hold && (j.Data || !away) && time.Since(j.Last) >= time.Duration(j.Every)*time.Minute {
				due = append(due, j.ID)
			}
		}
		a.mu.RUnlock()
		for _, id := range due {
			if ctx.Err() == nil {
				a.runJob(ctx, id, false)
			}
		}
	}
}

func (a *App) syncRoutes(in func(string, bool, handler)) {
	in("POST /api/sync", true, func(w http.ResponseWriter, r *http.Request, u *User) error {
		var q Job
		if !read(w, r, &q) {
			return nil
		}
		q.Name = strings.TrimSpace(q.Name)
		if q.Mode != "both" && q.Mode != "backup" || q.Every < 0 || q.Every > 60*24*31 || len(q.Name) > 80 {
			return errors.New("that makes no sense")
		}
		var err error
		if q.A.Path, err = clean(q.A.Path); err != nil {
			return err
		}
		if q.B.Path, err = clean(q.B.Path); err != nil {
			return err
		}
		err = a.edit(func(c *Config) error {
			x, y := c.location(q.A.Loc), c.location(q.B.Loc)
			if x == nil || y == nil {
				return errNotYours
			}
			fa, fb := q.A.Path, q.B.Path
			if x.Kind == "folder" && y.Kind == "folder" { // two locations can be the same folder, or one inside the other
				fa, fb = filepath.Join(x.Path, fa), filepath.Join(y.Path, fb)
				if within(fa, fb) || within(fb, fa) {
					return errors.New("one of those is inside the other")
				}
			} else if q.A.Loc == q.B.Loc && (fa == fb || fa == "." || fb == "." || strings.HasPrefix(fa+"/", fb+"/") || strings.HasPrefix(fb+"/", fa+"/")) {
				return errors.New("one of those is inside the other")
			}
			q.ID, q.Last, q.Said, q.Bad, q.Hold = token(6), time.Time{}, "", false, false
			if q.Name == "" {
				q.Name = x.Name + " and " + y.Name
			}
			c.Jobs = append(c.Jobs, q)
			return nil
		})
		if err != nil {
			return err
		}
		go a.runJob(a.background, q.ID, false)
		answer(w, q.ID)
		return nil
	})
	in("POST /api/sync/do", true, func(w http.ResponseWriter, r *http.Request, u *User) error {
		var q struct{ ID, Do string }
		if !read(w, r, &q) {
			return nil
		}
		switch q.Do {
		case "run", "force":
			go a.runJob(a.background, q.ID, q.Do == "force")
		case "remove":
			if err := a.edit(func(c *Config) error {
				if !slices.ContainsFunc(c.Jobs, func(j Job) bool { return j.ID == q.ID }) {
					return errors.New("that's gone already")
				}
				c.Jobs = slices.DeleteFunc(c.Jobs, func(j Job) bool { return j.ID == q.ID })
				return nil
			}); err != nil {
				return err
			}
			os.Remove(a.syncFile(q.ID))
		}
		answer(w, true)
		return nil
	})
}
