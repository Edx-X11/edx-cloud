package drive

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Edx-X11/edx-cloud/internal/cloud"
	"github.com/Edx-X11/edx-cloud/internal/localsend"
	"github.com/Edx-X11/edx-cloud/internal/nearby"
	"github.com/Edx-X11/edx-cloud/internal/netdrive"
)

// Version is filled in when a release is built.
var Version = "dev"

var quiet = log.New(io.Discard, "", 0)

// Options are what the command line decides.
type Options struct {
	Dir    string // where settings are kept
	Files  string // the first location, made if there are none
	Port   int    // for the secure address, or 0 for the one in the settings
	Web    int    // for this computer's own address, or 0 for any that's free
	NoLAN  bool   // don't listen to the network at all
	Mobile bool
	Phone  string // the phone's own files, if the app may use them
	Name   string // what to call this device, if nobody has said
}

// App is EDX Drive while it runs.
type App struct {
	opt   Options
	dir   string
	start time.Time

	mu        sync.RWMutex
	cfg       *Config
	stores    map[string]Store
	broken    map[string]string // locations that couldn't be opened, and why
	reach     Reach
	port      int
	web       int
	transfers []*Transfer
	sessions  map[string]session
	nearbyErr string
	sendErr   string // LocalSend
	ftpErr    string
	steps     map[string]int64 // the last sign-in code each person used

	logMu    sync.Mutex
	activity []Event
	logDue   bool
	syncMu   sync.Mutex

	staging      *folder
	reachChanged chan struct{}
	certs        *keeper
	codes        *Codes
	nearby       *nearby.Service
	localsend    *localsend.Service
	openToken    string
	secret       []byte
	guard        *guard
	events       *events
	thumbs       chan struct{}
	background   context.Context
	quit         chan struct{}
	restart      atomic.Bool
	moving       atomic.Int64 // requests that carry files
	update       Update
	mounted      string // where it shows as a drive
	mountErr     string
	login        bool // starts when the person signs in to the computer
}

// New loads the settings from a folder, making them on the first run.
func New(o Options) (*App, error) {
	if err := os.MkdirAll(o.Dir, 0o700); err != nil {
		return nil, err
	}
	cfg, err := loadConfig(o.Dir)
	if err != nil {
		return nil, err
	}
	a := &App{opt: o, dir: o.Dir, start: time.Now(), cfg: cfg, stores: map[string]Store{}, broken: map[string]string{}, sessions: map[string]session{}, steps: map[string]int64{},
		reachChanged: make(chan struct{}, 1), openToken: token(24), secret: make([]byte, 32), guard: newGuard(), events: newEvents(),
		thumbs: make(chan struct{}, 2), background: context.Background(), quit: make(chan struct{}, 1)}
	rand.Read(a.secret)
	if a.cfg.Name == "" {
		a.cfg.Name = strings.TrimSpace(o.Name)
	}
	if o.Mobile { // phones stop programs that take much memory
		debug.SetMemoryLimit(220 << 20)
		a.thumbs = make(chan struct{}, 1)
	}
	if a.cfg.Name == "" {
		h, _ := os.Hostname()
		h, _, _ = strings.Cut(h, ".")
		if h == "" || h == "localhost" {
			h = "My EDX Drive"
		}
		a.cfg.Name = h
	}
	if a.cfg.Accounts == nil {
		a.cfg.Accounts = map[string]*cloud.Account{}
	}
	if a.cfg.SMB == nil {
		a.cfg.SMB = map[string]SMB{}
	}
	if a.cfg.Net == nil {
		a.cfg.Net = map[string]netdrive.Config{}
	}
	if a.cfg.Keys == nil {
		a.cfg.Keys = map[string]cloud.Key{}
	}
	if len(a.cfg.Locations) == 0 && o.Files != "" {
		if err := os.MkdirAll(o.Files, 0o755); err != nil {
			return nil, err
		}
		l := a.cfg.addLocation(Location{Name: "Files", Kind: "folder", Path: o.Files})
		a.cfg.Inbox = l.ID
	}
	if o.Phone != "" && a.cfg.PhoneLoc == "" { // only once: it can be taken out again
		a.cfg.PhoneLoc = a.cfg.addLocation(Location{Name: "This phone", Kind: "folder", Path: o.Phone}).ID
	}
	for _, l := range a.cfg.Locations {
		a.open(l)
	}
	stage := filepath.Join(o.Dir, "staging")
	if err := os.MkdirAll(stage, 0o700); err != nil {
		return nil, err
	}
	if a.staging, err = openFolder(stage); err != nil {
		return nil, err
	}
	own, err := ownCert(o.Dir, a.cfg.Name, a.cfg.Address, nearby.Addresses())
	if err != nil {
		return nil, err
	}
	a.certs = &keeper{own: own}
	a.certs.set(a.cfg.Cert, a.cfg.Key)
	a.codes = newCodes(func() []byte {
		c, _ := a.certs.get(nil)
		return hashBytes(c.Certificate[0])
	})
	if a.nearby, err = nearby.New(own, a.hooks()); err != nil {
		return nil, err
	}
	a.localsend = localsend.New(own, a.hooks())
	a.loadSessions()
	a.loadActivity()
	a.login = a.atLogin()
	a.sweepUpdate()
	a.update.How = a.how()
	return a, a.cfg.save(a.dir)
}

