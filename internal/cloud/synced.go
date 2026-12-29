// Package cloud reaches Google Drive, OneDrive, Dropbox and iCloud Drive: through the folders their own apps keep on
// this computer, and (all but iCloud) directly over the web.
package cloud

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Synced is a folder that a cloud's own app keeps in step.
type Synced struct {
	Kind string `json:"kind"` // google, onedrive, dropbox or icloud
	Name string `json:"name"`
	Path string `json:"path"`
}

var names = map[string]string{"google": "Google Drive", "onedrive": "OneDrive", "dropbox": "Dropbox", "icloud": "iCloud Drive"}

// Find looks for synced folders on this computer.
func Find() []Synced {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	var drives []string
	if runtime.GOOS == "windows" {
		for c := 'D'; c <= 'Z'; c++ {
			drives = append(drives, string(c)+`:\`)
		}
	}
	return find(home, os.Getenv, runtime.GOOS, drives)
}

func find(home string, env func(string) string, system string, drives []string) []Synced {
	var out []Synced
	add := func(kind, path string) {
		if path == "" {
			return
		}
		if i, err := os.Stat(path); err != nil || !i.IsDir() {
			return
		}
		real, err := filepath.EvalSymlinks(path)
		if err != nil {
			real = path
		}
		count := 1
		for _, s := range out {
			// one inside another is the same account
			if s.Path == real || strings.HasPrefix(real, s.Path+string(filepath.Separator)) || strings.HasPrefix(s.Path, real+string(filepath.Separator)) {
				return
			}
			if s.Kind == kind {
				count++
			}
		}
		name := names[kind]
		if count > 1 {
			name += " (" + filepath.Base(real) + ")"
		}
		out = append(out, Synced{kind, name, real})
	}
	for _, v := range []string{"OneDriveConsumer", "OneDriveCommercial", "OneDrive"} {
		add("onedrive", env(v))
	}
	add("onedrive", filepath.Join(home, "OneDrive"))
	for _, base := range []string{env("APPDATA"), env("LOCALAPPDATA")} {
		if base != "" {
			for _, p := range dropbox(filepath.Join(base, "Dropbox", "info.json")) {
				add("dropbox", p)
			}
		}
	}
	for _, p := range dropbox(filepath.Join(home, ".dropbox", "info.json")) {
		add("dropbox", p)
	}
	add("dropbox", filepath.Join(home, "Dropbox"))
	if system == "darwin" {
		add("icloud", filepath.Join(home, "Library/Mobile Documents/com~apple~CloudDocs"))
	}
	add("icloud", filepath.Join(home, "iCloudDrive"))
	add("icloud", filepath.Join(home, "iCloud Drive"))
	list, _ := os.ReadDir(filepath.Join(home, "Library/CloudStorage"))
	for _, e := range list {
		p := filepath.Join(home, "Library/CloudStorage", e.Name())
		switch {
		case strings.HasPrefix(e.Name(), "GoogleDrive"):
			if i, err := os.Stat(filepath.Join(p, "My Drive")); err == nil && i.IsDir() {
				p = filepath.Join(p, "My Drive")
			}
			add("google", p)
		case strings.HasPrefix(e.Name(), "OneDrive"):
			add("onedrive", p)
		case strings.HasPrefix(e.Name(), "Dropbox"):
			add("dropbox", p)
		}
	}
	for _, d := range drives {
		add("google", filepath.Join(d, "My Drive"))
	}
	for _, n := range []string{"My Drive", "Google Drive/My Drive", "Google Drive", "GoogleDrive", "google-drive"} {
		add("google", filepath.Join(home, n))
	}
	return out
}

func dropbox(info string) []string {
	b, err := os.ReadFile(info)
	if err != nil {
		return nil
	}
	var m map[string]struct {
		Path string `json:"path"`
	}
	if json.Unmarshal(b, &m) != nil {
		return nil
	}
	var out []string
	for _, k := range []string{"personal", "business"} {
		if m[k].Path != "" {
			out = append(out, m[k].Path)
		}
	}
	return out
}
