package drive

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

// Event is something worth knowing about later: who signed in, what was shared, what failed.
type Event struct {
	When time.Time `json:"when"`
	Who  string    `json:"who"`
	From string    `json:"from,omitempty"`
	What string    `json:"what"`
	Bad  bool      `json:"bad,omitempty"`
}

const eventsKept = 500

func (a *App) loadActivity() {
	if b, err := os.ReadFile(filepath.Join(a.dir, "activity.json")); err == nil {
		json.Unmarshal(b, &a.activity)
	}
}

func (a *App) record(e Event) {
	e.When = time.Now().UTC()
	if r := []rune(e.What); len(r) > 200 {
		e.What = string(r[:200]) + "…"
	}
	if r := []rune(e.Who); len(r) > 60 {
		e.Who = string(r[:60]) + "…"
	}
	a.logMu.Lock()
	defer a.logMu.Unlock()
	a.activity = append(a.activity, e)
	if n := len(a.activity); n > eventsKept {
		a.activity = append([]Event(nil), a.activity[n-eventsKept:]...)
	}
	if !a.logDue { // gather a few before writing: somebody hammering at the door mustn't wear out the disk
		a.logDue = true
		time.AfterFunc(2*time.Second, a.saveActivity)
	}
}

func (a *App) saveActivity() {
	a.logMu.Lock()
	defer a.logMu.Unlock()
	a.logDue = false
	b, _ := json.Marshal(a.activity)
	writePrivate(filepath.Join(a.dir, "activity.json"), b)
}

func (a *App) note(r *http.Request, u *User, what string) {
	name := u.Name
	if name == "" {
		name = "You, at this computer"
	}
	a.record(Event{Who: name, From: from(r), What: what})
}
