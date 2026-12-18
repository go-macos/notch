# notch

Pure-Go (`CGO_ENABLED=0`) control of the display in and around the MacBook
notch: a panel that expands out of the notch to show a menu or content (text,
icon, progress), and "ears" on the left and right of the notch. A library
(`github.com/go-macos/notch`) and a command (`cmd/notch`).

```go
p, err := notch.New(notch.Options{
	Body:    notch.Menu{Items: []notch.MenuItem{{Title: "Pause", Do: pause}, {Title: "Quit", Do: quit}}},
	Left:    notch.Icon{Name: "bolt.fill", Description: "charging"},
	Right:   notch.Progress{Label: "82%", Fraction: 0.82},
	Trigger: notch.TriggerHover | notch.TriggerClick,
})
```

```
notch info [--screen N]                      geometry of every screen, as JSON
notch show --text "Build passed|2 min ago"   show for --duration (default 5s)
notch show --body 'menu:Pause|Resume|Quit' --left 'icon:bolt.fill|charging' --right 'text:82%'
notch show --virtual --expand --json         what AppKit reports about the panel
```

## Folding the ears

Ears cover menu-bar items (tray icons, app menus). `Panel.SetEarsFolded(true)`
shrinks the collapsed strip to exactly the notch, symmetric on both sides, with
an animated resize; `SetEarsFolded(false)` brings the ears back and
`EarsFolded()` reads the state. An expanded body still drops down while the
ears are folded. The geometry is the pure function `EarWidths(folded, left,
right)` feeding `Frames`, tested on every platform. Binding a key to it is the
host program's job (see go-macos/notchd).

## Threading

AppKit wants its main thread. `New` and every method of `*Panel` hop to it
(inline when already there) and give up with `ErrNoMainLoop` after
`MainHopTimeout` if nothing is running the main loop. A program must therefore
call `runtime.LockOSThread` in an `init` function and run
`objc.RunApp` on the main goroutine, as `cmd/notch` does
(`cmd/notch/run_darwin.go`, `main_thread_darwin.go`). A `LockOSThread` anywhere
later pins whichever thread the goroutine was moved to, and AppKit traps.

## What was measured (14-inch MacBook Pro, built-in display)

`NSScreen` exposes `safeAreaInsets`, `auxiliaryTopLeftArea` and
`auxiliaryTopRightArea` (the area left and right of the notch). The SDK header
(`NSScreen.h`) does not say in which coordinate space the auxiliary rectangles
are, so it was read live:

| value        | x    | y    | w    | h    |
|--------------|------|------|------|------|
| frame        | 0    | 0    | 2056 | 1329 |
| leftArea     | 0    | 1291 | 918  | 38   |
| rightArea    | 1138 | 1291 | 918  | 38   |
| notch (gap)  | 918  | 1291 | 220  | 38   |

They are in **global screen coordinates**, the space of `frame` (origin bottom
left), not relative to the screen. `Measure` derives the notch as the gap
between the two areas, `safeTop` high, and treats a screen with a safe area but
no two usable auxiliary areas as having no notch rather than guessing one.
`--virtual` invents a notch (default 200x32) on a screen without one.

**Window level.** The panel is a borderless non-activating `NSPanel` at level
25 (`NSStatusWindowLevel`), above the menu bar (24). Read back from the window,
levels 25, 101 and 1000 were all accepted, and a screenshot at level 25 shows
the ear drawn over the menu bar. 25 is one above the menu bar and below pop-up
menus (101), which is where a status window belongs; levels 101 and 1000 were
read back but not judged visually. `Level`
overrides it; the live test asserts the read-back value, with level 101 as a
negative control.

**Hover is polled, not tracked.** A collapsed panel must not accept mouse
events: it covers the menu bar, and a window that swallowed clicks there would
break the items under the ears. An `NSTrackingArea` needs such a window, so the
pointer is sampled every 30 ms (`+[NSEvent mouseLocation]`, `pressedMouseButtons`)
and fed to a pure decision function (`hover.step`), tested on every platform.
Hover is tested against the notch rectangle only, so crossing an ear does not
expand it; the panel folds back 300 ms after the pointer leaves it.

## Content seam

`Content` is `Size() Size` and `Build(Builder)`; `Builder` has `Text`, `Symbol`,
`Progress` and `Button`, in a top-left coordinate space. `Text`, `Icon`,
`Progress` and `Menu` implement it; a view of your own (a now-playing card, for
instance) implements it too and the panel never learns its type. Now-playing
itself is not part of this module.

## Other platforms

Everything compiles, and `New` validates its options exactly as on macOS and
then returns `ErrUnsupported`. `Measure`, `Frames`, the content types and
`ParseContent` are portable and tested there at 100 %.

## Security

`ParseContent` is the only parser; it is fuzzed (`FuzzParseContent`, corpus in
`testdata/fuzz`), never panics, and refuses specs over 4096 bytes. Text is
limited to 200 runes and menus to 12 rows, and must be valid UTF-8.
`govulncheck` runs in CI.

## Licence

BSD 3-Clause.
