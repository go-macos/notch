//go:build !darwin

package main

// runWithLoop has no AppKit to own: fn runs directly and reports
// notch.ErrUnsupported when it reaches for the notch.
func runWithLoop(fn func() error) error { return fn() }
