package netdrive

import (
	"testing"
	"time"
)

func TestLists(t *testing.T) {
	now := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	for s, want := range map[string]Entry{
		"-rw-r--r--   1 me  staff   1234 Feb  3 14:05 a file.txt": {"a file.txt", false, 1234, time.Date(2026, 2, 3, 14, 5, 0, 0, time.UTC)},
		"drwxr-xr-x  12 0 0 4096 Dec 24 08:00 Photos":             {"Photos", true, 0, time.Date(2025, 12, 24, 8, 0, 0, 0, time.UTC)},
		"-rw-r--r--+ 1 me  Domain 7 Jan  1  2020 old":             {"old", false, 7, time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)},
		"lrwxrwxrwx 1 a b 4 Jan  1  2020 link -> there":           {"link", false, 4, time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)},
		"02-03-26  02:05PM       <DIR>          My Pictures":      {"My Pictures", true, 0, time.Date(2026, 2, 3, 14, 5, 0, 0, time.UTC)},
		"02-03-2026  02:05PM                 99 b.txt":            {"b.txt", false, 99, time.Date(2026, 2, 3, 14, 5, 0, 0, time.UTC)},
	} {
		if e, ok := parseLIST(s, now); !ok || e != want {
			t.Errorf("%q: %+v", s, e)
		}
	}
	for _, s := range []string{"total 12", "", "junk", "-rw", "02-03-26", "d"} {
		if e, ok := parseLIST(s, now); ok {
			t.Errorf("%q: %+v", s, e)
		}
	}
	if e, ok := parseMLSD("Type=file;Size=5;Modify=20260203140500.123; a; b.txt"); !ok || e.Name != "a; b.txt" || e.Size != 5 || e.Mod.Hour() != 14 {
		t.Error(e)
	}
}
