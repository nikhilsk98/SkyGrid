package sim

import (
	"context"
	"sync"
	"time"

	"github.com/nikhilsk98/SkyGrid/internal/grid"
)

// Status values recorded in requests.csv. The first four are the
// coordinator's status strings; the last two are produced by the simulator.
const (
	StatusReserved       = "RESERVED"
	StatusConflict       = "CONFLICT"
	StatusUnavailable    = "UNAVAILABLE"
	StatusInvalid        = "INVALID"
	StatusDropped        = "DROPPED"         // no free worker when the tick fired; never sent
	StatusTransportError = "TRANSPORT_ERROR" // no HTTP response (refused, timeout, bad body)
)

// Planned is one request as sent: the generated Item plus when and for
// which slot.
type Planned struct {
	Seq           int
	SentUnixMS    int64
	RequestedSlot int64
	Item
}

// Response is what a Sender learned from one request.
type Response struct {
	HTTPCode   int
	Status     string
	StartSlot  int64
	Attempts   int
	CrossShard bool
	TxnID      string
	Error      string // transport error or the coordinator's reason
}

// Record is one row of requests.csv.
type Record struct {
	Planned
	Response
	Latency time.Duration
}

// Sender sends one request. Implementations must be safe for concurrent use.
type Sender interface {
	Send(ctx context.Context, p Planned) Response
}

// RunConfig controls the open-loop runner.
type RunConfig struct {
	Rate         float64       // offered requests per second
	Duration     time.Duration // how long to offer load
	Workers      int           // maximum requests in flight
	LeadSlots    int64         // start_slot = current slot + LeadSlots
	SlotDuration time.Duration
	Clock        func() time.Time // nil means time.Now
}

// Run offers load open-loop: a ticker fires Rate times per second for
// Duration. On each tick the next Item is generated and, if a worker is
// free, sent; if every worker is busy the request is recorded as DROPPED and
// not queued, so a slow server never slows the offered load.
//
// Run waits for in-flight requests to finish and returns every record in
// sequence order.
func Run(ctx context.Context, cfg RunConfig, w *Workload, s Sender) []Record {
	clock := cfg.Clock
	if clock == nil {
		clock = time.Now
	}
	interval := time.Duration(float64(time.Second) / cfg.Rate)
	if interval <= 0 {
		interval = time.Nanosecond
	}
	total := int(cfg.Rate * cfg.Duration.Seconds())

	records := make([]Record, total)
	free := make(chan struct{}, cfg.Workers) // one token per busy worker
	var wg sync.WaitGroup

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	sent := 0
loop:
	for sent < total {
		select {
		case <-ctx.Done():
			break loop
		case <-ticker.C:
		}
		now := clock()
		slot, _ := grid.SlotAt(now, cfg.SlotDuration)
		p := Planned{Seq: sent + 1, SentUnixMS: now.UnixMilli(), RequestedSlot: slot + cfg.LeadSlots, Item: w.Next()}
		i := sent
		sent++

		select {
		case free <- struct{}{}:
			wg.Go(func() {
				defer func() { <-free }()
				start := time.Now()
				resp := s.Send(ctx, p)
				records[i] = Record{Planned: p, Response: resp, Latency: time.Since(start)}
			})
		default:
			records[i] = Record{Planned: p, Response: Response{Status: StatusDropped}}
		}
	}
	wg.Wait()
	return records[:sent]
}
