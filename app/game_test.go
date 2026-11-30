package main

import (
	"math"
	"strings"
	"testing"
	"time"
)

// Two players in the open corridor on row 13, 3 tiles apart.
func duel() (*World, *Player, *Player) {
	w := NewWorld()
	a := w.AddPlayer("ann", nil, nil)
	b := w.AddPlayer("bob", nil, nil)
	a.X, a.Y, a.Yaw = 3.5, 13.5, 0       // ann looks east
	b.X, b.Y, b.Yaw = 6.5, 13.5, math.Pi // bob looks west, at ann
	return w, a, b
}

func TestFaceToFaceBothCanRead(t *testing.T) {
	_, a, b := duel()
	if !canRead(a, b) || !canRead(b, a) {
		t.Fatal("face to face, both should read each other")
	}
}

func TestCannotReadFromBehind(t *testing.T) {
	_, a, b := duel()
	b.Yaw = 0 // bob turns away from ann
	if canRead(a, b) {
		t.Fatal("ann sees the back of bob's head: no code")
	}
	if canRead(b, a) {
		t.Fatal("bob is not looking at ann")
	}
}

func TestWallBlocksReading(t *testing.T) {
	_, a, b := duel()
	a.X, a.Y, a.Yaw = 2.5, 11.5, math.Pi/2 // row 11, column 2, looking south at row 13 through the wall on row 12
	b.X, b.Y, b.Yaw = 2.5, 13.5, -math.Pi/2
	if canRead(a, b) {
		t.Fatal("wall between them")
	}
}

func TestRightGuessTags(t *testing.T) {
	w, a, b := duel()
	code, oldSpawn := b.Code, b.Spawns
	now := time.Now()
	w.Guess(a, code, now)
	if a.Score != 1 || b.Tagged != 1 || b.DeadUntil != now.Add(RespawnDelay) {
		t.Fatalf("expected elimination and countdown; score=%d tagged=%d deadUntil=%v", a.Score, b.Tagged, b.DeadUntil)
	}
	if b.Spawns != oldSpawn || canRead(a, b) || canSee(a, b) {
		t.Fatal("eliminated player must remain dead, invisible, and unreadable until respawn")
	}
	w.advanceRespawns(now.Add(RespawnDelay - time.Millisecond))
	if b.Spawns != oldSpawn {
		t.Fatal("respawn happened before the full 2 seconds")
	}
	w.advanceRespawns(now.Add(RespawnDelay))
	if b.Spawns != oldSpawn+1 || !b.DeadUntil.IsZero() || b.Code == code {
		t.Fatalf("expected respawn with new code after 2 seconds; spawns=%d deadUntil=%v code=%s", b.Spawns, b.DeadUntil, b.Code)
	}
}

func TestDeadPlayersCannotMoveGuessOrBeTaggedAgain(t *testing.T) {
	w, a, b := duel()
	now := time.Now()
	w.Guess(a, b.Code, now)
	deadX, deadY := b.X, b.Y
	b.Fwd = true
	w.move(b, 1)
	if b.X != deadX || b.Y != deadY {
		t.Fatal("eliminated player moved during respawn countdown")
	}
	w.Guess(b, a.Code, now.Add(time.Second))
	w.Guess(a, b.Code, now.Add(time.Second))
	if b.Score != 0 || a.Score != 1 || b.Tagged != 1 {
		t.Fatal("eliminated player attacked or was tagged again during countdown")
	}
	if canSee(b, a) || canRead(b, a) {
		t.Fatal("eliminated player should not observe opponents as an active player")
	}
}

func TestWrongGuessLocksOut(t *testing.T) {
	w, a, b := duel()
	now := time.Now()
	wrong := strings.Repeat("9", CodeDigits) // e.g. "9999": a well-formed code that isn't bob's
	if b.Code == wrong {
		wrong = strings.Repeat("8", CodeDigits)
	}
	w.Guess(a, wrong, now)
	w.Guess(a, b.Code, now.Add(500*time.Millisecond)) // right code, but during lockout
	if a.Score != 0 {
		t.Fatal("guess during lockout must be ignored")
	}
	w.Guess(a, b.Code, now.Add(2*time.Second))
	if a.Score != 1 {
		t.Fatal("after lockout the right code should work")
	}
}

func TestCodeOfSomeoneYouCantSeeDoesNothing(t *testing.T) {
	w, a, b := duel()
	b.Yaw = 0 // turned away
	w.Guess(a, b.Code, time.Now())
	if a.Score != 0 {
		t.Fatal("knowing a code is not enough; you must be able to read it now")
	}
}

// Every code is exactly CodeDigits ASCII digits (leading zeros kept) and no two players share one.
func TestNewCodesAreWellFormedAndUnique(t *testing.T) {
	w := NewWorld()
	seen := map[string]bool{}
	for i := 0; i < 500; i++ {
		p := w.AddPlayer("p", nil, nil)
		if len(p.Code) != CodeDigits || !allDigits(p.Code) {
			t.Fatalf("code %q is not %d digits", p.Code, CodeDigits)
		}
		if seen[p.Code] {
			t.Fatalf("code %q was given to two players", p.Code)
		}
		seen[p.Code] = true
	}
}
