//go:build darwin

package notch

import (
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-macos/objc"
)

// Window style and behaviour bits, from NSWindow.h / NSPanel.h.
const (
	styleBorderless    = 0
	styleNonactivating = 1 << 7 // NSWindowStyleMaskNonactivatingPanel

	backingBuffered = 2

	behaviorCanJoinAllSpaces    = 1 << 0
	behaviorStationary          = 1 << 4
	behaviorFullScreenAuxiliary = 1 << 8

	// kCALayerMinXMinYCorner | kCALayerMaxXMinYCorner: the BOTTOM corners (a
	// macOS layer has y growing upward).
	bottomCorners = 1 | 2
)

var (
	selFire    = objc.Sel("goNotchFire:")
	selHop     = objc.Sel("goNotchHop:")
	selScreens = objc.Sel("goNotchScreens:")
)

var (
	classOnce sync.Once
	classErr  error
	target    objc.ID

	// hopQ carries closures waiting for the main thread; see runOnMain.
	hopQ = make(chan func(), 64)

	handlersMu sync.Mutex
	handlers   = map[int]func(){}
	nextTag    int

	panelsMu sync.Mutex
	panels   = map[*Panel]struct{}{}
)

type edgeInsets struct{ Top, Left, Bottom, Right float64 }

// Seams over the objc calls that cannot fail on a healthy system, so a test can
// force each refusal path. Production values are the real calls.
var (
	loadFrameworks = func() error { return objc.Load(objc.AppKit, objc.Foundation) }
	registerTarget = func(methods []objc.MethodDef) (objc.Class, error) {
		return objc.RegisterClass("GoMacOSNotchTarget", objc.GetClass("NSObject"), methods)
	}
	newTarget = func(cls objc.Class) objc.ID {
		return objc.ID(cls).Send(objc.Sel("alloc")).Send(objc.Sel("init"))
	}
	allocWindow = func(r Rect) objc.ID {
		return objc.ClassID("NSPanel").Send(objc.Sel("alloc")).Send(
			objc.Sel("initWithContentRect:styleMask:backing:defer:"),
			toNS(r), styleBorderless|styleNonactivating, backingBuffered, false)
	}
	releaseWindow = func(w objc.ID) {
		w.Send(objc.Sel("orderOut:"), objc.ID(0))
		w.Send(objc.Sel("close"))
		w.Send(objc.Sel("release"))
	}
	ensure    = ensureClass
	readAll   = readScreens
	appExists = func() bool { return objc.App() != 0 }
)

func ensureClass() error {
	classOnce.Do(func() { classErr = buildClass() })
	return classErr
}

func buildClass() error {
	{
		if err := loadFrameworks(); err != nil {
			return fmt.Errorf("notch: loading AppKit: %w", err)
		}
		cls, err := registerTarget([]objc.MethodDef{
			{Cmd: selFire, Fn: func(_ objc.ID, _ objc.SEL, sender objc.ID) {
				fire(int(sender.Send(objc.Sel("tag"))))
			}},
			{Cmd: selHop, Fn: func(_ objc.ID, _ objc.SEL, _ objc.ID) {
				select {
				case fn := <-hopQ:
					fn()
				default:
				}
			}},
			{Cmd: selScreens, Fn: func(_ objc.ID, _ objc.SEL, _ objc.ID) {
				panelsMu.Lock()
				ps := make([]*Panel, 0, len(panels))
				for p := range panels {
					ps = append(ps, p)
				}
				panelsMu.Unlock()
				for _, p := range ps {
					objc.AutoreleasePool(func() { _ = p.relayout() })
				}
			}},
		})
		if err != nil {
			return fmt.Errorf("notch: registering the support class: %w", err)
		}
		if cls == 0 {
			return ErrNoClass
		}
		t := newTarget(cls)
		if t == 0 {
			return ErrNoClass
		}
		target = t
		target.Send(objc.Sel("retain")) // never released: AppKit may still message it
		nc := objc.ClassID("NSNotificationCenter").Send(objc.Sel("defaultCenter"))
		nc.Send(objc.Sel("addObserver:selector:name:object:"), target, selScreens,
			objc.NSString("NSApplicationDidChangeScreenParametersNotification"), objc.ID(0))
		return nil
	}
}

func addHandler(fn func()) int {
	handlersMu.Lock()
	defer handlersMu.Unlock()
	nextTag++
	handlers[nextTag] = fn
	return nextTag
}

