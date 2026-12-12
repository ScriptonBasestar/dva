//go:build linux

package cirun

import "testing"

func TestLinuxThreadHeadroom(t *testing.T) {
	for _, tc := range []struct {
		load, limit string
		count, max  uint64
	}{
		{"1.00 2.00 3.00 2/123 500", "1000\n", 123, 1000},
		{"1.00 2.00 3.00 invalid 500", "1000", 0, 0},
		{"1.00 2.00 3.00 2/123 500", "0", 0, 0},
		{"", "1000", 0, 0},
	} {
		count, max := linuxThreadHeadroom(tc.load, tc.limit)
		if count != tc.count || max != tc.max {
			t.Errorf("load %q limit %q: got %d/%d, want %d/%d", tc.load, tc.limit, count, max, tc.count, tc.max)
		}
	}
}
