// Command edx-drive runs EDX Drive, and sends and receives files with a code.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/Edx-X11/edx-cloud/internal/drive"
)

const usage = `EDX Drive: your files, on all your devices.

  edx-drive                      start, and open it in the browser
  edx-drive serve                start without opening a browser (servers, NAS)
  edx-drive password NAME        make or change a password, for computers with no screen
  edx-drive send FILE...         send files, showing a code for the other device
  edx-drive receive CODE         receive them, into this folder (--to FOLDER, --from ADDRESS)
  edx-drive version

Options for starting:
  --data FOLDER     where settings are kept
  --files FOLDER    the first location (default: a folder called "EDX Drive" in your home folder)
  --port N          port for other devices (default 8443)
  --local           this computer only: nothing on the network

Help: https://github.com/Edx-X11/edx-cloud/wiki
`

func main() {
	args := os.Args[1:]
	cmd := ""
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		cmd, args = args[0], args[1:]
	}
	var err error
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	switch cmd {
	case "":
		if len(args) > 0 && (args[0] == "--help" || args[0] == "-h" || args[0] == "-help") {
			fmt.Print(usage)
			return
		}
		if len(args) > 0 && (args[0] == "--version" || args[0] == "-version") {
			fmt.Println("EDX Drive", drive.Version)
			return
		}
		err = serve(ctx, args, true)
	case "serve":
		err = serve(ctx, args, false)
	case "password":
		err = password(args)
	case "send":
		err = send(ctx, args)
	case "receive":
		err = receive(ctx, args)
	case "version":
		fmt.Println("EDX Drive", drive.Version, runtime.GOOS+"/"+runtime.GOARCH)
	case "help":
		fmt.Print(usage)
	default:
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	if errors.Is(err, context.Canceled) {
		err = errors.New("stopped")
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "edx-drive:", err)
		os.Exit(1)
	}
}

func dataDir() string {
	if d := os.Getenv("EDX_DRIVE_DATA"); d != "" {
		return d
	}
	d, err := os.UserConfigDir()
	if err != nil {
		return ".edx-drive-data"
	}
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		return filepath.Join(d, "EDX Drive")
	}
	return filepath.Join(d, "edx-drive")
}

func options(name string, args []string) (*flag.FlagSet, *drive.Options, error) {
	f := flag.NewFlagSet(name, flag.ContinueOnError)
	f.SetOutput(io.Discard)
	o := &drive.Options{Mobile: os.Getenv("EDX_DRIVE_MOBILE") != "", Web: 8442, Phone: os.Getenv("EDX_DRIVE_PHONE"), Name: os.Getenv("EDX_DRIVE_NAME")}
	f.StringVar(&o.Dir, "data", dataDir(), "")
	files := os.Getenv("EDX_DRIVE_FILES")
	if files == "" {
		if h, err := os.UserHomeDir(); err == nil {
			files = filepath.Join(h, "EDX Drive")
		}
	}
	f.StringVar(&o.Files, "files", files, "")
	f.IntVar(&o.Port, "port", 0, "")
	f.BoolVar(&o.NoLAN, "local", false, "")
	if err := f.Parse(args); err != nil {
		return nil, nil, fmt.Errorf("%w (edx-drive help lists the options)", err)
	}
	var err error
	if o.Dir, err = filepath.Abs(o.Dir); err == nil && o.Files != "" {
		o.Files, err = filepath.Abs(o.Files)
	}
	return f, o, err
}

// running finds an EDX Drive that's running already with the same settings.
func running(dir string) string {
	b, err := os.ReadFile(filepath.Join(dir, "running.json"))
	var r drive.Running
	if err != nil || json.Unmarshal(b, &r) != nil {
		return ""
	}
	c := http.Client{Timeout: 2 * time.Second}
	res, err := c.Get(fmt.Sprintf("http://127.0.0.1:%d/api/hello", r.Web))
	if err != nil {
		return ""
	}
	defer res.Body.Close()
	var h struct{ App string }
	if json.NewDecoder(io.LimitReader(res.Body, 4096)).Decode(&h) != nil || h.App != "EDX Drive" {
		return ""
	}
	return fmt.Sprintf("http://127.0.0.1:%d/open?token=%s", r.Web, r.Token)
}

func serve(ctx context.Context, args []string, browser bool) error {
	_, o, err := options("edx-drive", args)
	if err != nil {
		return err
	}
	if u := running(o.Dir); u != "" {
		if browser && open(u) == nil {
			fmt.Println("EDX Drive is running already: opened it.")
			return nil
		}
		return errors.New("it's running already. Open " + u)
	}
	a, err := drive.New(*o)
	if err != nil {
		return err
	}
	err = a.Run(ctx, func(u string) {
		if p := os.Getenv("EDX_DRIVE_READY"); p != "" { // how the phone app learns where to look
			os.WriteFile(p+".new", []byte(u), 0o600)
			os.Rename(p+".new", p)
		}
		fmt.Println("EDX Drive", drive.Version, "is running. Leave this open; press Ctrl+C to stop.")
		fmt.Println("\n  On this computer:  ", u)
		if !o.NoLAN {
			for _, l := range a.Reach().Local {
				fmt.Println("  On your network:   ", l)
			}
		}
		if !a.Ready() {
			fmt.Println("\n  Other devices can't sign in until there's a password: make one in Settings, or run\n  edx-drive password NAME")
		}
		fmt.Println()
		if browser {
			open(u)
		}
	})
	if err == nil && a.Restart() {
		return drive.StartAgain()
	}
	return err
}