func dropHandlers(tags []int) {
	handlersMu.Lock()
	for _, t := range tags {
		delete(handlers, t)
	}
	handlersMu.Unlock()
}

// fire runs a row's handler on a fresh goroutine, so the handler may call back
// into the panel without deadlocking the main thread.
func fire(tag int) {
	handlersMu.Lock()
	fn := handlers[tag]
	handlersMu.Unlock()
	if fn != nil {
		go fn()
	}
}

func onMainThread() bool {
	return objc.Send[bool](objc.ClassID("NSThread"), objc.Sel("isMainThread"))
}

// runOnMain runs fn on the process main thread and waits for it: inline when
// already there, otherwise queued and waited for under [MainHopTimeout], because
// waitUntilDone:YES against a main thread that runs no loop blocks for ever
// with nothing of this package on the stack.
func runOnMain(fn func()) error {
	if err := ensure(); err != nil {
		return err
	}
	if onMainThread() {
		fn()
		return nil
	}
	// One state decides who owns fn: the main thread claims it to run, the
	// caller claims it to give up. Whoever loses does nothing, so fn never runs
	// after runOnMain has reported that it did not.
	const (
		pending = iota
		running
		abandoned
	)
	var state atomic.Int32
	done := make(chan struct{})
	queued := func() {
		if !state.CompareAndSwap(pending, running) {
			return
		}
		fn()
		close(done)
	}
	select {
	case hopQ <- queued:
	case <-time.After(MainHopTimeout):
		return ErrNoMainLoop
	}
	target.Send(objc.Sel("performSelectorOnMainThread:withObject:waitUntilDone:"),
		selHop, objc.ID(0), false)
	select {
	case <-done:
		return nil
	case <-time.After(MainHopTimeout):
		if state.CompareAndSwap(pending, abandoned) {
			return ErrNoMainLoop
		}
		// fn is already running on the main thread: wait for it to finish,
		// since its effects are about to exist.
		<-done
		return nil
	}
}

func toRect(r objc.NSRect) Rect {
	return Rect{r.Origin.X, r.Origin.Y, r.Size.Width, r.Size.Height}
}

func toNS(r Rect) objc.NSRect {
	return objc.NSRect{Origin: objc.NSPoint{X: r.X, Y: r.Y}, Size: objc.NSSize{Width: r.Width, Height: r.Height}}
}

// readScreens reads every NSScreen. Main thread only.
func readScreens() ([]Screen, error) {
	if !appExists() {
		return nil, ErrNoApplication
	}
	arr := objc.ClassID("NSScreen").Send(objc.Sel("screens"))
	n := int(arr.Send(objc.Sel("count")))
	out := make([]Screen, 0, n)
	for i := 0; i < n; i++ {
		sc := arr.Send(objc.Sel("objectAtIndex:"), i)
		s := Screen{Index: i, Main: i == 0}
		s.Name = objc.GoString(sc.Send(objc.Sel("localizedName")))
		s.Scale = objc.Send[float64](sc, objc.Sel("backingScaleFactor"))
		s.Frame = toRect(objc.Send[objc.NSRect](sc, objc.Sel("frame")))
		s.Visible = toRect(objc.Send[objc.NSRect](sc, objc.Sel("visibleFrame")))
		// safeAreaInsets and the auxiliary areas are macOS 12+; a screen that
		// does not answer is a screen without a notch.
		if objc.Send[bool](sc, objc.Sel("respondsToSelector:"), objc.Sel("safeAreaInsets")) {
			s.SafeTop = objc.Send[edgeInsets](sc, objc.Sel("safeAreaInsets")).Top
			s.LeftArea = toRect(objc.Send[objc.NSRect](sc, objc.Sel("auxiliaryTopLeftArea")))
			s.RightArea = toRect(objc.Send[objc.NSRect](sc, objc.Sel("auxiliaryTopRightArea")))
		}
		out = append(out, Measure(s))
	}
	return out, nil
}

// Screens reports every display and where its notch is.
func Screens() ([]Screen, error) {
	var (
		out  []Screen
		rerr error
	)
	if err := runOnMain(func() {
		objc.AutoreleasePool(func() { out, rerr = readAll() })
	}); err != nil {
		return nil, err
	}
	return out, rerr
}

