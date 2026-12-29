package cloud

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Key is an app's registration with a cloud service. It isn't secret: Google's "secret" for desktop apps isn't one.
type Key struct {
	ID     string `json:"id"`
	Secret string `json:"secret,omitempty"`
}

type provider struct {
	authorize, token string
	scope            string
	extra            map[string]string
	port             int // Dropbox wants the answer's address fixed in advance
}

var providers = map[string]provider{
	"google": {"https://accounts.google.com/o/oauth2/v2/auth", "https://oauth2.googleapis.com/token", "https://www.googleapis.com/auth/drive",
		map[string]string{"access_type": "offline", "prompt": "consent"}, 0},
	"onedrive": {"https://login.microsoftonline.com/common/oauth2/v2.0/authorize", "https://login.microsoftonline.com/common/oauth2/v2.0/token", "Files.ReadWrite offline_access", nil, 0},
	"dropbox":  {"https://www.dropbox.com/oauth2/authorize", "https://api.dropboxapi.com/oauth2/token", "", map[string]string{"token_access_type": "offline"}, 53684},
}

// Account is a signed-in cloud account. It renews its own access.
type Account struct {
	Kind    string `json:"kind"`
	Key     Key    `json:"key"`
	Refresh string `json:"refresh"`

	// Changed is called when Refresh has to be saved again.
	Changed func(*Account) `json:"-"`

	mu      sync.Mutex
	access  string
	expires time.Time
	hosts   map[string]string // tests put stand-ins here
}

var web = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

// ErrEnded means the account has to be connected again.
var ErrEnded = errors.New("the connection has ended: connect it again")

func random(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// Connect signs in on the service's own web page (RFC 8252 with PKCE): open is given the page's address, and the
// answer comes back to this computer only. No password passes through EDX Drive.
func Connect(ctx context.Context, kind string, key Key, open func(string)) (*Account, error) {
	return connect(ctx, kind, key, open, nil)
}

func connect(ctx context.Context, kind string, key Key, open func(string), hosts map[string]string) (*Account, error) {
	p, ok := providers[kind]
	if !ok {
		return nil, errors.New("no such cloud service")
	}
	if key.ID == "" {
		return nil, errors.New("this cloud service needs an app key first")
	}
	if h := hosts["auth"]; h != "" {
		p.authorize, p.token, p.port = h+"/authorize", h+"/token", 0
	}
	l, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", p.port))
	if err != nil {
		return nil, err
	}
	defer l.Close()
	host := "localhost"
	if kind == "google" {
		host = "127.0.0.1"
	}
	back := fmt.Sprintf("http://%s:%d/", host, l.Addr().(*net.TCPAddr).Port)
	verifier, state := random(48), random(24)
	sum := sha256.Sum256([]byte(verifier))
	q := url.Values{"client_id": {key.ID}, "response_type": {"code"}, "redirect_uri": {back}, "state": {state},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}, "code_challenge_method": {"S256"}}
	if p.scope != "" {
		q.Set("scope", p.scope)
	}
	for k, v := range p.extra {
		q.Set(k, v)
	}
	type answer struct {
		code string
		err  error
	}
	got := make(chan answer, 1)
	srv := &http.Server{ReadHeaderTimeout: 5 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.FormValue("state") != state { // a favicon, or somebody guessing
			http.NotFound(w, r)
			return
		}
		a, say := answer{code: r.FormValue("code")}, "You're connected. You can close this page and go back to EDX Drive."
		if a.code == "" {
			a.err, say = errors.New("the sign-in was cancelled"), "EDX Drive wasn't connected. Go back to it and try again."
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, `<!DOCTYPE html><meta charset=utf-8><title>EDX Drive</title><body style="background:#160c12;color:#f1dfe3;font:18px system-ui;display:grid;place-items:center;height:90vh"><p>%s</p>`, say)
		select {
		case got <- a:
		default:
		}
	})}
	go srv.Serve(l)
	defer func() { time.AfterFunc(time.Second, func() { srv.Close() }) }()
	open(p.authorize + "?" + q.Encode())
	ctx, stop := context.WithTimeout(ctx, 5*time.Minute)
	defer stop()
	select {
	case <-ctx.Done():
		return nil, errors.New("the sign-in wasn't finished in time")
	case a := <-got:
		if a.err != nil {
			return nil, a.err
		}
		acc := &Account{Kind: kind, Key: key, hosts: hosts}
		err := acc.exchange(ctx, url.Values{"grant_type": {"authorization_code"}, "code": {a.code}, "redirect_uri": {back}, "code_verifier": {verifier}})
		if err == nil && acc.Refresh == "" {
			err = errors.New("the service didn't allow EDX Drive to stay connected")
		}
		return acc, err
	}
}

