package drive

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base32"
	"encoding/binary"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

// AppPassword lets one program in over WebDAV or FTP, where there's nowhere to type a second step.
type AppPassword struct {
	ID   string    `json:"id"`
	Name string    `json:"name"`
	Hash string    `json:"hash"`
	Made time.Time `json:"made"`
}

var base32Plain = base32.StdEncoding.WithPadding(base32.NoPadding)

// totp is the six-digit code for one half-minute (RFC 6238).
func totp(secret string, step int64) string {
	k, err := base32Plain.DecodeString(secret)
	if err != nil {
		return ""
	}
	m := hmac.New(sha1.New, k)
	binary.Write(m, binary.BigEndian, step)
	h := m.Sum(nil)
	o := h[19] & 15
	return fmt.Sprintf("%06d", binary.BigEndian.Uint32(h[o:])&0x7fffffff%1_000_000)
}

var errCode = errors.New("type the code from your authenticator app")

// second checks a person's second step: a code from their app, or one of the spare codes, each of which works once.
func (a *App) second(name, code string) error {
	code = strings.ToLower(strings.NewReplacer(" ", "", "-", "").Replace(code))
	a.mu.Lock()
	defer a.mu.Unlock()
	u := a.cfg.user(name)
	if u == nil {
		return errors.New("wrong name or password")
	}
	if u.TOTP == "" {
		return nil
	}
	if code == "" {
		return errCode
	}
	now := time.Now().Unix() / 30
	for s := now - 1; s <= now+1; s++ { // clocks differ a little
		if same(totp(u.TOTP, s), code) && s > a.steps[strings.ToLower(u.Name)] {
			a.steps[strings.ToLower(u.Name)] = s // a code seen over a shoulder is no good again
			return nil
		}
	}
	if i := slices.Index(u.Spare, hashed(code)); i >= 0 {
		u.Spare = slices.Delete(u.Spare, i, i+1)
		return a.cfg.save(a.dir)
	}
	return errors.New("that code isn't right, or has been used")
}

// appSignIn is for programs that send a name and password: an app password, or the person's own if they have no second step.
func (a *App) appSignIn(ctx context.Context, who, name, password string) (*User, error) {
	if a.guard.wait(who) > 0 {
		return nil, errWait
	}
	a.mu.RLock()
	var v *User
	if u := a.cfg.user(name); u != nil {
		c := *u
		v = &c
	}
	a.mu.RUnlock()
	if v != nil {
		h := hashed(strings.ReplaceAll(password, " ", ""))
		for _, p := range v.Apps { // these are long and random, so a quick hash is enough
			if same(p.Hash, h) {
				return v, nil
			}
		}
		a.mu.RLock()
		need := a.cfg.NeedTOTP
		a.mu.RUnlock()
		if v.TOTP != "" || need {
			a.guard.note(who, false)
			return nil, errors.New("you have two-step sign-in, so this needs an app password: make one in Settings")
		}
	}
	return a.checkUser(ctx, who, name, password)
}

