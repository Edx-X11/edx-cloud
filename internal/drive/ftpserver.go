package drive

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/Edx-X11/edx-cloud/internal/nearby"
)

// The FTP server is for cameras, scanners, TVs and older programs that know nothing better. It serves the same
// locations to the same people, on the local network only. It wants TLS unless plain FTP is switched on as well.

func (a *App) serveFTP(ctx context.Context, port int, plain bool) error {
	l, err := net.Listen("tcp", ":"+strconv.Itoa(port))
	if err != nil {
		return err
	}
	defer l.Close()
	context.AfterFunc(ctx, func() { l.Close() })
	slots := make(chan struct{}, 40)
	for {
		c, err := l.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		ip, err := netip.ParseAddrPort(c.RemoteAddr().String())
		if err != nil || !nearby.Local(ip.Addr()) {
			c.Close()
			continue
		}
		select {
		case slots <- struct{}{}:
			go func() {
				defer func() { <-slots }()
				stop := context.AfterFunc(ctx, func() { c.Close() })
				defer stop()
				s := &ftpSession{a: a, c: c, r: bufio.NewReaderSize(c, 4096), plain: plain, at: "/"}
				s.ctx, s.stop = context.WithCancel(ctx)
				s.run()
			}()
		default:
			io.WriteString(c, "421 Too many at once\r\n")
			c.Close()
		}
	}
}

type ftpSession struct {
	a      *App
	c      net.Conn
	r      *bufio.Reader
	ctx    context.Context
	stop   context.CancelFunc
	plain  bool
	secure bool // commands are encrypted
	files  bool // and so are files
	name   string
	user   *User
	at     string
	pasv   net.Listener
	rest   int64
	from   string
}

func (s *ftpSession) say(code int, f string, a ...any) {
	s.c.SetWriteDeadline(time.Now().Add(30 * time.Second))
	fmt.Fprintf(s.c, "%d %s\r\n", code, strings.NewReplacer("\r", " ", "\n", " ").Replace(fmt.Sprintf(f, a...)))
}

func (s *ftpSession) run() {
	defer func() {
		recover() // one client's trouble stays its own
		s.stop()
		s.c.Close()
		if s.pasv != nil {
			s.pasv.Close()
		}
	}()
	s.say(220, "EDX Drive")
	for {
		wait := 5 * time.Minute
		if s.user == nil {
			wait = time.Minute
		}
		s.c.SetReadDeadline(time.Now().Add(wait))
		b, err := s.r.ReadSlice('\n')
		if err != nil {
			return
		}
		cmd, arg, _ := strings.Cut(strings.TrimRight(string(b), "\r\n"), " ")
		if !s.do(strings.ToUpper(cmd), arg) {
			return
		}
	}
}

// find turns a path into a location and a place in it. The top has no location: it's the list of them.
func (s *ftpSession) find(arg string) (full, loc, p string, err error) {
	if !path.IsAbs(arg) {
		arg = path.Join(s.at, arg)
	}
	full = path.Clean(arg)
	n, rest, _ := strings.Cut(strings.TrimPrefix(full, "/"), "/")
	if n == "" {
		return "/", "", ".", nil
	}
	loc, ok := s.a.davPlaces(s.user)[n]
	if !ok {
		return "", "", "", errNotYours
	}
	p, err = clean(rest)
	return
}

func (s *ftpSession) no(err error) {
	_, t := explain(err)
	s.say(550, "%s", t)
}

