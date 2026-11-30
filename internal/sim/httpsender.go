package sim

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// HTTPSender posts requests to a coordinator's /reserve endpoint.
type HTTPSender struct {
	client *http.Client
	url    string
}

// NewHTTPSender returns a sender for baseURL (e.g. http://localhost:8080)
// that keeps up to workers idle connections alive and gives up on a request
// after timeout.
func NewHTTPSender(baseURL string, workers int, timeout time.Duration) *HTTPSender {
	transport := &http.Transport{
		Proxy:               http.ProxyFromEnvironment,
		MaxIdleConns:        workers,
		MaxIdleConnsPerHost: workers,
		IdleConnTimeout:     90 * time.Second,
	}
	return &HTTPSender{
		client: &http.Client{Transport: transport, Timeout: timeout},
		url:    strings.TrimRight(baseURL, "/") + "/reserve",
	}
}

type point struct {
	X int `json:"x"`
	Y int `json:"y"`
}

type reserveBody struct {
	DroneID   int   `json:"drone_id"`
	From      point `json:"from"`
	To        point `json:"to"`
	StartSlot int64 `json:"start_slot"`
}

// responseBody is a lenient union of every response shape in docs/api.md.
type responseBody struct {
	Status     string `json:"status"`
	TxnID      string `json:"txn_id"`
	StartSlot  int64  `json:"start_slot"`
	Attempts   int    `json:"attempts"`
	CrossShard bool   `json:"cross_shard"`
	Reason     string `json:"reason"`
}

// Send implements Sender.
func (h *HTTPSender) Send(ctx context.Context, p Planned) Response {
	body, err := json.Marshal(reserveBody{
		DroneID:   p.DroneID,
		From:      point{p.From.X, p.From.Y},
		To:        point{p.To.X, p.To.Y},
		StartSlot: p.RequestedSlot,
	})
	if err != nil {
		return Response{Status: StatusTransportError, Error: err.Error()}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, h.url, bytes.NewReader(body))
	if err != nil {
		return Response{Status: StatusTransportError, Error: err.Error()}
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := h.client.Do(req)
	if err != nil {
		return Response{Status: StatusTransportError, Error: err.Error()}
	}
	defer resp.Body.Close()

	var rb responseBody
	if err := json.NewDecoder(resp.Body).Decode(&rb); err != nil {
		return Response{HTTPCode: resp.StatusCode, Status: StatusTransportError, Error: fmt.Sprintf("decode response: %v", err)}
	}
	return Response{
		HTTPCode:   resp.StatusCode,
		Status:     rb.Status,
		StartSlot:  rb.StartSlot,
		Attempts:   rb.Attempts,
		CrossShard: rb.CrossShard,
		TxnID:      rb.TxnID,
		Error:      rb.Reason,
	}
}
