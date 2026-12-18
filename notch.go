package notch

import (
	"errors"
	"fmt"
	"time"
	"unicode/utf8"
)

// Errors. They are values so a caller can branch with errors.Is.
var (
	// ErrUnsupported is returned on every platform other than macOS.
	ErrUnsupported = errors.New("notch: only macOS has a notch")
	// ErrNoMainLoop means the AppKit work could not be run on the main thread
	// within [MainHopTimeout]: the process main thread is not running a loop.
	ErrNoMainLoop = errors.New("notch: the main thread is not running an AppKit run loop")
	// ErrNoApplication means there is no shared NSApplication yet.
	ErrNoApplication = errors.New("notch: no NSApplication (is this a GUI process?)")
	// ErrNoScreen means the requested screen index does not exist.
	ErrNoScreen = errors.New("notch: no such screen")
	// ErrNoNotch means the chosen screen has no notch and no virtual notch was
	// asked for.
	ErrNoNotch = errors.New("notch: this screen has no notch (set Options.Virtual to draw one)")
	// ErrClosed means the panel was already closed.
	ErrClosed = errors.New("notch: panel closed")
	// ErrNoClass means the Objective-C support class could not be registered.
	ErrNoClass = errors.New("notch: could not register the Objective-C support class")
	// ErrNoWindow means AppKit returned no window.
	ErrNoWindow = errors.New("notch: AppKit returned no window")
	// ErrNoSymbol means this system has no SF Symbol of that name.
	ErrNoSymbol = errors.New("notch: no such SF Symbol")
	// ErrInvalid wraps every validation failure of a content or option value.
	ErrInvalid = errors.New("notch: invalid value")
)

// Limits on caller-supplied text and counts. A notch is a few hundred points
// wide; anything longer is a mistake or an attack on the main thread.
const (
	MaxTextRunes = 200
	MaxMenuRows  = 12
	MaxSpecBytes = 4096
)

