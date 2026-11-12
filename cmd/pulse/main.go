package main

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"pulse/internal/badge"
	"pulse/internal/record"
	"pulse/internal/source"
	"pulse/internal/tui"
)

const usage = "usage: pulse tab <tmux socket> <pane id>... | pulse tui [--popup] [--demo]"

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
	switch os.Args[1] {
	case "tab":
		fmt.Print(tab(os.Args[2:]))
	case "tui":
		if err := tui.Run(slices.Contains(os.Args[2:], "--demo"), slices.Contains(os.Args[2:], "--popup")); err != nil {
			fmt.Fprintln(os.Stderr, "pulse:", err)
			os.Exit(1)
		}
	default:
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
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
	recs, err := record.Decode(v, args[0])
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
