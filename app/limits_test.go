package main

import (
	"testing"
	"time"
)

func TestAllDigits(t *testing.T) {
	cases := map[string]bool{
		"123": true,
		"000": true,
		"12a": false,
		"abc": false,
		"":    false,
		"1 3": false,
		"-12": false,
		"１２３": false, // full-width digits are not ASCII 0-9
	}
	for in, want := range cases {
		if got := allDigits(in); got != want {
			t.Errorf("allDigits(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestRateLimiterBurstThenRefill(t *testing.T) {
	t0 := time.Unix(1000, 0)
	l := newRateLimiter(40, 40, t0)

	for i := 0; i < 40; i++ {
		if !l.allow(t0) {
			t.Fatalf("message %d of the first 40 was refused", i+1)
		}
	}
	if l.allow(t0) {
		t.Fatal("message 41 in the same instant was allowed")
	}

	// 100 ms later, 40/s has refilled 4 tokens: exactly 4 more messages.
	t1 := t0.Add(100 * time.Millisecond)
	for i := 0; i < 4; i++ {
		if !l.allow(t1) {
			t.Fatalf("refilled message %d was refused", i+1)
		}
	}
	if l.allow(t1) {
		t.Fatal("a 5th message after a 100 ms refill was allowed")
	}
}

func TestRateLimiterCapsAtBurst(t *testing.T) {
	t0 := time.Unix(1000, 0)
	l := newRateLimiter(40, 40, t0)

	// A long quiet period must not bank more than burst tokens.
	t1 := t0.Add(10 * time.Second)
	allowed := 0
	for i := 0; i < 100; i++ {
		if l.allow(t1) {
			allowed++
		}
	}
	if allowed != 40 {
		t.Fatalf("after 10 s idle, %d messages were allowed at once, want 40", allowed)
	}
}

func TestRateLimiterNormalClientNeverLimited(t *testing.T) {
	// The real client sends one input every 50 ms. Over a minute, none may be dropped.
	t0 := time.Unix(1000, 0)
	l := newRateLimiter(msgRate, msgBurst, t0)
	for i := 0; i < 20*60; i++ {
		if !l.allow(t0.Add(time.Duration(i) * 50 * time.Millisecond)) {
			t.Fatalf("normal-rate message %d was dropped", i)
		}
	}
}