func (s *ftpSession) do(cmd, arg string) bool {
	switch cmd {
	case "QUIT":
		s.say(221, "Bye")
		return false
	case "NOOP":
		s.say(200, "Here")
		return true
	case "SYST":
		s.say(215, "UNIX Type: L8")
		return true
	case "FEAT":
		io.WriteString(s.c, "211-Extras\r\n AUTH TLS\r\n PBSZ\r\n PROT\r\n EPSV\r\n UTF8\r\n SIZE\r\n MDTM\r\n REST STREAM\r\n MLST type*;size*;modify*;\r\n TVFS\r\n211 End\r\n")
		return true
	case "OPTS":
		s.say(200, "Fine")
		return true
	case "AUTH":
		if s.secure || strings.ToUpper(arg) != "TLS" && strings.ToUpper(arg) != "SSL" {
			s.say(504, "Not that")
			return true
		}
		if s.r.Buffered() > 0 { // commands slipped in ahead of the encryption
			return false
		}
		s.say(234, "Go on")
		t := tls.Server(s.c, &tls.Config{GetCertificate: s.a.certs.get, MinVersion: tls.VersionTLS12})
		t.SetDeadline(time.Now().Add(15 * time.Second))
		if t.Handshake() != nil {
			return false
		}
		t.SetDeadline(time.Time{})
		s.c, s.r, s.secure, s.user = t, bufio.NewReaderSize(t, 4096), true, nil
		return true
	case "PBSZ":
		s.say(200, "0")
		return true
	case "PROT":
		if arg = strings.ToUpper(arg); arg != "P" && (arg != "C" || !s.plain) || !s.secure {
			s.say(536, "Files have to be encrypted")
			return true
		}
		s.files = arg == "P"
		s.say(200, "Fine")
		return true
	case "USER":
		if !s.secure && !s.plain {
			s.say(530, "This server needs encryption: choose FTP over TLS (explicit)")
			return true
		}
		s.name, s.user = arg, nil
		s.say(331, "And the password")
		return true
	case "PASS":
		if !s.secure && !s.plain || s.name == "" {
			s.say(503, "Name first")
			return true
		}
		h, _, _ := net.SplitHostPort(s.c.RemoteAddr().String())
		u, err := s.a.appSignIn(s.ctx, fromIP(h), s.name, arg)
		if err != nil {
			time.Sleep(500 * time.Millisecond)
			s.say(530, "%s", err)
			return true
		}
		s.user = u
		s.say(230, "Hello")
		return true
	}
	if s.user == nil {
		s.say(530, "Sign in first")
		return true
	}
	// somebody may have changed what this person can do since
	s.a.mu.RLock()
	now := s.a.cfg.user(s.name)
	if now == nil || now.Password != s.user.Password {
		s.a.mu.RUnlock()
		s.say(421, "Sign in again")
		return false
	}
	u := *now
	s.a.mu.RUnlock()
	s.user = &u

	switch cmd {
	case "TYPE", "MODE", "STRU", "ALLO":
		s.say(200, "Fine")
	case "PWD", "XPWD":
		s.say(257, `"%s"`, strings.ReplaceAll(s.at, `"`, `""`))
	case "CWD", "XCWD", "CDUP", "XCUP":
		if strings.HasSuffix(cmd, "UP") {
			arg = ".."
		}
		full, loc, p, err := s.find(arg)
		if err == nil && loc != "" {
			var e Entry
			if e, err = s.stat(loc, p); err == nil && !e.Dir {
				err = errors.New("that isn't a folder")
			}
		}
		if err != nil {
			s.no(err)
			return true
		}
		s.at = full
		s.say(250, "Fine")
	case "PASV", "EPSV":
		if s.pasv != nil {
			s.pasv.Close()
		}
		host, _, _ := net.SplitHostPort(s.c.LocalAddr().String())
		l, err := net.Listen("tcp", net.JoinHostPort(host, "0"))
		if err != nil {
			s.say(425, "No port is free")
			return true
		}
		s.pasv = l
		port := l.Addr().(*net.TCPAddr).Port
		if cmd == "EPSV" {
			s.say(229, "Come in (|||%d|)", port)
			return true
		}
		ip, err := netip.ParseAddr(host)
		if err != nil || !ip.Unmap().Is4() {
			s.say(425, "Use EPSV")
			return true
		}
		b := ip.Unmap().As4()
		s.say(227, "Come in (%d,%d,%d,%d,%d,%d)", b[0], b[1], b[2], b[3], port/256, port%256)
	case "PORT", "EPRT": // these can be used to make a server attack others
		s.say(502, "Use passive mode")
	case "REST":
		n, err := strconv.ParseInt(arg, 10, 64)
		if err != nil || n < 0 {
			s.say(501, "Not a number")
			return true
		}
		s.rest = n
		s.say(350, "From there")
	case "LIST", "NLST", "MLSD":
		for strings.HasPrefix(arg, "-") { // ls options that some programs add
			_, arg, _ = strings.Cut(arg, " ")
		}
		l, err := s.list(arg)
		if err != nil {
			s.no(err)
			return true
		}
		s.data(func(c net.Conn) error {
			w := bufio.NewWriter(c)
			for _, e := range l {
				if strings.ContainsAny(e.Name, "\r\n") {
					continue
				}
				switch cmd {
				case "NLST":
					w.WriteString(e.Name + "\r\n")
				case "MLSD":
					w.WriteString(facts(e) + " " + e.Name + "\r\n")
				default:
					mode, at := "-rw-r--r--", e.Mod.Format("Jan _2 15:04")
					if e.Dir {
						mode = "drwxr-xr-x"
					}
					if time.Since(e.Mod) > 180*24*time.Hour {
						at = e.Mod.Format("Jan _2  2006")
					}
					fmt.Fprintf(w, "%s 1 edx edx %d %s %s\r\n", mode, e.Size, at, e.Name)
				}
			}
			return w.Flush()
		})
	case "SIZE", "MDTM", "MLST":
		full, loc, p, err := s.find(arg)
		var e Entry
		if err == nil {
			e, err = s.stat(loc, p)
		}
		switch {
		case err != nil:
			s.no(err)
		case cmd == "MLST":
			fmt.Fprintf(s.c, "250-Facts\r\n %s %s\r\n250 End\r\n", facts(e), full)
		case e.Dir:
			s.say(550, "That's a folder")
		case cmd == "SIZE":
			s.say(213, "%d", e.Size)
		default:
			s.say(213, "%s", e.Mod.UTC().Format("20060102150405"))
		}
	case "RETR":
		from := s.rest
		s.rest = 0
		_, loc, p, err := s.find(arg)
		var st Store
		if err == nil {
			st, err = s.a.store(s.user, loc, false)
		}
		var in io.ReadCloser
		if err == nil {
			if n, ok := st.(network); ok {
				in, _, err = n.Open(s.ctx, p, from)
			} else if in, err = st.Read(s.ctx, p); err == nil && from > 0 {
				if f, ok := in.(*os.File); ok {
					_, err = f.Seek(from, io.SeekStart)
				} else {
					_, err = io.CopyN(io.Discard, in, from)
				}
			}
		}
		if err != nil {
			s.no(err)
			return true
		}
		defer in.Close()
		s.data(func(c net.Conn) error { _, err := io.Copy(c, in); return err })
	case "STOR":
		if s.rest != 0 {
			s.rest = 0
			s.say(501, "Send files from the start")
			return true
		}
		_, loc, p, err := s.find(arg)
		var st Store
		if err == nil && (loc == "" || p == ".") {
			err = errors.New("files go inside a location")
		}
		if err == nil {
			st, err = s.a.store(s.user, loc, true)
		}
		if err == nil {
			err = goodName(path.Base(p))
		}
		if err != nil {
			s.no(err)
			return true
		}
		s.data(func(c net.Conn) error {
			in := c
			err := s.a.putAny(s.ctx, st, p, -1, in)
			s.a.tell("files")
			return err
		})
	case "DELE", "RMD", "XRMD", "MKD", "XMKD":
		full, loc, p, err := s.find(arg)
		var st Store
		if err == nil && (loc == "" || p == ".") {
			err = errors.New("locations are added and removed in EDX Drive itself")
		}
		if err == nil {
			st, err = s.a.store(s.user, loc, true)
		}
		if err == nil && strings.HasSuffix(cmd, "MKD") {
			if err = st.Mkdir(s.ctx, p); err == nil {
				s.a.tell("files")
				s.say(257, `"%s"`, strings.ReplaceAll(full, `"`, `""`))
				return true
			}
		} else if err == nil {
			var e Entry
			if e, err = st.Stat(s.ctx, p); err == nil && e.Dir != (cmd != "DELE") {
				err = errors.New("that isn't the right kind of thing")
			}
			if err == nil && e.Dir {
				var l []Entry
				if l, err = st.List(s.ctx, p); err == nil && len(l) > 0 {
					err = errors.New("that folder isn't empty")
				}
			}
			if err == nil {
				err = st.Delete(s.ctx, p)
			}
		}
		if err != nil {
			s.no(err)
			return true
		}
		s.a.tell("files")
		s.say(250, "Done")
	case "RNFR":
		_, loc, p, err := s.find(arg)
		if err == nil {
			_, err = s.stat(loc, p)
		}
		if err != nil || loc == "" || p == "." {
			s.say(550, "That can't be renamed")
			return true
		}
		s.from = arg
		if !path.IsAbs(arg) {
			s.from = path.Join(s.at, arg)
		}
		s.say(350, "To what?")
	case "RNTO":
		if s.from == "" {
			s.say(503, "RNFR first")
			return true
		}
		_, l1, from, e1 := s.find(s.from)
		_, l2, to, e2 := s.find(arg)
		s.from = ""
		err := errors.Join(e1, e2)
		if err == nil && (l1 != l2 || to == ".") {
			err = errors.New("that would move it to another location: copy it instead")
		}
		var st Store
		if err == nil {
			st, err = s.a.store(s.user, l1, true)
		}
		if err == nil {
			err = st.Rename(s.ctx, from, to)
		}
		if err != nil {
			s.no(err)
			return true
		}
		s.a.tell("files")
		s.say(250, "Done")
	case "ABOR":
		s.say(226, "Nothing to stop")
	default:
		s.say(502, "Not that")
	}
	return true
}

