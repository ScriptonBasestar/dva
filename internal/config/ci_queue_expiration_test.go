package config

import (
	"strings"
	"testing"
)

func TestQueueExpirationRequiresBoundedFeedback(t *testing.T) {
	for _, tc := range []struct {
		name, fields string
		wantOK       bool
	}{
		{"feedback", "purpose: feedback\n      queue_expire_after: 1h", true},
		{"max", "purpose: feedback\n      queue_expire_after: 720h", true},
		{"zero", "purpose: feedback\n      queue_expire_after: 0s", false},
		{"bad", "purpose: feedback\n      queue_expire_after: forever", false},
		{"too long", "purpose: feedback\n      queue_expire_after: 721h", false},
		{"implicit purpose", "queue_expire_after: 1h", false},
		{"release", "purpose: release\n      queue_expire_after: 1h", false},
		{"fresh", "purpose: feedback\n      fresh: true\n      queue_expire_after: 1h", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := loadCIConfig(t, "ci:\n  profiles:\n    full:\n      timeout: 1m\n      "+tc.fields+"\n      steps: [{name: unit, run: 'true'}]\n")
			if (err == nil) != tc.wantOK {
				t.Fatalf("config validation error = %v, want success %t", err, tc.wantOK)
			}
			if err != nil && !strings.Contains(err.Error(), "queue_expire_after") {
				t.Fatalf("unrelated validation error: %v", err)
			}
		})
	}
}
