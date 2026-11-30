package metadata

import (
	"context"
	"testing"
)

func TestNewRejectsBadPoolSize(t *testing.T) {
	for _, n := range []int{0, -1} {
		if _, err := New(context.Background(), "postgres://u@localhost/db", n); err == nil {
			t.Errorf("pool size %d accepted", n)
		}
	}
}

func TestNewRejectsEmptyDSN(t *testing.T) {
	if _, err := New(context.Background(), "", 1); err == nil {
		t.Error("empty dsn accepted")
	}
}
