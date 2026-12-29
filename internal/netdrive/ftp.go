package netdrive

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"
)

type ftp struct {
	c        Config
	host     string
	port     string
	top      string
	implicit bool
	tls      *tls.Config

	mu   sync.Mutex
	idle []*line
}

func newFTP(c Config, u *url.URL) *ftp {
	f := &ftp{c: c, host: u.Hostname(), port: u.Port(), top: path.Clean("/" + u.Path), implicit: u.Scheme == "ftps" && (u.Port() == "" || u.Port() == "990")}
	if f.port == "" {
		f.port = map[bool]string{true: "990", false: "21"}[f.implicit]
	}
	f.tls = c.verify(f.host)
	// many servers insist that a file's connection resumes the first one's session, and mean the older kind of session
	f.tls.MaxVersion, f.tls.ClientSessionCache = tls.VersionTLS12, tls.NewLRUClientSessionCache(8)
	return f
}

// line is a connection for commands. Files each have a connection of their own.
type line struct {
	net.Conn
	r      *bufio.Reader
	secure bool
	mlsd   bool
	used   time.Time
}

type reply struct {
	code int
	text string
}

func (r reply) Error() string { return "the drive said: " + r.text }

func (l *line) read() (reply, error) {
	l.SetReadDeadline(time.Now().Add(60 * time.Second))
	var all []string
	for n := 0; ; n++ {
		s, err := l.r.ReadSlice('\n')
		if err != nil {
			return reply{}, err
		}
		t := strings.TrimRight(string(s), "\r\n")
		all = append(all, t)
		// an answer of many lines ends with one that has its number and a space
		if len(t) >= 4 && t[3] == ' ' && t[:3] == all[0][:min(3, len(all[0]))] {
			c, err := strconv.Atoi(t[:3])
			if err != nil {
				return reply{}, errors.New("that isn't an FTP server")
			}
			return reply{c, strings.Join(all, "\n")}, nil
		}
		if n > 500 || n == 0 && len(t) < 4 {
			return reply{}, errors.New("that isn't an FTP server")
		}
	}
}

func (l *line) cmd(format string, a ...any) (reply, error) {
	s := fmt.Sprintf(format, a...)
	if strings.ContainsAny(s, "\r\n\x00") {
		return reply{}, errors.New("that name has characters FTP can't send")
	}
	l.SetWriteDeadline(time.Now().Add(30 * time.Second))
	if _, err := io.WriteString(l, s+"\r\n"); err != nil {
		return reply{}, err
	}
	return l.read()
}

// want sends a command, and makes an error of any answer that isn't in the hundred that means it worked.
func (l *line) want(hundred int, format string, a ...any) (reply, error) {
	r, err := l.cmd(format, a...)
	if err == nil && r.code/100 != hundred {
		err = r
		if r.code == 550 {
			err = fmt.Errorf("%w (%s)", fs.ErrNotExist, r.text)
		}
	}
	return r, err
}

func (f *ftp) dial(ctx context.Context) (*line, error) {
	c, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(f.host, f.port))
	if err != nil {
		return nil, fmt.Errorf("the drive can't be reached: %w", err)
	}
	l := &line{Conn: c, r: bufio.NewReaderSize(c, 8192)}
	bad := func(err error) (*line, error) { l.Close(); return nil, err }
	secure := func() error {
		t := tls.Client(l.Conn, f.tls)
		x, stop := context.WithTimeout(ctx, 15*time.Second)
		defer stop()
		if err := t.HandshakeContext(x); err != nil {
			var s Stranger
			if errors.As(err, &s) {
				return s
			}
			return fmt.Errorf("a safe connection couldn't be made: %w", err)
		}
		// nothing that came before counts now
		l.Conn, l.r, l.secure = t, bufio.NewReaderSize(t, 8192), true
		return nil
	}
	if f.implicit {
		if err := secure(); err != nil {
			return bad(err)
		}
	}
	if r, err := l.read(); err != nil {
		return bad(err)
	} else if r.code/100 != 2 {
		return bad(r)
	}
	if !l.secure {
		r, err := l.cmd("AUTH TLS")
		if err != nil {
			return bad(err)
		}
		if r.code == 234 {
			if err := secure(); err != nil {
				return bad(err)
			}
		} else if !f.c.Plain {
			return bad(ErrPlain)
		}
	}
	user := f.c.User
	if user == "" {
		user = "anonymous"
	}
	r, err := l.cmd("USER %s", user)
	if err == nil && r.code == 331 {
		r, err = l.cmd("PASS %s", f.c.Password)
	}
	if err != nil {
		return bad(err)
	}
	if r.code/100 != 2 {
		return bad(errors.New("the drive didn't accept that name and password"))
	}
	if l.secure {
		if _, err := l.want(2, "PBSZ 0"); err != nil {
			return bad(err)
		}
		if _, err := l.want(2, "PROT P"); err != nil {
			return bad(errors.New("the server won't encrypt files"))
		}
	}
	if r, err := l.cmd("FEAT"); err == nil && r.code == 211 {
		l.mlsd = strings.Contains(strings.ToUpper(r.text), "MLST")
		if strings.Contains(strings.ToUpper(r.text), "UTF8") {
			l.cmd("OPTS UTF8 ON")
		}
	}
	if _, err := l.want(2, "TYPE I"); err != nil {
		return bad(err)
	}
	return l, nil
}

