package main

import (
	"bytes"
	"log"
	"strings"
	"testing"
	"time"
)

// captureLog sends log output to a buffer for the rest of the test.
func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	old := log.Writer()
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(old) })
	return &buf
}

func TestTickStatsWarnsOncePerMinute(t *testing.T) {
	buf := captureLog(t)
	var s tickStats
	t0 := time.Unix(1000, 0)

	s.record(2*time.Millisecond, 5, t0) // fast: no warning
	if buf.Len() != 0 {
		t.Fatalf("a fast tick was logged: %q", buf.String())
	}
	for i := 1; i <= 30; i++ { // a second of slow ticks
		s.record(25*time.Millisecond, 5, t0.Add(time.Duration(i)*time.Second/TickRate))
	}
	if n := strings.Count(buf.String(), "slow tick"); n != 1 {
		t.Fatalf("expected exactly 1 slow-tick warning, got %d:\n%s", n, buf.String())
	}
	if s.slow != 30 || s.count != 31 || s.max != 25*time.Millisecond {
		t.Fatalf("counters wrong: slow=%d count=%d max=%v", s.slow, s.count, s.max)
	}
}

func TestTickStatsSummaryEveryMinute(t *testing.T) {
	buf := captureLog(t)
	var s tickStats
	t0 := time.Unix(1000, 0)

	s.record(2*time.Millisecond, 7, t0)
	s.record(4*time.Millisecond, 7, t0.Add(30*time.Second))
	if strings.Contains(buf.String(), "last minute") {
		t.Fatal("summary logged before a minute passed")
	}
	s.record(6*time.Millisecond, 7, t0.Add(time.Minute))
	out := buf.String()
	if !strings.Contains(out, "ticks in the last minute: 3, avg 4ms, max 6ms, slow 0, players now 7") {
		t.Fatalf("unexpected summary: %q", out)
	}
	if s.count != 0 || !s.since.Equal(t0.Add(time.Minute)) {
		t.Fatalf("window not reset: count=%d since=%v", s.count, s.since)
	}
}
