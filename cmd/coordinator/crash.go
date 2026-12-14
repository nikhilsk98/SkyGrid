package main

import (
	"fmt"
	"log/slog"
	"strconv"

	"github.com/nikhilsk98/SkyGrid/internal/reserve"
)

// crashExitCode is the exit status of an injected crash.
const crashExitCode = 3

// crashHooks builds fault-injection hooks from the environment:
//
//	CRASH_AFTER=prepare   exit right after every shard prepared (no decision yet)
//	CRASH_AFTER=decision  exit right after COMMIT was logged (nothing committed)
//	CRASH_PROBABILITY=p   crash with probability p per cross-shard txn (default 1.0)
//
// With CRASH_AFTER unset no hooks are installed. exit is os.Exit in
// production; it must not return.
func crashHooks(getenv func(string) string, random func() float64, exit func(int), log *slog.Logger) (reserve.Hooks, error) {
	point := getenv("CRASH_AFTER")
	if point == "" {
		return reserve.Hooks{}, nil
	}
	p := 1.0
	if s := getenv("CRASH_PROBABILITY"); s != "" {
		v, err := strconv.ParseFloat(s, 64)
		if err != nil || v < 0 || v > 1 {
			return reserve.Hooks{}, fmt.Errorf("CRASH_PROBABILITY must be in [0, 1], got %q", s)
		}
		p = v
	}
	crash := func(txn string) {
		if random() < p {
			log.Error("injected crash", slog.String("crash_after", point), slog.String("txn_id", txn))
			exit(crashExitCode)
		}
	}
	switch point {
	case "prepare":
		log.Warn("fault injection enabled", slog.String("crash_after", point), slog.Float64("probability", p))
		return reserve.Hooks{AfterPrepare: crash}, nil
	case "decision":
		log.Warn("fault injection enabled", slog.String("crash_after", point), slog.Float64("probability", p))
		return reserve.Hooks{AfterDecision: crash}, nil
	}
	return reserve.Hooks{}, fmt.Errorf("CRASH_AFTER must be prepare or decision, got %q", point)
}
