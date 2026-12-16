package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/go-macos/notch"
)

var errBoom = errors.New("boom")

type failWriter struct{}

func (failWriter) Write([]byte) (int, error) { return 0, errBoom }

type fakePanel struct {
	expandErr, infoErr error
	expanded, closed   int
}

func (f *fakePanel) Expand() error { f.expanded++; return f.expandErr }
func (f *fakePanel) Info() (notch.Info, error) {
	return notch.Info{}, f.infoErr
}
func (f *fakePanel) Close() error { f.closed++; return nil }

// exec runs the command tree with the loop replaced by a direct call and the
// notch package replaced by the given fakes. A panic in the command is an
// assertion failure, not a crash that hides the others.
func exec(t *testing.T, out interface{ Write([]byte) (int, error) }, args ...string) (err error) {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			t.Errorf("%v crashed instead of returning an error: %v", args, r)
		}
	}()
	oldLoop := withLoop
	withLoop = func(fn func() error) error { return fn() }
	t.Cleanup(func() { withLoop = oldLoop })
	c := RootCmd()
	c.SetArgs(args)
	c.SetOut(out)
	c.SetErr(&bytes.Buffer{})
	return c.Execute()
}

func fakeScreens(t *testing.T, scs []notch.Screen, err error) {
	t.Helper()
	old := screens
	screens = func() ([]notch.Screen, error) { return scs, err }
	t.Cleanup(func() { screens = old })
}

func fakePanels(t *testing.T, p *fakePanel, newErr error) {
	t.Helper()
	old := newPanel
	newPanel = func(notch.Options) (panel, error) {
		if newErr != nil {
			return nil, newErr
		}
		return p, nil
	}
	t.Cleanup(func() { newPanel = old })
}

func TestInfoScreensError(t *testing.T) {
	fakeScreens(t, nil, errBoom)
	if err := exec(t, &bytes.Buffer{}, "info"); !errors.Is(err, errBoom) {
		t.Errorf("err = %v, want the Screens error", err)
	}
}

func TestInfoScreenIndex(t *testing.T) {
	fakeScreens(t, []notch.Screen{{Name: "a"}, {Name: "b"}}, nil)
	for _, idx := range []string{"2", "9"} {
		err := exec(t, &bytes.Buffer{}, "info", "--screen", idx)
		if !errors.Is(err, notch.ErrNoScreen) {
			t.Errorf("--screen %s: err = %v, want ErrNoScreen", idx, err)
		}
	}
	for arg, want := range map[string]int{"0": 1, "1": 1} {
		var out bytes.Buffer
		if err := exec(t, &out, "info", "--screen", arg); err != nil {
			t.Fatal(err)
		}
		var got []notch.Screen
		if err := json.Unmarshal(out.Bytes(), &got); err != nil || len(got) != want {
			t.Errorf("--screen %s: %d screens, %v", arg, len(got), err)
		}
	}
	var out bytes.Buffer
	if err := exec(t, &out, "info"); err != nil {
		t.Fatal(err)
	}
	var all []notch.Screen
	if err := json.Unmarshal(out.Bytes(), &all); err != nil || len(all) != 2 {
		t.Errorf("all screens: %d, %v", len(all), err)
	}
}

// A failed New must come back as a nil interface, not a nil *Panel wrapped in
// a non-nil one that a caller would then call through.
func TestNewPanelErrorIsNilInterface(t *testing.T) {
	p, err := newPanel(notch.Options{Screen: -1})
	if err == nil || p != nil {
		t.Errorf("newPanel(invalid) = %v, %v; want nil, error", p, err)
	}
}

func TestShowNewFails(t *testing.T) {
	fakePanels(t, nil, errBoom)
	if err := exec(t, &bytes.Buffer{}, "show", "--text", "x"); !errors.Is(err, errBoom) {
		t.Errorf("err = %v, want the New error", err)
	}
}

func TestShowExpandFails(t *testing.T) {
	p := &fakePanel{expandErr: errBoom}
	fakePanels(t, p, nil)
	if err := exec(t, &bytes.Buffer{}, "show", "--text", "x", "--expand"); !errors.Is(err, errBoom) {
		t.Errorf("err = %v, want the Expand error", err)
	}
	if p.closed != 1 {
		t.Errorf("panel closed %d times, want 1", p.closed)
	}
}

func TestShowInfoFails(t *testing.T) {
	fakePanels(t, &fakePanel{infoErr: errBoom}, nil)
	if err := exec(t, &bytes.Buffer{}, "show", "--text", "x", "--json"); !errors.Is(err, errBoom) {
		t.Errorf("err = %v, want the Info error", err)
	}
}

func TestShowJSONWriteFails(t *testing.T) {
	fakePanels(t, &fakePanel{}, nil)
	if err := exec(t, failWriter{}, "show", "--text", "x", "--json"); !errors.Is(err, errBoom) {
		t.Errorf("err = %v, want the write error", err)
	}
}

func TestShowSuccess(t *testing.T) {
	p := &fakePanel{}
	fakePanels(t, p, nil)
	var out bytes.Buffer
	if err := exec(t, &out, "show", "--text", "x", "--expand", "--json", "--duration", "1ms"); err != nil {
		t.Fatal(err)
	}
	if p.expanded != 1 || p.closed != 1 || !strings.Contains(out.String(), "{") {
		t.Errorf("expanded %d closed %d out %q", p.expanded, p.closed, out.String())
	}
	p2 := &fakePanel{}
	fakePanels(t, p2, nil)
	out.Reset()
	if err := exec(t, &out, "show", "--text", "x", "--duration", "1ms"); err != nil {
		t.Fatal(err)
	}
	if p2.expanded != 0 || out.Len() != 0 {
		t.Errorf("without --expand/--json: expanded %d, out %q", p2.expanded, out.String())
	}
}

func TestWaitZeroBlocksUntilCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = wait(ctx, 0); close(done) }()
	select {
	case <-done:
		t.Fatal("wait(ctx, 0) returned before the context was cancelled")
	case <-time.After(50 * time.Millisecond):
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("wait(ctx, 0) ignored the cancellation")
	}
}

func TestFinish(t *testing.T) {
	old := osExit
	t.Cleanup(func() { osExit = old })
	code := -1
	osExit = func(c int) { code = c }
	var b bytes.Buffer
	finish(&b, nil)
	if code != 0 || b.Len() != 0 {
		t.Errorf("nil: code %d stderr %q", code, b.String())
	}
	code = -1
	finish(&b, errBoom)
	if code != 1 || !strings.Contains(b.String(), "notch: boom") {
		t.Errorf("error: code %d stderr %q", code, b.String())
	}
}
