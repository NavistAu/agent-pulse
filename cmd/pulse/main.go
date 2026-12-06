package main

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"pulse/internal/agy"
	"pulse/internal/awake"
	"pulse/internal/badge"
	"pulse/internal/record"
	"pulse/internal/source"
	"pulse/internal/tmux"
	"pulse/internal/tui"

	bc "github.com/NavistAu/beachcomber/sdks/go"
)

const usage = "usage: pulse tui [--popup | --sidebar WIDTH] | pulse restore | pulse awake on|off|status | pulse sidebar [--all] [--width N] | pulse colours | pulse park <pane id> | pulse tab <tmux socket> <pane id>... | pulse agy-hook | pulse agy-heartbeat <session> <pid>"

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
	switch os.Args[1] {
	case "tab":
		fmt.Print(tab(os.Args[2:]))
	case "tui":
		width := 0 // --sidebar N: hold the pane at N columns
		if i := slices.Index(os.Args, "--sidebar"); i > 0 && i+1 < len(os.Args) {
			width, _ = strconv.Atoi(os.Args[i+1])
		}
		if err := tui.Run(slices.Contains(os.Args[2:], "--popup"), width, false); err != nil {
			fmt.Fprintln(os.Stderr, "pulse:", err)
			os.Exit(1)
		}
	case "restore": // after a crash or a reboot: the sidebar, opened on the remembered agents
		if err := tui.Run(false, 0, true); err != nil {
			fmt.Fprintln(os.Stderr, "pulse:", err)
			os.Exit(1)
		}
	case "awake": // pulse awake on|off|status: keep a closed lid working on battery while agents run
		sub := ""
		if len(os.Args) > 2 {
			sub = os.Args[2]
		}
		switch sub {
		case "on":
			exe, err := os.Executable()
			fail(err)
			fail(awake.Enable(exe))
			fmt.Println(awake.Status())
		case "off":
			fail(awake.Disable())
			fmt.Println(awake.Status())
		case "status", "":
			fmt.Println(awake.Status())
		case "watch": // started by on, detached
			c, err := source.Client()
			fail(err)
			defer c.Close()
			awake.Watch(func() bool { return anyBusy(c) })
		default:
			fail(fmt.Errorf("awake on|off|status"))
		}
	case "park": // pulse park <pane id>: the M-i key
		if len(os.Args) < 3 {
			fail(fmt.Errorf("park needs a pane id"))
		}
		fail(tmux.TogglePark(socket(), os.Args[2]))
	case "colours":
		fail(tmux.SetColours(socket(), tui.WindowColour))
	case "sidebar":
		exe, err := os.Executable()
		fail(err)
		width := 44
		if i := slices.Index(os.Args, "--width"); i > 0 && i+1 < len(os.Args) {
			width, err = strconv.Atoi(os.Args[i+1])
			fail(err)
		}
		fail(tmux.ToggleSidebar(socket(), fmt.Sprintf("%s tui --sidebar %d", exe, width), width, slices.Contains(os.Args[2:], "--all")))
	case "agy-hook":
		fail(agy.HandleHook(os.Stdin, os.Stdout))
	case "agy-heartbeat":
		if len(os.Args) < 4 {
			fail(fmt.Errorf("agy-heartbeat needs <session> <pid>"))
		}
		pid, _ := strconv.Atoi(os.Args[3])
		agy.RunHeartbeat(os.Args[2], pid)
	default:
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
}

func socket() string { return record.Socket(os.Getenv("TMUX")) }

func fail(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "pulse:", err)
		os.Exit(1)
	}
}

// tab is the roll-up for one tmux window; "" on any failure, so the tab never shows an error.
func tab(args []string) string {
	if len(args) < 2 {
		return ""
	}
	c, err := source.Client()
	if err != nil {
		return ""
	}
	defer c.Close()
	v, err := source.Get(c)
	if err != nil {
		return ""
	}
	recs, _, err := record.Decode(v, args[0])
	if err != nil {
		return ""
	}
	panes := map[string]bool{}
	for _, p := range strings.Fields(strings.Join(args[1:], " ")) {
		panes[p] = true
	}
	var here []record.Record
	for _, r := range recs {
		if panes[r.Tmux.Pane] {
			here = append(here, r)
		}
	}
	return badge.Rollup(here, time.Now())
}

// anyBusy is whether any session, on any server, is working or waits on its own background work.
// An unreadable comb counts as busy: no reading is no reason to sleep.
func anyBusy(c *bc.Client) bool {
	v, err := source.Get(c)
	if err != nil {
		return true
	}
	b, _ := json.Marshal(v)
	var all map[string]struct {
		State string `json:"state"`
	}
	if json.Unmarshal(b, &all) != nil {
		return true
	}
	for _, r := range all {
		if r.State == "working" || r.State == "background" {
			return true
		}
	}
	return false
}