// Rect is a rectangle in AppKit global screen coordinates: points, origin at
// the bottom-left of the primary screen, y growing upward.
type Rect struct {
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

// MaxX is the right edge.
func (r Rect) MaxX() float64 { return r.X + r.Width }

// MaxY is the top edge.
func (r Rect) MaxY() float64 { return r.Y + r.Height }

// Empty reports whether the rectangle has no area.
func (r Rect) Empty() bool { return r.Width <= 0 || r.Height <= 0 }

// Contains reports whether the point is inside the rectangle, edges included:
// a pointer pushed against the top of the screen sits exactly on MaxY.
func (r Rect) Contains(x, y float64) bool {
	return !r.Empty() && x >= r.X && x <= r.MaxX() && y >= r.Y && y <= r.MaxY()
}

// Outset grows the rectangle by d on every side.
func (r Rect) Outset(d float64) Rect {
	return Rect{r.X - d, r.Y - d, r.Width + 2*d, r.Height + 2*d}
}

// Size is a width and a height in points.
type Size struct {
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

// Screen describes one display and where its notch is.
type Screen struct {
	Index int     `json:"index"` // position in NSScreen.screens; 0 carries the menu bar
	Name  string  `json:"name"`
	Main  bool    `json:"main"`
	Scale float64 `json:"scale"`
	Frame Rect    `json:"frame"`
	// Visible is the frame minus the menu bar and the Dock.
	Visible Rect `json:"visible"`
	// SafeTop is safeAreaInsets.top: how far the notch hangs below the top edge.
	SafeTop float64 `json:"safeTop"`
	// LeftArea and RightArea are auxiliaryTopLeftArea / auxiliaryTopRightArea,
	// the menu-bar rectangles either side of the notch.
	LeftArea  Rect `json:"leftArea"`
	RightArea Rect `json:"rightArea"`
	// HasNotch is true when the display really has a notch.
	HasNotch bool `json:"hasNotch"`
	// Virtual is true when Notch was invented by [VirtualNotch].
	Virtual bool `json:"virtual"`
	// Notch is the notch rectangle; the zero Rect when there is none.
	Notch Rect `json:"notch"`
}

// Measure derives HasNotch and Notch from the raw AppKit values already in s
// (Frame, SafeTop, LeftArea, RightArea). The notch is the gap between the two
// auxiliary areas, and hangs SafeTop below the top edge. A screen reporting a
// safe area without two usable auxiliary areas, or with overlapping ones, is
// treated as having no notch rather than as having a guessed one.
func Measure(s Screen) Screen {
	s.HasNotch, s.Virtual, s.Notch = false, false, Rect{}
	if s.SafeTop <= 0 || s.LeftArea.Empty() || s.RightArea.Empty() {
		return s
	}
	w := s.RightArea.X - s.LeftArea.MaxX()
	if w <= 0 {
		return s
	}
	s.HasNotch = true
	s.Notch = Rect{X: s.LeftArea.MaxX(), Y: s.Frame.MaxY() - s.SafeTop, Width: w, Height: s.SafeTop}
	return s
}

// VirtualNotch gives a notch-less screen an invented notch of size sz centered
// at the top of its frame, so the same code runs on an external display. A
// screen that already has a notch is returned unchanged.
func VirtualNotch(s Screen, sz Size) Screen {
	if s.HasNotch {
		return s
	}
	if sz.Width <= 0 || sz.Height <= 0 {
		sz = DefaultVirtualSize
	}
	s.Virtual = true
	s.Notch = Rect{
		X:      s.Frame.X + (s.Frame.Width-sz.Width)/2,
		Y:      s.Frame.MaxY() - sz.Height,
		Width:  sz.Width,
		Height: sz.Height,
	}
	return s
}

// DefaultVirtualSize approximates a 14-inch MacBook Pro notch.
var DefaultVirtualSize = Size{Width: 200, Height: 32}

// EarWidths returns the widths of the left and right ears that [Frames] should
// receive: the content widths unchanged, or both zero when the ears are folded,
// so that the collapsed frame is exactly the notch, symmetric on both sides.
func EarWidths(folded bool, left, right float64) (l, r float64) {
	if folded {
		return 0, 0
	}
	return left, right
}

// Frames computes the two window frames of a panel: Collapsed spans the left
// ear, the notch and the right ear, and is as tall as the notch; Expanded hangs
// down from the notch by contentH, is at least as wide as Collapsed and as wide
// as contentW, is centered on the notch and is clamped inside the screen frame.
func Frames(screen, notch Rect, leftEar, rightEar float64, content Size) (collapsed, expanded Rect) {
	if leftEar < 0 {
		leftEar = 0
	}
	if rightEar < 0 {
		rightEar = 0
	}
	collapsed = Rect{
		X:      notch.X - leftEar,
		Y:      notch.Y,
		Width:  leftEar + notch.Width + rightEar,
		Height: notch.Height,
	}
	w := content.Width
	if w < collapsed.Width {
		w = collapsed.Width
	}
	if w > screen.Width {
		w = screen.Width
	}
	h := notch.Height + content.Height
	cx := notch.X + notch.Width/2
	x := cx - w/2
	if x < screen.X {
		x = screen.X
	}
	if x+w > screen.MaxX() {
		x = screen.MaxX() - w
	}
	expanded = Rect{X: x, Y: notch.MaxY() - h, Width: w, Height: h}
	return collapsed, expanded
}

// Trigger selects what expands the panel.
type Trigger uint8

// Triggers combine with |. The zero value is manual: only Expand and Collapse.
const (
	TriggerHover Trigger = 1 << iota
	TriggerClick
)

// Options configures [New].
type Options struct {
	// Screen is the index into [Screens]; 0 is the screen with the menu bar.
	Screen int
	// Virtual draws a notch on a screen that has none.
	Virtual bool
	// VirtualSize is the size of that notch; zero means [DefaultVirtualSize].
	VirtualSize Size
	// Body is shown below the notch when the panel is expanded.
	Body Content
	// Left and Right are the ears, shown beside the notch at all times.
	Left, Right Content
	// Trigger says what expands the panel by itself.
	Trigger Trigger
	// Level is the NSWindow level; 0 means [DefaultLevel].
	Level int
}

// MainHopTimeout bounds how long a call waits for the main thread.
var MainHopTimeout = 3 * time.Second

// DefaultLevel is the window level of a panel. See the README for the
// measurement that chose it.
const DefaultLevel = 25

// Validate reports [ErrInvalid] for a malformed option.
func (o Options) Validate() error {
	if o.Screen < 0 {
		return fmt.Errorf("%w: screen index %d", ErrInvalid, o.Screen)
	}
	if o.VirtualSize.Width < 0 || o.VirtualSize.Height < 0 {
		return fmt.Errorf("%w: negative virtual notch size", ErrInvalid)
	}
	for _, c := range []Content{o.Body, o.Left, o.Right} {
		if err := validateContent(c); err != nil {
			return err
		}
	}
	return nil
}

func validateContent(c Content) error {
	// A nil Content fails the assertion (ok is false), so it needs no guard
	// of its own; TestValidateContentRunsValidator pins that.
	if v, ok := c.(interface{ Validate() error }); ok {
		return v.Validate()
	}
	return nil
}

func checkText(field, s string, required bool) error {
	if required && s == "" {
		return fmt.Errorf("%w: %s is empty", ErrInvalid, field)
	}
	if !utf8.ValidString(s) {
		return fmt.Errorf("%w: %s is not valid UTF-8", ErrInvalid, field)
	}
	if utf8.RuneCountInString(s) > MaxTextRunes {
		return fmt.Errorf("%w: %s longer than %d characters", ErrInvalid, field, MaxTextRunes)
	}
	return nil
}

// Info is what a panel reads back from AppKit about itself.
type Info struct {
	Frame    Rect   `json:"frame"`
	Level    int    `json:"level"`
	Visible  bool   `json:"visible"`
	Expanded bool   `json:"expanded"`
	Screen   Screen `json:"screen"`
}