// open makes a location usable. Call it with mu held, or before anything else runs.
func (a *App) open(l Location) {
	delete(a.broken, l.ID)
	if l.Kind == "network" {
		d, err := netdrive.New(a.cfg.Net[l.ID])
		if err != nil {
			a.broken[l.ID] = err.Error()
			return
		}
		a.stores[l.ID] = network{d}
		return
	}
	if l.Kind != "folder" {
		acc := a.cfg.Accounts[l.ID]
		if acc == nil {
			a.broken[l.ID] = "connect this account again"
			return
		}
		acc.Changed = func(*cloud.Account) {
			go func() { // it may be told while the settings are in use
				a.mu.Lock()
				defer a.mu.Unlock()
				a.cfg.save(a.dir)
			}()
		}
		a.stores[l.ID] = remote{acc}
		return
	}
	f, err := openFolder(l.Path)
	if err != nil {
		a.broken[l.ID] = "this folder can't be opened: is its disk connected?"
		return
	}
	f.keepOut(a.dir)
	a.stores[l.ID] = f
}

// store finds a location that a person may use.
func (a *App) store(u *User, loc string, write bool) (Store, error) {
	c := u.can(loc)
	if c == "" {
		return nil, errNotYours
	}
	if write && c != "write" {
		return nil, errReadOnly
	}
	a.mu.RLock()
	s, why, l := a.stores[loc], a.broken[loc], a.cfg.location(loc)
	a.mu.RUnlock()
	if s != nil {
		return s, nil
	}
	if l == nil {
		return nil, errNotYours
	}
	if l.Kind == "folder" { // a disk that has been plugged in since
		a.reconnect(l)
		a.mu.Lock()
		a.open(*l)
		s, why = a.stores[loc], a.broken[loc]
		a.mu.Unlock()
		if s != nil {
			return s, nil
		}
	}
	return nil, errors.New(why)
}

var (
	errNotYours = errors.New("there's no such location, or it isn't shared with you")
	errReadOnly = errors.New("you can look at this location but not change it")
)

func (a *App) hasAdmin() bool {
	return slices.ContainsFunc(a.cfg.Users, func(u User) bool { return u.Admin && u.Password != "" })
}

// edit changes the settings and saves them, or puts them back if they can't be saved.
func (a *App) edit(f func(c *Config) error) error {
	a.mu.Lock()
	before, _ := json.Marshal(a.cfg)
	err := f(a.cfg)
	if err == nil {
		err = a.cfg.save(a.dir)
	}
	if err != nil {
		old := &Config{}
		json.Unmarshal(before, old)
		for id, acc := range old.Accounts {
			if now := a.cfg.Accounts[id]; now != nil {
				acc.Changed = now.Changed
			}
		}
		if old.Accounts == nil {
			old.Accounts = map[string]*cloud.Account{}
		}
		if old.SMB == nil {
			old.SMB = map[string]SMB{}
		}
		if old.Net == nil {
			old.Net = map[string]netdrive.Config{}
		}
		if old.Keys == nil {
			old.Keys = map[string]cloud.Key{}
		}
		a.cfg = old
	}
	a.mu.Unlock()
	a.tell("state")
	return err
}

func (a *App) tell(what string) { a.events.send(what) }

