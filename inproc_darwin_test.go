//go:build darwin

package notch

import (
	"errors"
	"os"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-macos/objc"
)

// The in-process tests need the process main thread to run an AppKit loop, as
// the CLI does: TestMain owns it, and runs the tests on a goroutine.
func init() { runtime.LockOSThread() }

func TestMain(m *testing.M) {
	objc.App() // the shared application, created on the main thread
	go func() { os.Exit(m.Run()) }()
	objc.RunApp(1)
}

var errBoom = errors.New("boom")

// swap replaces *p for the test and restores it afterwards.
func swap[T any](t *testing.T, p *T, v T) {
	t.Helper()
	old := *p
	*p = v
	t.Cleanup(func() { *p = old })
}

func plainScreen() Screen {
	return Measure(Screen{Name: "fake", Scale: 1,
		Frame: Rect{0, 0, 1000, 800}, Visible: Rect{0, 0, 1000, 780}})
}

func notchedScreen(t *testing.T) Screen {
	t.Helper()
	s := Measure(Screen{Name: "fake", Scale: 1,
		Frame: Rect{0, 0, 1000, 800}, Visible: Rect{0, 0, 1000, 770}, SafeTop: 30,
		LeftArea: Rect{0, 770, 400, 30}, RightArea: Rect{600, 770, 400, 30}})
	if !s.HasNotch {
		t.Fatal("the fixture screen must have a notch")
	}
	return s
}

// useScreens makes the package read these screens (or fail), and counts reads.
func useScreens(t *testing.T, scs []Screen, err error) *atomic.Int32 {
	t.Helper()
	var n atomic.Int32
	swap(t, &readAll, func() ([]Screen, error) {
		n.Add(1)
		return scs, err
	})
	return &n
}

func failEnsure(t *testing.T) { swap(t, &ensure, func() error { return errBoom }) }

// symbolContent draws one SF Symbol, which a system without that name refuses.
type symbolContent struct{ name string }

func (c symbolContent) Size() Size { return Size{20, 20} }
func (c symbolContent) Build(b Builder) {
	b.Symbol(Rect{0, 0, 20, 20}, c.name, "x")
}

type invalidContent struct{}

func (invalidContent) Size() Size      { return Size{20, 20} }
func (invalidContent) Build(Builder)   {}
func (invalidContent) Validate() error { return ErrInvalid }

// try runs fn and turns a panic into an ordinary failure, so a missing guard is
// reported as an assertion and not left to whatever the crash happens to hit.
func try(t *testing.T, what string, fn func()) {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			t.Errorf("%s: crashed instead of refusing: %v", what, r)
		}
	}()
	fn()
}

const noSuchSymbol = "no.such.symbol.in.sf.symbols.xyz"

// These two come first on purpose: without their guard the code crashes on the
// main thread, which no recover can catch, and would hide every later test.
func TestContentSizeNil(t *testing.T) {
	try(t, "nil content", func() {
		if got := contentSize(nil); got != (Size{}) {
			t.Errorf("nil content: %v", got)
		}
	})
	if got := contentSize(symbolContent{"x"}); got != (Size{20, 20}) {
		t.Fatalf("content: %v", got)
	}
}

func TestNewInvalidOptions(t *testing.T) {
	// Only the options are wrong: past the guard a panel would be made.
	useScreens(t, []Screen{plainScreen()}, nil)
	try(t, "invalid options", func() {
		p, err := New(Options{Virtual: true, VirtualSize: Size{-1, 10}})
		if !errors.Is(err, ErrInvalid) {
			t.Errorf("invalid options: %v", err)
		}
		if p != nil {
			_ = p.Close()
		}
	})
}

