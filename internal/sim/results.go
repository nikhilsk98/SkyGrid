package sim

import (
	"encoding/csv"
	"fmt"
	"io"
	"math"
	"sort"
	"strconv"
	"time"
)

// CSVHeader is the header row of requests.csv.
var CSVHeader = []string{
	"seq", "sent_unix_ms", "drone_id", "from_x", "from_y", "to_x", "to_y", "hot",
	"requested_slot", "http_code", "status", "start_slot", "delay_slots", "attempts",
	"cross_shard", "latency_ms", "txn_id", "error",
}

// WriteCSV writes the header and one row per record.
func WriteCSV(w io.Writer, records []Record) error {
	cw := csv.NewWriter(w)
	if err := cw.Write(CSVHeader); err != nil {
		return err
	}
	for _, r := range records {
		startSlot, delay := "", ""
		if r.Status == StatusReserved {
			startSlot = strconv.FormatInt(r.StartSlot, 10)
			delay = strconv.FormatInt(r.StartSlot-r.RequestedSlot, 10)
		}
		httpCode, attempts, latency := "", "", ""
		if r.Status != StatusDropped {
			latency = strconv.FormatFloat(ms(r.Latency), 'f', 3, 64)
		}
		if r.HTTPCode != 0 {
			httpCode = strconv.Itoa(r.HTTPCode)
		}
		if r.Attempts != 0 {
			attempts = strconv.Itoa(r.Attempts)
		}
		row := []string{
			strconv.Itoa(r.Seq),
			strconv.FormatInt(r.SentUnixMS, 10),
			strconv.Itoa(r.DroneID),
			strconv.Itoa(r.From.X), strconv.Itoa(r.From.Y),
			strconv.Itoa(r.To.X), strconv.Itoa(r.To.Y),
			strconv.FormatBool(r.Hot),
			strconv.FormatInt(r.RequestedSlot, 10),
			httpCode,
			r.Status,
			startSlot,
			delay,
			attempts,
			strconv.FormatBool(r.CrossShard),
			latency,
			r.TxnID,
			r.Error,
		}
		if err := cw.Write(row); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}

// Latency holds latency percentiles in milliseconds.
type Latency struct {
	Count int     `json:"count"`
	P50   float64 `json:"p50_ms"`
	P95   float64 `json:"p95_ms"`
	P99   float64 `json:"p99_ms"`
	Max   float64 `json:"max_ms"`
}

// Summary is summary.json.
type Summary struct {
	Run             string         `json:"run"`
	Config          any            `json:"config"`
	StartedAt       time.Time      `json:"started_at"`
	ElapsedSec      float64        `json:"elapsed_sec"`
	Planned         int            `json:"planned"`  // ticks fired (sent + dropped)
	Sent            int            `json:"sent"`     // requests actually sent
	Answered        int            `json:"answered"` // requests that got an HTTP response
	OfferedRPS      float64        `json:"offered_rps"`
	AchievedRPS     float64        `json:"achieved_rps"` // answered / elapsed
	Counts          map[string]int `json:"counts"`
	HotRequests     int            `json:"hot_requests"`
	LatencyAll      Latency        `json:"latency_all"`      // every answered request
	LatencyReserved Latency        `json:"latency_reserved"` // RESERVED only
	MeanAttempts    float64        `json:"mean_attempts"`    // over RESERVED and CONFLICT
	MaxAttempts     int            `json:"max_attempts"`
	MeanDelaySlots  float64        `json:"mean_delay_slots"` // over RESERVED
	MaxDelaySlots   int64          `json:"max_delay_slots"`
	// RetryDistribution maps "attempts needed" to how many RESERVED or
	// CONFLICT responses needed that many attempts.
	RetryDistribution map[string]int `json:"retry_distribution"`

	// CrossShardReserved is the fraction of RESERVED answers with
	// cross_shard=true; LatencyCross / LatencySingle split RESERVED latency.
	CrossShardReserved float64 `json:"cross_shard_reserved"`
	LatencySingle      Latency `json:"latency_single_shard"`
	LatencyCross       Latency `json:"latency_cross_shard"`
}

// Summarize computes the summary of a run.
func Summarize(run string, cfg any, startedAt time.Time, elapsed time.Duration, offeredRPS float64, records []Record) Summary {
	s := Summary{
		Run:        run,
		Config:     cfg,
		StartedAt:  startedAt.UTC(),
		ElapsedSec: elapsed.Seconds(),
		Planned:    len(records),
		OfferedRPS: offeredRPS,
		Counts: map[string]int{
			StatusReserved: 0, StatusConflict: 0, StatusUnavailable: 0, StatusInvalid: 0,
			StatusDropped: 0, StatusTransportError: 0,
		},
		RetryDistribution: map[string]int{},
	}
	var all, reserved, single, cross []float64
	var attemptSum, attemptN int
	var delaySum int64
	for _, r := range records {
		s.Counts[r.Status]++
		if r.Hot {
			s.HotRequests++
		}
		if r.Status != StatusDropped {
			s.Sent++
		}
		if r.HTTPCode != 0 {
			s.Answered++
			all = append(all, ms(r.Latency))
		}
		if r.Status == StatusReserved || r.Status == StatusConflict {
			attemptSum += r.Attempts
			attemptN++
			s.MaxAttempts = max(s.MaxAttempts, r.Attempts)
			s.RetryDistribution[strconv.Itoa(r.Attempts)]++
		}
		if r.Status == StatusReserved {
			reserved = append(reserved, ms(r.Latency))
			if r.CrossShard {
				cross = append(cross, ms(r.Latency))
			} else {
				single = append(single, ms(r.Latency))
			}
			d := r.StartSlot - r.RequestedSlot
			delaySum += d
			s.MaxDelaySlots = max(s.MaxDelaySlots, d)
		}
	}
	if elapsed > 0 {
		s.AchievedRPS = round3(float64(s.Answered) / elapsed.Seconds())
	}
	if attemptN > 0 {
		s.MeanAttempts = round3(float64(attemptSum) / float64(attemptN))
	}
	if len(reserved) > 0 {
		s.MeanDelaySlots = round3(float64(delaySum) / float64(len(reserved)))
		s.CrossShardReserved = round3(float64(len(cross)) / float64(len(reserved)))
	}
	s.LatencySingle = latencyOf(single)
	s.LatencyCross = latencyOf(cross)
	s.LatencyAll = latencyOf(all)
	s.LatencyReserved = latencyOf(reserved)
	return s
}

func latencyOf(v []float64) Latency {
	sort.Float64s(v)
	return Latency{
		Count: len(v),
		P50:   round3(Percentile(v, 50)),
		P95:   round3(Percentile(v, 95)),
		P99:   round3(Percentile(v, 99)),
		Max:   round3(Percentile(v, 100)),
	}
}

// Percentile returns the p-th percentile (0 < p <= 100) of sorted using the
// nearest-rank method: the smallest value with at least p% of the values at
// or below it. It returns 0 for an empty slice.
func Percentile(sorted []float64, p float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	rank := int(math.Ceil(p / 100 * float64(len(sorted))))
	rank = min(max(rank, 1), len(sorted))
	return sorted[rank-1]
}

// HumanSummary is the short text printed at the end of a run.
func HumanSummary(s Summary) string {
	c := s.Counts
	return fmt.Sprintf(`run %s
  offered %.1f req/s, achieved %.1f req/s over %.1f s (%d planned, %d sent, %d answered)
  reserved %d  conflict %d  unavailable %d  invalid %d  dropped %d  transport errors %d  (hot %d)
  latency all      p50 %.1f  p95 %.1f  p99 %.1f  max %.1f ms
  latency reserved p50 %.1f  p95 %.1f  p99 %.1f  max %.1f ms
  attempts mean %.3f max %d, delay slots mean %.3f max %d
  cross-shard %.1f%% of reserved; p50/p99 single-shard %.1f/%.1f ms, cross-shard %.1f/%.1f ms
`,
		s.Run, s.OfferedRPS, s.AchievedRPS, s.ElapsedSec, s.Planned, s.Sent, s.Answered,
		c[StatusReserved], c[StatusConflict], c[StatusUnavailable], c[StatusInvalid], c[StatusDropped], c[StatusTransportError], s.HotRequests,
		s.LatencyAll.P50, s.LatencyAll.P95, s.LatencyAll.P99, s.LatencyAll.Max,
		s.LatencyReserved.P50, s.LatencyReserved.P95, s.LatencyReserved.P99, s.LatencyReserved.Max,
		s.MeanAttempts, s.MaxAttempts, s.MeanDelaySlots, s.MaxDelaySlots,
		100*s.CrossShardReserved, s.LatencySingle.P50, s.LatencySingle.P99, s.LatencyCross.P50, s.LatencyCross.P99)
}

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }

func round3(v float64) float64 { return math.Round(v*1000) / 1000 }
