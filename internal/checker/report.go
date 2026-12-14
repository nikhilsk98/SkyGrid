package checker

import (
	"fmt"
	"io"
)

// WriteHuman prints the report for people: every kind with its full count,
// then the kept examples.
func WriteHuman(w io.Writer, r *Report) error {
	c := r.Counts
	p := func(format string, args ...any) { _, _ = fmt.Fprintf(w, format, args...) }

	p("SkyGrid safety check: %d shards, %d reservations, %d txns (%d cross-shard), %d flights, %d COMMIT / %d ABORT decisions (%d ms)\n",
		c.Shards, c.Reservations, c.Txns, c.CrossShard, c.Flights, c.CommitTxns, c.AbortedTxns, r.DurationMS)
	p("\nViolations: %d\n", r.ViolationCount())
	for _, f := range r.Violations {
		writeFinding(p, f)
	}
	p("\nWarnings:\n")
	if len(r.Warnings) == 0 {
		p("  none\n")
	}
	for _, f := range r.Warnings {
		writeFinding(p, f)
	}
	if r.OK {
		p("\nRESULT: OK (0 violations)\n")
	} else {
		p("\nRESULT: FAILED (%d violations)\n", r.ViolationCount())
	}
	return nil
}

func writeFinding(p func(string, ...any), f Finding) {
	p("  %-28s %d\n", f.Kind, f.Count)
	for _, ex := range f.Examples {
		p("      - %s\n", ex)
	}
	if hidden := f.Count - len(f.Examples); hidden > 0 && len(f.Examples) > 0 {
		p("      ... and %d more\n", hidden)
	}
}
