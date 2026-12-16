package notch

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Content is the seam through which anything is drawn in the panel: the body
// that drops out of the notch and the ears beside it. A view the package does
// not know about — a now-playing card, say — implements Content and draws with
// the [Builder] primitives; the panel never needs to learn its type.
//
// Size is the area the content wants, in points. Build is called with a
// [Builder] whose coordinate space is exactly that area, origin top-left, y
// growing downward, and may be called again after every change of screen.
type Content interface {
	Size() Size
	Build(b Builder)
}

// Builder is what a [Content] draws with. Rectangles are in the content's own
// top-left coordinate space. It is implemented by the AppKit backend and by
// test doubles.
type Builder interface {
	// Text draws a one-line label.
	Text(r Rect, s string, st TextStyle)
	// Symbol draws an SF Symbol by name, with a description for screen readers.
	Symbol(r Rect, name, description string)
	// Progress draws a determinate bar; fraction is clamped to [0, 1].
	Progress(r Rect, fraction float64)
	// Button draws a borderless button that calls do on its own goroutine.
	Button(r Rect, title string, do func())
}

// TextStyle is how a label looks.
type TextStyle struct {
	Size      float64 // points; 0 means 13
	Bold      bool
	Secondary bool // dimmer
}

// Text is a title with an optional subtitle.
type Text struct{ Title, Subtitle string }

// Validate implements the optional check [Options.Validate] runs.
func (t Text) Validate() error {
	if err := checkText("title", t.Title, true); err != nil {
		return err
	}
	return checkText("subtitle", t.Subtitle, false)
}

func textWidth(s string) float64 {
	w := float64(utf8.RuneCountInString(s))*7 + 24
	return math.Min(math.Max(w, 120), 520)
}

// Size implements [Content].
func (t Text) Size() Size {
	w := textWidth(t.Title)
	h := 30.0
	if t.Subtitle != "" {
		w = math.Max(w, textWidth(t.Subtitle))
		h = 48
	}
	return Size{w, h}
}

// Build implements [Content].
func (t Text) Build(b Builder) {
	sz := t.Size()
	if t.Subtitle == "" {
		b.Text(Rect{12, 6, sz.Width - 24, 18}, t.Title, TextStyle{Size: 13, Bold: true})
		return
	}
	b.Text(Rect{12, 6, sz.Width - 24, 18}, t.Title, TextStyle{Size: 13, Bold: true})
	b.Text(Rect{12, 26, sz.Width - 24, 16}, t.Subtitle, TextStyle{Size: 11, Secondary: true})
}

// Icon is one SF Symbol.
type Icon struct{ Name, Description string }

// Validate implements the optional check [Options.Validate] runs.
func (i Icon) Validate() error {
	if err := checkText("symbol name", i.Name, true); err != nil {
		return err
	}
	return checkText("symbol description", i.Description, true)
}

// Size implements [Content].
func (Icon) Size() Size { return Size{28, 22} }

// Build implements [Content].
func (i Icon) Build(b Builder) { b.Symbol(Rect{5, 2, 18, 18}, i.Name, i.Description) }

// Progress is a label above a determinate bar.
type Progress struct {
	Label    string
	Fraction float64 // 0..1
}

// Validate implements the optional check [Options.Validate] runs.
func (p Progress) Validate() error {
	if math.IsNaN(p.Fraction) || p.Fraction < 0 || p.Fraction > 1 {
		return fmt.Errorf("%w: progress %v outside [0, 1]", ErrInvalid, p.Fraction)
	}
	return checkText("label", p.Label, false)
}

// Size implements [Content].
func (p Progress) Size() Size {
	return Size{math.Max(220, textWidth(p.Label)), 46}
}

// Build implements [Content].
func (p Progress) Build(b Builder) {
	sz := p.Size()
	b.Text(Rect{12, 6, sz.Width - 24, 16}, p.Label, TextStyle{Size: 12})
	b.Progress(Rect{12, 28, sz.Width - 24, 10}, p.Fraction)
}

// MenuItem is one row of a [Menu].
type MenuItem struct {
	Title string
	Do    func() // runs on its own goroutine; may be nil
}

// Menu is a column of clickable rows.
type Menu struct{ Items []MenuItem }

// Validate implements the optional check [Options.Validate] runs.
func (m Menu) Validate() error {
	if len(m.Items) == 0 {
		return fmt.Errorf("%w: a menu needs at least one row", ErrInvalid)
	}
	if len(m.Items) > MaxMenuRows {
		return fmt.Errorf("%w: a menu has at most %d rows", ErrInvalid, MaxMenuRows)
	}
	for _, it := range m.Items {
		if err := checkText("menu row", it.Title, true); err != nil {
			return err
		}
	}
	return nil
}

const menuRowHeight = 26

// Size implements [Content].
func (m Menu) Size() Size {
	w := 180.0
	for _, it := range m.Items {
		w = math.Max(w, textWidth(it.Title))
	}
	return Size{w, 8 + menuRowHeight*float64(len(m.Items))}
}

// Build implements [Content].
func (m Menu) Build(b Builder) {
	sz := m.Size()
	for i, it := range m.Items {
		b.Button(Rect{8, 4 + menuRowHeight*float64(i), sz.Width - 16, menuRowHeight}, it.Title, it.Do)
	}
}

// ParseContent turns a one-line specification into a [Content]. It exists for
// the command line and is the package's parser, so it is fuzzed; it never
// panics and refuses anything over [MaxSpecBytes].
//
//	text:Title            text:Title|Subtitle
//	icon:symbol.name|Description
//	progress:0.4          progress:0.4|Label
//	menu:One|Two|Three    (rows without handlers)
func ParseContent(spec string) (Content, error) {
	if len(spec) > MaxSpecBytes {
		return nil, fmt.Errorf("%w: specification longer than %d bytes", ErrInvalid, MaxSpecBytes)
	}
	kind, rest, ok := strings.Cut(spec, ":")
	if !ok {
		return nil, fmt.Errorf("%w: want kind:value, got %q", ErrInvalid, truncate(spec))
	}
	parts := strings.Split(rest, "|")
	var c Content
	switch kind {
	case "text":
		if len(parts) > 2 {
			return nil, fmt.Errorf("%w: text takes Title|Subtitle", ErrInvalid)
		}
		t := Text{Title: parts[0]}
		if len(parts) == 2 {
			t.Subtitle = parts[1]
		}
		c = t
	case "icon":
		if len(parts) != 2 {
			return nil, fmt.Errorf("%w: icon takes name|description", ErrInvalid)
		}
		c = Icon{Name: parts[0], Description: parts[1]}
	case "progress":
		if len(parts) > 2 {
			return nil, fmt.Errorf("%w: progress takes fraction|label", ErrInvalid)
		}
		f, err := strconv.ParseFloat(parts[0], 64)
		if err != nil {
			return nil, fmt.Errorf("%w: progress fraction %q", ErrInvalid, truncate(parts[0]))
		}
		p := Progress{Fraction: f}
		if len(parts) == 2 {
			p.Label = parts[1]
		}
		c = p
	case "menu":
		m := Menu{}
		for _, p := range parts {
			m.Items = append(m.Items, MenuItem{Title: p})
		}
		c = m
	default:
		return nil, fmt.Errorf("%w: unknown content kind %q", ErrInvalid, truncate(kind))
	}
	if err := validateContent(c); err != nil {
		return nil, err
	}
	return c, nil
}

func truncate(s string) string {
	if len(s) > 32 {
		return strings.ToValidUTF8(s[:32], "?") + "..."
	}
	return s
}
