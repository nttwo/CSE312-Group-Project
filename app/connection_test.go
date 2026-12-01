package main

// connection_test.go: one connection per username (a newer connection replaces the older one).

import (
	"math"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// isClosed reports whether ch has been closed (without blocking).
func isClosed(ch chan []byte) bool {
	select {
	case _, ok := <-ch:
		return !ok
	default:
		return false
	}
}

func TestJoinSameNameReplacesOlderConnection(t *testing.T) {
	w := NewWorld()
	oldSend, newSend := make(chan []byte, 1), make(chan []byte, 1)
	old := w.join("ann", oldSend)
	cur := w.join("ann", newSend)

	if len(w.Players) != 1 || w.Players[cur.ID] != cur {
		t.Fatalf("expected only the newer ann in the world, got %d players", len(w.Players))
	}
	if !isClosed(oldSend) || old.KickReason == "" {
		t.Fatal("the older connection must be closed and told why")
	}
	if isClosed(newSend) || cur.KickReason != "" {
		t.Fatal("the newer connection must stay open")
	}
}

func TestJoinDifferentNamesBothStay(t *testing.T) {
	w := NewWorld()
	w.join("ann", make(chan []byte, 1))
	w.join("bob", make(chan []byte, 1))
	if len(w.Players) != 2 {
		t.Fatalf("different users must both stay, got %d players", len(w.Players))
	}
}

func TestJoinNeverReplacesABot(t *testing.T) {
	w := NewWorld()
	bot := w.AddPlayer("Waffle", nil, &BotBrain{TypeSpeed: 2.5})
	human := w.join("Waffle", make(chan []byte, 1)) // a user registered a bot's name
	if w.Players[bot.ID] != bot || w.Players[human.ID] != human {
		t.Fatal("a human joining with a bot's name must not remove the bot")
	}
}

// The replaced connection's reader still sends "leave" when its socket drops. That must not
// close Send a second time (a panic) or remove the newer player.
func TestLateLeaveOfReplacedConnectionIsHarmless(t *testing.T) {
	w := NewWorld()
	old := w.join("ann", make(chan []byte, 1))
	cur := w.join("ann", make(chan []byte, 1))

	w.remove(old) // would panic with "close of closed channel" if it closed Send again
	if w.Players[cur.ID] != cur {
		t.Fatal("a late leave from the old connection removed the new one")
	}
}

func TestReplacedPlayerLeavesDossiers(t *testing.T) {
	w, a, _ := duel()
	old := w.join("carl", make(chan []byte, 1))
	old.X, old.Y, old.Yaw = 4.5, 13.5, a.Yaw+math.Pi // between ann and bob, facing ann
	w.learnCodes(time.Now())
	if _, ok := a.Known[old.ID]; !ok {
		t.Fatal("test setup: ann should know carl's code")
	}
	w.join("carl", make(chan []byte, 1))
	if _, ok := a.Known[old.ID]; ok {
		t.Fatal("the replaced player must be removed from dossiers")
	}
}

// End to end: the same user connects twice. The first connection gets close code 4001,
// the second keeps playing, and another user is not affected.
func TestWSSecondConnectionReplacesFirst(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(handleWS))
	defer srv.Close()
	exp := time.Now().Add(time.Hour)

	first, _, err := dialWS(srv, signTestToken(t, "erin", exp), srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	other, _, err := dialWS(srv, signTestToken(t, "frank", exp), srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	readYou(t, first) // both are in the game
	readYou(t, other)

	second, _, err := dialWS(srv, signTestToken(t, "erin", exp), srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()

	// The first connection must end with close code 4001.
	deadline := time.Now().Add(3 * time.Second)
	for {
		first.SetReadDeadline(deadline)
		_, _, err := first.ReadMessage()
		if err == nil {
			continue // frames sent before the replacement
		}
		if !websocket.IsCloseError(err, KickedCloseCode) {
			t.Fatalf("first connection: expected close code %d, got %v", KickedCloseCode, err)
		}
		break
	}

	// The second connection and the other user keep receiving game state.
	for i := 0; i < 10; i++ {
		readYou(t, second)
		readYou(t, other)
	}
}