// Running is left in the settings folder for other commands to find this one by.
type Running struct {
	Web   int    `json:"web"`
	Token string `json:"token"`
	PID   int    `json:"pid"`
}

func listen(host string, port int) (net.Listener, error) {
	var last error
	for i := 0; i < 20; i++ {
		l, err := net.Listen("tcp", net.JoinHostPort(host, strconv.Itoa(port+i)))
		if err == nil {
			return l, nil
		}
		last = err
	}
	return nil, last
}

// Run serves until the context ends. Ready is given the address for the person at this computer.
func (a *App) Run(ctx context.Context, ready func(open string)) error {
	a.background = ctx
	web, err := listen("127.0.0.1", a.opt.Web)
	if err != nil {
		return err
	}
	a.web = web.Addr().(*net.TCPAddr).Port
	port := a.opt.Port
	if port == 0 {
		port = a.cfg.Port
	}
	host := ""
	if a.opt.NoLAN {
		host = "127.0.0.1"
	}
	secure, err := listen(host, port)
	if err != nil {
		web.Close()
		return fmt.Errorf("port %d can't be used: %w", port, err)
	}
	a.mu.Lock()
	a.port = secure.Addr().(*net.TCPAddr).Port
	a.mu.Unlock()

	run := filepath.Join(a.dir, "running.json")
	b, _ := json.Marshal(Running{a.web, a.openToken, os.Getpid()})
	if err := writePrivate(run, b); err != nil {
		return err
	}
	defer os.Remove(run)

	outside := &http.Server{Handler: a.handler(false), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 64 << 10, ErrorLog: quiet,
		TLSConfig: &tls.Config{GetCertificate: a.certs.get, GetConfigForClient: a.nearby.TLS, MinVersion: tls.VersionTLS12}}
	here := &http.Server{Handler: a.handler(true), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 64 << 10, ErrorLog: quiet}
	failed := make(chan error, 2)
	go func() { failed <- outside.ServeTLS(secure, "", "") }()
	go func() { failed <- here.Serve(web) }()

	inner, stop := context.WithCancel(ctx)
	var wg sync.WaitGroup
	if !a.opt.NoLAN {
		wg.Add(1)
		go func() { defer wg.Done(); a.keepOpen(inner) }()
		a.codes.Answer(inner, func() int { return a.port })
		go func() {
			if err := a.nearby.Run(inner); err != nil && inner.Err() == nil {
				a.mu.Lock()
				a.nearbyErr = "Other devices can't find this one: " + err.Error()
				a.mu.Unlock()
				a.tell("state")
			}
		}()
	}
	go a.housework(inner)
	go a.keepSyncing(inner)
	go a.keepUpdated(inner)
	go func() { // shares that need signing in to again since the computer started
		a.mu.RLock()
		l := append([]Location{}, a.cfg.Locations...)
		a.mu.RUnlock()
		for i := range l {
			a.mu.RLock()
			_, smb := a.cfg.SMB[l[i].ID]
			a.mu.RUnlock()
			if smb {
				a.store(&owner, l[i].ID, false)
				a.tell("state")
			}
		}
	}()
	wg.Add(1)
	go func() {
		defer wg.Done()
		a.whileOn(inner, func(c *Config) string { return onIf(c.Mount && !a.opt.Mobile) + c.MountLetter }, &a.mountErr, a.mount)
	}()
	if !a.opt.NoLAN {
		go a.whileOn(inner, func(c *Config) string { return onIf(c.LocalSend && c.Nearby) }, &a.sendErr, a.localsend.Run)
		go a.whileOn(inner, func(c *Config) string { return onIf(c.FTP) + strconv.Itoa(c.FTPPort) + strconv.FormatBool(c.FTPPlain) }, &a.ftpErr, func(ctx context.Context) error {
			a.mu.RLock()
			port, plain := a.cfg.FTPPort, a.cfg.FTPPlain
			a.mu.RUnlock()
			return a.serveFTP(ctx, port, plain)
		})
	}
	if ready != nil {
		ready(a.OpenURL())
	}
	select {
	case <-ctx.Done():
		err = nil
	case <-a.quit:
		err = nil
		time.Sleep(300 * time.Millisecond) // so the page hears
	case err = <-failed:
	}
	stop()
	a.events.close()
	gone := make(chan struct{})
	go func() { wg.Wait(); close(gone) }() // the drive is taken away and the router's port closed while we still answer
	select {
	case <-gone:
	case <-time.After(8 * time.Second):
	}
	end, done := context.WithTimeout(context.Background(), 5*time.Second)
	defer done()
	outside.Shutdown(end)
	here.Shutdown(end)
	return err
}

