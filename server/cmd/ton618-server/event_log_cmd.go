package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
)

// eventPieceCount is what pieces of ended turns take up.
type eventPieceCount struct{ turns, pieces, bytes int64 }

func (c *eventPieceCount) add(p db.EventPieces) {
	c.turns, c.pieces, c.bytes = c.turns+1, c.pieces+p.Pieces, c.bytes+p.Bytes
}

func (c eventPieceCount) String() string {
	return fmt.Sprintf("%6d turns  %10d pieces  %8.1f MB", c.turns, c.pieces, float64(c.bytes)/1e6)
}

// runEventLogCommand reports which pieces of answers could leave the event log, because the blocks of their turn hold the
// same (TON-562). It prints numbers only, never text, and changes nothing.
func runEventLogCommand(args []string, cfg config.Config, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("event-log", flag.ContinueOnError)
	fs.SetOutput(stderr)
	days := fs.Int("days", 3, "look at turns that ended at least this many days ago")
	turns := fs.Bool("turns", false, "list every turn whose blocks differ")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *days < 0 || fs.NArg() > 0 {
		fmt.Fprintln(stderr, "event-log: --days takes a number of days, and there are no other arguments")
		return 2
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
	defer cancel()
	store, err := db.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		fmt.Fprintf(stderr, "event-log: %v\n", err)
		return 1
	}
	defer store.Close()
	before := time.Now().Add(-time.Duration(*days) * 24 * time.Hour)
	threads, err := store.ThreadsWithEndedTurns(ctx, before)
	if err != nil {
		fmt.Fprintf(stderr, "event-log: %v\n", err)
		return 1
	}
	var held eventPieceCount
	differ := map[string]*eventPieceCount{}
	for _, th := range threads {
		checked, err := store.CheckEventLog(ctx, th[0], before)
		if err != nil {
			fmt.Fprintf(stderr, "event-log: %s: %v\n", th[1], err)
			return 1
		}
		for _, p := range checked {
			if p.Differs == "" {
				held.add(p)
				continue
			}
			if differ[p.Differs] == nil {
				differ[p.Differs] = &eventPieceCount{}
			}
			differ[p.Differs].add(p)
			if *turns {
				fmt.Fprintf(stdout, "%-8s turn %4d  %8d pieces  %s\n", th[1], p.Index, p.Pieces, p.Differs)
			}
		}
	}
	fmt.Fprintf(stdout, "%d threads with turns that ended at least %d days ago\n\n", len(threads), *days)
	fmt.Fprintf(stdout, "%s  their blocks hold the same: these pieces could go\n", held)
	why := make([]string, 0, len(differ))
	for w := range differ {
		why = append(why, w)
	}
	slices.SortFunc(why, func(a, b string) int {
		if d := differ[b].pieces - differ[a].pieces; d != 0 {
			return int(d)
		}
		return strings.Compare(a, b)
	})
	for _, w := range why {
		fmt.Fprintf(stdout, "%s  these stay: %s\n", differ[w], w)
	}
	fmt.Fprintln(stdout, "\nNothing was changed.")
	return 0
}
