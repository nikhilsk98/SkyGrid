package main

import (
	"errors"
	"testing"

	"github.com/nikhilsk98/SkyGrid/internal/txnid"
)

func TestResolveID(t *testing.T) {
	host := func(h string, err error) func() (string, error) {
		return func() (string, error) { return h, err }
	}
	cases := []struct {
		id, host, want string
		err            error
	}{
		{"coord-1", "ignored", "coord-1", nil},
		{"auto", "ip-10-0-1-23.ec2.internal", "c-ip-10-0-1-23-ec2-internal", nil},
		{"auto", "", "c-unknown", nil},
		{"auto", "x", "c-unknown", errors.New("boom")},
	}
	for _, c := range cases {
		got := resolveID(c.id, host(c.host, c.err), txnid.MaxCoordinatorIDLen)
		if got != c.want {
			t.Errorf("resolveID(%q, %q) = %q, want %q", c.id, c.host, got, c.want)
		}
		if err := txnid.ValidateCoordinatorID(got); err != nil {
			t.Errorf("resolveID result %q invalid: %v", got, err)
		}
	}
	long := resolveID("auto", host("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", nil), 20)
	if len(long) != 20 {
		t.Errorf("long hostname not truncated: %d chars", len(long))
	}
}
