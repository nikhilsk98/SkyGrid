package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/nikhilsk98/SkyGrid/internal/grid"
	"github.com/nikhilsk98/SkyGrid/internal/reserve"
)

// fakeReserver returns a fixed result and remembers the last request.
type fakeReserver struct {
	res  reserve.Result
	last reserve.Request
	n    int
}

func (f *fakeReserver) Reserve(_ context.Context, req reserve.Request) reserve.Result {
	f.last = req
	f.n++
	return f.res
}

type fakePinger struct{ err error }

func (f fakePinger) Ping(context.Context) error { return f.err }

const validBody = `{"drone_id":57,"from":{"x":3,"y":10},"to":{"x":80,"y":62},"start_slot":1795000100}`

func newServer(t *testing.T, res reserve.Result, pingErr error) (*httptest.Server, *fakeReserver) {
	t.Helper()
	fr := &fakeReserver{res: res}
	srv := httptest.NewServer(NewHandler(fr, fakePinger{err: pingErr}, slog.New(slog.NewTextHandler(io.Discard, nil))))
	t.Cleanup(srv.Close)
	return srv, fr
}

// do sends a request and returns the status, headers and decoded body.
func do(t *testing.T, method, url, body string) (int, http.Header, map[string]any) {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), method, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); ct != "application/json" {
		t.Errorf("%s %s: Content-Type %q", method, url, ct)
	}
	var out map[string]any
	if method != http.MethodHead {
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			t.Fatalf("%s %s: decode body: %v", method, url, err)
		}
	}
	return resp.StatusCode, resp.Header, out
}

func keys(m map[string]any) []string {
	var k []string
	for key := range m {
		k = append(k, key)
	}
	sort.Strings(k)
	return k
}

func TestReserve200(t *testing.T) {
	srv, fr := newServer(t, reserve.Result{
		Outcome: reserve.Reserved, TxnID: "coord-1-1-000001", StartSlot: 1795000102, EndSlot: 1795000231,
		PathLength: 130, Shards: []int{0}, Attempts: 3,
	}, nil)
	code, _, body := do(t, http.MethodPost, srv.URL+"/reserve", validBody)
	if code != http.StatusOK || body["status"] != StatusReserved || body["attempts"] != 3.0 {
		t.Fatalf("got %d %v", code, body)
	}
	want := []string{"attempts", "cross_shard", "end_slot", "path_length", "shards", "start_slot", "status", "txn_id"}
	if got := keys(body); !reflect.DeepEqual(got, want) {
		t.Errorf("keys %v, want %v", got, want)
	}
	wantReq := reserve.Request{DroneID: 57, From: grid.Point{X: 3, Y: 10}, To: grid.Point{X: 80, Y: 62}, StartSlot: 1795000100}
	if fr.last != wantReq {
		t.Errorf("service got %+v", fr.last)
	}
}

func TestReserve409(t *testing.T) {
	srv, _ := newServer(t, reserve.Result{Outcome: reserve.Conflict, TxnID: "x", Attempts: 5, Reason: "cell 1 slot 2 already reserved"}, nil)
	code, _, body := do(t, http.MethodPost, srv.URL+"/reserve", validBody)
	if code != http.StatusConflict || body["status"] != StatusConflict || body["reason"] != "cell 1 slot 2 already reserved" {
		t.Fatalf("got %d %v", code, body)
	}
	if got := keys(body); !reflect.DeepEqual(got, []string{"attempts", "reason", "status", "txn_id"}) {
		t.Errorf("keys %v", got)
	}
}

func TestReserve503(t *testing.T) {
	srv, _ := newServer(t, reserve.Result{Outcome: reserve.Unavailable, Reason: "shard 0 unreachable", Attempts: 5}, nil)
	code, _, body := do(t, http.MethodPost, srv.URL+"/reserve", validBody)
	if code != http.StatusServiceUnavailable || body["status"] != StatusUnavailable || body["reason"] != "shard 0 unreachable" {
		t.Fatalf("got %d %v", code, body)
	}
	if got := keys(body); !reflect.DeepEqual(got, []string{"reason", "status"}) {
		t.Errorf("keys %v", got)
	}
}

func TestReserve400FromService(t *testing.T) {
	srv, _ := newServer(t, reserve.Result{Outcome: reserve.Invalid, Reason: "to.x out of range"}, nil)
	code, _, body := do(t, http.MethodPost, srv.URL+"/reserve", validBody)
	if code != http.StatusBadRequest || body["status"] != StatusInvalid || body["reason"] != "to.x out of range" {
		t.Fatalf("got %d %v", code, body)
	}
}