// Panel is a live notch panel. Its methods are safe from any goroutine.
type Panel struct {
	mu      sync.Mutex // guards closed, closing, geo
	closed  bool
	closing bool // a Close is waiting for the main thread
	geo     geometry

	opts Options
	hov  hover
	stop chan struct{}

	// main-thread only
	win, root, bodyView objc.ID
	tags                []int
	expanded            bool
	hidden              bool

	folded bool // guarded by mu
}

// geometry is the part of the panel's layout the pointer poller reads.
type geometry struct {
	notch, collapsed, expanded Rect
	expandedNow                bool
}

func contentSize(c Content) Size {
	if c == nil {
		return Size{}
	}
	return c.Size()
}

// New puts a panel at the notch of the chosen screen. It must run after the
// shared NSApplication exists; see the package documentation for the main loop.
func New(o Options) (*Panel, error) {
	if err := o.Validate(); err != nil {
		return nil, err
	}
	p := &Panel{opts: o, stop: make(chan struct{})}
	var mainErr error
	if err := runOnMain(func() {
		objc.AutoreleasePool(func() { mainErr = p.create() })
	}); err != nil {
		return nil, err
	}
	if mainErr != nil {
		return nil, mainErr
	}
	panelsMu.Lock()
	panels[p] = struct{}{}
	panelsMu.Unlock()
	if o.Trigger != 0 {
		go p.poll()
	}
	return p, nil
}

// pick resolves the screen the panel lives on. Main thread only.
func (p *Panel) pick() (Screen, error) {
	scs, err := readAll()
	if err != nil {
		return Screen{}, err
	}
	if p.opts.Screen >= len(scs) {
		return Screen{}, fmt.Errorf("%w: index %d of %d", ErrNoScreen, p.opts.Screen, len(scs))
	}
	s := scs[p.opts.Screen]
	if !s.HasNotch {
		if !p.opts.Virtual {
			return s, ErrNoNotch
		}
		s = VirtualNotch(s, p.opts.VirtualSize)
	}
	return s, nil
}

func (p *Panel) level() int {
	if p.opts.Level != 0 {
		return p.opts.Level
	}
	return DefaultLevel
}

// teardown removes the window and its handlers. Main thread only; safe to run
// twice.
func (p *Panel) teardown() {
	dropHandlers(p.tags)
	p.tags = nil
	if p.win != 0 {
		releaseWindow(p.win)
		p.win = 0
	}
}

// create builds the window. A failure after the window exists tears it down
// again: the caller never receives the panel, so nobody else could.
func (p *Panel) create() (err error) {
	defer func() {
		if err != nil {
			p.teardown()
		}
	}()
	s, err := p.pick()
	if err != nil {
		return err
	}
	g := p.frames(s)
	p.win = allocWindow(g.collapsed)
	if p.win == 0 {
		return ErrNoWindow
	}
	w := p.win
	w.Send(objc.Sel("setReleasedWhenClosed:"), false)
	w.Send(objc.Sel("setOpaque:"), false)
	w.Send(objc.Sel("setBackgroundColor:"), objc.ClassID("NSColor").Send(objc.Sel("clearColor")))
	w.Send(objc.Sel("setHasShadow:"), false)
	w.Send(objc.Sel("setHidesOnDeactivate:"), false)
	w.Send(objc.Sel("setBecomesKeyOnlyIfNeeded:"), true)
	w.Send(objc.Sel("setLevel:"), p.level())
	w.Send(objc.Sel("setCollectionBehavior:"),
		behaviorCanJoinAllSpaces|behaviorStationary|behaviorFullScreenAuxiliary)
	w.Send(objc.Sel("setIgnoresMouseEvents:"), true)
	w.Send(objc.Sel("setAppearance:"), objc.ClassID("NSAppearance").Send(
		objc.Sel("appearanceNamed:"), objc.NSString("NSAppearanceNameDarkAqua")))

	p.root = objc.ClassID("NSView").Send(objc.Sel("alloc")).Send(
		objc.Sel("initWithFrame:"), toNS(Rect{0, 0, g.collapsed.Width, g.collapsed.Height}))
	p.root.Send(objc.Sel("setWantsLayer:"), true)
	w.Send(objc.Sel("setContentView:"), p.root)
	p.root.Send(objc.Sel("release")) // the window holds it
	if err := p.layout(s, g); err != nil {
		return err
	}
	w.Send(objc.Sel("orderFrontRegardless"))
	return nil
}