func (f *ftp) get(ctx context.Context) (*line, error) {
	for {
		f.mu.Lock()
		n := len(f.idle)
		if n == 0 {
			f.mu.Unlock()
			return f.dial(ctx)
		}
		l := f.idle[n-1]
		f.idle = f.idle[:n-1]
		f.mu.Unlock()
		if time.Since(l.used) < 45*time.Second {
			if _, err := l.want(2, "NOOP"); err == nil {
				return l, nil
			}
		}
		l.Close()
	}
}

func (f *ftp) put(l *line) {
	l.used = time.Now()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.idle) >= 3 {
		l.Close()
		return
	}
	f.idle = append(f.idle, l)
}

// with uses a connection, keeping it for next time if the server answered sensibly.
func (f *ftp) with(ctx context.Context, do func(l *line) error) error {
	l, err := f.get(ctx)
	if err != nil {
		return err
	}
	stop := context.AfterFunc(ctx, func() { l.SetDeadline(time.Unix(1, 0)) })
	err = do(l)
	var r reply
	if !stop() || err != nil && !errors.As(err, &r) && !errors.Is(err, fs.ErrNotExist) {
		l.Close()
	} else {
		f.put(l)
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

func (f *ftp) at(p string) string { return path.Join(f.top, p) }

// data opens the connection a file or list comes over. It goes to the same computer, whatever address the server gives.
func (f *ftp) data(ctx context.Context, l *line) (net.Conn, error) {
	port := ""
	r, err := l.cmd("EPSV")
	if err != nil {
		return nil, err
	}
	if r.code == 229 {
		if i := strings.Index(r.text, "|||"); i >= 0 {
			port, _, _ = strings.Cut(r.text[i+3:], "|")
		}
	} else {
		if r, err = l.want(2, "PASV"); err != nil {
			return nil, err
		}
		if i := strings.IndexByte(r.text, '('); i >= 0 {
			n := strings.Split(strings.TrimRight(strings.SplitN(r.text[i+1:], ")", 2)[0], " "), ",")
			if len(n) == 6 {
				a, _ := strconv.Atoi(n[4])
				b, _ := strconv.Atoi(n[5])
				port = strconv.Itoa(a*256 + b)
			}
		}
	}
	if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
		return nil, errors.New("the server's answer can't be read")
	}
	host, _, _ := net.SplitHostPort(l.RemoteAddr().String())
	c, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(host, port))
	if err != nil {
		return nil, fmt.Errorf("the server's port for files can't be reached: %w", err)
	}
	return c, nil
}

func (f *ftp) wrap(l *line, c net.Conn) net.Conn {
	if l.secure {
		return tls.Client(c, f.tls)
	}
	return c
}

func (f *ftp) List(ctx context.Context, p string) (out []Entry, err error) {
	err = f.with(ctx, func(l *line) error {
		c, err := f.data(ctx, l)
		if err != nil {
			return err
		}
		defer c.Close()
		mlsd := l.mlsd
		if mlsd {
			_, err = l.want(1, "MLSD %s", f.at(p))
		} else {
			if _, err = l.want(2, "CWD %s", f.at(p)); err == nil {
				_, err = l.want(1, "LIST -a")
			}
		}
		if err != nil {
			return err
		}
		d := f.wrap(l, c)
		d.SetDeadline(time.Now().Add(2 * time.Minute))
		s := bufio.NewScanner(io.LimitReader(d, 256<<20))
		s.Buffer(nil, 1<<20)
		for s.Scan() {
			var e Entry
			ok := false
			if mlsd {
				e, ok = parseMLSD(s.Text())
			} else {
				e, ok = parseLIST(s.Text(), time.Now())
			}
			if ok && e.Name != "." && e.Name != ".." && !strings.ContainsAny(e.Name, "/\\\x00") {
				out = append(out, e)
			}
		}
		d.Close()
		if err := s.Err(); err != nil {
			return err
		}
		return done(l)
	})
	return out, err
}

