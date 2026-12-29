//go:build ios

// Command edx-drive-ios is EDX Drive as a library, for the iPhone and iPad app: iOS doesn't let apps run other programs.
package main

/*
#include <stdlib.h>
*/
import "C"

import (
	"context"
	"os"
	"sync"

	"github.com/Edx-X11/edx-cloud/internal/drive"
)

var (
	mu   sync.Mutex
	stop context.CancelFunc
	done chan struct{}
)

// EDXDriveStart starts the drive, or starts it afresh if iOS took its connections away while the app was asleep. The
// address of its page is given back, or what went wrong, with an exclamation mark in front. Free it.
//
//export EDXDriveStart
func EDXDriveStart(data, files, device *C.char) *C.char {
	mu.Lock()
	defer mu.Unlock()
	if stop != nil {
		stop()
		<-done
		stop = nil
	}
	os.Setenv("EDX_DRIVE_MOBILE", C.GoString(device))
	a, err := drive.New(drive.Options{Dir: C.GoString(data), Files: C.GoString(files), Web: 8442, Mobile: true})
	if err != nil {
		return C.CString("!" + err.Error())
	}
	ctx, end := context.WithCancel(context.Background())
	ready, over, failed := make(chan string, 1), make(chan struct{}), make(chan error, 1)
	go func() {
		defer close(over)
		failed <- a.Run(ctx, func(u string) { ready <- u })
	}()
	select {
	case u := <-ready:
		stop, done = end, over
		return C.CString(u)
	case err := <-failed:
		end()
		if err == nil {
			err = context.Canceled
		}
		return C.CString("!" + err.Error())
	}
}

func main() {}