func facts(e Entry) string {
	t := "type=file;size=" + strconv.FormatInt(e.Size, 10) + ";"
	if e.Dir {
		t = "type=dir;"
	}
	if !e.Mod.IsZero() {
		t += "modify=" + e.Mod.UTC().Format("20060102150405") + ";"
	}
	return t
}

func (s *ftpSession) stat(loc, p string) (Entry, error) {
	if loc == "" || p == "." {
		return Entry{Name: "/", Dir: true}, nil
	}
	st, err := s.a.store(s.user, loc, false)
	if err != nil {
		return Entry{}, err
	}
	return st.Stat(s.ctx, p)
}

func (s *ftpSession) list(arg string) ([]Entry, error) {
	_, loc, p, err := s.find(arg)
	if err != nil {
		return nil, err
	}
	if loc == "" {
		var l []Entry
		for n := range s.a.davPlaces(s.user) {
			l = append(l, Entry{Name: n, Dir: true, Mod: s.a.start})
		}
		order(l)
		return l, nil
	}
	st, err := s.a.store(s.user, loc, false)
	if err != nil {
		return nil, err
	}
	if p != "." {
		if e, err := st.Stat(s.ctx, p); err != nil {
			return nil, err
		} else if !e.Dir {
			return []Entry{e}, nil
		}
	}
	return st.List(s.ctx, p)
}

