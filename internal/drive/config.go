// Package drive is EDX Drive itself: storage, people, sharing, and the web server they're reached through.
package drive

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Edx-X11/edx-cloud/internal/cloud"
	"github.com/Edx-X11/edx-cloud/internal/netdrive"
)

// Location is a place files are kept: a folder on this computer, or a cloud account.
type Location struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Kind string `json:"kind"` // folder, google, onedrive or dropbox for an account, or network
	Path string `json:"path,omitempty"`
	Icon string `json:"icon,omitempty"` // which cloud a synced folder belongs to
}

// User is somebody who can sign in. An admin can do everything; anyone else reaches the locations they're given.
type User struct {
	Name     string            `json:"name"`
	Password string            `json:"password"`
	Admin    bool              `json:"admin"`
	Access   map[string]string `json:"access,omitempty"` // location id to "read" or "write"
	TOTP     string            `json:"totp,omitempty"`   // the secret their authenticator app shares
	Spare    []string          `json:"spare,omitempty"`  // hashes of codes for when the phone is lost
	Invite   string            `json:"invite,omitempty"` // hash of the link that lets them choose a password
	Until    time.Time         `json:"until,omitzero"`   // when that link ends
	Apps     []AppPassword     `json:"apps,omitempty"`
}

// Share is a link that opens one file or folder without signing in.
type Share struct {
	ID       string    `json:"id"`
	Location string    `json:"location"`
	Path     string    `json:"path"`
	Name     string    `json:"name"`
	By       string    `json:"by"`
	Made     time.Time `json:"made"`
	Expires  time.Time `json:"expires,omitzero"`
	Password string    `json:"password,omitempty"`
	Limit    int       `json:"limit,omitempty"` // downloads allowed, or 0 for any number
	Used     int       `json:"used"`
	Upload   bool      `json:"upload,omitempty"` // a drop box: people add files and see nothing
}

// Trusted is a device whose files are always accepted.
type Trusted struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Config is everything that's remembered between runs.
type Config struct {
	Name        string                     `json:"name"`
	Port        int                        `json:"port"`
	Anywhere    bool                       `json:"anywhere"`
	Address     string                     `json:"address,omitempty"` // a name people reach this by, such as drive.example.com
	Cert        string                     `json:"cert,omitempty"`
	Key         string                     `json:"key,omitempty"`
	Nearby      bool                       `json:"nearby"`
	PIN         string                     `json:"pin,omitempty"`
	AutoTake    bool                       `json:"autoTake"`
	NeedTOTP    bool                       `json:"needTOTP"`  // nobody gets further than setting up two-step sign-in without it
	LocalSend   bool                       `json:"localSend"` // also swap files with the LocalSend app
	FTP         bool                       `json:"ftp"`
	FTPPort     int                        `json:"ftpPort"`
	FTPPlain    bool                       `json:"ftpPlain"`
	Updates     string                     `json:"updates,omitempty"` // "auto", "off", or "" to ask
	Mount       bool                       `json:"mount"`             // show it all as a drive on this computer
	MountLetter string                     `json:"mountLetter,omitempty"`
	MountKey    string                     `json:"mountKey,omitempty"`
	SMB         map[string]SMB             `json:"smb,omitempty"`
	Jobs        []Job                      `json:"jobs,omitempty"`
	Net         map[string]netdrive.Config `json:"net,omitempty"`
	Trusted     []Trusted                  `json:"trusted,omitempty"`
	PhoneLoc    string                     `json:"phoneLoc,omitempty"` // location id of the phone's own files
	Inbox       string                     `json:"inbox"`              // location id that received files go to
	Locations   []Location                 `json:"locations"`
	Users       []User                     `json:"users"`
	Shares      []Share                    `json:"shares"`
	Keys        map[string]cloud.Key       `json:"keys,omitempty"`
	Accounts    map[string]*cloud.Account  `json:"accounts,omitempty"`
}

func loadConfig(dir string) (*Config, error) {
	c := &Config{Port: 8443, Nearby: true, LocalSend: true, FTPPort: 2121}
	b, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if errors.Is(err, os.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, c); err != nil {
		return nil, fmt.Errorf("config.json can't be read (%w): fix it, or move it away to start afresh", err)
	}
	return c, nil
}

func (c *Config) save(dir string) error {
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return writePrivate(filepath.Join(dir, "config.json"), b)
}

// writePrivate replaces a file in one step, readable by this person only.
func writePrivate(name string, b []byte) error {
	f, err := os.CreateTemp(filepath.Dir(name), ".edx-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), name)
}

func (c *Config) location(id string) *Location {
	for i := range c.Locations {
		if c.Locations[i].ID == id {
			return &c.Locations[i]
		}
	}
	return nil
}

func (c *Config) user(name string) *User {
	for i := range c.Users {
		if strings.EqualFold(c.Users[i].Name, name) {
			return &c.Users[i]
		}
	}
	return nil
}

func (c *Config) share(id string) *Share {
	for i := range c.Shares {
		if subtle.ConstantTimeCompare([]byte(c.Shares[i].ID), []byte(id)) == 1 {
			return &c.Shares[i]
		}
	}
	return nil
}

// can says what a person may do in a location: "", "read" or "write".
func (u *User) can(loc string) string {
	if u.Admin {
		return "write"
	}
	return u.Access[loc]
}

// addLocation adds a folder, unless it's there already.
func (c *Config) addLocation(l Location) *Location {
	for i := range c.Locations {
		if l.Path != "" && c.Locations[i].Path == l.Path {
			return &c.Locations[i]
		}
	}
	if l.ID == "" {
		l.ID = token(6)
	}
	c.Locations = append(c.Locations, l)
	return &c.Locations[len(c.Locations)-1]
}

func (c *Config) removeLocation(id string) {
	c.Locations = slices.DeleteFunc(c.Locations, func(l Location) bool { return l.ID == id })
	c.Shares = slices.DeleteFunc(c.Shares, func(s Share) bool { return s.Location == id })
	delete(c.Accounts, id)
	delete(c.Net, id)
	delete(c.SMB, id)
	c.Jobs = slices.DeleteFunc(c.Jobs, func(j Job) bool { return j.A.Loc == id || j.B.Loc == id })
	for i := range c.Users {
		delete(c.Users[i].Access, id)
	}
}

func token(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// rounds makes each guess at a stolen password hash slow (OWASP's figure for PBKDF2 with SHA-256).
var rounds = 600_000

func hashPassword(p string) string {
	salt := make([]byte, 16)
	rand.Read(salt)
	k, _ := pbkdf2.Key(sha256.New, p, salt, rounds, 32)
	return fmt.Sprintf("pbkdf2-sha256$%d$%s$%s", rounds, base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(k))
}

// nobody is checked when there's no such user, so that taking as long says nothing about who exists.
var nobody = hashPassword(token(16))

func checkPassword(hash, p string) bool {
	f := strings.Split(hash, "$")
	if len(f) != 4 {
		return false
	}
	var n int
	fmt.Sscan(f[1], &n)
	salt, e1 := base64.RawStdEncoding.DecodeString(f[2])
	want, e2 := base64.RawStdEncoding.DecodeString(f[3])
	if n < 1 || e1 != nil || e2 != nil {
		return false
	}
	k, err := pbkdf2.Key(sha256.New, p, salt, n, len(want))
	return err == nil && subtle.ConstantTimeCompare(k, want) == 1
}

func goodPassword(p string) error {
	if len([]rune(p)) < 8 {
		return errors.New("a password needs at least 8 characters")
	}
	if len(p) > 1000 {
		return errors.New("that password is too long")
	}
	return nil
}
