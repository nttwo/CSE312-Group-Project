package main

// dossier_test.go: reading a code and executing it later from anywhere, and the doubling lockout.
// These use duel() from game_test.go: ann and bob face each other 3 tiles apart on maze row 13.

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
	"time"
)

// sendAway moves bob to the far corner of the maze (row 1, column 20) and turns ann around,
// so nobody can read anybody: only the dossier can make a guess work.
func sendAway(a, b *Player) {
	b.X, b.Y = 20.5, 1.5
	a.Yaw += math.Pi
}

// wrongCode returns a well-formed code that nobody in w has.
func wrongCode(w *World) string {
	for _, d := range "98765" {
		c := strings.Repeat(string(d), CodeDigits)
		taken := false
		for _, p := range w.Players {
			taken = taken || p.Code == c
		}
		if !taken {
			return c
		}
	}
	panic("no free code")
}

func TestExecuteFromAnywhereAfterReading(t *testing.T) {
	w, a, b := duel()
	now := time.Now()
	w.learnCodes(now) // ann reads bob's code
	sendAway(a, b)
	if canRead(a, b) {
		t.Fatal("test setup: ann must not be able to read bob any more")
	}
	w.Guess(a, b.Code, now.Add(5*time.Second))
	if a.Score != 1 || b.DeadUntil.IsZero() {
		t.Fatal("a code read earlier must tag its owner from across the map")
	}
}

func TestNeverReadCodeDoesNothing(t *testing.T) {
	w, a, b := duel()
	b.Yaw = 0 // bob faces away: ann never sees his code
	now := time.Now()
	w.learnCodes(now)
	w.Guess(a, b.Code, now)
	if a.Score != 0 || !b.DeadUntil.IsZero() {
		t.Fatal("a code you never read must not work, even if you guess it")
	}
	if !a.LockedUntil.After(now) {
		t.Fatal("a guess that hits nobody you know must lock you out")
	}
}

func TestOldCodeFailsAfterRespawn(t *testing.T) {
	w, a, b := duel()
	now := time.Now()
	w.learnCodes(now)
	old := b.Code
	w.respawn(b) // bob gets a new code (and a new place)
	a.Yaw += math.Pi
	if b.Code == old {
		t.Fatal("test setup: respawn must change the code")
	}
	w.Guess(a, old, now.Add(time.Second))
	if a.Score != 0 {
		t.Fatal("a code from before the owner respawned must not work")
	}
}

func TestDossierExpires(t *testing.T) {
	for _, c := range []struct {
		after time.Duration
		hits  bool
	}{{DossierTTL - time.Second, true}, {DossierTTL + time.Second, false}} {
		w, a, b := duel()
		now := time.Now()
		w.learnCodes(now)
		sendAway(a, b)
		w.Guess(a, b.Code, now.Add(c.after))
		if got := a.Score == 1; got != c.hits {
			t.Errorf("guess %v after reading: tagged=%v, want %v", c.after, got, c.hits)
		}
	}
}

func TestDeadTargetCannotBeTagged(t *testing.T) {
	w, a, b := duel()
	now := time.Now()
	w.learnCodes(now)
	b.DeadUntil = now.Add(RespawnDelay) // bob was just tagged by someone else
	w.Guess(a, b.Code, now)
	if a.Score != 0 {
		t.Fatal("a player in the respawn countdown must not be tagged again")
	}
}

func TestLockoutDoublesAndResets(t *testing.T) {
	w, a, b := duel()
	b.Yaw = 0 // keep ann from reading bob, so the "hit" below has to come from the dossier
	wrong := wrongCode(w)
	now := time.Now()

	// Each wrong guess is made right when the previous lockout ends.
	for i, want := range []time.Duration{1500 * time.Millisecond, 3 * time.Second, 6 * time.Second, 6 * time.Second} {
		w.Guess(a, wrong, now)
		if got := a.LockedUntil.Sub(now); got != want {
			t.Fatalf("wrong guess %d: lockout %v, want %v", i+1, got, want)
		}
		now = a.LockedUntil
	}

	// A hit forgives the streak.
	b.Yaw = math.Pi
	w.learnCodes(now)
	w.Guess(a, b.Code, now)
	if a.Score != 1 {
		t.Fatal("test setup: the hit should have landed")
	}
	w.Guess(a, wrong, now)
	if got := a.LockedUntil.Sub(now); got != Lockout {
		t.Fatalf("after a hit, lockout %v, want %v", got, Lockout)
	}

	// So does staying calm for StreakReset.
	now = a.LockedUntil
	w.Guess(a, wrong, now) // streak 2: 3 s
	now = now.Add(StreakReset + time.Second)
	w.Guess(a, wrong, now)
	if got := a.LockedUntil.Sub(now); got != Lockout {
		t.Fatalf("after %v without mistakes, lockout %v, want %v", StreakReset, got, Lockout)
	}
}

func TestLockoutFor(t *testing.T) {
	want := []time.Duration{1500 * time.Millisecond, 3 * time.Second, 6 * time.Second, 6 * time.Second, 6 * time.Second}
	for i, w := range want {
		if got := lockoutFor(i + 1); got != w {
			t.Errorf("lockoutFor(%d) = %v, want %v", i+1, got, w)
		}
	}
}

func TestForgetPlayer(t *testing.T) {
	w, a, b := duel()
	w.learnCodes(time.Now())
	if _, ok := a.Known[b.ID]; !ok {
		t.Fatal("test setup: ann should know bob's code")
	}
	w.forgetPlayer(b.ID)
	if _, ok := a.Known[b.ID]; ok {
		t.Fatal("a player who left must be removed from dossiers")
	}
}

// The dossier stays on the server: after bob is out of sight, nothing ann receives contains his code.
func TestDossierIsNeverSent(t *testing.T) {
	w, a, b := duel()
	a.Send = make(chan []byte, 1)
	now := time.Now()
	w.learnCodes(now) // ann knows bob's code...
	sendAway(a, b)    // ...but can no longer see him
	w.broadcast(now, true)

	var msg struct {
		You struct {
			Code string `json:"code"`
		} `json:"you"`
		Players []struct {
			ID   int    `json:"id"`
			Code string `json:"code"`
		} `json:"players"`
	}
	raw := <-a.Send
	if err := json.Unmarshal(raw, &msg); err != nil {
		t.Fatal(err)
	}
	for _, p := range msg.Players {
		if p.ID == b.ID || p.Code == b.Code {
			t.Fatalf("ann was sent bob or his code while he is out of sight: %s", raw)
		}
	}
	if strings.Contains(string(raw), `"known"`) || strings.Contains(string(raw), `"Known"`) {
		t.Fatalf("the dossier leaked into the state message: %s", raw)
	}
}

func TestKillerCodeChangesOnTag(t *testing.T) {
	w, a, b := duel()
	now := time.Now()
	w.learnCodes(now) // both ann and bob learn each other's codes
	oldAnnCode := a.Code

	w.Guess(a, b.Code, now) // ann tags bob
	if a.Code == oldAnnCode || a.Code == "" {
		t.Fatalf("killer's code must change after tagging someone (still %q)", a.Code)
	}

	// Once bob respawns, ann's old code must no longer tag ann.
	w.advanceRespawns(now.Add(RespawnDelay))
	sendAway(b, a)
	w.Guess(b, oldAnnCode, now.Add(RespawnDelay+time.Second))
	if b.Score != 0 || !a.DeadUntil.IsZero() {
		t.Fatal("respawned player must not be able to tag killer using killer's pre-kill code")
	}
}