func (a *App) accountRoutes(in func(string, bool, handler)) {
	// me finds the person asking. The owner at this computer has no account of their own to change.
	me := func(c *Config, u *User) (*User, error) {
		if x := c.user(u.Name); u.Name != "" && x != nil {
			return x, nil
		}
		return nil, errors.New("sign in with your name and password to change this: here you're the computer's owner")
	}
	// whose account a request is about: your own, or for the owner at this computer, the person they name
	whose := func(u *User, name string) *User {
		if u.Name == "" && name != "" {
			return &User{Name: name, Admin: true}
		}
		return u
	}
	in("POST /api/me/totp", false, func(w http.ResponseWriter, r *http.Request, u *User) error {
		var q struct{ Do, Code, Secret, Password, For string }
		if !read(w, r, &q) {
			return nil
		}
		asked := u
		u = whose(u, q.For)
		switch q.Do {
		case "start":
			b := make([]byte, 20)
			rand.Read(b)
			s := base32Plain.EncodeToString(b)
			a.mu.RLock()
			label := "EDX Drive (" + a.cfg.Name + ")"
			a.mu.RUnlock()
			answer(w, map[string]string{"secret": s, "url": "otpauth://totp/" + url.PathEscape(label+":"+u.Name) + "?secret=" + s + "&issuer=" + url.PathEscape(label)})
			return nil
		case "on":
			now := time.Now().Unix() / 30
			if k, err := base32Plain.DecodeString(q.Secret); err != nil || len(k) < 16 {
				return errors.New("start again")
			}
			code := strings.ReplaceAll(q.Code, " ", "")
			if !same(totp(q.Secret, now), code) && !same(totp(q.Secret, now-1), code) {
				return errors.New("that code isn't right: is your phone's clock right?")
			}
			var spare []string
			err := a.edit(func(c *Config) error {
				x, err := me(c, u)
				if err != nil {
					return err
				}
				x.TOTP, x.Spare = q.Secret, nil
				for range 8 {
					s := token(5)
					spare = append(spare, s[:5]+"-"+s[5:])
					x.Spare = append(x.Spare, hashed(s))
				}
				return nil
			})
			if err != nil {
				return err
			}
			a.note(r, asked, "turned on two-step sign-in for "+u.Name)
			answer(w, spare)
			return nil
		case "off":
			a.mu.RLock()
			hash := ""
			if x := a.cfg.user(u.Name); x != nil {
				hash = x.Password
			}
			a.mu.RUnlock()
			if err := a.guard.try(r.Context(), from(r), hash, q.Password); err != nil {
				return errors.New("wrong password")
			}
			err := a.edit(func(c *Config) error {
				x, err := me(c, u)
				if err == nil && c.NeedTOTP {
					err = errors.New("everyone here has to have it")
				}
				if err == nil {
					x.TOTP, x.Spare = "", nil
				}
				return err
			})
			if err == nil {
				a.note(r, u, "turned off two-step sign-in")
				answer(w, true)
			}
			return err
		}
		return errors.New("that isn't a request")
	})
	in("POST /api/me/apps", false, func(w http.ResponseWriter, r *http.Request, u *User) error {
		var q struct{ Name, Remove string }
		if !read(w, r, &q) {
			return nil
		}
		q.Name = strings.TrimSpace(q.Name)
		if q.Remove == "" && (q.Name == "" || len(q.Name) > 60) {
			return errors.New("give it a name, such as the program's")
		}
		b := make([]byte, 15)
		rand.Read(b)
		pass := strings.ToLower(base32Plain.EncodeToString(b))
		err := a.edit(func(c *Config) error {
			x, err := me(c, u)
			if err != nil {
				return err
			}
			if q.Remove != "" {
				x.Apps = slices.DeleteFunc(x.Apps, func(p AppPassword) bool { return p.ID == q.Remove })
				return nil
			}
			if len(x.Apps) >= 50 {
				return errors.New("that's a lot of app passwords: remove some first")
			}
			x.Apps = append(x.Apps, AppPassword{token(6), q.Name, hashed(pass), time.Now().UTC()})
			return nil
		})
		if err != nil {
			return err
		}
		if q.Remove != "" {
			a.guard.forget()
			answer(w, true)
			return nil
		}
		a.note(r, u, "made an app password for "+q.Name)
		answer(w, pass[:6]+" "+pass[6:12]+" "+pass[12:18]+" "+pass[18:])
		return nil
	})

	in("GET /api/me/sessions", false, func(w http.ResponseWriter, r *http.Request, u *User) error {
		type place struct {
			ID    string    `json:"id"`
			Made  time.Time `json:"made"`
			From  string    `json:"from"`
			Agent string    `json:"agent"`
			This  bool      `json:"this"`
		}
		c, _ := r.Cookie(cookieName)
		out := []place{}
		a.mu.RLock()
		x := a.cfg.user(u.Name)
		for k, s := range a.sessions {
			if x != nil && !s.Local && strings.EqualFold(s.User, u.Name) && s.Proof == hashed(x.Password) && time.Now().Before(s.Until) {
				out = append(out, place{s.ID, s.Made, s.From, s.Agent, c != nil && k == hashed(c.Value)})
			}
		}
		a.mu.RUnlock()
		slices.SortFunc(out, func(a, b place) int { return b.Made.Compare(a.Made) })
		answer(w, out)
		return nil
	})
	in("POST /api/me/sessions", false, func(w http.ResponseWriter, r *http.Request, u *User) error {
		var q struct {
			ID     string // one to sign out
			Others bool   // or every one but this
		}
		if !read(w, r, &q) {
			return nil
		}
		c, _ := r.Cookie(cookieName)
		a.mu.Lock()
		for k, s := range a.sessions {
			this := c != nil && k == hashed(c.Value)
			if u.Name != "" && !s.Local && strings.EqualFold(s.User, u.Name) && (q.ID != "" && s.ID == q.ID || q.Others && !this) {
				delete(a.sessions, k)
			}
		}
		a.saveSessions()
		a.mu.Unlock()
		a.note(r, u, "signed out other devices")
		answer(w, true)
		return nil
	})

	const inviteLife = 48 * time.Hour
	in("POST /api/users/invite", true, func(w http.ResponseWriter, r *http.Request, u *User) error {
		var q struct {
			Name   string
			Again  bool // they're here already, and need a new password
			Access map[string]string
		}
		if !read(w, r, &q) {
			return nil
		}
		q.Name = strings.TrimSpace(q.Name)
		if q.Name == "" || len(q.Name) > 60 || strings.ContainsAny(q.Name, ":\x00\r\n") {
			return errors.New("that name can't be used")
		}
		t := token(16)
		err := a.edit(func(c *Config) error {
			if !a.hasAdmin() {
				return errors.New("make your own password first")
			}
			x := c.user(q.Name)
			if q.Again != (x != nil) {
				return errors.New(map[bool]string{true: "there's nobody called that", false: "there's somebody with that name already"}[q.Again])
			}
			if x == nil {
				c.Users = append(c.Users, User{Name: q.Name, Access: map[string]string{}})
				x = &c.Users[len(c.Users)-1]
				for k, v := range q.Access {
					if c.location(k) != nil && (v == "read" || v == "write") {
						x.Access[k] = v
					}
				}
			}
			x.Invite, x.Until = hashed(t), time.Now().Add(inviteLife)
			return nil
		})
		if err != nil {
			return err
		}
		a.note(r, u, "made an invite for "+q.Name)
		answer(w, t)
		return nil
	})
}

