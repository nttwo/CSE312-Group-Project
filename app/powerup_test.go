package main

import (
	"fmt"
	"testing"
	"time"
)

func TestPickupCapsAtPlusOneAndExpires(t *testing.T) {
	w := NewWorld()
	p := w.AddPlayer("ann", nil, nil)
	p.X, p.Y = 3.5, 3.5
	now := time.Now()
	w.Pickups = []Pickup{{ID: 1, Kind: "plus1", X: 3.5, Y: 3.5}, {ID: 2, Kind: "plus1", X: 3.5, Y: 3.5}}
	w.advanceModifiers(now)
	if len(p.Code) != CodeDigits+1 || p.CodeMod != 1 {
		t.Fatalf("expected +1 digit (%d), got len=%d mod=%d", CodeDigits+1, len(p.Code), p.CodeMod)
	}

	// Second pickup must stay capped at +1 above base CodeDigits.
	w.advanceModifiers(now.Add(100 * time.Millisecond))
	if len(p.Code) != CodeDigits+1 || p.CodeMod != 1 {
		t.Fatalf("expected cap at +1 digit (%d), got len=%d mod=%d", CodeDigits+1, len(p.Code), p.CodeMod)
	}

	// Once ModDuration passes, code returns to base CodeDigits.
	w.advanceModifiers(now.Add(ModDuration + time.Second))
	if len(p.Code) != CodeDigits || p.CodeMod != 0 {
		t.Fatalf("expected code length to expire back to %d, got len=%d mod=%d", CodeDigits, len(p.Code), p.CodeMod)
	}
}

func TestLavaShrinksDownToOneDigitAndNeverDeadlocks(t *testing.T) {
	w := NewWorld()
	w.Lava = []LavaPatch{{X: 5.5, Y: 5.5, R: 1.0}}
	p := w.AddPlayer("bob", nil, nil)
	p.X, p.Y = 5.5, 5.5

	now := time.Now()
	for wantLen := CodeDigits - 1; wantLen >= MinCodeDigits; wantLen-- {
		w.advanceModifiers(now)
		if len(p.Code) != wantLen {
			t.Fatalf("expected %d digits after lava tick, got %d (%q)", wantLen, len(p.Code), p.Code)
		}
		now = now.Add(LavaWait)
	}

	// Staying on lava further must stay floored at MinCodeDigits (1).
	w.advanceModifiers(now)
	if len(p.Code) != MinCodeDigits {
		t.Fatalf("expected floor at %d digit, got %d", MinCodeDigits, len(p.Code))
	}

	// Even with 15 players all shrunk to 1 digit, newCodeOfLength(1) must not hang or duplicate.
	for i := 0; i < 15; i++ {
		pl := w.AddPlayer(fmt.Sprintf("p%d", i), nil, nil)
		pl.CodeMod = -(CodeDigits - 1)
		w.assignFreshCode(pl)
		if pl.Code == "" {
			t.Fatal("empty code assigned")
		}
	}
}

func TestCoverHidesCodeForThreeSeconds(t *testing.T) {
	w, a, b := duel()
	now := time.Now()
	w.applyPickup(b, "cover", now)
	if canRead(a, b) {
		t.Fatal("covered player must not be readable")
	}
	w.advanceModifiers(now.Add(CoverDuration - time.Millisecond))
	if canRead(a, b) {
		t.Fatal("cover expired before 3 seconds")
	}
	w.advanceModifiers(now.Add(CoverDuration))
	if !canRead(a, b) {
		t.Fatal("cover should expire after 3 seconds")
	}
}

func TestRerollChangesCodeAndBreaksDossier(t *testing.T) {
	w, a, b := duel()
	now := time.Now()
	w.learnCodes(now)
	oldB := b.Code
	w.applyPickup(b, "reroll", now)
	if b.Code == oldB || b.Code == "" {
		t.Fatalf("reroll must assign a new code, still %q", b.Code)
	}
	sendAway(a, b)
	w.Guess(a, oldB, now.Add(time.Second))
	if a.Score != 0 {
		t.Fatal("old dossier code must not hit after reroll")
	}
}

func TestDashIncreasesMoveSpeed(t *testing.T) {
	w := NewWorld()
	p := w.AddPlayer("runner", nil, nil)
	p.X, p.Y, p.Yaw = 3.5, 13.5, 0
	p.Fwd = true
	w.move(p, 0.5)
	normalDist := p.X - 3.5

	p.X = 3.5
	w.applyPickup(p, "dash", time.Now())
	w.move(p, 0.5)
	dashDist := p.X - 3.5
	if dashDist <= normalDist*1.5 {
		t.Fatalf("expected dash distance ~1.6x normal (%v vs %v)", dashDist, normalDist)
	}
}

func TestPlazaTunnelLavaCoversChokepoint(t *testing.T) {
	old := MapRows
	MapRows = plazaMap
	t.Cleanup(func() { MapRows = old })

	w := NewWorld()
	w.spawnHazards()
	if len(w.Lava) != 20 {
		t.Fatalf("expected 20 plaza lava patches, got %d", len(w.Lava))
	}
	for _, lv := range w.Lava {
		if isWall(lv.X, lv.Y) {
			t.Fatalf("lava patch (%v,%v) placed inside wall", lv.X, lv.Y)
		}
	}

	// Narrow tunnel at x=5.5, y=9.5: hugging the wall edge (x=5.3) must still trigger lava.
	p := w.AddPlayer("tunnel", nil, nil)
	p.X, p.Y = 5.3, 9.5
	w.advanceModifiers(time.Now())
	if len(p.Code) != CodeDigits-1 {
		t.Fatalf("expected narrow-tunnel lava to shrink code to %d, got %d", CodeDigits-1, len(p.Code))
	}
}
