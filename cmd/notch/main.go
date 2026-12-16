// Command notch shows content in and around the MacBook notch.
//
//	notch info [--screen N]
//	notch show --text "Build passed" --duration 5s
//	notch show --body 'menu:Pause|Resume|Quit' --trigger hover,click
//	notch show --left 'icon:bolt.fill|charging' --right 'text:82%' --duration 10s
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"time"

	"github.com/go-hamadryad/hamadryad/cobra"
	"github.com/go-macos/notch"
)

var osExit = os.Exit

// withLoop runs fn with an AppKit main loop available (darwin) or directly.
// It is a variable so tests replace it.
var withLoop = runWithLoop

// panel is the part of *notch.Panel the show command drives; the seam lets the
// tests make each call fail, which a real window server never does on demand.
type panel interface {
	Expand() error
	Info() (notch.Info, error)
	Close() error
}

var (
	screens  = notch.Screens
	newPanel = func(o notch.Options) (panel, error) {
		p, err := notch.New(o)
		if err != nil {
			return nil, err
		}
		return p, nil
	}
)

// finish ends the process with fn's verdict: silent 0, or the error on stderr
// and 1. runWithLoop calls it from the goroutine that ran fn.
func finish(stderr io.Writer, err error) {
	if err != nil {
		fmt.Fprintln(stderr, "notch:", err)
		osExit(1)
		return
	}
	osExit(0)
}

func main() {
	if err := RootCmd().Execute(); err != nil {
		fmt.Fprintln(os.Stderr, "notch:", err)
		osExit(1)
	}
}

// RootCmd builds the command tree.
func RootCmd() *cobra.Command {
	root := &cobra.Command{
		Use:           "notch",
		Short:         "Drive the display in and around the MacBook notch",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.AddCommand(infoCmd(), showCmd())
	return root
}

func infoCmd() *cobra.Command {
	var screen int
	c := &cobra.Command{
		Use:   "info",
		Short: "Print every screen and its notch geometry as JSON",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return withLoop(func() error {
				scs, err := screens()
				if err != nil {
					return err
				}
				if screen >= 0 {
					if screen >= len(scs) {
						return fmt.Errorf("%w: index %d of %d", notch.ErrNoScreen, screen, len(scs))
					}
					scs = scs[screen : screen+1]
				}
				return writeJSON(cmd.OutOrStdout(), scs)
			})
		},
	}
	c.Flags().IntVar(&screen, "screen", -1, "only this screen index (default: all)")
	return c
}

func showCmd() *cobra.Command {
	var (
		text, body, left, right, trigger string
		duration                         time.Duration
		screen, level                    int
		virtual, expand, asJSON          bool
	)
	c := &cobra.Command{
		Use:   "show",
		Short: "Put a panel on the notch for a while",
		Long: `Put a panel on the notch. Content is kind:value, kinds text, icon,
progress and menu:

  text:Title|Subtitle   icon:symbol.name|Description
  progress:0.4|Label    menu:One|Two|Three

--text TITLE is shorthand for --body text:TITLE. With --duration 0 the panel
stays until interrupted.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if duration < 0 {
				return fmt.Errorf("--duration must not be negative")
			}
			if text != "" && body != "" {
				return fmt.Errorf("--text and --body are exclusive")
			}
			if text != "" {
				body = "text:" + text
			}
			o := notch.Options{Screen: screen, Virtual: virtual, Level: level}
			var err error
			if o.Trigger, err = parseTrigger(trigger); err != nil {
				return err
			}
			for _, s := range []struct {
				spec string
				dst  *notch.Content
			}{{body, &o.Body}, {left, &o.Left}, {right, &o.Right}} {
				if s.spec == "" {
					continue
				}
				if *s.dst, err = notch.ParseContent(s.spec); err != nil {
					return err
				}
			}
			if err := o.Validate(); err != nil {
				return err
			}
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt)
			defer stop()
			out := cmd.OutOrStdout()
			return withLoop(func() error {
				p, err := newPanel(o)
				if err != nil {
					return err
				}
				defer p.Close()
				if expand {
					if err := p.Expand(); err != nil {
						return err
					}
				}
				if asJSON {
					in, err := p.Info()
					if err != nil {
						return err
					}
					if err := writeJSON(out, in); err != nil {
						return err
					}
				}
				return wait(ctx, duration)
			})
		},
	}
	f := c.Flags()
	f.StringVar(&text, "text", "", "title shown in the body (shorthand for --body text:TITLE)")
	f.StringVar(&body, "body", "", "content shown when expanded")
	f.StringVar(&left, "left", "", "content of the left ear")
	f.StringVar(&right, "right", "", "content of the right ear")
	f.DurationVar(&duration, "duration", 5*time.Second, "how long to stay (0 = until interrupted)")
	f.StringVar(&trigger, "trigger", "hover,click", "what expands the panel: hover, click, both comma-separated, or none")
	f.IntVar(&screen, "screen", 0, "screen index (0 carries the menu bar)")
	f.BoolVar(&virtual, "virtual", false, "draw a virtual notch on a screen that has none")
	f.BoolVar(&expand, "expand", false, "start expanded")
	f.IntVar(&level, "level", 0, "NSWindow level (0 = the measured default)")
	f.BoolVar(&asJSON, "json", false, "print what AppKit reports about the panel")
	return c
}

func parseTrigger(s string) (notch.Trigger, error) {
	var t notch.Trigger
	for _, w := range strings.Split(s, ",") {
		switch strings.TrimSpace(w) {
		case "hover":
			t |= notch.TriggerHover
		case "click":
			t |= notch.TriggerClick
		case "none", "":
		default:
			return 0, fmt.Errorf("unknown trigger %q (hover, click, none)", w)
		}
	}
	return t, nil
}

func wait(ctx context.Context, d time.Duration) error {
	if d == 0 {
		<-ctx.Done()
		return nil
	}
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
	return nil
}

func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}
