package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"testing"
)

func TestLoad(t *testing.T) {
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	path := ConfigFlag(fs)
	cfg, err := Load(fs, []string{"-config", "../../config/skygrid.yaml"}, path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Coordinator.ID != "coord-1" {
		t.Errorf("coordinator.id = %q", cfg.Coordinator.ID)
	}
}

func TestLoadErrors(t *testing.T) {
	tests := map[string][]string{
		"missing file": {"-config", "does/not/exist.yaml"},
		"extra args":   {"-config", "../../config/skygrid.yaml", "extra"},
		"bad flag":     {"-nope"},
	}
	for name, args := range tests {
		fs := flag.NewFlagSet("test", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		if _, err := Load(fs, args, ConfigFlag(fs)); err == nil {
			t.Errorf("%s: Load succeeded", name)
		}
	}
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	if _, err := Load(fs, []string{"-h"}, ConfigFlag(fs)); !errors.Is(err, flag.ErrHelp) {
		t.Errorf("-h: err = %v, want flag.ErrHelp", err)
	}
}

func TestNewLoggerTagsBinary(t *testing.T) {
	var buf bytes.Buffer
	NewLogger(&buf, "checker").Info("hello")
	var rec map[string]any
	if err := json.Unmarshal(buf.Bytes(), &rec); err != nil {
		t.Fatalf("not JSON: %q", buf.String())
	}
	if rec["binary"] != "checker" || rec["msg"] != "hello" {
		t.Errorf("record = %v", rec)
	}
}
