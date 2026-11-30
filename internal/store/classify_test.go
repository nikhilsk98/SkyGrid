package store

import (
	"context"
	"errors"
	"fmt"
	"io"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestClassifyLockTimeout(t *testing.T) {
	for _, code := range []string{"55P03", "40P01"} {
		err := classify(context.Background(), 2, &pgconn.PgError{Code: code})
		if !errors.Is(err, ErrLockTimeout) {
			t.Errorf("code %s: got %v, want ErrLockTimeout", code, err)
		}
		var se *ShardError
		if errors.As(err, &se) {
			t.Errorf("code %s: lock timeout must not be a ShardError", code)
		}
	}
}

func TestClassifyTaken(t *testing.T) {
	tests := []struct {
		detail string
		cell   int
		slot   int64
	}{
		{"Key (cell_id, time_slot)=(4580, 1795000216) already exists.", 4580, 1795000216},
		{"Key (cell_id, time_slot)=(0, 7) already exists.", 0, 7},
		{"something unexpected", 0, 0},
		{"", 0, 0},
	}
	for _, tt := range tests {
		err := classify(context.Background(), 0, &pgconn.PgError{Code: "23505", Detail: tt.detail})
		var taken *TakenError
		if !errors.As(err, &taken) {
			t.Fatalf("detail %q: got %v, want *TakenError", tt.detail, err)
		}
		if taken.CellID != tt.cell || taken.TimeSlot != tt.slot {
			t.Errorf("detail %q: got cell %d slot %d, want %d %d", tt.detail, taken.CellID, taken.TimeSlot, tt.cell, tt.slot)
		}
	}
}

func TestClassifyShardError(t *testing.T) {
	tests := []error{
		&pgconn.PgError{Code: "42P01"}, // undefined_table
		io.ErrUnexpectedEOF,
		errors.New("dial tcp: connection refused"),
		fmt.Errorf("wrapped: %w", &pgconn.PgError{Code: "08006"}),
	}
	for _, in := range tests {
		err := classify(context.Background(), 3, in)
		var se *ShardError
		if !errors.As(err, &se) {
			t.Fatalf("%v: got %T, want *ShardError", in, err)
		}
		if se.ShardID != 3 || !errors.Is(err, in) {
			t.Errorf("%v: shard %d, unwrap lost cause: %v", in, se.ShardID, err)
		}
	}
}

func TestClassifyContextErrorsUnwrapped(t *testing.T) {
	if err := classify(context.Background(), 0, fmt.Errorf("x: %w", context.DeadlineExceeded)); err != context.DeadlineExceeded { //nolint:errorlint // must be the bare sentinel
		t.Errorf("deadline: got %v", err)
	}
	if err := classify(context.Background(), 0, fmt.Errorf("x: %w", context.Canceled)); err != context.Canceled { //nolint:errorlint // must be the bare sentinel
		t.Errorf("canceled: got %v", err)
	}
	// A canceled caller context wins even if pgx reports something else.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := classify(ctx, 0, &pgconn.PgError{Code: "57014"}); err != context.Canceled { //nolint:errorlint // must be the bare sentinel
		t.Errorf("canceled ctx: got %v", err)
	}
	if err := classify(context.Background(), 0, nil); err != nil {
		t.Errorf("nil: got %v", err)
	}
}

func TestReserveUnknownShard(t *testing.T) {
	p := &Postgres{pools: map[int]*pgxpool.Pool{1: nil}}
	err := p.Reserve(context.Background(), 9, Request{})
	var se *ShardError
	if !errors.As(err, &se) || se.ShardID != 9 {
		t.Errorf("unknown shard: got %v", err)
	}
	err = p.Reserve(context.Background(), 1, Request{})
	if !errors.As(err, &se) || !errors.Is(err, errNotConnected) {
		t.Errorf("unconnected shard: got %v", err)
	}
}