func TestReserve400BadBodies(t *testing.T) {
	tests := map[string]string{
		"unknown field":    `{"drone_id":1,"from":{"x":0,"y":0},"to":{"x":1,"y":1},"start_slot":5,"priority":1}`,
		"unknown in point": `{"drone_id":1,"from":{"x":0,"y":0,"z":1},"to":{"x":1,"y":1},"start_slot":5}`,
		"empty":            ``,
		"not json":         `hello`,
		"wrong type":       `{"drone_id":"one","from":{"x":0,"y":0},"to":{"x":1,"y":1},"start_slot":5}`,
		"missing drone":    `{"from":{"x":0,"y":0},"to":{"x":1,"y":1},"start_slot":5}`,
		"missing to":       `{"drone_id":1,"from":{"x":0,"y":0},"start_slot":5}`,
		"missing from.y":   `{"drone_id":1,"from":{"x":0},"to":{"x":1,"y":1},"start_slot":5}`,
		"missing slot":     `{"drone_id":1,"from":{"x":0,"y":0},"to":{"x":1,"y":1}}`,
		"two objects":      validBody + validBody,
		"too large":        `{"drone_id":1,"pad":"` + strings.Repeat("a", maxBodyBytes) + `"}`,
	}
	for name, body := range tests {
		t.Run(name, func(t *testing.T) {
			srv, fr := newServer(t, reserve.Result{Outcome: reserve.Reserved}, nil)
			code, _, out := do(t, http.MethodPost, srv.URL+"/reserve", body)
			if code != http.StatusBadRequest || out["status"] != StatusInvalid || out["reason"] == "" {
				t.Errorf("got %d %v", code, out)
			}
			if fr.n != 0 {
				t.Error("service called for a bad body")
			}
		})
	}
}

func TestMethodNotAllowed(t *testing.T) {
	srv, _ := newServer(t, reserve.Result{}, nil)
	tests := []struct{ method, path, allow string }{
		{http.MethodGet, "/reserve", "POST"},
		{http.MethodPut, "/reserve", "POST"},
		{http.MethodPost, "/health", "GET"},
		{http.MethodDelete, "/health", "GET"},
	}
	for _, tt := range tests {
		code, hdr, _ := do(t, tt.method, srv.URL+tt.path, "")
		if code != http.StatusMethodNotAllowed || hdr.Get("Allow") != tt.allow {
			t.Errorf("%s %s: got %d Allow=%q", tt.method, tt.path, code, hdr.Get("Allow"))
		}
	}
}

func TestNotFound(t *testing.T) {
	srv, _ := newServer(t, reserve.Result{}, nil)
	if code, _, _ := do(t, http.MethodGet, srv.URL+"/nope", ""); code != http.StatusNotFound {
		t.Errorf("got %d", code)
	}
}

func TestHealth(t *testing.T) {
	srv, _ := newServer(t, reserve.Result{}, nil)
	code, _, body := do(t, http.MethodGet, srv.URL+"/health", "")
	if code != http.StatusOK || !reflect.DeepEqual(body, map[string]any{"status": "ok"}) {
		t.Errorf("got %d %v", code, body)
	}

	srv, _ = newServer(t, reserve.Result{}, errors.New("down"))
	code, _, body = do(t, http.MethodGet, srv.URL+"/health", "")
	want := map[string]any{"status": "unavailable", "reason": "metadata db unreachable"}
	if code != http.StatusServiceUnavailable || !reflect.DeepEqual(body, want) {
		t.Errorf("got %d %v", code, body)
	}
}

// docExample returns the first ```json block after the line starting with
// heading in docs/api.md.
func docExample(t *testing.T, heading string) []byte {
	t.Helper()
	doc, err := os.ReadFile("../../docs/api.md")
	if err != nil {
		t.Fatal(err)
	}
	_, after, ok := bytes.Cut(doc, []byte("\n"+heading))
	if !ok {
		t.Fatalf("heading %q not found in docs/api.md", heading)
	}
	_, after, ok = bytes.Cut(after, []byte("```json\n"))
	if !ok {
		t.Fatalf("no json block after %q", heading)
	}
	block, _, ok := bytes.Cut(after, []byte("```"))
	if !ok {
		t.Fatalf("unterminated json block after %q", heading)
	}
	return block
}

// decodeStrict decodes data into v, rejecting unknown fields, and checks
// that re-encoding v gives back exactly the same set of keys, so neither the
// doc nor the struct has a field the other lacks.
func decodeStrict(t *testing.T, name string, data []byte, v any) {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		t.Fatalf("%s: docs/api.md example does not decode: %v\n%s", name, err, data)
	}
	var docKeys, codeKeys map[string]any
	_ = json.Unmarshal(data, &docKeys)
	enc, _ := json.Marshal(v)
	_ = json.Unmarshal(enc, &codeKeys)
	if !reflect.DeepEqual(keys(docKeys), keys(codeKeys)) {
		t.Errorf("%s: doc keys %v, code keys %v", name, keys(docKeys), keys(codeKeys))
	}
}

func TestDocExamplesMatchCode(t *testing.T) {
	var req ReserveRequest
	decodeStrict(t, "request", docExample(t, "### Request"), &req)

	var ok ReservedResponse
	decodeStrict(t, "200", docExample(t, "### 200 OK"), &ok)
	if ok.Status != StatusReserved || ok.Attempts != 3 || ok.PathLength != 130 ||
		ok.EndSlot != ok.StartSlot+int64(ok.PathLength)-1 {
		t.Errorf("200 example inconsistent: %+v", ok)
	}

	var conflict ConflictResponse
	decodeStrict(t, "409", docExample(t, "### 409 Conflict"), &conflict)
	if conflict.Status != StatusConflict || conflict.Attempts != 5 || conflict.Reason == "" {
		t.Errorf("409 example: %+v", conflict)
	}

	var unavailable ErrorResponse
	decodeStrict(t, "503", docExample(t, "### 503 Service Unavailable"), &unavailable)
	if unavailable.Status != StatusUnavailable {
		t.Errorf("503 example: %+v", unavailable)
	}

	var invalid ErrorResponse
	decodeStrict(t, "400", docExample(t, "### 400 Bad Request"), &invalid)
	if invalid.Status != StatusInvalid {
		t.Errorf("400 example: %+v", invalid)
	}
}