func (a *Account) exchange(ctx context.Context, f url.Values) error {
	f.Set("client_id", a.Key.ID)
	if a.Key.Secret != "" {
		f.Set("client_secret", a.Key.Secret)
	}
	at := providers[a.Kind].token
	if h := a.hosts["auth"]; h != "" {
		at = h + "/token"
	}
	req, err := http.NewRequestWithContext(ctx, "POST", at, strings.NewReader(f.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := web.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	var t struct {
		Access  string `json:"access_token"`
		Refresh string `json:"refresh_token"`
		Expires int    `json:"expires_in"`
		Error   string `json:"error"`
		More    string `json:"error_description"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&t); err != nil {
		return fmt.Errorf("the service's answer made no sense (%s)", res.Status)
	}
	if res.StatusCode != 200 {
		if t.Error == "invalid_grant" {
			return ErrEnded
		}
		return fmt.Errorf("the service said no: %s %s", t.Error, t.More)
	}
	a.access, a.expires = t.Access, time.Now().Add(time.Duration(max(t.Expires, 120)-60)*time.Second)
	if t.Refresh != "" && t.Refresh != a.Refresh {
		a.Refresh = t.Refresh
		if a.Changed != nil {
			a.Changed(a)
		}
	}
	return nil
}

func (a *Account) bearer(ctx context.Context, fresh bool) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !fresh && a.access != "" && time.Now().Before(a.expires) {
		return a.access, nil
	}
	if err := a.exchange(ctx, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {a.Refresh}}); err != nil {
		return "", err
	}
	return a.access, nil
}

// Error is a service's refusal.
type Error struct {
	Code int
	Text string
}

func (e Error) Error() string { return fmt.Sprintf("the service said no (%d): %s", e.Code, e.Text) }

// call sends a request with the account's access. A body that can only be read once is sent once.
func (a *Account) call(ctx context.Context, method, at string, head map[string]string, body io.Reader, size int64) (*http.Response, error) {
	seek, again := body.(io.Seeker)
	again = again || body == nil
	for try := 0; ; try++ {
		tok, err := a.bearer(ctx, false)
		if err != nil {
			return nil, err
		}
		req, err := http.NewRequestWithContext(ctx, method, at, body)
		if err != nil {
			return nil, err
		}
		if body != nil {
			req.ContentLength = size
			if size == 0 {
				req.Body = http.NoBody
			}
		}
		req.Header.Set("Authorization", "Bearer "+tok)
		for k, v := range head {
			req.Header.Set(k, v)
		}
		res, err := web.Do(req)
		if err != nil {
			return nil, err
		}
		if res.StatusCode < 400 {
			return res, nil
		}
		b, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
		res.Body.Close()
		if again && try < 3 && (res.StatusCode == 401 && try == 0 || res.StatusCode == 429 || res.StatusCode >= 500) {
			if res.StatusCode == 401 {
				if _, err := a.bearer(ctx, true); err != nil {
					return nil, err
				}
			} else {
				wait := time.Duration(1<<try) * time.Second
				if s := res.Header.Get("Retry-After"); s != "" {
					if d, err := time.ParseDuration(s + "s"); err == nil {
						wait = min(d, 30*time.Second)
					}
				}
				select {
				case <-time.After(wait):
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
			if seek != nil {
				seek.Seek(0, io.SeekStart)
			}
			continue
		}
		return nil, Error{res.StatusCode, reason(b)}
	}
}

func reason(b []byte) string {
	var m struct {
		Error   json.RawMessage `json:"error"`
		Summary string          `json:"error_summary"`
	}
	if json.Unmarshal(b, &m) == nil {
		var e struct {
			Message string `json:"message"`
		}
		if json.Unmarshal(m.Error, &e) == nil && e.Message != "" {
			return e.Message
		}
		if m.Summary != "" {
			return m.Summary
		}
	}
	s := strings.ToValidUTF8(string(b), "")
	if len(s) > 200 {
		s = s[:200]
	}
	return s
}

func (a *Account) json(ctx context.Context, method, at string, in, out any) error {
	var body io.Reader
	var size int64
	head := map[string]string{}
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body, size = strings.NewReader(string(b)), int64(len(b))
		head["Content-Type"] = "application/json"
	}
	res, err := a.call(ctx, method, at, head, body, size)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if out == nil {
		return nil
	}
	return json.NewDecoder(io.LimitReader(res.Body, 64<<20)).Decode(out)
}
