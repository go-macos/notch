//go:build !darwin

package notch

import (
	"errors"
	"testing"
)

func TestUnsupported(t *testing.T) {
	if _, err := Screens(); !errors.Is(err, ErrUnsupported) {
		t.Error(err)
	}
	if _, err := New(Options{}); !errors.Is(err, ErrUnsupported) {
		t.Error(err)
	}
	// Validation happens first, so a bad option is reported the same everywhere.
	if _, err := New(Options{Screen: -1}); !errors.Is(err, ErrInvalid) {
		t.Error(err)
	}
	var p *Panel
	for name, err := range map[string]error{
		"Expand": p.Expand(), "Collapse": p.Collapse(), "Close": p.Close(),
		"SetBody": p.SetBody(Text{Title: "x"}), "SetEars": p.SetEars(nil, nil), "SetEarsFolded": p.SetEarsFolded(true),
	} {
		if !errors.Is(err, ErrUnsupported) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if p.EarsFolded() {
		t.Error("EarsFolded is true with no panel")
	}
	if _, err := p.Info(); !errors.Is(err, ErrUnsupported) {
		t.Error(err)
	}
	if err := p.SetBody(Text{}); !errors.Is(err, ErrInvalid) {
		t.Error(err)
	}
	if err := p.SetEars(Text{}, nil); !errors.Is(err, ErrInvalid) {
		t.Error(err)
	}
	if err := p.SetEars(nil, Text{}); !errors.Is(err, ErrInvalid) {
		t.Error(err)
	}
}
