package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

func TestRunBadConfig(t *testing.T) {
	var buf bytes.Buffer
	if code := run(context.Background(), []string{"-config", "missing.yaml"}, &buf); code != 1 {
		t.Errorf("exit code %d, want 1", code)
	}
	if !strings.Contains(buf.String(), `"level":"ERROR"`) {
		t.Errorf("missing error log:\n%s", buf.String())
	}
}

func TestRunNoShardReachable(t *testing.T) {
	for _, k := range []string{"SKYGRID_SHARD_0_DSN", "SKYGRID_SHARD_1_DSN", "SKYGRID_SHARD_2_DSN", "SKYGRID_SHARD_3_DSN"} {
		t.Setenv(k, "postgres://u:p@127.0.0.1:1/skygrid?connect_timeout=1")
	}
	var buf bytes.Buffer
	if code := run(context.Background(), []string{"-config", "../../config/skygrid.yaml", "-once"}, &buf); code != 1 {
		t.Fatalf("exit code %d, want 1\n%s", code, buf.String())
	}
	if strings.Contains(buf.String(), ":skygrid@") {
		t.Errorf("log leaks a DSN password:\n%s", buf.String())
	}
}
