// Command summarytable prints two simulator summary.json files side by side.
// scripts/phase1_checkpoint.sh uses it when jq is not installed.
//
//	go run ./scripts/summarytable UNIFORM_SUMMARY HOTSPOT_SUMMARY UNIFORM_CHECKER_EXIT HOTSPOT_CHECKER_EXIT
package main

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/nikhilsk98/SkyGrid/internal/sim"
)

func main() {
	if len(os.Args) != 5 {
		fmt.Fprintln(os.Stderr, "usage: summarytable UNIFORM_SUMMARY HOTSPOT_SUMMARY UNIFORM_CHECKER_EXIT HOTSPOT_CHECKER_EXIT")
		os.Exit(2)
	}
	a, err := load(os.Args[1])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	b, err := load(os.Args[2])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	checkerResult := func(code string) string {
		if code == "0" {
			return "OK (0 violations)"
		}
		return "FAILED (exit " + code + ")"
	}

	row := func(name string, x, y any) { fmt.Printf("%-24s %20v %20v\n", name, x, y) }
	row("metric", "uniform", "hotspot")
	row("offered req/s", a.OfferedRPS, b.OfferedRPS)
	row("achieved req/s", a.AchievedRPS, b.AchievedRPS)
	for _, st := range []string{sim.StatusReserved, sim.StatusConflict, sim.StatusUnavailable, sim.StatusInvalid, sim.StatusDropped, sim.StatusTransportError} {
		row(st, a.Counts[st], b.Counts[st])
	}
	row("latency p50 ms", a.LatencyAll.P50, b.LatencyAll.P50)
	row("latency p95 ms", a.LatencyAll.P95, b.LatencyAll.P95)
	row("latency p99 ms", a.LatencyAll.P99, b.LatencyAll.P99)
	row("mean attempts", a.MeanAttempts, b.MeanAttempts)
	row("mean delay slots", a.MeanDelaySlots, b.MeanDelaySlots)
	row("checker", checkerResult(os.Args[3]), checkerResult(os.Args[4]))
}

func load(path string) (sim.Summary, error) {
	var s sim.Summary
	data, err := os.ReadFile(path) // #nosec G304 G703 -- path comes from the checkpoint script
	if err != nil {
		return s, err
	}
	if err := json.Unmarshal(data, &s); err != nil {
		return s, fmt.Errorf("%s: %w", path, err)
	}
	return s, nil
}