func (p *Panel) frames(s Screen) geometry {
	l, r := contentSize(p.opts.Left), contentSize(p.opts.Right)
	lw, rw := EarWidths(p.earsFolded(), l.Width, r.Width)
	c, e := Frames(s.Frame, s.Notch, lw, rw, contentSize(p.opts.Body))
	return geometry{notch: s.Notch, collapsed: c, expanded: e, expandedNow: p.expanded}
}

// layout (re)builds every subview and sets the window frame. Main thread only.
func (p *Panel) layout(s Screen, g geometry) error {
	frame := g.collapsed
	if p.expanded {
		frame = g.expanded
	}
	p.win.Send(objc.Sel("setFrame:display:"), toNS(frame), true)
	p.root.Send(objc.Sel("setFrameSize:"), objc.NSSize{Width: frame.Width, Height: frame.Height})

	// Drop the previous subviews and their handlers.
	subs := p.root.Send(objc.Sel("subviews"))
	subs.Send(objc.Sel("makeObjectsPerformSelector:"), objc.Sel("removeFromSuperview"))
	dropHandlers(p.tags)
	p.tags = nil

	layer := p.root.Send(objc.Sel("layer"))
	layer.Send(objc.Sel("setBackgroundColor:"),
		objc.ClassID("NSColor").Send(objc.Sel("blackColor")).Send(objc.Sel("CGColor")))
	layer.Send(objc.Sel("setCornerRadius:"), 10.0)
	layer.Send(objc.Sel("setMaskedCorners:"), bottomCorners)

	nh := g.notch.Height
	var first error
	keep := func(err error) {
		if first == nil {
			first = err
		}
	}
	// Ears sit in the top band, either side of the notch.
	folded := p.earsFolded()
	if c := p.opts.Left; c != nil && !folded {
		sz := c.Size()
		keep(p.place(c, Rect{g.collapsed.X - frame.X, frame.Height - nh + (nh-sz.Height)/2, sz.Width, sz.Height}, false))
	}
	if c := p.opts.Right; c != nil && !folded {
		sz := c.Size()
		keep(p.place(c, Rect{g.notch.MaxX() - frame.X, frame.Height - nh + (nh-sz.Height)/2, sz.Width, sz.Height}, false))
	}
	p.bodyView = 0
	if c := p.opts.Body; c != nil {
		sz := c.Size()
		keep(p.place(c, Rect{(frame.Width - sz.Width) / 2, 0, sz.Width, sz.Height}, true))
	}
	p.syncState()
	p.mu.Lock()
	p.geo = g
	p.geo.expandedNow = p.expanded
	p.mu.Unlock()
	return first
}

// place builds c into a fresh container view at r (root coordinates).
func (p *Panel) place(c Content, r Rect, body bool) error {
	v := objc.ClassID("NSView").Send(objc.Sel("alloc")).Send(objc.Sel("initWithFrame:"), toNS(r))
	p.root.Send(objc.Sel("addSubview:"), v)
	v.Send(objc.Sel("release"))
	if body {
		p.bodyView = v
	}
	b := &builder{p: p, view: v, h: r.Height}
	c.Build(b)
	return b.err
}

// syncState applies what depends on whether the panel is expanded: the body's
// visibility and whether the window takes the mouse.
func (p *Panel) syncState() {
	if p.bodyView != 0 {
		p.bodyView.Send(objc.Sel("setHidden:"), !p.expanded)
	}
	p.win.Send(objc.Sel("setIgnoresMouseEvents:"), !p.expanded)
}

// relayout recomputes everything after a screen change. Main thread only.
func (p *Panel) relayout() error {
	p.mu.Lock()
	closed := p.closed
	p.mu.Unlock()
	if closed || p.win == 0 {
		return nil
	}
	s, err := p.pick()
	if err != nil {
		// The screen went away: hide until it returns.
		p.win.Send(objc.Sel("orderOut:"), objc.ID(0))
		p.hidden = true
		return err
	}
	p.hidden = false
	if err := p.layout(s, p.frames(s)); err != nil {
		return err
	}
	p.win.Send(objc.Sel("orderFrontRegardless"))
	return nil
}

// Expand drops the body out of the notch.
func (p *Panel) Expand() error { return p.setExpanded(true) }

// Collapse folds the body back into the notch.
func (p *Panel) Collapse() error { return p.setExpanded(false) }

