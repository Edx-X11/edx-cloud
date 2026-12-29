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
		if v.TOTP != "" {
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
	in("POST /api/me/totp", false, func(w http.ResponseWriter, r *http.Request, u *User) error {
		var q struct{ Do, Code, Secret, Password string }
		if !read(w, r, &q) {
			return nil
		}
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
			a.note(r, u, "turned on two-step sign-in")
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
}
