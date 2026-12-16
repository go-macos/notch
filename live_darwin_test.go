//go:build darwin

package notch_test

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/go-macos/notch"
)

// These tests run the real command against the real window server and assert
// what AppKit reports back, not what the code asked for. They skip where there
// is no window server (a headless CI runner has none).

func buildNotch(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "notch")
	cmd := exec.Command("go", "build", "-o", bin, "./cmd/notch")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	return bin
}

func runNotch(t *testing.T, bin string, args ...string) ([]byte, error) {
	t.Helper()
	cmd := exec.Command(bin, args...)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	done := make(chan error, 1)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			t.Logf("stderr: %.400s", errb.String())
		}
		return out.Bytes(), err
	case <-time.After(30 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatalf("%v did not exit", args)
		return nil, nil
	}
}

func liveScreens(t *testing.T, bin string) []notch.Screen {
	out, err := runNotch(t, bin, "info")
	if err != nil {
		t.Skipf("no window server: %v", err)
	}
	var scs []notch.Screen
	if err := json.Unmarshal(out, &scs); err != nil || len(scs) == 0 {
		t.Fatalf("info output: %v\n%s", err, out)
	}
	return scs
}

func TestLiveInfo(t *testing.T) {
	scs := liveScreens(t, buildNotch(t))
	for i, s := range scs {
		if s.Frame.Empty() || s.Scale <= 0 || s.Index != i {
			t.Errorf("screen %d: %+v", i, s)
		}
		if s.HasNotch {
			// The notch hangs from the top edge, centered between the ears.
			if s.Notch.MaxY() != s.Frame.MaxY() || s.Notch.Height != s.SafeTop {
				t.Errorf("notch %+v not at the top of %+v", s.Notch, s.Frame)
			}
			if s.Notch.X != s.LeftArea.MaxX() || s.Notch.MaxX() != s.RightArea.X {
				t.Errorf("notch %+v is not the gap between %+v and %+v", s.Notch, s.LeftArea, s.RightArea)
			}
		}
	}
}

func TestLiveShow(t *testing.T) {
	bin := buildNotch(t)
	scs := liveScreens(t, bin)
	main := scs[0]
	show := func(args ...string) notch.Info {
		t.Helper()
		args = append([]string{"show", "--json", "--duration", "300ms", "--trigger", "none"}, args...)
		out, err := runNotch(t, bin, args...)
		if err != nil {
			t.Fatalf("show %v: %v", args, err)
		}
		var in notch.Info
		if err := json.Unmarshal(out, &in); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		return in
	}
	if !main.HasNotch {
		t.Log("screen 0 has no notch: using --virtual")
	}
	virtual := []string{}
	if !main.HasNotch {
		virtual = []string{"--virtual"}
	}

	col := show(append(virtual, "--text", "hello")...)
	if !col.Visible || col.Expanded || col.Level != notch.DefaultLevel {
		t.Errorf("collapsed: %+v", col)
	}
	if col.Frame.Width <= 0 || col.Frame.MaxY() != main.Frame.MaxY() {
		t.Errorf("collapsed frame %+v is not hanging from the top of %+v", col.Frame, main.Frame)
	}
	exp := show(append(virtual, "--text", "hello|world", "--expand")...)
	if !exp.Expanded || exp.Frame.Height <= col.Frame.Height || exp.Frame.MaxY() != main.Frame.MaxY() {
		t.Errorf("expanded %+v vs collapsed %+v", exp.Frame, col.Frame)
	}
	if exp.Frame.X < main.Frame.X || exp.Frame.MaxX() > main.Frame.MaxX() {
		t.Errorf("expanded frame %+v leaves the screen %+v", exp.Frame, main.Frame)
	}
	// Negative control: the level is read back from the window, so asking for
	// another one must show up.
	if in := show(append(virtual, "--text", "x", "--level", "101")...); in.Level != 101 || in.Level == col.Level {
		t.Errorf("level 101 read back as %d", in.Level)
	}
	// Ears widen the collapsed strip on both sides of the notch.
	ears := show(append(virtual, "--left", "text:L", "--right", "text:R")...)
	if ears.Frame.Width <= col.Frame.Width {
		t.Errorf("ears did not widen the strip: %v vs %v", ears.Frame.Width, col.Frame.Width)
	}
}

func TestLiveRefusals(t *testing.T) {
	bin := buildNotch(t)
	liveScreens(t, bin)
	if _, err := runNotch(t, bin, "show", "--screen", "99", "--duration", "1ms"); err == nil {
		t.Error("screen 99 accepted")
	}
	if _, err := runNotch(t, bin, "info", "--screen", "99"); err == nil {
		t.Error("info --screen 99 accepted")
	}
}
