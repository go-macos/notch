//go:build darwin

package main

import (
	"fmt"
	"os"
	"runtime"

	"github.com/go-macos/objc"
)

// accessory: no Dock tile, no application menu.
const accessory = 1

// runWithLoop owns the process main thread with an AppKit loop and runs fn on a
// goroutine, as the panel's main-thread hops need. It does not return: -[NSApp
// stop:] only takes effect after an event, and an accessory application with
// nothing on screen receives none, so the process ends with fn's verdict as its
// exit status instead. fn has closed every panel by then.
func runWithLoop(fn func() error) error {
	runtime.LockOSThread()
	objc.App() // creates the application on the main thread
	go func() {
		if err := fn(); err != nil {
			fmt.Fprintln(os.Stderr, "notch:", err)
			osExit(1)
			return
		}
		osExit(0)
	}()
	objc.RunApp(accessory)
	return nil
}
