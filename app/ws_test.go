package main

// ws_test.go: end-to-end tests for the /ws handshake, the heartbeat and token expiry.
// Each test starts a real HTTP test server running handleWS and connects with a gorilla client.

import (
	"crypto/rand"
	"crypto/rsa"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/gorilla/websocket"
)

var testPriv *rsa.PrivateKey // signs the tokens used in these tests

func TestMain(m *testing.M) {
	// Short heartbeat timings so the tests run in about a second instead of 30.
	// Set once, before any server goroutine starts, so nothing reads them while they change.
	pingEvery = 100 * time.Millisecond
	pongWait = 300 * time.Millisecond

	var err error
	testPriv, err = rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		panic(err)
	}
	pubKey = &testPriv.PublicKey // the key handleWS verifies with

	go runGame(0, 2.5) // the game loop must run, or "join" would block forever
	os.Exit(m.Run())
}

func signTestToken(t *testing.T, sub string, exp time.Time) string {
	t.Helper()
	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.RegisteredClaims{
		Issuer:    "faceoff-auth",
		Subject:   sub,
		ExpiresAt: jwt.NewNumericDate(exp),
	})
	signed, err := tok.SignedString(testPriv)
	if err != nil {
		t.Fatal(err)
	}
	return signed
}

// dialWS connects to the test server like a browser would: with an Origin header and the token cookie.
func dialWS(srv *httptest.Server, token, origin string) (*websocket.Conn, *http.Response, error) {
	h := http.Header{}
	h.Set("Origin", origin)
	if token != "" {
		h.Set("Cookie", "token="+token)
	}
	return websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/ws", h)
}

func isTimeout(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

func TestWSRejectsMissingCookie(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(handleWS))
	defer srv.Close()

	_, resp, err := dialWS(srv, "", srv.URL)
	if err == nil || resp == nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without a token cookie, got resp=%v err=%v", resp, err)
	}
}

func TestWSRejectsOtherOrigin(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(handleWS))
	defer srv.Close()

	token := signTestToken(t, "alice", time.Now().Add(time.Hour))
	_, resp, err := dialWS(srv, token, "http://evil.com")
	if err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for another origin, got resp=%v err=%v", resp, err)
	}
}

// A client that keeps reading answers pings automatically, so it must stay connected
// well past pongWait.
func TestWSHeartbeatKeepsLiveClient(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(handleWS))
	defer srv.Close()

	conn, _, err := dialWS(srv, signTestToken(t, "alice", time.Now().Add(time.Hour)), srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	end := time.Now().Add(3 * pongWait)
	for time.Now().Before(end) {
		conn.SetReadDeadline(time.Now().Add(time.Second))
		if _, _, err := conn.ReadMessage(); err != nil {
			t.Fatalf("live client was disconnected: %v", err)
		}
	}
}

// A client that never reads never answers pings, so the server must drop it after pongWait.
func TestWSHeartbeatDropsSilentClient(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(handleWS))
	defer srv.Close()

	conn, _, err := dialWS(srv, signTestToken(t, "bob", time.Now().Add(time.Hour)), srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	time.Sleep(3 * pongWait) // stay silent: no reads means no pongs

	// Now read what's left. The server should already have closed the connection,
	// so we reach an error quickly, and it must not be our own read timeout.
	deadline := time.Now().Add(2 * time.Second)
	for {
		conn.SetReadDeadline(deadline)
		if _, _, err := conn.ReadMessage(); err != nil {
			if isTimeout(err) {
				t.Fatal("silent client is still connected after missing its pongs")
			}
			return // the server closed the connection: pass
		}
	}
}

// readYou reads frames until the next "state" and returns the "you" part.
func readYou(t *testing.T, conn *websocket.Conn) (lockedMs int64, score int) {
	t.Helper()
	for {
		conn.SetReadDeadline(time.Now().Add(2 * time.Second))
		var m struct {
			T   string `json:"t"`
			You struct {
				LockedMs int64 `json:"lockedMs"`
				Score    int   `json:"score"`
			} `json:"you"`
		}
		if err := conn.ReadJSON(&m); err != nil {
			t.Fatalf("reading state: %v", err)
		}
		if m.T == "state" {
			return m.You.LockedMs, m.You.Score
		}
	}
}