func done(l *line) error {
	r, err := l.read()
	if err == nil && r.code/100 != 2 {
		return r
	}
	return err
}

func parseMLSD(s string) (Entry, bool) {
	facts, name, ok := strings.Cut(s, "; ")
	if !ok {
		return Entry{}, false
	}
	e := Entry{Name: name}
	for _, f := range strings.Split(facts, ";") {
		k, v, _ := strings.Cut(f, "=")
		switch strings.ToLower(k) {
		case "type":
			switch strings.ToLower(v) {
			case "dir":
				e.Dir = true
			case "file":
			case "cdir", "pdir":
				return Entry{}, false
			}
		case "size":
			e.Size, _ = strconv.ParseInt(v, 10, 64)
		case "modify":
			e.Mod, _ = time.Parse("20060102150405", v[:min(14, len(v))])
		}
	}
	if e.Dir {
		e.Size = 0
	}
	return e, true
}

// parseLIST reads the lists of older servers, which look like ls -l or like DOS.
func parseLIST(s string, now time.Time) (Entry, bool) {
	rest := s
	next := func() string {
		rest = strings.TrimLeft(rest, " ")
		w, r, _ := strings.Cut(rest, " ")
		rest = r
		return w
	}
	if s == "" {
		return Entry{}, false
	}
	if s[0] >= '0' && s[0] <= '9' {
		day, at, size := next(), next(), next()
		e := Entry{Name: strings.TrimLeft(rest, " "), Dir: size == "<DIR>"}
		if !e.Dir {
			n, err := strconv.ParseInt(size, 10, 64)
			if err != nil {
				return Entry{}, false
			}
			e.Size = n
		}
		for _, f := range []string{"01-02-06 03:04PM", "01-02-2006 03:04PM", "01-02-06 15:04", "01-02-2006 15:04"} {
			if t, err := time.Parse(f, day+" "+at); err == nil {
				e.Mod = t
				break
			}
		}
		return e, e.Name != ""
	}
	if !strings.ContainsRune("-dl", rune(s[0])) {
		return Entry{}, false
	}
	kind := next()[0]
	next()
	next()
	next()
	n, err := strconv.ParseInt(next(), 10, 64)
	if err != nil {
		return Entry{}, false
	}
	mon, day, at := next(), next(), next()
	e := Entry{Name: rest, Dir: kind == 'd', Size: n}
	if e.Dir {
		e.Size = 0
	}
	if kind == 'l' {
		e.Name, _, _ = strings.Cut(rest, " -> ")
	}
	if strings.Contains(at, ":") {
		if t, err := time.Parse("Jan 2 15:04 2006", mon+" "+day+" "+at+" "+strconv.Itoa(now.Year())); err == nil {
			if t.After(now.Add(48 * time.Hour)) {
				t = t.AddDate(-1, 0, 0)
			}
			e.Mod = t
		}
	} else {
		e.Mod, _ = time.Parse("Jan 2 2006", mon+" "+day+" "+at)
	}
	return e, e.Name != ""
}

func (f *ftp) Stat(ctx context.Context, p string) (Entry, error) {
	if p == "." {
		return Entry{Name: "", Dir: true}, f.with(ctx, func(l *line) error { _, err := l.want(2, "CWD %s", f.at(p)); return err })
	}
	l, err := f.List(ctx, path.Dir(p))
	if err != nil {
		return Entry{}, err
	}
	for _, e := range l {
		if e.Name == path.Base(p) {
			return e, nil
		}
	}
	return Entry{}, fs.ErrNotExist
}

// reading is a file coming in. Closing it settles things with the server.
type reading struct {
	net.Conn
	f     *ftp
	l     *line
	stop  func() bool
	ended bool
}

func (r *reading) Read(b []byte) (int, error) {
	r.Conn.SetReadDeadline(time.Now().Add(2 * time.Minute))
	n, err := r.Conn.Read(b)
	if err == io.EOF {
		r.ended = true
	}
	return n, err
}

func (r *reading) Close() error {
	r.stop()
	r.Conn.Close()
	if r.ended && done(r.l) == nil {
		r.f.put(r.l)
	} else {
		r.l.Close()
	}
	return nil
}

