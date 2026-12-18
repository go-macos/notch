package notch

import (
	"errors"
	"math"
	"strings"
	"testing"
	"time"
)

// The measured geometry of the author's 14-inch MacBook Pro built-in display
// (see README): the auxiliary areas are in global screen coordinates.
func macbook() Screen {
	return Screen{
		Frame:     Rect{0, 0, 2056, 1329},
		SafeTop:   38,
		LeftArea:  Rect{0, 1291, 918, 38},
		RightArea: Rect{1138, 1291, 918, 38},
	}
}

func TestRect(t *testing.T) {
	r := Rect{10, 20, 30, 40}
	if r.MaxX() != 40 || r.MaxY() != 60 {
		t.Fatalf("max = %v,%v", r.MaxX(), r.MaxY())
	}
	for _, c := range []struct {
		x, y float64
		in   bool
	}{{10, 20, true}, {40, 60, true}, {25, 40, true}, {9.9, 40, false}, {25, 60.1, false}, {40.1, 40, false}, {25, 19, false}} {
		if got := r.Contains(c.x, c.y); got != c.in {
			t.Errorf("Contains(%v,%v) = %v, want %v", c.x, c.y, got, c.in)
		}
	}
	if o := r.Outset(2); o != (Rect{8, 18, 34, 44}) {
		t.Errorf("Outset = %+v", o)
	}
	for _, e := range []Rect{{}, {0, 0, 0, 5}, {0, 0, 5, 0}, {0, 0, -1, 5}} {
		if !e.Empty() {
			t.Errorf("%+v should be empty", e)
		}
	}
	if r.Empty() {
		t.Error("non-empty rect reported empty")
	}
}

func TestMeasure(t *testing.T) {
	s := Measure(macbook())
	if !s.HasNotch || s.Virtual {
		t.Fatalf("HasNotch=%v Virtual=%v", s.HasNotch, s.Virtual)
	}
	if want := (Rect{918, 1291, 220, 38}); s.Notch != want {
		t.Fatalf("Notch = %+v, want %+v", s.Notch, want)
	}
	// Negative controls: each missing ingredient means no notch.
	for name, mut := range map[string]func(*Screen){
		"no safe area":  func(s *Screen) { s.SafeTop = 0 },
		"no left area":  func(s *Screen) { s.LeftArea = Rect{} },
		"no right area": func(s *Screen) { s.RightArea = Rect{} },
		"overlap":       func(s *Screen) { s.RightArea.X = 900 },
		"touching":      func(s *Screen) { s.RightArea.X = s.LeftArea.MaxX() },
	} {
		in := macbook()
		mut(&in)
		in.HasNotch, in.Notch = true, Rect{1, 1, 1, 1} // stale values must be cleared
		got := Measure(in)
		if got.HasNotch || got.Notch != (Rect{}) {
			t.Errorf("%s: HasNotch=%v Notch=%+v", name, got.HasNotch, got.Notch)
		}
	}
}

func TestVirtualNotch(t *testing.T) {
	ext := Screen{Frame: Rect{100, 50, 1000, 800}}
	v := VirtualNotch(ext, Size{})
	if !v.Virtual || v.HasNotch {
		t.Fatalf("Virtual=%v HasNotch=%v", v.Virtual, v.HasNotch)
	}
	if want := (Rect{100 + 400, 850 - 32, 200, 32}); v.Notch != want {
		t.Fatalf("Notch = %+v, want %+v", v.Notch, want)
	}
	if v := VirtualNotch(ext, Size{60, 10}); v.Notch.Width != 60 || v.Notch.Height != 10 {
		t.Fatalf("explicit size ignored: %+v", v.Notch)
	}
	if v := VirtualNotch(ext, Size{-1, 10}); v.Notch.Width != 200 {
		t.Fatalf("negative width not defaulted: %+v", v.Notch)
	}
	real := Measure(macbook())
	if got := VirtualNotch(real, Size{10, 10}); got != real {
		t.Fatal("a real notch must not be replaced")
	}
}