// join lets somebody with an invite choose their password. It works once.
func (a *App) join(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("X-EDX") == "" {
		fail(w, 403, "that didn't come from EDX Drive's page")
		return
	}
	var q struct{ Token, Password string }
	if !read(w, r, &q) {
		return
	}
	who := from(r)
	if a.guard.wait(who) > 0 {
		fail(w, 429, errWait.Error())
		return
	}
	find := func(c *Config) *User {
		h := hashed(q.Token)
		for i := range c.Users {
			if x := &c.Users[i]; x.Invite != "" && same(x.Invite, h) && time.Now().Before(x.Until) {
				return x
			}
		}
		return nil
	}
	a.mu.RLock()
	name := ""
	if x := find(a.cfg); x != nil {
		name = x.Name
	}
	drive := a.cfg.Name
	a.mu.RUnlock()
	if name == "" {
		a.guard.note(who, false)
		fail(w, 404, "this invite has been used, or has ended: ask for a new one")
		return
	}
	if q.Password == "" { // just looking who it's for
		answer(w, map[string]string{"name": name, "drive": drive})
		return
	}
	if err := goodPassword(q.Password); err != nil {
		fail(w, 400, err.Error())
		return
	}
	hash, second := hashPassword(q.Password), false
	err := a.edit(func(c *Config) error {
		x := find(c)
		if x == nil {
			return errors.New("this invite has just been used")
		}
		x.Password, x.Invite, x.Until = hash, "", time.Time{}
		second = x.TOTP != ""
		return nil
	})
	if err != nil {
		refuse(w, err)
		return
	}
	a.note(r, &User{Name: name}, "chose a password from an invite")
	if !second { // with two-step sign-in, the link alone isn't enough to get in
		a.signIn(w, r, session{User: name, Proof: hashed(hash)})
	}
	answer(w, map[string]bool{"in": !second})
}
