package drive

import (
	"context"
	"net"
	"strconv"
	"time"

	"github.com/Edx-X11/edx-cloud/internal/nat"
	"github.com/Edx-X11/edx-cloud/internal/nearby"
)

// Reach is how this device can be reached.
type Reach struct {
	On      bool     `json:"on"`
	Busy    bool     `json:"busy"`
	Via     string   `json:"via,omitempty"`
	Public  string   `json:"public,omitempty"`
	Port    int      `json:"port,omitempty"`
	Shared  bool     `json:"shared"`
	Problem string   `json:"problem,omitempty"`
	URL     string   `json:"url,omitempty"`
	Local   []string `json:"local"`
}

// keepOpen asks the router to forward the port for as long as "Reach it from anywhere" is on, and closes it after.
func (a *App) keepOpen(ctx context.Context) {
	var m *nat.Mapping
	shut := func() {
		if m != nil {
			c, stop := context.WithTimeout(context.Background(), 4*time.Second)
			m.Close(c)
			stop()
			m = nil
		}
	}
	defer shut()
	for {
		a.mu.RLock()
		// never put a drive on the internet that anyone could walk into
		on := a.cfg.Anywhere && a.hasAdmin()
		port := a.port
		a.mu.RUnlock()
		wait := 24 * time.Hour
		if !on {
			shut()
			a.setReach(Reach{})
		} else {
			if m == nil {
				a.setReach(Reach{On: true, Busy: true})
			}
			c, stop := context.WithTimeout(ctx, 25*time.Second)
			var err error
			if m != nil {
				err = m.Renew(c)
			}
			if m == nil || err != nil {
				m, err = nat.Open(c, port, port)
			}
			stop()
			if err != nil {
				m = nil
				a.setReach(Reach{On: true, Problem: err.Error()})
				wait = 5 * time.Minute
			} else {
				r := Reach{On: true, Via: m.Via, Port: m.External, Shared: m.Shared()}
				if m.Public.IsValid() {
					r.Public = m.Public.String()
				}
				a.setReach(r)
				wait = nat.Life / 3
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-a.reachChanged:
		case <-time.After(wait):
		}
	}
}

func (a *App) setReach(r Reach) {
	a.mu.Lock()
	a.reach = r
	a.mu.Unlock()
	a.tell("reach")
}

// Reach says how to get here, on the local network and from outside.
func (a *App) Reach() Reach {
	a.mu.RLock()
	defer a.mu.RUnlock()
	r := a.reach
	for _, ip := range nearby.Addresses() {
		r.Local = append(r.Local, "https://"+net.JoinHostPort(ip.String(), strconv.Itoa(a.port)))
	}
	host := a.cfg.Address
	if host == "" && !r.Shared {
		host = r.Public
	}
	if r.On && host != "" {
		port := r.Port
		if port == 0 {
			port = a.port // forwarded by hand
		}
		r.URL = "https://" + net.JoinHostPort(host, strconv.Itoa(port))
		if port == 443 {
			r.URL = "https://" + host
		}
	}
	return r
}