// data waits for the connection that a file or a list goes over, which has to come from the same computer.
func (s *ftpSession) data(use func(net.Conn) error) {
	if s.pasv == nil {
		s.say(425, "PASV or EPSV first")
		return
	}
	if !s.files && !s.plain {
		s.say(521, "Files have to be encrypted: PROT P first")
		return
	}
	l := s.pasv
	s.pasv = nil
	defer l.Close()
	s.say(150, "Coming")
	l.(*net.TCPListener).SetDeadline(time.Now().Add(20 * time.Second))
	c, err := l.Accept()
	if err != nil {
		s.say(425, "Nobody came")
		return
	}
	defer c.Close()
	a, _, _ := net.SplitHostPort(c.RemoteAddr().String())
	b, _, _ := net.SplitHostPort(s.c.RemoteAddr().String())
	if a != b {
		s.say(425, "Somebody else came")
		return
	}
	c = &brisk{c}
	if s.files {
		t := tls.Server(c, &tls.Config{GetCertificate: s.a.certs.get, MinVersion: tls.VersionTLS12})
		if err := t.HandshakeContext(s.ctx); err != nil {
			s.say(425, "That connection isn't encrypted")
			return
		}
		c = t
	}
	if err = use(c); err == nil {
		err = c.Close()
	}
	if err != nil {
		_, t := explain(err)
		s.say(451, "%s", t)
		return
	}
	s.say(226, "Done")
}

// brisk gives up on a connection that has gone quiet.
type brisk struct{ net.Conn }

func (b *brisk) Read(p []byte) (int, error) {
	b.SetReadDeadline(time.Now().Add(2 * time.Minute))
	return b.Conn.Read(p)
}

func (b *brisk) Write(p []byte) (int, error) {
	b.SetWriteDeadline(time.Now().Add(2 * time.Minute))
	return b.Conn.Write(p)
}