func (f *ftp) Open(ctx context.Context, p string, from int64) (io.ReadCloser, int64, error) {
	l, err := f.get(ctx)
	if err != nil {
		return nil, 0, err
	}
	bad := func(err error) (io.ReadCloser, int64, error) { l.Close(); return nil, 0, err }
	size := int64(-1)
	if r, err := l.cmd("SIZE %s", f.at(p)); err != nil {
		return bad(err)
	} else if r.code == 213 && len(r.text) > 4 {
		if n, err := strconv.ParseInt(strings.TrimSpace(r.text[4:]), 10, 64); err == nil {
			size = max(0, n-from)
		}
	}
	c, err := f.data(ctx, l)
	if err != nil {
		return bad(err)
	}
	if from > 0 {
		if _, err := l.want(3, "REST %d", from); err != nil {
			c.Close()
			return bad(err)
		}
	}
	if _, err := l.want(1, "RETR %s", f.at(p)); err != nil {
		c.Close()
		return bad(err)
	}
	c = f.wrap(l, c)
	return &reading{Conn: c, f: f, l: l, stop: context.AfterFunc(ctx, func() { c.SetDeadline(time.Unix(1, 0)) })}, size, nil
}

func (f *ftp) Put(ctx context.Context, p string, size int64, r io.Reader) error {
	return f.with(ctx, func(l *line) error {
		// a file only gets its name once all of it is there
		tmp := path.Join(path.Dir(f.at(p)), ".edx-"+strconv.FormatInt(time.Now().UnixNano(), 36)+".part")
		c, err := f.data(ctx, l)
		if err != nil {
			return err
		}
		defer c.Close()
		if _, err := l.want(1, "STOR %s", tmp); err != nil {
			return err
		}
		d := f.wrap(l, c)
		stop := context.AfterFunc(ctx, func() { d.SetDeadline(time.Unix(1, 0)) })
		defer stop()
		if t, ok := d.(*tls.Conn); ok { // even an empty file has to say hello
			if err := t.HandshakeContext(ctx); err != nil {
				return err
			}
		}
		n, err := io.Copy(d, r)
		if err == nil && size >= 0 && n != size {
			err = io.ErrUnexpectedEOF
		}
		if e := d.Close(); err == nil {
			err = e
		}
		if e := done(l); err == nil {
			err = e
		}
		if err == nil {
			if _, err = l.want(3, "RNFR %s", tmp); err == nil {
				if _, err = l.want(2, "RNTO %s", f.at(p)); err != nil { // some servers won't rename over a file
					l.cmd("DELE %s", f.at(p))
					if _, err = l.want(3, "RNFR %s", tmp); err == nil {
						_, err = l.want(2, "RNTO %s", f.at(p))
					}
				}
			}
		}
		if err != nil {
			l.cmd("DELE %s", tmp)
		}
		return err
	})
}

func (f *ftp) Mkdir(ctx context.Context, p string) error {
	return f.with(ctx, func(l *line) error {
		if r, err := l.cmd("CWD %s", f.at(p)); err != nil {
			return err
		} else if r.code/100 == 2 {
			return fs.ErrExist
		}
		at := ""
		for _, s := range strings.Split(p, "/") {
			at = path.Join(at, s)
			if r, err := l.cmd("CWD %s", f.at(at)); err != nil {
				return err
			} else if r.code/100 == 2 {
				continue
			}
			if r, err := l.want(2, "MKD %s", f.at(at)); err != nil {
				if r.code == 550 {
					return fs.ErrPermission
				}
				return err
			}
		}
		return nil
	})
}

func (f *ftp) Rename(ctx context.Context, from, to string) error {
	if _, err := f.Stat(ctx, to); err == nil {
		return fs.ErrExist // servers differ on what they'd do
	}
	return f.with(ctx, func(l *line) error {
		if _, err := l.want(3, "RNFR %s", f.at(from)); err != nil {
			return err
		}
		_, err := l.want(2, "RNTO %s", f.at(to))
		return err
	})
}

func (f *ftp) Delete(ctx context.Context, p string) error {
	e, err := f.Stat(ctx, p)
	if err != nil {
		return err
	}
	if !e.Dir {
		return f.with(ctx, func(l *line) error { _, err := l.want(2, "DELE %s", f.at(p)); return err })
	}
	kids, err := f.List(ctx, p)
	if err != nil {
		return err
	}
	for _, k := range kids {
		if err := f.Delete(ctx, path.Join(p, k.Name)); err != nil {
			return err
		}
	}
	return f.with(ctx, func(l *line) error { _, err := l.want(2, "RMD %s", f.at(p)); return err })
}
