package main

import (
	"io"
	"log/slog"
	"testing"
)

func TestCrashHooks(t *testing.T) {
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	var exited []int
	exit := func(c int) { exited = append(exited, c) }

	h, err := crashHooks(env(nil), func() float64 { return 0 }, exit, quiet)
	if err != nil || h.AfterPrepare != nil || h.AfterDecision != nil {
		t.Fatalf("off by default: %+v %v", h, err)
	}

	h, err = crashHooks(env(map[string]string{"CRASH_AFTER": "prepare"}), func() float64 { return 0.99 }, exit, quiet)
	if err != nil || h.AfterPrepare == nil || h.AfterDecision != nil {
		t.Fatalf("prepare: %+v %v", h, err)
	}
	h.AfterPrepare("t-1")
	if len(exited) != 1 || exited[0] != crashExitCode {
		t.Fatalf("exits %v", exited)
	}

	h, _ = crashHooks(env(map[string]string{"CRASH_AFTER": "decision", "CRASH_PROBABILITY": "0.5"}), func() float64 { return 0.7 }, exit, quiet)
	h.AfterDecision("t-2") // 0.7 >= 0.5: no crash
	if len(exited) != 1 {
		t.Fatalf("crashed despite probability: %v", exited)
	}

	for _, bad := range []map[string]string{{"CRASH_AFTER": "commit"}, {"CRASH_AFTER": "prepare", "CRASH_PROBABILITY": "2"}} {
		if _, err := crashHooks(env(bad), func() float64 { return 0 }, exit, quiet); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
}
