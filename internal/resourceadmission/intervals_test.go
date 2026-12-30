package resourceadmission

import (
	"testing"
	"time"
)

func TestIntervalPatterns(t *testing.T) {
	now := time.Now()
	for _, kind := range []string{"burst", "sustained", "unknown"} {
		var s intervalStats
		cpu := 0.0
		for i := 0; i <= 120; i++ {
			if i > 0 {
				switch kind {
				case "sustained":
					cpu += 61.0 / 120
				case "burst":
					cpu += 0.5
					if i <= 2 {
						cpu += 0.5
					}
				default:
					cpu += 0.5
				}
			}
			s.add(now.Add(time.Duration(i)*500*time.Millisecond), map[processKey]float64{{1, 2}: cpu}, 1)
		}
		l := Lease{}
		l.recordCommand(61*time.Second, time.Minute, Origin{}, 1, "test", s)
		if got := l.result().ExcessDetails[0]; got.Kind != kind || got.Samples != 120 {
			t.Fatalf("%s %+v", kind, got)
		}
	}
}

func TestBrokenCPUInterval(t *testing.T) {
	now := time.Now()
	var s intervalStats
	for i, birth := range []uint64{1, 1, 1, 2, 2, 2} {
		s.add(now.Add(time.Duration(i)*500*time.Millisecond), map[processKey]float64{{1, birth}: float64(i)}, 1)
	}
	if s.longest != time.Second || s.samples != 4 {
		t.Fatal(s)
	}
	s.add(now.Add(5*time.Second), map[processKey]float64{{1, 2}: 10}, 1)
	if s.streak != 0 {
		t.Fatal(s)
	}
}
