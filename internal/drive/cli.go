package drive

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/Edx-X11/edx-cloud/internal/nearby"
)

// Ready says whether anyone can sign in from another device.
func (a *App) Ready() bool { a.mu.RLock(); defer a.mu.RUnlock(); return a.hasAdmin() }

// SetPassword makes an admin, or changes somebody's password, while EDX Drive isn't running.
func SetPassword(o Options, name, password string) error {
	if err := goodPassword(password); err != nil {
		return err
	}
	if err := os.MkdirAll(o.Dir, 0o700); err != nil {
		return err
	}
	c, err := loadConfig(o.Dir)
	if err != nil {
		return err
	}
	name = strings.TrimSpace(name)
	u := c.user(name)
	if u == nil {
		c.Users = append(c.Users, User{Name: name, Admin: true})
		u = &c.Users[len(c.Users)-1]
	}
	u.Password = hashPassword(password)
	return c.save(o.Dir)
}

// OfferFile puts a file on this computer up for sending.
func OfferFile(p, name string, size int64) Offered {
	return Offered{name, size, func(context.Context) (io.ReadCloser, error) { return os.Open(p) }}
}

// SendCode offers files by code until the context ends.
func SendCode(ctx context.Context, port int, files []Offered, moved func(int64), done func(bool)) (string, error) {
	dir, err := os.MkdirTemp("", "edx-drive-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	cert, err := ownCert(dir, "send", "", nearby.Addresses())
	if err != nil {
		return "", err
	}
	c, _, err := CodeServer(ctx, cert, port)
	if err != nil {
		return "", err
	}
	return c.Offer(files, moved, done)
}

// SaveInto stores received files in a folder, beside anything with the same name.
func SaveInto(dir string) (func(name string, size int64, r io.Reader) error, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(abs, 0o755); err != nil {
		return nil, err
	}
	f, err := openFolder(abs)
	if err != nil {
		return nil, err
	}
	return func(name string, size int64, r io.Reader) error {
		p, err := clean(name)
		if err != nil {
			return err
		}
		defer f.root.Remove(hidden) // only goes if there's nothing in it
		defer f.root.Remove(hidden + "/uploads")
		return f.Put(context.Background(), f.free(p), size, r)
	}, nil
}
