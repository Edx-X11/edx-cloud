package drive

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	cookieName  = "edx_drive"
	sessionLife = 30 * 24 * time.Hour
)

// session is a signed-in browser. Only a hash of its cookie is kept.
type session struct {
	User  string    `json:"user"` // "" for the person at this computer
	Local bool      `json:"local,omitempty"`
	Until time.Time `json:"until"`
	ID    string    `json:"id,omitempty"`
	Made  time.Time `json:"made,omitzero"`
	From  string    `json:"from,omitempty"`
	Agent string    `json:"agent,omitempty"`
	Proof string    `json:"proof,omitempty"` // of the password it was made with, so changing that signs everyone out
}

func hashed(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }

func (a *App) loadSessions() {
	b, err := os.ReadFile(filepath.Join(a.dir, "sessions.json"))
	if err == nil {
		json.Unmarshal(b, &a.sessions)
	}
	if a.sessions == nil {
		a.sessions = map[string]session{}
	}
}

func (a *App) saveSessions() { // with mu held
	keep := map[string]session{}
	for k, s := range a.sessions {
		if !s.Local {
			keep[k] = s
		}
	}
	b, _ := json.Marshal(keep)
	writePrivate(filepath.Join(a.dir, "sessions.json"), b)
}

func (a *App) sweepSessions() {
	a.mu.Lock()
	defer a.mu.Unlock()
	for k, s := range a.sessions {
		if time.Now().After(s.Until) {
			delete(a.sessions, k)
		}
	}
	a.saveSessions()
}

func (a *App) signIn(w http.ResponseWriter, r *http.Request, s session) {
	t := token(32)
	s.Until = time.Now().Add(sessionLife)
	s.ID, s.Made, s.From, s.Agent = token(8), time.Now().UTC(), from(r), r.UserAgent()
	if len(s.Agent) > 300 {
		s.Agent = s.Agent[:300]
	}
	a.mu.Lock()
	a.sessions[hashed(t)] = s
	if !s.Local {
		a.saveSessions()
	}
	a.mu.Unlock()
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: t, Path: "/", MaxAge: int(sessionLife.Seconds()), HttpOnly: true, Secure: r.TLS != nil, SameSite: http.SameSiteStrictMode})
}

// owner is the person sitting at the computer EDX Drive runs on.
var owner = User{Admin: true}