func open(u string) error {
	switch runtime.GOOS {
	case "windows":
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", u).Start()
	case "darwin":
		return exec.Command("open", u).Start()
	}
	if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		return errors.New("no screen")
	}
	return exec.Command("xdg-open", u).Start()
}

func password(args []string) error {
	f, o, err := options("password", args)
	if err != nil {
		return err
	}
	if f.NArg() != 1 {
		return errors.New("give a name: edx-drive password NAME")
	}
	if running(o.Dir) != "" {
		return errors.New("EDX Drive is running: change passwords in its Settings, or stop it first")
	}
	fmt.Fprint(os.Stderr, "Password for "+f.Arg(0)+" (at least 8 characters; it shows as you type): ")
	p, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && p == "" {
		return errors.New("no password was given")
	}
	if err := drive.SetPassword(*o, f.Arg(0), strings.TrimRight(p, "\r\n")); err != nil {
		return err
	}
	fmt.Println("Done.")
	return nil
}

func send(ctx context.Context, args []string) error {
	f := flag.NewFlagSet("send", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	port := f.Int("port", 0, "")
	if err := f.Parse(args); err != nil || f.NArg() == 0 {
		return errors.New("give the files to send: edx-drive send FILE...")
	}
	var files []drive.Offered
	var total int64
	for _, p := range f.Args() {
		p = filepath.Clean(p)
		err := filepath.WalkDir(p, func(q string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			i, err := os.Stat(q)
			if err != nil || !i.Mode().IsRegular() {
				return err
			}
			abs, err := filepath.Abs(p)
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(p, q)
			if err != nil {
				return err
			}
			files = append(files, drive.OfferFile(q, filepath.ToSlash(filepath.Join(filepath.Base(abs), rel)), i.Size()))
			total += i.Size()
			return nil
		})
		if err != nil {
			return err
		}
	}
	if len(files) == 0 {
		return errors.New("there are no files in there")
	}
	done := make(chan bool, 1)
	code, err := drive.SendCode(ctx, *port, files, bar(total), func(ok bool) { done <- ok })
	if err != nil {
		return err
	}
	fmt.Printf("%d file(s), %s. On the other device run:\n\n  edx-drive receive %s\n\nor type the code under \"Nearby and codes\" in EDX Drive. It works once, on this network.\n\n", len(files), human(total), code)
	select {
	case <-done:
		fmt.Println("\nSent.")
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(30 * time.Minute):
		return errors.New("nobody used the code")
	}
}

func receive(ctx context.Context, args []string) error {
	f := flag.NewFlagSet("receive", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	to := f.String("to", ".", "")
	from := f.String("from", "", "")
	yes := f.Bool("yes", false, "")
	code := ""
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		code, args = args[0], args[1:]
	}
	if err := f.Parse(args); err != nil {
		return err
	}
	if code == "" {
		code = f.Arg(0)
	}
	if code == "" {
		return errors.New("give the code: edx-drive receive 42-amber-otter")
	}
	in, err := drive.Meet(ctx, code, *from)
	if err != nil {
		return err
	}
	var total int64
	for i, x := range in.Files {
		total += x.Size
		if i < 10 {
			fmt.Printf("  %s  %s\n", x.Name, human(x.Size))
		}
	}
	if n := len(in.Files); n > 10 {
		fmt.Printf("  and %d more\n", n-10)
	}
	if !*yes {
		fmt.Printf("Receive %s into %s? [Y/n] ", human(total), *to)
		a, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		if a = strings.ToLower(strings.TrimSpace(a)); a != "" && a != "y" && a != "yes" {
			return errors.New("stopped")
		}
	}
	save, err := drive.SaveInto(*to)
	if err != nil {
		return err
	}
	if err := in.Fetch(ctx, save, bar(total)); err != nil {
		return err
	}
	fmt.Println("\nReceived.")
	return nil
}

func bar(total int64) func(int64) {
	var last time.Time
	return func(n int64) {
		if time.Since(last) < 200*time.Millisecond && n < total {
			return
		}
		last = time.Now()
		p := 100
		if total > 0 {
			p = int(100 * n / total)
		}
		fmt.Fprintf(os.Stderr, "\r%3d%%  %s of %s   ", p, human(n), human(total))
	}
}

func human(n int64) string {
	if n < 1000 {
		return fmt.Sprintf("%d B", n)
	}
	f, i := float64(n), -1
	for ; f >= 1000 && i < 4; i++ {
		f /= 1000
	}
	return fmt.Sprintf("%.1f %cB", f, "kMGTP"[i])
}
