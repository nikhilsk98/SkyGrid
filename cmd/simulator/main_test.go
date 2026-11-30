package main

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/nikhilsk98/SkyGrid/internal/sim"
)

func TestRunBadConfig(t *testing.T) {
	var buf bytes.Buffer
	if code := run(context.Background(), []string{"-config", "missing.yaml"}, io.Discard, &buf); code != 1 {
		t.Errorf("exit code %d, want 1", code)
	}
	if !strings.Contains(buf.String(), `"level":"ERROR"`) {
		t.Errorf("missing error log:\n%s", buf.String())
	}
}

func TestRunAgainstFakeCoordinator(t *testing.T) {
	var n atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			StartSlot int64 `json:"start_slot"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "application/json")
		if n.Add(1)%2 == 0 {
			w.WriteHeader(http.StatusConflict)
			_, _ = io.WriteString(w, `{"status":"CONFLICT","txn_id":"t","attempts":5,"reason":"cell 1 slot 2 already reserved"}`)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status": "RESERVED", "txn_id": "t", "start_slot": body.StartSlot + 1, "end_slot": body.StartSlot + 9,
			"path_length": 9, "shards": []int{0}, "cross_shard": false, "attempts": 2,
		})
	}))
	defer srv.Close()

	out := filepath.Join(t.TempDir(), "run1")
	var stdout, logs bytes.Buffer
	args := []string{"-config", "../../config/skygrid.yaml", "-url", srv.URL, "-rate", "40", "-duration", "500ms", "-out", out, "-hot-spot", "-seed", "5"}
	if code := run(context.Background(), args, &stdout, &logs); code != 0 {
		t.Fatalf("exit %d\n%s", code, logs.String())
	}

	f, err := os.Open(filepath.Join(out, "requests.csv"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	rows, err := csv.NewReader(f).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 21 || strings.Join(rows[0], ",") != strings.Join(sim.CSVHeader, ",") {
		t.Fatalf("csv has %d rows, header %v", len(rows), rows[0])
	}

	data, err := os.ReadFile(filepath.Join(out, "summary.json"))
	if err != nil {
		t.Fatal(err)
	}
	var s sim.Summary
	if err := json.Unmarshal(data, &s); err != nil {
		t.Fatal(err)
	}
	if s.Planned != 20 || s.Counts["RESERVED"] != 10 || s.Counts["CONFLICT"] != 10 || s.Run != "run1" {
		t.Errorf("summary %+v", s)
	}
	if s.MeanDelaySlots != 1 || s.MeanAttempts != 3.5 {
		t.Errorf("mean delay %v attempts %v", s.MeanDelaySlots, s.MeanAttempts)
	}
	if !strings.Contains(stdout.String(), "reserved 10") {
		t.Errorf("human summary:\n%s", stdout.String())
	}
}