func onIf(b bool) string {
	if b {
		return "on "
	}
	return "off"
}

// whileOn runs something for as long as the settings say so, afresh when they change. If it fails, what went wrong is
// kept for the settings page, and it's tried again now and then.
func (a *App) whileOn(ctx context.Context, want func(*Config) string, problem *string, run func(context.Context) error) {
	say := func(s string) {
		a.mu.Lock()
		changed := *problem != s
		*problem = s
		a.mu.Unlock()
		if changed {
			a.tell("state")
		}
	}
	wanted := func() string { a.mu.RLock(); defer a.mu.RUnlock(); return want(a.cfg) }
	for ctx.Err() == nil {
		now := wanted()
		inner, stop := context.WithCancel(ctx)
		done := make(chan error, 1)
		if strings.HasPrefix(now, "on ") {
			go func() { done <- run(inner) }()
		}
		say("")
		var ended chan error = done
		var again <-chan time.Time
		t := time.NewTicker(time.Second)
		for wait := true; wait; {
			select {
			case <-ctx.Done():
				wait = false
			case err := <-ended:
				if err != nil {
					say(err.Error())
				}
				ended, again = nil, time.After(time.Minute)
			case <-again:
				wait = false
			case <-t.C:
				wait = wanted() == now
			}
		}
		t.Stop()
		stop()
		if ended != nil && strings.HasPrefix(now, "on ") {
			<-done
		}
	}
}

// OpenURL signs in the person at this computer.
func (a *App) OpenURL() string {
	return fmt.Sprintf("http://127.0.0.1:%d/open?token=%s", a.web, a.openToken)
}

func (a *App) housework(ctx context.Context) {
	for {
		a.mu.RLock()
		var l []*folder
		for _, s := range a.stores {
			if f, ok := s.(*folder); ok {
				l = append(l, f)
			}
		}
		a.mu.RUnlock()
		for _, f := range append(l, a.staging) {
			f.tidy()
		}
		a.sweepThumbs()
		a.sweepSessions()
		a.mu.Lock()
		n := len(a.cfg.Shares)
		a.cfg.Shares = slices.DeleteFunc(a.cfg.Shares, func(s Share) bool { return !s.Expires.IsZero() && time.Since(s.Expires) > 7*24*time.Hour })
		if len(a.cfg.Shares) != n {
			a.cfg.save(a.dir)
		}
		a.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-time.After(6 * time.Hour):
		}
	}
}

// ---------------------------------------------------------------------------------------- telling pages

// events tells open pages that something has changed; they ask what.
type events struct {
	mu     sync.Mutex
	subs   map[chan string]bool
	closed bool
}

func newEvents() *events { return &events{subs: map[chan string]bool{}} }

func (e *events) send(what string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for c := range e.subs {
		select {
		case c <- what:
		default: // it has plenty to be getting on with
		}
	}
}

func (e *events) close() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.closed = true
	for c := range e.subs {
		close(c)
		delete(e.subs, c)
	}
}

func (e *events) serve(w http.ResponseWriter, r *http.Request) {
	c := make(chan string, 32)
	e.mu.Lock()
	if e.closed || len(e.subs) > 200 {
		e.mu.Unlock()
		fail(w, 503, "try again")
		return
	}
	e.subs[c] = true
	e.mu.Unlock()
	defer func() { e.mu.Lock(); delete(e.subs, c); e.mu.Unlock() }()
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("X-Accel-Buffering", "no")
	out := http.NewResponseController(w)
	fmt.Fprint(w, "data: hello\n\n")
	out.Flush()
	beat := time.NewTicker(25 * time.Second)
	defer beat.Stop()
	for {
		var err error
		select {
		case <-r.Context().Done():
			return
		case m, ok := <-c:
			if !ok {
				return
			}
			_, err = fmt.Fprintf(w, "data: %s\n\n", m)
		case <-beat.C:
			_, err = fmt.Fprint(w, ": \n\n")
		}
		if err != nil || out.Flush() != nil {
			return
		}
	}
}