func (p *Panel) setExpanded(on bool) error {
	if err := p.alive(); err != nil {
		return err
	}
	return runOnMain(func() {
		objc.AutoreleasePool(func() {
			if p.win == 0 || p.expanded == on {
				return
			}
			p.expanded = on
			p.mu.Lock()
			g := p.geo
			g.expandedNow = on
			p.geo = g
			p.mu.Unlock()
			f := g.collapsed
			if on {
				f = g.expanded
			}
			p.syncState()
			p.win.Send(objc.Sel("setFrame:display:animate:"), toNS(f), true, true)
			p.root.Send(objc.Sel("setFrameSize:"), objc.NSSize{Width: f.Width, Height: f.Height})
			// Re-place the subviews for the new frame.
			if s, err := p.pick(); err == nil {
				_ = p.layout(s, p.frames(s))
			}
		})
	})
}

// earsFolded reports the fold state; safe from any goroutine.
func (p *Panel) earsFolded() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.folded
}

// EarsFolded reports whether the ears are folded away.
func (p *Panel) EarsFolded() bool { return p.earsFolded() }

// SetEarsFolded folds (true) or unfolds (false) both ears. Folded, the
// collapsed strip is exactly the notch, so the menu-bar items the ears covered
// are visible; an expanded body still drops down. The resize is animated.
func (p *Panel) SetEarsFolded(folded bool) error {
	if err := p.alive(); err != nil {
		return err
	}
	var lerr error
	err := runOnMain(func() {
		objc.AutoreleasePool(func() {
			if p.win == 0 || p.earsFolded() == folded {
				return
			}
			// The state is recorded first: with the screen gone it is
			// applied when the screen returns, and the error is reported.
			p.mu.Lock()
			p.folded = folded
			p.mu.Unlock()
			s, err := p.pick()
			if err != nil {
				lerr = err
				return
			}
			g := p.frames(s)
			f := g.collapsed
			if p.expanded {
				f = g.expanded
			}
			p.win.Send(objc.Sel("setFrame:display:animate:"), toNS(f), true, true)
			lerr = p.layout(s, g)
		})
	})
	if err != nil {
		return err
	}
	return lerr
}

// SetBody replaces the content shown when expanded.
func (p *Panel) SetBody(c Content) error { return p.set(func(o *Options) { o.Body = c }, c) }

// SetEars replaces both ears; either may be nil.
func (p *Panel) SetEars(left, right Content) error {
	return p.set(func(o *Options) { o.Left, o.Right = left, right }, left, right)
}

func (p *Panel) set(apply func(*Options), cs ...Content) error {
	for _, c := range cs {
		if err := validateContent(c); err != nil {
			return err
		}
	}
	if err := p.alive(); err != nil {
		return err
	}
	var lerr error
	err := runOnMain(func() {
		objc.AutoreleasePool(func() {
			apply(&p.opts)
			lerr = p.relayout()
		})
	})
	if err != nil {
		return err
	}
	return lerr
}

// Info reads the panel back from AppKit.
func (p *Panel) Info() (Info, error) {
	if err := p.alive(); err != nil {
		return Info{}, err
	}
	var in Info
	var serr error
	err := runOnMain(func() {
		objc.AutoreleasePool(func() {
			in.Frame = toRect(objc.Send[objc.NSRect](p.win, objc.Sel("frame")))
			in.Level = int(p.win.Send(objc.Sel("level")))
			in.Visible = objc.Send[bool](p.win, objc.Sel("isVisible"))
			in.Expanded = p.expanded
			in.Screen, serr = p.pick()
		})
	})
	if err != nil {
		return Info{}, err
	}
	return in, serr
}

func (p *Panel) alive() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return ErrClosed
	}
	return nil
}

// Close removes the panel. A second Close reports [ErrClosed].
func (p *Panel) Close() error {
	p.mu.Lock()
	if p.closed || p.closing {
		p.mu.Unlock()
		return ErrClosed
	}
	p.closing = true
	p.mu.Unlock()
	err := runOnMain(func() { objc.AutoreleasePool(p.teardown) })
	p.mu.Lock()
	p.closing = false
	p.closed = err == nil
	p.mu.Unlock()
	if err != nil {
		// The window is still there and the panel still works: Close may be
		// called again once the main loop runs.
		return err
	}
	close(p.stop)
	panelsMu.Lock()
	delete(panels, p)
	panelsMu.Unlock()
	return nil
}

