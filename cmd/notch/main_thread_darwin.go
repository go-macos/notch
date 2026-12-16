//go:build darwin

package main

import "runtime"

// init pins the main goroutine to the process main OS thread. Only an init
// function is guaranteed to run on it: LockOSThread later, from main, pins
// whichever thread the scheduler happened to move the goroutine to, and AppKit
// then traps in the event wait.
func init() { runtime.LockOSThread() }