// Malformed guesses must be dropped: no lockout, no score change. The guesses are built from
// CodeDigits, so this keeps testing the right thing if the code length changes.
// A well-formed guess is the control: it must be processed (a lockout, or a tag by chance).
func TestWSDropsNonDigitGuess(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(handleWS))
	defer srv.Close()

	conn, _, err := dialWS(srv, signTestToken(t, "dave", time.Now().Add(time.Hour)), srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	_, startScore := readYou(t, conn)
	malformed := map[string]string{
		"right length, not digits": strings.Repeat("a", CodeDigits),      // e.g. "aaaa"
		"empty guess":              "",                                   // below MinCodeDigits
		"digits, too long":         strings.Repeat("1", MaxCodeDigits+1), // e.g. "111111"
	}
	for what, code := range malformed {
		if err := conn.WriteJSON(map[string]string{"t": "guess", "code": code}); err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 15; i++ { // half a second of frames
			locked, score := readYou(t, conn)
			if locked > 0 || score != startScore {
				t.Fatalf("%s guess %q was processed: lockedMs=%d score=%d", what, code, locked, score)
			}
		}
	}

	control := strings.Repeat("1", CodeDigits) // e.g. "1111"
	if err := conn.WriteJSON(map[string]string{"t": "guess", "code": control}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 30; i++ {
		locked, score := readYou(t, conn)
		if locked > 0 || score != startScore {
			return // the well-formed guess was processed: pass
		}
	}
	t.Fatalf("control guess %q was never processed, so this test can't tell anything apart", control)
}

// When the JWT's exp passes, the server must close the socket with code 1008.
func TestWSClosesWhenTokenExpires(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(handleWS))
	defer srv.Close()

	// exp is stored in whole seconds, so +2s means "expires in 1 to 2 seconds".
	conn, _, err := dialWS(srv, signTestToken(t, "carol", time.Now().Add(2*time.Second)), srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	deadline := time.Now().Add(4 * time.Second)
	for {
		conn.SetReadDeadline(deadline)
		_, _, err := conn.ReadMessage()
		if err == nil {
			continue // game state still arriving; keep reading (this also answers pings)
		}
		if !websocket.IsCloseError(err, websocket.ClosePolicyViolation) {
			t.Fatalf("expected close code 1008 (session expired), got: %v", err)
		}
		return
	}
}

func TestWSSingleSessionPerUsername(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(handleWS))
	defer srv.Close()

	tok := signTestToken(t, "eve", time.Now().Add(time.Hour))
	conn1, _, err := dialWS(srv, tok, srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer conn1.Close()
	readYou(t, conn1) // ensure conn1 has joined

	// Joining again as the same user (different casing too) must kick conn1 and keep only 1 copy.
	tok2 := signTestToken(t, "Eve", time.Now().Add(time.Hour))
	conn2, _, err := dialWS(srv, tok2, srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer conn2.Close()

	deadline := time.Now().Add(2 * time.Second)
	for {
		conn1.SetReadDeadline(deadline)
		if _, _, err := conn1.ReadMessage(); err != nil {
			if !websocket.IsCloseError(err, KickedCloseCode) {
				t.Fatalf("expected conn1 to close with code %d, got: %v", KickedCloseCode, err)
			}
			break
		}
	}

	// Verify the scoreboard on conn2 lists Eve exactly once.
	for i := 0; i < 40; i++ {
		conn2.SetReadDeadline(time.Now().Add(2 * time.Second))
		var m struct {
			T     string `json:"t"`
			Board []struct {
				Name string `json:"name"`
			} `json:"board"`
		}
		if err := conn2.ReadJSON(&m); err != nil {
			t.Fatal(err)
		}
		if m.T == "state" && len(m.Board) > 0 {
			count := 0
			for _, row := range m.Board {
				if strings.EqualFold(row.Name, "eve") {
					count++
				}
			}
			if count != 1 {
				t.Fatalf("expected exactly 1 entry for eve on board, got %d (%v)", count, m.Board)
			}
			return
		}
	}
	t.Fatal("never received scoreboard frame on conn2")
}

func TestJoinDoesNotDeleteBotWithSameName(t *testing.T) {
	w := NewWorld()
	bot := w.AddPlayer("Waffle", nil, &BotBrain{TypeSpeed: 2.5})
	humanSend := make(chan []byte, 1)
	human := w.AddPlayer("Alice", humanSend, nil)

	w.join("waffle", make(chan []byte, 1))
	if _, ok := w.Players[bot.ID]; !ok {
		t.Fatal("expected bot Waffle to remain in world when human with same name joins")
	}

	w.join("alice", make(chan []byte, 1))
	if _, ok := w.Players[human.ID]; ok {
		t.Fatal("expected duplicate human session Alice to be evicted")
	}
}
