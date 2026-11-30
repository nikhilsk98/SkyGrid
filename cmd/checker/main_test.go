package main

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"

	"github.com/nikhilsk98/SkyGrid/internal/checker"
)

func TestRunBadConfig(t *testing.T) {
	var buf bytes.Buffer
	if code := run(context.Background(), []string{"-config", "missing.yaml"}, io.Discard, &buf); code != checker.ExitError {
		t.Errorf("exit code %d, want %d", code, checker.ExitError)
	}
	if !strings.Contains(buf.String(), `"level":"ERROR"`) {
		t.Errorf("missing error log:\n%s", buf.String())
	}
}

func TestRunUnreachableShardIsExit2(t *testing.T) {
	t.Setenv("SKYGRID_METADATA_DSN", "postgres://u:p@127.0.0.1:1/skygrid?connect_timeout=2")
	var buf bytes.Buffer
	if code := run(context.Background(), []string{"-config", "../../config/skygrid.yaml"}, io.Discard, &buf); code != checker.ExitError {
		t.Errorf("exit code %d, want %d\n%s", code, checker.ExitError, buf.String())
	}
	if strings.Contains(buf.String(), ":p@") {
		t.Errorf("log leaks a password:\n%s", buf.String())
	}
}