// poll samples the pointer and feeds the portable [hover] policy.
func (p *Panel) poll() {
	const every = 30 * time.Millisecond
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-p.stop:
			return
		case <-t.C:
		}
		pt := objc.Send[objc.NSPoint](objc.ClassID("NSEvent"), objc.Sel("mouseLocation"))
		pressed := objc.Send[uint](objc.ClassID("NSEvent"), objc.Sel("pressedMouseButtons"))&1 != 0
		p.mu.Lock()
		g := p.geo
		p.mu.Unlock()
		if g.expanded.Empty() {
			continue
		}
		act := p.hov.step(g.expandedNow, p.opts.Trigger,
			g.notch.Outset(1).Contains(pt.X, pt.Y),
			g.expanded.Outset(6).Contains(pt.X, pt.Y), pressed, every)
		switch act {
		case actExpand:
			_ = p.Expand()
		case actCollapse:
			_ = p.Collapse()
		}
	}
}

// builder draws Content primitives as AppKit views into one container view.
type builder struct {
	p    *Panel
	view objc.ID
	h    float64 // container height, for the top-left to bottom-left flip
	err  error
}

func (b *builder) rect(r Rect) objc.NSRect {
	return toNS(Rect{r.X, b.h - (r.Y + r.Height), r.Width, r.Height})
}

func (b *builder) add(v objc.ID) {
	b.view.Send(objc.Sel("addSubview:"), v)
	v.Send(objc.Sel("release"))
}

func (b *builder) Text(r Rect, s string, st TextStyle) {
	tf := objc.ClassID("NSTextField").Send(objc.Sel("labelWithString:"), objc.NSString(s))
	tf.Send(objc.Sel("retain"))
	tf.Send(objc.Sel("setFrame:"), b.rect(r))
	size := st.Size
	if size == 0 {
		size = 13
	}
	weight := 0.0
	if st.Bold {
		weight = 0.4 // NSFontWeightBold
	}
	tf.Send(objc.Sel("setFont:"), objc.ClassID("NSFont").Send(objc.Sel("systemFontOfSize:weight:"), size, weight))
	alpha := 1.0
	if st.Secondary {
		alpha = 0.65
	}
	tf.Send(objc.Sel("setTextColor:"), objc.ClassID("NSColor").Send(objc.Sel("colorWithWhite:alpha:"), 1.0, alpha))
	tf.Send(objc.Sel("setLineBreakMode:"), 4) // NSLineBreakByTruncatingTail
	b.add(tf)
}

func (b *builder) Symbol(r Rect, name, desc string) {
	img := objc.ClassID("NSImage").Send(objc.Sel("imageWithSystemSymbolName:accessibilityDescription:"),
		objc.NSString(name), objc.NSString(desc))
	if img == 0 {
		if b.err == nil {
			b.err = fmt.Errorf("%w: this system has no symbol called %q", ErrNoSymbol, name)
		}
		return
	}
	iv := objc.ClassID("NSImageView").Send(objc.Sel("alloc")).Send(objc.Sel("initWithFrame:"), b.rect(r))
	iv.Send(objc.Sel("setImage:"), img)
	iv.Send(objc.Sel("setContentTintColor:"), objc.ClassID("NSColor").Send(objc.Sel("whiteColor")))
	b.add(iv)
}

func (b *builder) Progress(r Rect, fraction float64) {
	if fraction < 0 {
		fraction = 0
	}
	if fraction > 1 {
		fraction = 1
	}
	pi := objc.ClassID("NSProgressIndicator").Send(objc.Sel("alloc")).Send(objc.Sel("initWithFrame:"), b.rect(r))
	pi.Send(objc.Sel("setStyle:"), 0) // bar
	pi.Send(objc.Sel("setIndeterminate:"), false)
	pi.Send(objc.Sel("setMinValue:"), 0.0)
	pi.Send(objc.Sel("setMaxValue:"), 1.0)
	pi.Send(objc.Sel("setDoubleValue:"), fraction)
	b.add(pi)
}

func (b *builder) Button(r Rect, title string, do func()) {
	btn := objc.ClassID("NSButton").Send(objc.Sel("alloc")).Send(objc.Sel("initWithFrame:"), b.rect(r))
	btn.Send(objc.Sel("setTitle:"), objc.NSString(title))
	btn.Send(objc.Sel("setBordered:"), false)
	btn.Send(objc.Sel("setAlignment:"), 0) // left
	tag := addHandler(do)
	b.p.tags = append(b.p.tags, tag)
	btn.Send(objc.Sel("setTag:"), tag)
	btn.Send(objc.Sel("setTarget:"), target)
	btn.Send(objc.Sel("setAction:"), selFire)
	b.add(btn)
}