// who is the person making a request, or nil.
func (a *App) who(r *http.Request, here bool) *User {
	c, err := r.Cookie(cookieName)
	if err != nil {
		return nil
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	s, ok := a.sessions[hashed(c.Value)]
	if !ok || time.Now().After(s.Until) {
		return nil
	}
	if s.Local {
		if !here { // a cookie for this computer is no good anywhere else
			return nil
		}
		u := owner
		return &u
	}
	u := a.cfg.user(s.User)
	if u == nil || s.Proof != hashed(u.Password) {
		return nil
	}
	v := *u
	v.Access = map[string]string{}
	for k, x := range u.Access {
		v.Access[k] = x
	}
	return &v
}

// guard slows down guessing: after a few wrong passwords an address waits, longer each time.
type guard struct {
	mu   sync.Mutex
	bad  map[string]*strikes
	work chan struct{} // hashing is slow on purpose, so only a few at once
	good map[string]time.Time
}

type strikes struct {
	n    int
	last time.Time
}

func newGuard() *guard {
	return &guard{bad: map[string]*strikes{}, work: make(chan struct{}, 3), good: map[string]time.Time{}}
}

// from is who to count a guess against: an address, or a whole network for IPv6, where addresses are free.
func from(r *http.Request) string {
	h, _, _ := net.SplitHostPort(r.RemoteAddr)
	return fromIP(h)
}

func fromIP(h string) string {
	ip, err := netip.ParseAddr(h)
	if err != nil {
		return h
	}
	ip = ip.Unmap().WithZone("")
	if ip.Is6() {
		p, _ := ip.Prefix(64)
		return p.String()
	}
	return ip.String()
}

func (g *guard) wait(who string) time.Duration {
	g.mu.Lock()
	defer g.mu.Unlock()
	s := g.bad[who]
	if s == nil || s.n < 5 {
		return 0
	}
	hold := min(15*time.Minute, time.Duration(1<<min(12, s.n-5))*5*time.Second)
	return max(0, hold-time.Since(s.last))
}

func (g *guard) note(who string, ok bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if ok {
		delete(g.bad, who)
		return
	}
	if len(g.bad) > 10_000 { // forget the oldest rather than fill up
		for k, s := range g.bad {
			if time.Since(s.last) > time.Hour || len(g.bad) > 20_000 {
				delete(g.bad, k)
			}
		}
	}
	s := g.bad[who]
	if s == nil || time.Since(s.last) > 24*time.Hour {
		s = &strikes{}
		g.bad[who] = s
	}
	s.n++
	s.last = time.Now()
}

// forget makes programs sign in afresh.
func (g *guard) forget() { g.mu.Lock(); clear(g.good); g.mu.Unlock() }

var errWait = errors.New("too many wrong passwords: wait a few minutes and try again")

// try checks a password for whoever is asking.
func (g *guard) try(ctx context.Context, who, hash, password string) error {
	if g.wait(who) > 0 {
		return errWait
	}
	if len(password) > 1000 {
		return errors.New("wrong name or password")
	}
	select {
	case g.work <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-g.work }()
	if g.wait(who) > 0 { // others from there may have failed while this one queued
		return errWait
	}
	ok := checkPassword(hash, password)
	g.note(who, ok)
	if !ok {
		return errors.New("wrong name or password")
	}
	return nil
}

func (a *App) checkUser(ctx context.Context, who, name, password string) (*User, error) {
	a.mu.RLock()
	hash := nobody
	var v *User
	if u := a.cfg.user(name); u != nil {
		c := *u
		v, hash = &c, u.Password
	}
	a.mu.RUnlock()
	if err := a.guard.try(ctx, who, hash, password); err != nil {
		return nil, err
	}
	if v == nil {
		return nil, errors.New("wrong name or password")
	}
	return v, nil
}

// basic checks a name and password sent with every request, as WebDAV programs do. A right one is remembered for a
// while, since checking is slow.
func (a *App) basic(r *http.Request) (*User, error) {
	name, pass, ok := r.BasicAuth()
	if !ok {
		return nil, errors.New("sign in with your EDX Drive name and password")
	}
	a.mu.RLock()
	hash := ""
	var v User
	if u := a.cfg.user(name); u != nil {
		v, hash = *u, u.Password
	}
	a.mu.RUnlock()
	m := hmac.New(sha256.New, a.secret)
	m.Write([]byte(strings.ToLower(name) + "\x00" + hash + v.TOTP + strconv.Itoa(len(v.Apps)) + "\x00" + pass))
	k := hex.EncodeToString(m.Sum(nil))
	a.guard.mu.Lock()
	until, known := a.guard.good[k]
	a.guard.mu.Unlock()
	if known && hash != "" && time.Now().Before(until) {
		return &v, nil
	}
	u, err := a.appSignIn(r.Context(), from(r), name, pass)
	if err != nil {
		return nil, err
	}
	a.guard.mu.Lock()
	if len(a.guard.good) > 1000 {
		clear(a.guard.good)
	}
	a.guard.good[k] = time.Now().Add(15 * time.Minute)
	a.guard.mu.Unlock()
	return u, nil
}

// pass is what a browser holds once it has given a share's password.
func (a *App) pass(s *Share) string {
	m := hmac.New(sha256.New, a.secret)
	m.Write([]byte("share\x00" + s.ID + "\x00" + s.Password))
	return hex.EncodeToString(m.Sum(nil))
}

func same(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }
