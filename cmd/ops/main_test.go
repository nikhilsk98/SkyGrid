package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

func TestRunUsage(t *testing.T) {
	var out, logs bytes.Buffer
	if code := run(context.Background(), []string{"-config", "../../config/skygrid.yaml"}, &out, &logs); code != 2 {
		t.Fatalf("no command: exit %d, want 2", code)
	}
	if !strings.Contains(logs.String(), "usage: ops") {
		t.Fatalf("usage not printed: %q", logs.String())
	}
	logs.Reset()
	if code := run(context.Background(), []string{"-config", "../../config/skygrid.yaml", "bogus"}, &out, &logs); code != 2 {
		t.Fatalf("unknown command: exit %d, want 2", code)
	}
}

func TestRunBadConfig(t *testing.T) {
	var out, logs bytes.Buffer
	if code := run(context.Background(), []string{"-config", "/nonexistent.yaml", "reset"}, &out, &logs); code != 1 {
		t.Fatalf("bad config: exit %d, want 1", code)
	}
}

func TestSeedRejectsBadShardCount(t *testing.T) {
	var out, logs bytes.Buffer
	if code := run(context.Background(), []string{"-config", "../../config/skygrid.yaml", "seed", "-shards", "9"}, &out, &logs); code != 1 {
		t.Fatalf("seed -shards 9: exit %d, want 1", code)
	}
}
