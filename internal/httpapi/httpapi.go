// Package httpapi serves the coordinator's HTTP API from docs/api.md:
// POST /reserve and GET /health (and GET /metrics when mounted). It only translates between JSON and
// internal/reserve; it holds no reservation logic.
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/nikhilsk98/SkyGrid/internal/grid"
	"github.com/nikhilsk98/SkyGrid/internal/reserve"
)

// maxBodyBytes limits a request body to 1 MB.
const maxBodyBytes = 1 << 20

// healthTimeout bounds the metadata ping behind GET /health.
const healthTimeout = time.Second

// Status strings used in every response body.
const (
	StatusReserved    = "RESERVED"
	StatusConflict    = "CONFLICT"
	StatusUnavailable = "UNAVAILABLE"
	StatusInvalid     = "INVALID"
)

// Reserver runs one reservation. *reserve.Service implements it.
type Reserver interface {
	Reserve(ctx context.Context, req reserve.Request) reserve.Result
}

// Pinger checks a dependency for GET /health. *metadata.Client implements it.
type Pinger interface {
	Ping(ctx context.Context) error
}

// ReserveRequest is the POST /reserve body. Pointer fields let us tell a
// missing field from a zero value.
type ReserveRequest struct {
	DroneID   *int      `json:"drone_id"`
	From      *PointDTO `json:"from"`
	To        *PointDTO `json:"to"`
	StartSlot *int64    `json:"start_slot"`
}

// PointDTO is a grid coordinate in JSON.
type PointDTO struct {
	X *int `json:"x"`
	Y *int `json:"y"`
}

// ReservedResponse is the 200 body.
type ReservedResponse struct {
	Status     string `json:"status"`
	TxnID      string `json:"txn_id"`
	StartSlot  int64  `json:"start_slot"`
	EndSlot    int64  `json:"end_slot"`
	PathLength int    `json:"path_length"`
	Shards     []int  `json:"shards"`
	CrossShard bool   `json:"cross_shard"`
	Attempts   int    `json:"attempts"`
}

// ConflictResponse is the 409 body.
type ConflictResponse struct {
	Status   string `json:"status"`
	TxnID    string `json:"txn_id"`
	Attempts int    `json:"attempts"`
	Reason   string `json:"reason"`
}

// ErrorResponse is the 400 and 503 body.
type ErrorResponse struct {
	Status string `json:"status"`
	Reason string `json:"reason"`
}

// healthResponse is the GET /health body.
type healthResponse struct {
	Status string `json:"status"`
	Reason string `json:"reason,omitempty"`
}

// Handler serves the coordinator API.
type Handler struct {
	svc    Reserver
	health Pinger
	log    *slog.Logger
	mux    *http.ServeMux
}

// NewHandler returns the HTTP handler for the coordinator.
func NewHandler(svc Reserver, health Pinger, log *slog.Logger) *Handler {
	h := &Handler{svc: svc, health: health, log: log, mux: http.NewServeMux()}
	h.mux.HandleFunc("/reserve", onlyMethod(http.MethodPost, h.handleReserve))
	h.mux.HandleFunc("/health", onlyMethod(http.MethodGet, h.handleHealth))
	h.mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusNotFound, ErrorResponse{Status: StatusInvalid, Reason: "not found"})
	})
	return h
}

// Handle mounts an extra GET endpoint, e.g. GET /metrics.
func (h *Handler) Handle(pattern string, handler http.Handler) {
	h.mux.HandleFunc(pattern, onlyMethod(http.MethodGet, handler.ServeHTTP))
}

// ServeHTTP implements http.Handler.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.mux.ServeHTTP(w, r)
}

// onlyMethod answers 405 with an Allow header (and a JSON body) for any
// method other than method. GET handlers also accept HEAD, like net/http.
func onlyMethod(method string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		allowed := r.Method == method || (method == http.MethodGet && r.Method == http.MethodHead)
		if !allowed {
			w.Header().Set("Allow", method)
			writeJSON(w, http.StatusMethodNotAllowed, ErrorResponse{
				Status: StatusInvalid, Reason: fmt.Sprintf("method %s not allowed; use %s", r.Method, method)})
			return
		}
		next(w, r)
	}
}

func (h *Handler) handleReserve(w http.ResponseWriter, r *http.Request) {
	req, err := decodeReserve(w, r)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, ErrorResponse{Status: StatusInvalid, Reason: err.Error()})
		return
	}
	res := h.svc.Reserve(r.Context(), req)
	switch res.Outcome {
	case reserve.Reserved:
		writeJSON(w, http.StatusOK, ReservedResponse{
			Status:     StatusReserved,
			TxnID:      res.TxnID,
			StartSlot:  res.StartSlot,
			EndSlot:    res.EndSlot,
			PathLength: res.PathLength,
			Shards:     res.Shards,
			CrossShard: res.CrossShard,
			Attempts:   res.Attempts,
		})
	case reserve.Conflict:
		writeJSON(w, http.StatusConflict, ConflictResponse{
			Status: StatusConflict, TxnID: res.TxnID, Attempts: res.Attempts, Reason: res.Reason})
	case reserve.Invalid:
		writeJSON(w, http.StatusBadRequest, ErrorResponse{Status: StatusInvalid, Reason: res.Reason})
	default: // reserve.Unavailable
		writeJSON(w, http.StatusServiceUnavailable, ErrorResponse{Status: StatusUnavailable, Reason: res.Reason})
	}
}

// decodeReserve reads and checks the POST /reserve body. Range checks
// (coordinates, start_slot window) are left to the reserve service.
func decodeReserve(w http.ResponseWriter, r *http.Request) (reserve.Request, error) {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	dec.DisallowUnknownFields()
	var body ReserveRequest
	if err := dec.Decode(&body); err != nil {
		if errors.Is(err, io.EOF) {
			return reserve.Request{}, errors.New("request body is empty")
		}
		return reserve.Request{}, err
	}
	if dec.More() {
		return reserve.Request{}, errors.New("request body must be a single JSON object")
	}
	switch {
	case body.DroneID == nil:
		return reserve.Request{}, errors.New("drone_id is required")
	case body.StartSlot == nil:
		return reserve.Request{}, errors.New("start_slot is required")
	}
	from, err := body.From.point("from")
	if err != nil {
		return reserve.Request{}, err
	}
	to, err := body.To.point("to")
	if err != nil {
		return reserve.Request{}, err
	}
	return reserve.Request{DroneID: *body.DroneID, From: from, To: to, StartSlot: *body.StartSlot}, nil
}

func (p *PointDTO) point(name string) (grid.Point, error) {
	switch {
	case p == nil:
		return grid.Point{}, fmt.Errorf("%s is required", name)
	case p.X == nil:
		return grid.Point{}, fmt.Errorf("%s.x is required", name)
	case p.Y == nil:
		return grid.Point{}, fmt.Errorf("%s.y is required", name)
	}
	return grid.Point{X: *p.X, Y: *p.Y}, nil
}

func (h *Handler) handleHealth(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), healthTimeout)
	defer cancel()
	if err := h.health.Ping(ctx); err != nil {
		h.log.Warn("health check failed", slog.Any("error", err))
		writeJSON(w, http.StatusServiceUnavailable, healthResponse{Status: "unavailable", Reason: "metadata db unreachable"})
		return
	}
	writeJSON(w, http.StatusOK, healthResponse{Status: "ok"})
}

// writeJSON writes v as the JSON body with the given status code.
func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	// An encode error means the client went away; nothing useful to do.
	_ = json.NewEncoder(w).Encode(v)
}