func TestEarWidthsFolded(t *testing.T) {
	s := Screen{Frame: Rect{0, 0, 2056, 1329}, Notch: Rect{918, 1297, 220, 32}}
	if l, r := EarWidths(false, 80, 60); l != 80 || r != 60 {
		t.Errorf("unfolded = %v, %v", l, r)
	}
	l, r := EarWidths(true, 80, 60)
	col, exp := Frames(s.Frame, s.Notch, l, r, Size{300, 100})
	if col != s.Notch {
		t.Errorf("folded collapsed = %+v, want exactly the notch %+v", col, s.Notch)
	}
	if exp.Height != 132 || exp.Width != 300 {
		t.Errorf("folded expanded = %+v", exp)
	}
}

func TestFrames(t *testing.T) {
	s := Measure(macbook())
	col, exp := Frames(s.Frame, s.Notch, 80, 60, Size{300, 100})
	if want := (Rect{838, 1291, 360, 38}); col != want {
		t.Errorf("collapsed = %+v, want %+v", col, want)
	}
	if want := (Rect{1028 - 180, 1329 - 138, 360, 138}); exp != want {
		t.Errorf("expanded = %+v, want %+v", exp, want)
	}
	// Content narrower than the collapsed strip: the strip wins.
	if _, e := Frames(s.Frame, s.Notch, 0, 0, Size{50, 10}); e.Width != 220 {
		t.Errorf("narrow content width = %v", e.Width)
	}
	// Negative ears are clamped to zero.
	if c, _ := Frames(s.Frame, s.Notch, -5, -5, Size{}); c.Width != 220 || c.X != 918 {
		t.Errorf("negative ears: %+v", c)
	}
	// Wider than the screen: clamped to the screen.
	if _, e := Frames(s.Frame, s.Notch, 0, 0, Size{5000, 10}); e.Width != 2056 || e.X != 0 {
		t.Errorf("huge content: %+v", e)
	}
	// A notch near the left edge pushes the panel right, near the right edge left.
	scr := Rect{0, 0, 1000, 800}
	if _, e := Frames(scr, Rect{10, 770, 50, 30}, 0, 0, Size{200, 50}); e.X != 0 {
		t.Errorf("left clamp: %+v", e)
	}
	if _, e := Frames(scr, Rect{940, 770, 50, 30}, 0, 0, Size{200, 50}); e.MaxX() != 1000 {
		t.Errorf("right clamp: %+v", e)
	}
}

