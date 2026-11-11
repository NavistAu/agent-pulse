// Package source reads pulse.sessions from comb through its Go SDK.
package source

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"

	bc "github.com/NavistAu/beachcomber/sdks/go"
)

const Key = "pulse.sessions"

// The SDK looks for libbeachcomber beside the first comb on PATH. A comb installed without it
// (a dev build in ~/.local/bin) needs another copy named.
// shortcut: fixed fallback paths; drop once every comb install ships its library beside it.
func findLib() {
	if os.Getenv("BEACHCOMBER_LIB") != "" {
		return
	}
	if comb, err := exec.LookPath("comb"); err == nil {
		if real, err := filepath.EvalSymlinks(comb); err == nil {
			if _, err := os.Stat(filepath.Join(filepath.Dir(real), "..", "lib", "libbeachcomber.dylib")); err == nil {
				return
			}
		}
	}
	for _, p := range []string{"/opt/homebrew/lib/libbeachcomber.dylib", "/usr/local/lib/libbeachcomber.dylib"} {
		if _, err := os.Stat(p); err == nil {
			os.Setenv("BEACHCOMBER_LIB", p)
			return
		}
	}
}

func Client() (*bc.Client, error) {
	findLib()
	return bc.NewClient()
}

// Get is the current value of pulse.sessions: nil when there are none.
func Get(c *bc.Client) (any, error) { return c.Get(Key, "", nil) }

// ErrEnded: the daemon closed the stream (it restarted or exited); watch again.
var ErrEnded = errors.New("comb watch ended")

// Watch calls fn with every frame's value (the whole subtree; nil when empty) until the stream ends.
func Watch(c *bc.Client, fn func(any)) error {
	w, err := c.Watch(Key, "", nil)
	if err != nil {
		return err
	}
	defer w.Close()
	for {
		ev, err := w.NextEvent()
		if err != nil {
			return err
		}
		if ev == nil {
			return ErrEnded
		}
		fn(ev.Data)
	}
}
