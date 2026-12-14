package reserve

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/nikhilsk98/SkyGrid/internal/metadata"
)

// crossEnv routes regions 0..9 to shard 0 and 10..19 to shard 1, so the
// api.md example path (regions 0-4, 9, 14) spans shards 0 and 1.
func crossEnv(t *testing.T) *testEnv {
	t.Helper()
	env := newEnv(t)
	env.svc.d.Router = splitRouter{}
	return env
}

func TestTwoPhaseCommitHappyPath(t *testing.T) {
	env := crossEnv(t)
	var hooks []string
	env.svc.d.Hooks = Hooks{
		AfterPrepare:  func(string) { hooks = append(hooks, "prepare") },
		AfterDecision: func(string) { hooks = append(hooks, "decision") },
	}
	res := env.svc.Reserve(context.Background(), apiRequest())
	if res.Outcome != Reserved || !res.CrossShard || !slices.Equal(res.Shards, []int{0, 1}) || res.Attempts != 1 {
		t.Fatalf("got %+v", res)
	}
	want := []string{"prepare:0", "prepare:1", "commit:0", "commit:1"}
	if !slices.Equal(env.store.events, want) {
		t.Errorf("events %v, want %v", env.store.events, want)
	}
	if d := env.decisions.stored[res.TxnID]; d != metadata.DecisionCommit {
		t.Errorf("decision %q", d)
	}
	if !slices.Equal(hooks, []string{"prepare", "decision"}) {
		t.Errorf("hooks %v", hooks)
	}
	rows := len(env.store.calls[0].Rows) + len(env.store.calls[1].Rows)
	if rows != res.PathLength {
		t.Errorf("prepared %d rows, path has %d", rows, res.PathLength)
	}
	if len(env.flights.flights) != 1 || !env.flights.flights[0].CrossShard {
		t.Errorf("flights %+v", env.flights.flights)
	}
}

func TestTwoPhasePrepareLockTimeoutRollsBackAndRetries(t *testing.T) {
	env := crossEnv(t)
	env.store.prepareScript = []error{nil, errLock}
	res := env.svc.Reserve(context.Background(), apiRequest())
	if res.Outcome != Reserved || res.Attempts != 2 || res.StartSlot != nowSlot+100 {
		t.Fatalf("got %+v", res)
	}
	want := []string{"prepare:0", "prepare:1", "rollback:0", "rollback:1", "prepare:0", "prepare:1", "commit:0", "commit:1"}
	if !slices.Equal(env.store.events, want) {
		t.Errorf("events %v", env.store.events)
	}
	if len(env.decisions.stored) != 1 {
		t.Errorf("decisions %v: a failed prepare must not log a decision", env.decisions.stored)
	}
}

func TestTwoPhasePrepareTakenDelaysDeparture(t *testing.T) {
	env := crossEnv(t)
	env.store.prepareScript = []error{taken(4580, nowSlot+216)}
	res := env.svc.Reserve(context.Background(), apiRequest())
	if res.Outcome != Reserved || res.Attempts != 2 || res.StartSlot != nowSlot+101 {
		t.Fatalf("got %+v", res)
	}
	if env.store.events[1] != "rollback:0" {
		t.Errorf("events %v", env.store.events)
	}
}

func TestTwoPhaseRecoveryAbortedFirst(t *testing.T) {
	env := crossEnv(t)
	env.decisions.preset = metadata.DecisionAbort
	res := env.svc.Reserve(context.Background(), apiRequest())
	if res.Outcome != Conflict || res.Reason != "transaction aborted (decision log)" || res.Attempts != 5 {
		t.Fatalf("got %+v", res)
	}
	for _, e := range env.store.events {
		if strings.HasPrefix(e, "commit") {
			t.Fatalf("committed after recovery aborted: %v", env.store.events)
		}
	}
}

func TestTwoPhaseStoredCommitIsFollowed(t *testing.T) {
	env := crossEnv(t)
	env.decisions.preset = metadata.DecisionCommit
	res := env.svc.Reserve(context.Background(), apiRequest())
	if res.Outcome != Reserved {
		t.Fatalf("got %+v", res)
	}
	if !slices.Contains(env.store.events, "commit:1") {
		t.Errorf("events %v", env.store.events)
	}
}

func TestTwoPhaseCommitRetriedNeverRolledBack(t *testing.T) {
	env := crossEnv(t)
	env.store.commitFailures = 2
	res := env.svc.Reserve(context.Background(), apiRequest())
	if res.Outcome != Reserved {
		t.Fatalf("got %+v", res)
	}
	for _, e := range env.store.events {
		if strings.HasPrefix(e, "rollback") {
			t.Fatalf("rolled back after COMMIT was logged: %v", env.store.events)
		}
	}
}

func TestTwoPhaseDecisionUnknownLeavesPrepared(t *testing.T) {
	env := crossEnv(t)
	env.svc.d.Settings.MaxAttempts = 1
	env.decisions.insertErr = errors.New("metadata down")
	env.decisions.getErr = errors.New("metadata down")
	res := env.svc.Reserve(context.Background(), apiRequest())
	if res.Outcome != Unavailable || res.Reason != "decision log unavailable" {
		t.Fatalf("got %+v", res)
	}
	if !slices.Equal(env.store.events, []string{"prepare:0", "prepare:1"}) {
		t.Errorf("events %v: an unknown decision must be left to recovery", env.store.events)
	}
}

func TestTwoPhaseInsertFailedNothingStoredAborts(t *testing.T) {
	env := crossEnv(t)
	env.svc.d.Settings.MaxAttempts = 1
	env.decisions.insertErr = errors.New("insert failed")
	res := env.svc.Reserve(context.Background(), apiRequest())
	if res.Outcome != Conflict || res.Reason != "transaction aborted (decision log)" {
		t.Fatalf("got %+v", res)
	}
	if !slices.Equal(env.store.events, []string{"prepare:0", "prepare:1", "rollback:0", "rollback:1"}) {
		t.Errorf("events %v", env.store.events)
	}
}

func TestTwoPhaseShardDownIsUnavailable(t *testing.T) {
	env := crossEnv(t)
	env.svc.d.Settings.MaxAttempts = 2
	env.store.prepareScript = []error{nil, shardDown, nil, shardDown}
	res := env.svc.Reserve(context.Background(), apiRequest())
	if res.Outcome != Unavailable || res.Attempts != 2 || !strings.Contains(res.Reason, "unreachable") {
		t.Fatalf("got %+v", res)
	}
}

func TestTwoPhaseRequestTimeoutDuringPrepare(t *testing.T) {
	env := crossEnv(t)
	env.store.prepareScript = []error{nil, context.DeadlineExceeded}
	res := env.svc.Reserve(context.Background(), apiRequest())
	if res.Outcome != Unavailable || res.Reason != "request timed out" {
		t.Fatalf("got %+v", res)
	}
	if !slices.Equal(env.store.events, []string{"prepare:0", "prepare:1", "rollback:0", "rollback:1"}) {
		t.Errorf("events %v", env.store.events)
	}
}
