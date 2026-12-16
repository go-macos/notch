package notch

import "time"

// collapseDelay is how long the pointer must stay outside the expanded panel
// before it folds back: long enough that grazing the edge does not flicker.
const collapseDelay = 300 * time.Millisecond

type action uint8

const (
	actNone action = iota
	actExpand
	actCollapse
)

// hover is the portable decision half of the hover/click expansion. The darwin
// side samples the pointer (+[NSEvent mouseLocation], +[NSEvent
// pressedMouseButtons]) and feeds the samples here, so the policy is tested on
// every platform with no window server.
//
// The pointer is polled rather than tracked with an NSTrackingArea on purpose:
// a tracking area needs a view subclass and a window that accepts mouse events,
// and a collapsed panel must accept none — it sits over the menu bar, and a
// window that swallowed clicks there would break the menu-bar items under the
// ears.
type hover struct {
	outFor     time.Duration
	wasPressed bool
}

// step consumes one sample taken dt after the previous one.
func (h *hover) step(expanded bool, t Trigger, inCollapsed, inExpanded, pressed bool, dt time.Duration) action {
	rising := pressed && !h.wasPressed
	h.wasPressed = pressed
	if t == 0 {
		return actNone
	}
	if !expanded {
		h.outFor = 0
		if t&TriggerHover != 0 && inCollapsed {
			return actExpand
		}
		if t&TriggerClick != 0 && rising && inCollapsed {
			return actExpand
		}
		return actNone
	}
	if inExpanded {
		h.outFor = 0
		return actNone
	}
	h.outFor += dt
	if h.outFor >= collapseDelay {
		h.outFor = 0
		return actCollapse
	}
	return actNone
}
