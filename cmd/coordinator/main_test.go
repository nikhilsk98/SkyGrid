package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestRunDefaultConfig(t *testing.T) {
	var buf bytes.Buffer
	if code := run(context.Background(), []string{"-config", "../../config/skygrid.yaml"}, &buf); code != 0 {
		t.Fatalf("exit code %d, log:\n%s", code, buf.String())
	}
	out := buf.String()
	for _, want := range []string{`"binary":"coordinator"`, `"msg":"starting"`, `"id":"coord-1"`, `"regions":20`, `skygrid:xxxxx@localhost:5450`} {
		if !strings.Contains(out, want) {
			t.Errorf("startup log missing %s:\n%s", want, out)
		}
	}
	if strings.Contains(out, ":skygrid@") {
		t.Errorf("log leaks a DSN password:\n%s", out)
	}
}

func TestRunBadConfig(t *testing.T) {
	var buf bytes.Buffer
	if code := run(context.Background(), []string{"-config", "missing.yaml"}, &buf); code != 1 {
		t.Errorf("exit code %d, want 1", code)
	}
}

func TestHealthHandler(t *testing.T) {
	srv := httptest.NewServer(newMux())
	defer srv.Close()

	resp, err := http.Get(srv.URL + "/health")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("status = %d", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q", ct)
	}
	var body map[string]string
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil || body["status"] != "ok" || len(body) != 1 {
		t.Errorf("body = %v, %v", body, err)
	}

	post, err := http.Post(srv.URL+"/health", "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	post.Body.Close()
	if post.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("POST /health status = %d, want 405", post.StatusCode)
	}
}

func TestServeShutsDownOnCancel(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- serve(ctx, slog.New(slog.NewTextHandler(io.Discard, nil)), ln) }()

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
