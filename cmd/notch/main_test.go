package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/go-macos/notch"
)

var errReached = errors.New("reached the loop")

// run executes the command tree with the AppKit loop replaced by a stub that
// reports it was reached, so what the command validated before it is observable
// on every platform.
func run(t *testing.T, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	old := withLoop
	withLoop = func(func() error) error { return errReached }
	t.Cleanup(func() { withLoop = old })
	var out, errb bytes.Buffer
	c := RootCmd()
	c.SetArgs(args)
	c.SetOut(&out)
	c.SetErr(&errb)
	err = c.Execute()
	return out.String(), errb.String(), err
}

func TestReachesLoop(t *testing.T) {
	for _, args := range [][]string{
		{"info"},
		{"info", "--screen", "1"},
		{"show", "--text", "hi"},
		{"show", "--body", "menu:a|b", "--left", "icon:bolt|c", "--right", "progress:.5", "--trigger", "none", "--duration", "0"},
		{"show", "--virtual", "--expand", "--json", "--level", "101", "--screen", "2"},
	} {
		if _, _, err := run(t, args...); !errors.Is(err, errReached) {
			t.Errorf("%v: %v", args, err)
		}
	}
}

func TestRefusals(t *testing.T) {
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"show", "--duration", "-1s"}, "negative"},
		{[]string{"show", "--text", "a", "--body", "text:b"}, "exclusive"},
		{[]string{"show", "--trigger", "tap"}, "unknown trigger"},
		{[]string{"show", "--body", "nope"}, "kind:value"},
		{[]string{"show", "--left", "bogus:1"}, "unknown content kind"},
		{[]string{"show", "--screen", "-1", "--text", "a"}, "screen index"},
		{[]string{"info", "extra"}, "unknown command"},
		{[]string{"show", "extra"}, "unknown command"},
	} {
		_, _, err := run(t, c.args...)
		if err == nil || errors.Is(err, errReached) || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%v: %v, want %q", c.args, err, c.want)
		}
	}
}

func TestInfoBody(t *testing.T) {
	// Drive the closure handed to the loop directly, with Screens failing the
	// way it does where there is no AppKit.
	old, oldT := withLoop, notch.MainHopTimeout
	notch.MainHopTimeout = 100 * time.Millisecond
	t.Cleanup(func() { withLoop, notch.MainHopTimeout = old, oldT })
	for _, args := range [][]string{{"info"}, {"info", "--screen", "99"}, {"show", "--text", "x", "--duration", "1ms"}} {
		withLoop = func(fn func() error) error { return fn() }
		c := RootCmd()
		c.SetArgs(args)
		c.SetOut(&bytes.Buffer{})
		c.SetErr(&bytes.Buffer{})
		res := make(chan error, 1)
		go func() { res <- c.Execute() }()
		var err error
		select {
		case err = <-res:
		case <-time.After(5 * time.Second): // a hop that never gives up
			t.Fatalf("%v: no answer from a main thread that runs no loop", args)
		}
		if err == nil {
			// Only an environment with a working window server and main loop
			// gets here, and live_darwin_test.go covers that one.
			t.Logf("%v succeeded in-process", args)
		}
	}
}

func TestParseTrigger(t *testing.T) {
	for in, want := range map[string]notch.Trigger{
		"":                0,
		"none":            0,
		"hover":           notch.TriggerHover,
		"click":           notch.TriggerClick,
		"hover,click":     notch.TriggerHover | notch.TriggerClick,
		" click , hover ": notch.TriggerHover | notch.TriggerClick,
	} {
		got, err := parseTrigger(in)
		if err != nil || got != want {
			t.Errorf("%q: %v, %v", in, got, err)
		}
	}
	if _, err := parseTrigger("hover,wiggle"); err == nil {
		t.Error("unknown word accepted")
	}
}

func TestWait(t *testing.T) {
	start := time.Now()
	if err := wait(context.Background(), 20*time.Millisecond); err != nil || time.Since(start) < 20*time.Millisecond {
		t.Errorf("returned early or failed: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := wait(ctx, time.Hour); err != nil {
		t.Error(err)
	}
	if err := wait(ctx, 0); err != nil {
		t.Error(err)
	}
}

func TestWriteJSON(t *testing.T) {
	var b bytes.Buffer
	if err := writeJSON(&b, notch.Rect{X: 1}); err != nil || !strings.Contains(b.String(), "\n  \"x\": 1") {
		t.Errorf("%q %v", b.String(), err)
	}
}

func TestMain_(t *testing.T) {
	oldExit, oldArgs := osExit, os.Args
	t.Cleanup(func() { osExit, os.Args = oldExit, oldArgs })
	code := -1
	osExit = func(c int) { code = c }
	os.Args = []string{"notch", "frobnicate"}
	main()
	if code != 1 {
		t.Errorf("exit code %d, want 1", code)
	}
	code = -1
	os.Args = []string{"notch", "--help"}
	main()
	if code != -1 {
		t.Errorf("--help exited %d", code)
	}
}
