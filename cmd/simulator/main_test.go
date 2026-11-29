package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestRunDefaultConfig(t *testing.T) {
	var buf bytes.Buffer
	if code := run([]string{"-config", "../../config/skygrid.yaml"}, &buf); code != 0 {
		t.Fatalf("exit code %d, log:\n%s", code, buf.String())
	}
	out := buf.String()
	if !strings.Contains(out, `"binary":"simulator"`) || !strings.Contains(out, `"msg":"starting"`) {
		t.Errorf("missing startup log:\n%s", out)
	}
	if strings.Contains(out, ":skygrid@") {
		t.Errorf("log leaks a DSN password:\n%s", out)
	}
}

func TestRunBadConfig(t *testing.T) {
	var buf bytes.Buffer
	if code := run([]string{"-config", "missing.yaml"}, &buf); code != 1 {
		t.Errorf("exit code %d, want 1", code)
	}
	if !strings.Contains(buf.String(), `"level":"ERROR"`) {
		t.Errorf("missing error log:\n%s", buf.String())
	}
}
