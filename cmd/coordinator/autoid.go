package main

import "strings"

// AutoID is the coordinator ID value that asks the coordinator to derive its
// ID from the host name. Replicas of one service share their environment, so
// a fixed ID would make every replica claim the same identity.
const AutoID = "auto"

// resolveID returns id unchanged unless it is AutoID; then it builds
// "c-<hostname>" with every character outside [A-Za-z0-9_-] replaced by '-'
// and the result cut to maxLen.
func resolveID(id string, hostname func() (string, error), maxLen int) string {
	if id != AutoID {
		return id
	}
	h, err := hostname()
	if err != nil || h == "" {
		h = "unknown"
	}
	out := []rune("c-")
	for _, r := range h {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			out = append(out, r)
		} else {
			out = append(out, '-')
		}
	}
	s := strings.TrimRight(string(out), "-")
	if len(s) > maxLen {
		s = s[:maxLen]
	}
	return s
}