func TestBuildClassRefusals(t *testing.T) {
	if err := ensure(); err != nil { // the real class first: target is global
		t.Fatal(err)
	}
	saved := target
	t.Cleanup(func() { target = saved })

	t.Run("load", func(t *testing.T) {
		swap(t, &loadFrameworks, func() error { return errBoom })
		err := buildClass()
		if !errors.Is(err, errBoom) || !strings.Contains(err.Error(), "loading AppKit") {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("register", func(t *testing.T) {
		swap(t, &registerTarget, func([]objc.MethodDef) (objc.Class, error) { return 0, errBoom })
		err := buildClass()
		if !errors.Is(err, errBoom) || !strings.Contains(err.Error(), "registering") {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("zero class", func(t *testing.T) {
		var made atomic.Int32
		swap(t, &registerTarget, func([]objc.MethodDef) (objc.Class, error) { return 0, nil })
		swap(t, &newTarget, func(objc.Class) objc.ID { made.Add(1); return 0 })
		if err := buildClass(); !errors.Is(err, ErrNoClass) {
			t.Fatalf("got %v", err)
		}
		if made.Load() != 0 {
			t.Fatal("an instance was made of a zero class")
		}
	})
	t.Run("zero target", func(t *testing.T) {
		swap(t, &registerTarget, func([]objc.MethodDef) (objc.Class, error) { return 1, nil })
		swap(t, &newTarget, func(objc.Class) objc.ID { return 0 })
		if err := buildClass(); !errors.Is(err, ErrNoClass) {
			t.Fatalf("got %v", err)
		}
		if target != saved {
			t.Fatal("a zero target replaced the real one")
		}
	})
}

func TestRunOnMainInline(t *testing.T) {
	swap(t, &MainHopTimeout, 150*time.Millisecond)
	var inner error
	var onMain, ran bool
	err := runOnMain(func() {
		onMain = onMainThread()
		inner = runOnMain(func() { ran = true })
	})
	if err != nil || inner != nil || !onMain || !ran {
		t.Fatalf("outer %v inner %v onMain %v ran %v", err, inner, onMain, ran)
	}
}

func TestAbandonedHopNeverRuns(t *testing.T) {
	var blocked, ran atomic.Bool
	swap(t, &MainHopTimeout, 2*time.Second)
	go func() {
		_ = runOnMain(func() { blocked.Store(true); time.Sleep(400 * time.Millisecond) })
	}()
	for !blocked.Load() {
		time.Sleep(5 * time.Millisecond)
	}
	MainHopTimeout = 60 * time.Millisecond
	res := make(chan error, 1)
	go func() { res <- runOnMain(func() { ran.Store(true) }) }()
	var err error
	select {
	case err = <-res:
	case <-time.After(5 * time.Second): // a hop that waits for a call nobody runs
		t.Fatal("runOnMain never gave up on a call the main thread had not started")
	}
	if !errors.Is(err, ErrNoMainLoop) {
		t.Fatalf("got %v, want ErrNoMainLoop", err)
	}
	time.Sleep(700 * time.Millisecond) // the main thread frees up and drains the queue
	if ran.Load() {
		t.Fatal("a call that was reported as failed ran anyway")
	}
}

func TestEnsureFailureReachesEveryEntry(t *testing.T) {
	useScreens(t, []Screen{plainScreen()}, nil)
	p, err := New(Options{Virtual: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	failEnsure(t)
	if scs, err := Screens(); !errors.Is(err, errBoom) || scs != nil {
		t.Fatalf("Screens: %v %v", scs, err)
	}
	if _, err := New(Options{Virtual: true}); !errors.Is(err, errBoom) {
		t.Fatalf("New: %v", err)
	}
	if err := p.SetBody(nil); !errors.Is(err, errBoom) {
		t.Fatalf("SetBody: %v", err)
	}
	if _, err := p.Info(); !errors.Is(err, errBoom) {
		t.Fatalf("Info: %v", err)
	}
}

func TestReadScreensNeedsApplication(t *testing.T) {
	swap(t, &appExists, func() bool { return false })
	if _, err := readScreens(); !errors.Is(err, ErrNoApplication) {
		t.Fatalf("got %v", err)
	}
	if scs, err := Screens(); !errors.Is(err, ErrNoApplication) || scs != nil {
		t.Fatalf("Screens: %v %v", scs, err)
	}
}

func TestLevel(t *testing.T) {
	if got := (&Panel{}).level(); got != DefaultLevel {
		t.Fatalf("default: %d", got)
	}
	if got := (&Panel{opts: Options{Level: 7}}).level(); got != 7 {
		t.Fatalf("explicit: %d", got)
	}
}

func TestPick(t *testing.T) {
	t.Run("read fails", func(t *testing.T) {
		useScreens(t, nil, errBoom)
		if _, err := (&Panel{}).pick(); !errors.Is(err, errBoom) {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("index", func(t *testing.T) {
		useScreens(t, []Screen{plainScreen()}, nil)
		try(t, "one past the end", func() {
			if _, err := (&Panel{opts: Options{Screen: 1, Virtual: true}}).pick(); !errors.Is(err, ErrNoScreen) {
				t.Errorf("one past the end: %v", err)
			}
		})
		if _, err := (&Panel{opts: Options{Screen: 0, Virtual: true}}).pick(); err != nil {
			t.Fatalf("the last screen: %v", err)
		}
	})
	t.Run("no notch", func(t *testing.T) {
		useScreens(t, []Screen{plainScreen()}, nil)
		if _, err := (&Panel{}).pick(); !errors.Is(err, ErrNoNotch) {
			t.Fatalf("not virtual: %v", err)
		}
		s, err := (&Panel{opts: Options{Virtual: true}}).pick()
		if err != nil || !s.Virtual || s.Notch.Empty() {
			t.Fatalf("virtual: %+v %v", s, err)
		}
	})
	t.Run("real notch", func(t *testing.T) {
		useScreens(t, []Screen{notchedScreen(t)}, nil)
		s, err := (&Panel{}).pick()
		if err != nil || !s.HasNotch || s.Virtual {
			t.Fatalf("got %+v %v", s, err)
		}
	})
}

func TestNewRefusals(t *testing.T) {
	useScreens(t, []Screen{plainScreen()}, nil)
	if _, err := New(Options{Screen: 5, Virtual: true}); !errors.Is(err, ErrNoScreen) {
		t.Fatalf("missing screen: %v", err)
	}
	if _, err := New(Options{}); !errors.Is(err, ErrNoNotch) {
		t.Fatalf("no notch: %v", err)
	}
	if _, err := New(Options{Virtual: true, Left: symbolContent{noSuchSymbol}}); !errors.Is(err, ErrNoSymbol) {
		t.Fatalf("unknown symbol: %v", err)
	}
	swap(t, &allocWindow, func(Rect) objc.ID { return 0 })
	if _, err := New(Options{Virtual: true}); !errors.Is(err, ErrNoWindow) {
		t.Fatalf("no window: %v", err)
	}
}

// plainNotchWidth is the width of the virtual notch of plainScreen.
func plainNotchWidth(t *testing.T) float64 {
	t.Helper()
	return VirtualNotch(plainScreen(), Size{}).Notch.Width
}

func TestEarsFold(t *testing.T) {
	n := useScreens(t, []Screen{plainScreen()}, nil)
	p, err := New(Options{Virtual: true, Left: symbolContent{"gear"}, Right: symbolContent{"gear"}, Body: symbolContent{"gear"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	open, _ := p.Info()
	if p.EarsFolded() {
		t.Fatal("ears start folded")
	}
	// With no screen the error is reported and the request is remembered.
	good := readAll
	swap(t, &readAll, func() ([]Screen, error) { return nil, errBoom })
	if err := p.SetEarsFolded(true); !errors.Is(err, errBoom) || !p.EarsFolded() {
		t.Fatalf("no screen: %v, folded %v", err, p.EarsFolded())
	}
	readAll = good
	if err := p.SetEarsFolded(false); err != nil {
		t.Fatal(err)
	}
	if err := p.SetEarsFolded(true); err != nil {
		t.Fatal(err)
	}
	// Folding folded ears lays nothing out again.
	before := n.Load()
	if err := p.SetEarsFolded(true); err != nil || n.Load() != before {
		t.Fatalf("second fold: %v, %d reads more", err, n.Load()-before)
	}
	goodEnsure := ensure
	failEnsure(t)
	if err := p.SetEarsFolded(false); !errors.Is(err, errBoom) {
		t.Fatalf("no main loop: %v", err)
	}
	ensure = goodEnsure
	folded, _ := p.Info()
	if !p.EarsFolded() || folded.Frame.Width != open.Frame.Width-40 ||
		folded.Frame.Width != plainNotchWidth(t) || folded.Frame.X != open.Frame.X+20 {
		t.Fatalf("folded %+v, open %+v", folded.Frame, open.Frame)
	}
	// An expanded body still drops while folded.
	if err := p.Expand(); err != nil {
		t.Fatal(err)
	}
	if in, _ := p.Info(); in.Frame.Height <= folded.Frame.Height {
		t.Fatalf("expanded while folded: %+v", in.Frame)
	}
	_ = p.Collapse()
	if err := p.SetEarsFolded(false); err != nil {
		t.Fatal(err)
	}
	if back, _ := p.Info(); p.EarsFolded() || back.Frame != open.Frame {
		t.Fatalf("unfolded %+v, open %+v", back.Frame, open.Frame)
	}
}

func TestPanelStateGuards(t *testing.T) {
	n := useScreens(t, []Screen{plainScreen()}, nil)
	p, err := New(Options{Virtual: true, Body: symbolContent{"gear"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })

	// A second Expand finds the panel expanded and lays nothing out again.
	if err := p.Expand(); err != nil {
		t.Fatal(err)
	}
	after := n.Load()
	if err := p.Expand(); err != nil {
		t.Fatal(err)
	}
	if n.Load() != after {
		t.Fatal("expanding an expanded panel laid it out again")
	}
	if in, err := p.Info(); err != nil || !in.Expanded {
		t.Fatalf("info: %+v %v", in, err)
	}
	if err := p.Collapse(); err != nil {
		t.Fatal(err)
	}
	if in, _ := p.Info(); in.Expanded {
		t.Fatal("still expanded after Collapse")
	}

	// A content that fails validation is refused before anything changes.
	before := n.Load()
	if err := p.SetBody(invalidContent{}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid body: %v", err)
	}
	if err := p.SetEars(nil, invalidContent{}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid ear: %v", err)
	}
	if n.Load() != before {
		t.Fatal("a refused content still triggered a layout")
	}

	// A content AppKit cannot draw is reported by the layout.
	if err := p.SetBody(symbolContent{noSuchSymbol}); !errors.Is(err, ErrNoSymbol) {
		t.Fatalf("unknown symbol: %v", err)
	}
	if err := p.SetBody(symbolContent{"gear"}); err != nil {
		t.Fatal(err)
	}

	// The screen going away hides the panel and reports it; it comes back.
	hidden := func() bool {
		var h bool
		_ = runOnMain(func() { h = p.hidden })
		return h
	}
	swap(t, &readAll, func() ([]Screen, error) { return nil, errBoom })
	if err := p.SetBody(symbolContent{"gear"}); !errors.Is(err, errBoom) {
		t.Fatalf("screen gone: %v", err)
	}
	if !hidden() {
		t.Fatal("the panel was not hidden")
	}
	if _, err := p.Info(); !errors.Is(err, errBoom) {
		t.Fatalf("Info without a screen: %v", err)
	}
	swap(t, &readAll, func() ([]Screen, error) { return []Screen{plainScreen()}, nil })
	if err := p.SetBody(symbolContent{"gear"}); err != nil {
		t.Fatal(err)
	}
	if hidden() {
		t.Fatal("the panel stayed hidden")
	}
}

func TestRelayoutSkipsDeadPanels(t *testing.T) {
	n := useScreens(t, []Screen{plainScreen()}, nil)
	if err := (&Panel{}).relayout(); err != nil {
		t.Fatalf("no window: %v", err)
	}
	if n.Load() != 0 {
		t.Fatal("a panel without a window read the screens")
	}
	if err := (&Panel{}).Expand(); err != nil {
		t.Fatalf("expand without a window: %v", err)
	}
	if n.Load() != 0 {
		t.Fatal("expanding a panel without a window read the screens")
	}

	p, err := New(Options{Virtual: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	p.mu.Lock()
	p.closed = true
	p.mu.Unlock()
	before := n.Load()
	if err := p.relayout(); err != nil {
		t.Fatalf("closed: %v", err)
	}
	if n.Load() != before {
		t.Fatal("a closed panel read the screens")
	}
	p.mu.Lock()
	p.closed = false
	p.mu.Unlock()
}

func TestClosedPanelRefusesEverything(t *testing.T) {
	useScreens(t, []Screen{plainScreen()}, nil)
	p, err := New(Options{Virtual: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	var again error
	try(t, "second Close", func() { again = p.Close() })
	for name, err := range map[string]error{
		"Close":    again,
		"Expand":   p.Expand(),
		"Collapse": p.Collapse(),
		"SetBody":  p.SetBody(nil),
		"SetEars":  p.SetEars(nil, nil),
		"alive":    p.alive(),
		"Fold":     p.SetEarsFolded(true),
	} {
		if !errors.Is(err, ErrClosed) {
			t.Errorf("%s: %v, want ErrClosed", name, err)
		}
	}
	if _, err := p.Info(); !errors.Is(err, ErrClosed) {
		t.Errorf("Info: %v, want ErrClosed", err)
	}
}

// countReleases wraps releaseWindow and counts the windows it frees.
func countReleases(t *testing.T) *atomic.Int32 {
	var n atomic.Int32
	orig := releaseWindow
	swap(t, &releaseWindow, func(w objc.ID) { n.Add(1); orig(w) })
	return &n
}

func TestFailedCreateFreesItsWindow(t *testing.T) {
	useScreens(t, []Screen{plainScreen()}, nil)
	n := countReleases(t)
	if _, err := New(Options{Virtual: true, Left: symbolContent{noSuchSymbol}}); !errors.Is(err, ErrNoSymbol) {
		t.Fatalf("got %v, want ErrNoSymbol", err)
	}
	if n.Load() != 1 {
		t.Fatalf("released %d windows, want 1", n.Load())
	}
}

func TestTimedOutHopNeverRunsAfterTheErrorOrIsWaitedFor(t *testing.T) {
	swap(t, &MainHopTimeout, 50*time.Millisecond)
	var ran atomic.Bool
	err := runOnMain(func() { time.Sleep(150 * time.Millisecond); ran.Store(true) })
	if (err == nil) != ran.Load() {
		t.Fatalf("err %v but ran %v: a reported failure must mean it never ran", err, ran.Load())
	}
	time.Sleep(300 * time.Millisecond)
	if err != nil && ran.Load() {
		t.Fatal("a call reported as failed ran later")
	}
}

func TestTimedOutCloseCanBeRetried(t *testing.T) {
	useScreens(t, []Screen{plainScreen()}, nil)
	n := countReleases(t)
	p, err := New(Options{Virtual: true})
	if err != nil {
		t.Fatal(err)
	}
	good := ensure
	failEnsure(t)
	if err := p.Close(); !errors.Is(err, errBoom) {
		t.Fatalf("first Close: %v, want errBoom", err)
	}
	ensure = good
	if err := p.Close(); err != nil {
		t.Fatalf("retried Close: %v", err)
	}
	if n.Load() != 1 {
		t.Fatalf("released %d windows, want 1", n.Load())
	}
	if err := p.Close(); !errors.Is(err, ErrClosed) {
		t.Fatalf("third Close: %v, want ErrClosed", err)
	}
}
