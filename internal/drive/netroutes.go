package drive

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/Edx-X11/edx-cloud/internal/cloud"
	"github.com/Edx-X11/edx-cloud/internal/nearby"
	"github.com/Edx-X11/edx-cloud/internal/netdrive"
)

// Mounted is a disk or network share this computer has open.
type Mounted struct {
	Name    string `json:"name"`
	Path    string `json:"path"`
	Network bool   `json:"network"`
}

func (a *App) bridged() bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.cfg.LocalSend && a.cfg.Nearby && a.sendErr == "" && !a.opt.NoLAN
}

// devices are the EDX Drives found nearby, then any LocalSend apps.
func (a *App) devices() []nearby.Device {
	l := a.nearby.Devices()
	if a.bridged() {
		for _, d := range a.localsend.Devices() {
			// an EDX Drive with the bridge on is found both ways: its own way is better
			if !slices.ContainsFunc(l, func(e nearby.Device) bool { return e.IP == d.IP && e.Name == d.Name }) {
				l = append(l, d)
			}
		}
	}
	return l
}

func (a *App) netRoutes(in func(string, bool, handler)) {
	in("GET /api/places", true, func(w http.ResponseWriter, r *http.Request, u *User) error {
		l := cloud.Find()
		if l == nil {
			l = []cloud.Synced{}
		}
		answer(w, map[string]any{"clouds": l, "mounted": mounted()})
		return nil
	})
	in("POST /api/quit", true, func(w http.ResponseWriter, r *http.Request, u *User) error {
		if u.Name != "" {
			return errors.New("turn it off at the computer it runs on: from here you couldn't turn it on again")
		}
		answer(w, true)
		select {
		case a.quit <- struct{}{}:
		default:
		}
		return nil
	})
	in("POST /api/login-item", true, func(w http.ResponseWriter, r *http.Request, u *User) error {
		var q struct{ On bool }
		if !read(w, r, &q) {
			return nil
		}
		if err := a.setAtLogin(q.On); err != nil {
			return err
		}
		a.mu.Lock()
		a.login = q.On
		a.mu.Unlock()
		answer(w, true)
		return nil
	})
	in("GET /api/activity", true, func(w http.ResponseWriter, r *http.Request, u *User) error {
		a.logMu.Lock()
		l := append([]Event{}, a.activity...)
		a.logMu.Unlock()
		slices.Reverse(l)
		answer(w, l)
		return nil
	})
	// connect to a drive on another computer, or change how
	in("POST /api/net", true, func(w http.ResponseWriter, r *http.Request, u *User) error {
		var q struct {
			ID, Name, URL, User, Password, Trust string
			Plain                                bool
		}
		if !read(w, r, &q) {
			return nil
		}
		c := netdrive.Config{URL: strings.TrimSpace(q.URL), User: strings.TrimSpace(q.User), Password: q.Password, Trust: q.Trust, Plain: q.Plain}
		if !strings.Contains(c.URL, "://") && c.URL != "" {
			c.URL = "https://" + c.URL
		}
		if q.ID != "" && q.Password == "" {
			a.mu.RLock()
			old := a.cfg.Net[q.ID]
			a.mu.RUnlock()
			if old.URL != c.URL { // a saved password only ever goes where it went before
				return errors.New("type the password again: the address is different")
			}
			c.Password = old.Password
		}
		d, err := netdrive.New(c)
		if err == nil {
			ctx, stop := context.WithTimeout(r.Context(), 30*time.Second)
			defer stop()
			_, err = d.List(ctx, ".")
		}
		var s netdrive.Stranger
		if errors.As(err, &s) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(428)
			answerBody(w, map[string]string{"error": err.Error(), "fingerprint": s.Fingerprint})
			return nil
		}
		if errors.Is(err, netdrive.ErrPlain) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(428)
			answerBody(w, map[string]any{"error": err.Error(), "plain": true})
			return nil
		}
		if err != nil {
			return err
		}
		host := c.URL
		if x, err := url.Parse(c.URL); err == nil {
			host = x.Hostname()
		}
		id := q.ID
		err = a.edit(func(cfg *Config) error {
			if id == "" {
				n := strings.TrimSpace(q.Name)
				if n == "" {
					n = host
				}
				id = token(6)
				cfg.Net[id] = c
				a.open(*cfg.addLocation(Location{ID: id, Name: n, Kind: "network"}))
				return nil
			}
			l := cfg.location(id)
			if l == nil || l.Kind != "network" {
				return errNotYours
			}
			cfg.Net[id] = c
			a.open(*l)
			return nil
		})
		if err != nil {
			return err
		}
		a.note(r, u, "connected the network drive "+host)
		answer(w, id)
		return nil
	})
}
