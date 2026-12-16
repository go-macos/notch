// Package notch drives the display in and around the MacBook notch, in pure Go:
// no cgo, no osascript, no Objective-C source. AppKit is reached through
// github.com/go-macos/objc.
//
// [Screens] reports every display with the notch rectangle measured from
// NSScreen.safeAreaInsets and the two auxiliary menu-bar areas. [New] puts a
// borderless, non-activating panel on the notch: it can show "ears" left and
// right of the notch and drop a body out of it on hover or click.
//
// What is drawn is a [Content]. [Text], [Icon], [Progress] and [Menu] are
// provided; anything else — a now-playing card, for instance — implements
// [Content] and draws with the [Builder] primitives, with no change here.
//
// # Threading
//
// Every AppKit call is marshalled to the process main thread, so the methods
// are safe from any goroutine. The main thread must run an AppKit loop (for
// instance objc.RunApp): from another goroutine, in a process whose main thread
// runs none, calls report [ErrNoMainLoop] after [MainHopTimeout]. The package
// never changes the activation policy.
//
// # Other platforms
//
// Everything compiles; [New] validates and then reports [ErrUnsupported]. The
// geometry and content model run everywhere.
package notch
