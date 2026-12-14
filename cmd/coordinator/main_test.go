package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

const repoConfig = "../../config/skygrid.yaml"

func TestCheckConfig(t *testing.T) {
	var stdout, logs bytes.Buffer
	if code := run(context.Background(), []string{"-config", repoConfig, "-check-config"}, &stdout, &logs); code != 0 {
		t.Fatalf("exit code %d, log:\n%s", code, logs.String())
	}
	out := stdout.String()
	for _, want := range []string{`"id": "coord-1"`, `"max_future_slots": 3600`, `"request_timeout_ms": 5000`, `skygrid:xxxxx@localhost:5450`} {
		if !strings.Contains(out, want) {
			t.Errorf("config output missing %s:\n%s", want, out)
		}
	}
	if strings.Contains(out, ":skygrid@") {
		t.Errorf("output leaks a DSN password:\n%s", out)
	}
}

func TestRunBadConfig(t *testing.T) {
	var buf bytes.Buffer
	if code := run(context.Background(), []string{"-config", "missing.yaml"}, io.Discard, &buf); code != 1 {
		t.Errorf("exit code %d, want 1", code)
	}
}

func TestRunFailsFastWhenNoShardReachable(t *testing.T) {
	// Port 1 on localhost refuses connections immediately.
	for i := range 4 {
		t.Setenv(fmt.Sprintf("SKYGRID_SHARD_%d_DSN", i), "postgres://u:p@127.0.0.1:1/skygrid?connect_timeout=2")
	}
	var logs bytes.Buffer
	if code := run(context.Background(), []string{"-config", repoConfig}, io.Discard, &logs); code != 1 {
		t.Fatalf("exit code %d, want 1; log:\n%s", code, logs.String())
	}
	if !strings.Contains(logs.String(), "no shard is reachable") || !strings.Contains(logs.String(), `"shard":0`) {
		t.Errorf("log does not explain the failure:\n%s", logs.String())
	}
}

func TestServeShutsDownOnCancel(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	go func() { done <- serve(ctx, slog.New(slog.NewTextHandler(io.Discard, nil)), ln, handler, time.Second) }()

	resp, err := http.Get("http://" + ln.Addr().String() + "/health")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("status = %d", resp.StatusCode)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("serve returned %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("serve did not stop after cancel")
	}
}
