package notch

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestIconValidateEachField(t *testing.T) {
	if err := (Icon{Name: "", Description: "d"}).Validate(); !errors.Is(err, ErrInvalid) {
		t.Errorf("empty name with a description: err = %v, want ErrInvalid", err)
	}
	if err := (Icon{Name: "n", Description: ""}).Validate(); !errors.Is(err, ErrInvalid) {
		t.Errorf("empty description with a name: err = %v, want ErrInvalid", err)
	}
	if err := (Icon{Name: "n", Description: "d"}).Validate(); err != nil {
		t.Errorf("valid icon: %v", err)
	}
}

func TestParseContentSpecBound(t *testing.T) {
	// A well-formed spec over the bound must be refused for its size, not for
	// anything later: the body is short enough for Text to accept.
	long := "text:" + strings.Repeat("a", MaxSpecBytes)
	_, err := ParseContent(long)
	if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "specification longer") {
		t.Errorf("oversize spec: err = %v, want the size refusal", err)
	}
}

// The three-part case is its own test and sits first: were the guard gone,
// "icon:a" would panic and end the run before any assertion about it.
func TestParseIconThreeParts(t *testing.T) {
	_, err := ParseContent("icon:a|b|c")
	if err == nil || !strings.Contains(err.Error(), "name|description") {
		t.Errorf("err = %v, want the icon arity refusal", err)
	}
}

func TestParseIconOnePart(t *testing.T) {
	_, err := ParseContent("icon:a")
	if err == nil || !strings.Contains(err.Error(), "name|description") {
		t.Errorf("err = %v, want the icon arity refusal", err)
	}
}

func TestHoverNoTriggerNeverActs(t *testing.T) {
	var h hover
	if got := h.step(true, 0, false, false, false, 10*collapseDelay); got != actNone {
		t.Errorf("expanded, no trigger, pointer away: %v, want actNone", got)
	}
	if got := h.step(false, 0, true, false, true, time.Millisecond); got != actNone {
		t.Errorf("collapsed, no trigger, pointer on the notch: %v, want actNone", got)
	}
}

type countingValidator struct{ n *int }

func (c countingValidator) Size() Size      { return Size{} }
func (c countingValidator) Build(Builder)   {}
func (c countingValidator) Validate() error { *c.n++; return nil }

func TestValidateContentRunsValidator(t *testing.T) {
	var n int
	if err := validateContent(countingValidator{&n}); err != nil || n != 1 {
		t.Errorf("validator ran %d times, err %v", n, err)
	}
	if err := validateContent(nil); err != nil {
		t.Errorf("nil content: %v", err)
	}
}