func TestOptionsValidate(t *testing.T) {
	ok := Options{Body: Text{Title: "x"}, Left: Icon{"bolt", "charging"}, Right: nil}
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	bad := map[string]Options{
		"screen":      {Screen: -1},
		"virtual w":   {VirtualSize: Size{-1, 0}},
		"virtual h":   {VirtualSize: Size{0, -1}},
		"body":        {Body: Text{}},
		"left":        {Left: Progress{Fraction: 2}},
		"right":       {Right: Menu{}},
		"unvalidated": {},
	}
	delete(bad, "unvalidated")
	for name, o := range bad {
		if err := o.Validate(); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	// A Content without Validate (a third-party view) is accepted as is.
	if err := (Options{Body: plain{}}).Validate(); err != nil {
		t.Fatal(err)
	}
}

type plain struct{}

func (plain) Size() Size      { return Size{10, 10} }
func (plain) Build(b Builder) {}

func TestCheckText(t *testing.T) {
	if err := checkText("f", "", true); !errors.Is(err, ErrInvalid) {
		t.Error("empty required accepted")
	}
	if err := checkText("f", "", false); err != nil {
		t.Error(err)
	}
	if err := checkText("f", "a\xffb", false); !errors.Is(err, ErrInvalid) {
		t.Error("invalid UTF-8 accepted")
	}
	if err := checkText("f", strings.Repeat("é", MaxTextRunes), false); err != nil {
		t.Errorf("limit itself refused: %v", err)
	}
	if err := checkText("f", strings.Repeat("é", MaxTextRunes+1), false); !errors.Is(err, ErrInvalid) {
		t.Error("over limit accepted")
	}
}

func TestHover(t *testing.T) {
	const dt = 30 * time.Millisecond
	var h hover
	if a := h.step(false, 0, true, true, true, dt); a != actNone {
		t.Error("manual panel must never act")
	}
	h = hover{}
	if a := h.step(false, TriggerHover, true, false, false, dt); a != actExpand {
		t.Error("hover over the notch must expand")
	}
	if a := h.step(false, TriggerHover, false, false, true, dt); a != actNone {
		t.Error("hover trigger ignores clicks away from the notch")
	}
	h = hover{}
	if a := h.step(false, TriggerClick, true, false, false, dt); a != actNone {
		t.Error("click trigger must not expand on hover")
	}
	if a := h.step(false, TriggerClick, true, false, true, dt); a != actExpand {
		t.Error("click rising edge must expand")
	}
	h = hover{}
	h.step(false, TriggerClick, false, false, true, dt) // press began outside
	if a := h.step(false, TriggerClick, true, false, true, dt); a != actNone {
		t.Error("a held button dragged onto the notch is not a click")
	}
	if a := h.step(false, TriggerClick, false, false, false, dt); a != actNone {
		t.Error("idle")
	}
	// Expanded: stays while inside, folds after collapseDelay outside.
	h = hover{}
	if a := h.step(true, TriggerHover, false, true, false, dt); a != actNone {
		t.Error("inside expanded must stay")
	}
	var got action
	var n int
	for ; n < 100 && got == actNone; n++ {
		got = h.step(true, TriggerHover, false, false, false, dt)
	}
	if got != actCollapse || time.Duration(n)*dt < collapseDelay || time.Duration(n-1)*dt >= collapseDelay {
		t.Errorf("collapsed after %d samples (%v), action %v", n, time.Duration(n)*dt, got)
	}
	// Re-entering resets the countdown.
	h = hover{}
	h.step(true, TriggerHover, false, false, false, 200*time.Millisecond)
	h.step(true, TriggerHover, false, true, false, dt)
	if a := h.step(true, TriggerHover, false, false, false, 200*time.Millisecond); a != actNone {
		t.Error("countdown was not reset by re-entering")
	}
}

type recorder struct{ calls []string }

func (r *recorder) Text(_ Rect, s string, st TextStyle) {
	r.calls = append(r.calls, "text:"+s)
}
func (r *recorder) Symbol(_ Rect, n, d string) { r.calls = append(r.calls, "symbol:"+n+"/"+d) }
func (r *recorder) Progress(_ Rect, f float64) { r.calls = append(r.calls, "progress") }
func (r *recorder) Button(_ Rect, s string, do func()) {
	r.calls = append(r.calls, "button:"+s)
	if do != nil {
		do()
	}
}

func TestContentBuild(t *testing.T) {
	fired := 0
	for _, c := range []struct {
		c    Content
		want string
	}{
		{Text{Title: "a"}, "text:a"},
		{Text{Title: "a", Subtitle: "b"}, "text:a text:b"},
		{Icon{"bolt", "charging"}, "symbol:bolt/charging"},
		{Progress{Label: "l", Fraction: .5}, "text:l progress"},
		{Menu{Items: []MenuItem{{"x", func() { fired++ }}, {"y", nil}}}, "button:x button:y"},
	} {
		var r recorder
		c.c.Build(&r)
		if got := strings.Join(r.calls, " "); got != c.want {
			t.Errorf("%T: %q, want %q", c.c, got, c.want)
		}
		sz := c.c.Size()
		if sz.Width <= 0 || sz.Height <= 0 {
			t.Errorf("%T: size %+v", c.c, sz)
		}
	}
	if fired != 1 {
		t.Errorf("menu handler fired %d times", fired)
	}
}

func TestContentSizes(t *testing.T) {
	if w := (Text{Title: "a"}).Size().Width; w != 120 {
		t.Errorf("min width %v", w)
	}
	if w := (Text{Title: strings.Repeat("x", 200)}).Size().Width; w != 520 {
		t.Errorf("max width %v", w)
	}
	long := strings.Repeat("y", 40)
	if (Text{Title: "a", Subtitle: long}).Size().Width <= (Text{Title: "a"}).Size().Width {
		t.Error("subtitle must widen the content")
	}
	if got := (Menu{Items: make([]MenuItem, 3)}).Size().Height; got != 8+3*menuRowHeight {
		t.Errorf("menu height %v", got)
	}
	if got := (Menu{Items: []MenuItem{{Title: strings.Repeat("z", 60)}}}).Size().Width; got <= 180 {
		t.Errorf("menu width %v", got)
	}
}

func TestContentValidate(t *testing.T) {
	long := strings.Repeat("a", MaxTextRunes+1)
	rows := make([]MenuItem, MaxMenuRows+1)
	for i := range rows {
		rows[i].Title = "r"
	}
	bad := []interface{ Validate() error }{
		Text{}, Text{Title: "a", Subtitle: long},
		Icon{}, Icon{Name: "a"},
		Progress{Fraction: -.1}, Progress{Fraction: 1.1}, Progress{Fraction: math.NaN()}, Progress{Label: long},
		Menu{}, Menu{Items: rows}, Menu{Items: []MenuItem{{Title: ""}}},
	}
	for i, v := range bad {
		if err := v.Validate(); !errors.Is(err, ErrInvalid) {
			t.Errorf("case %d (%T): %v", i, v, err)
		}
	}
	good := []interface{ Validate() error }{
		Text{Title: "a"}, Icon{"a", "b"}, Progress{Fraction: 0}, Progress{Fraction: 1}, Menu{Items: rows[:MaxMenuRows]},
	}
	for i, v := range good {
		if err := v.Validate(); err != nil {
			t.Errorf("good %d (%T): %v", i, v, err)
		}
	}
}

func TestParseContent(t *testing.T) {
	good := map[string]Content{
		"text:Hi":               Text{Title: "Hi"},
		"text:Hi|Sub":           Text{Title: "Hi", Subtitle: "Sub"},
		"icon:bolt.fill|charge": Icon{"bolt.fill", "charge"},
		"progress:0.4":          Progress{Fraction: .4},
		"progress:1|Done":       Progress{Label: "Done", Fraction: 1},
	}
	for spec, want := range good {
		got, err := ParseContent(spec)
		if err != nil || got != want {
			t.Errorf("%q: %v, %v", spec, got, err)
		}
	}
	m, err := ParseContent("menu:A|B|C")
	if err != nil || len(m.(Menu).Items) != 3 {
		t.Errorf("menu: %v %v", m, err)
	}
	for _, spec := range []string{
		"", "nocolon", "text:", "text:a|b|c", "icon:a", "icon:a|b|c", "icon:|", "progress:x", "progress:2",
		"progress:0.1|a|b", "menu:", "menu:a||b", "bogus:1", strings.Repeat("a", MaxSpecBytes+1),
		"text:a\xff", strings.Repeat("k", 40) + ":x", "nocolon" + strings.Repeat("n", 40),
	} {
		if c, err := ParseContent(spec); !errors.Is(err, ErrInvalid) || c != nil {
			t.Errorf("%.40q: %v, %v", spec, c, err)
		}
	}
	if got := truncate("short"); got != "short" {
		t.Error(got)
	}
	if got := truncate(strings.Repeat("é", 30)); !strings.HasSuffix(got, "...") {
		t.Error(got)
	}
}

func FuzzParseContent(f *testing.F) {
	for _, s := range []string{"text:a|b", "icon:x|y", "progress:0.5|l", "menu:a|b", "", ":", "text:\xff", "progress:NaN", "progress:1e999"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, spec string) {
		c, err := ParseContent(spec)
		if err != nil {
			if c != nil {
				t.Fatalf("content with error: %v", err)
			}
			return
		}
		// Whatever parsed must satisfy the contract the panel relies on.
		if err := validateContent(c); err != nil {
			t.Fatalf("parsed content fails Validate: %v", err)
		}
		sz := c.Size()
		if !(sz.Width > 0 && sz.Height > 0) || math.IsInf(sz.Width, 0) || math.IsInf(sz.Height, 0) {
			t.Fatalf("size %+v", sz)
		}
		c.Build(&recorder{})
	})
}
