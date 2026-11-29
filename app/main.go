package main

// main.go: HTTP server, WebSocket connections and the game loop.
//
// Concurrency design (same idea as a chat hub):
//   - ONE goroutine (runGame) owns the World. Nothing else reads or writes it.
//   - Each connection has a reader goroutine that turns JSON into messages on the inbox channel,
//     and a writer goroutine that sends whatever arrives on that player's Send channel.
//   - So there are no locks around game state at all.

import (
	"crypto/rsa"
	"encoding/json"
	"log"
	"math"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
)

type inMsg struct {
	kind   string // "join", "leave", "input", "guess"
	name   string
	send   chan []byte
	reply  chan *Player
	player *Player

	// input
	F, B, L, R bool
	Yaw        float64
	Code       string
}

var inbox = make(chan inMsg, 256)

// What the client sends us.
type clientMsg struct {
	T    string  `json:"t"`
	F    bool    `json:"f"`
	B    bool    `json:"b"`
	L    bool    `json:"l"`
	R    bool    `json:"r"`
	Yaw  float64 `json:"yaw"`
	Code string  `json:"code"`
}

// What we send each client, every tick. Only what that player is allowed to know.
type viewPlayer struct {
	ID   int     `json:"id"`
	Name string  `json:"name"`
	X    float64 `json:"x"`
	Y    float64 `json:"y"`
	Yaw  float64 `json:"yaw"`
	Code string  `json:"code,omitempty"` // only present when canRead(you, them)
}
type youView struct {
	ID       int     `json:"id"`
	X        float64 `json:"x"`
	Y        float64 `json:"y"`
	Code     string  `json:"code"`
	Score    int     `json:"score"`
	LockedMs int64   `json:"lockedMs"`
	Yaw      float64 `json:"yaw"`
	Spawns   int     `json:"spawns"`
	DeadMs   int64   `json:"deadMs"`
	KilledBy string  `json:"killedBy,omitempty"`
}
type scoreRow struct {
	Name   string `json:"name"`
	Score  int    `json:"score"`
	Tagged int    `json:"tagged"`
	Bot    bool   `json:"bot"`
}
type stateMsg struct {
	T       string       `json:"t"`
	You     youView      `json:"you"`
	Players []viewPlayer `json:"players"`
	Events  []string     `json:"events,omitempty"`
	Board   []scoreRow   `json:"board,omitempty"`
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }

func runGame(numBots int, botSpeed float64) {
	w := NewWorld()
	for i := 0; i < numBots && i < len(botNames); i++ {
		w.AddPlayer(botNames[i], nil, &BotBrain{TypeSpeed: botSpeed})
	}
	w.Events = nil

	ticker := time.NewTicker(time.Second / TickRate)
	last := time.Now()
	tick := 0
	for {
		select {
		case m := <-inbox:
			switch m.kind {
			case "join":
				m.reply <- w.AddPlayer(m.name, m.send, nil)
			case "leave":
				if _, ok := w.Players[m.player.ID]; ok {
					delete(w.Players, m.player.ID)
					close(m.player.Send)
					w.Events = append(w.Events, m.player.Name+" left")
				}
			case "input":
				p := m.player
				p.Fwd, p.Back, p.Left, p.Right = m.F, m.B, m.L, m.R
				if !math.IsNaN(m.Yaw) && !math.IsInf(m.Yaw, 0) {
					p.Yaw = m.Yaw
				}
			case "guess":
				if _, ok := w.Players[m.player.ID]; ok {
					w.Guess(m.player, m.Code, time.Now())
				}
			}

		case now := <-ticker.C:
			dt := now.Sub(last).Seconds()
			last = now
			tick++
			w.advanceRespawns(now)
			for _, p := range w.Players {
				if !p.DeadUntil.IsZero() {
					continue
				}
				if p.Bot != nil {
					w.thinkBot(p, dt, now)
				}
				w.move(p, dt)
			}
			var board []scoreRow
			if tick%TickRate == 0 { // scoreboard once a second
				for _, p := range w.Players {
					board = append(board, scoreRow{p.Name, p.Score, p.Tagged, p.Bot != nil})
				}
			}
			for _, me := range w.Players {
				if me.Send == nil {
					continue
				}
				msg := stateMsg{T: "state", Events: w.Events, Board: board}
				msg.You = youView{
					ID: me.ID, X: round2(me.X), Y: round2(me.Y),
					Code: me.Code, Score: me.Score, Yaw: round2(me.Yaw), Spawns: me.Spawns,
				}
				if !me.DeadUntil.IsZero() {
					msg.You.DeadMs = int64(math.Ceil(me.DeadUntil.Sub(now).Seconds() * 1000))
					msg.You.KilledBy = me.KilledBy
					msg.You.Code = "" // no active identity while eliminated
				}
				if left := me.LockedUntil.Sub(now); left > 0 {
					msg.You.LockedMs = left.Milliseconds()
				}
				msg.Players = []viewPlayer{}
				for _, o := range w.Players {
					if o == me || !canSee(me, o) {
						continue // interest management: you never hear about players you can't see
					}
					vp := viewPlayer{o.ID, o.Name, round2(o.X), round2(o.Y), round2(o.Yaw), ""}
					if canRead(me, o) {
						vp.Code = o.Code
					}
					msg.Players = append(msg.Players, vp)
				}
				b, _ := json.Marshal(msg)
				select {
				case me.Send <- b:
				default: // client too slow: drop this frame instead of blocking the whole game
				}
			}
			w.Events = nil
		}
	}
}

func validOrigin(r *http.Request) bool {
	u, err := url.Parse(r.Header.Get("Origin"))
	if err != nil || u.Host == "" || u.Host != r.Host {
		return false
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return false
	}
	if r.Header.Get("X-Forwarded-Proto") == "https" && u.Scheme != "https" {
		return false
	}
	return true
}

var upgrader = websocket.Upgrader{
	// Only accept pages served by this same server (blocks other sites from opening sockets as you).
	CheckOrigin: validOrigin,
}

var nameOK = regexp.MustCompile(`[^A-Za-z0-9_]`)
var pubKey *rsa.PublicKey

// Heartbeat timing (PROTOCOL.md section 3). Variables, not constants, so tests can shorten them.
var (
	pingEvery = 20 * time.Second // how often the server pings each client
	pongWait  = 30 * time.Second // drop the client if no pong arrives within this time
)

func handleWS(wr http.ResponseWriter, r *http.Request) {
	if !validOrigin(r) {
		http.Error(wr, "forbidden", http.StatusForbidden)
		return
	}
	cookie, err := r.Cookie("token")
	if err != nil {
		http.Error(wr, "unauthorized", http.StatusUnauthorized)
		return
	}
	claims, err := verifyTokenClaims(cookie.Value, pubKey)
	if err != nil {
		http.Error(wr, "unauthorized", http.StatusUnauthorized)
		return
	}
	expires := claims.ExpiresAt.Time // the socket is closed when the login expires
	name := nameOK.ReplaceAllString(claims.Subject, "")
	if len(name) > 12 {
		name = name[:12]
	}
	if name == "" {
		http.Error(wr, "unauthorized", http.StatusUnauthorized)
		return
	}
	conn, err := upgrader.Upgrade(wr, r, nil)
	if err != nil {
		log.Println("upgrade:", err)
		return
	}
	conn.SetReadLimit(1024)

	// Heartbeat, read side: every pong (the browser's automatic answer to our ping) extends the
	// read deadline. If no pong arrives within pongWait, ReadMessage fails and the player is removed.
	conn.SetReadDeadline(time.Now().Add(pongWait))
	conn.SetPongHandler(func(string) error {
		return conn.SetReadDeadline(time.Now().Add(pongWait))
	})

	send := make(chan []byte, 8)
	reply := make(chan *Player)
	inbox <- inMsg{kind: "join", name: name, send: send, reply: reply}
	p := <-reply

	// first message: the map and the rules, so the client can draw the maze
	hello, _ := json.Marshal(map[string]any{"t": "welcome", "id": p.ID, "map": MapRows,
		"readRange": ReadRange, "digits": CodeDigits})
	conn.WriteMessage(websocket.TextMessage, hello)

	// writer goroutine: the ONLY goroutine that writes to conn from here on
	// (gorilla allows one writer at a time), so pings and the close frame are sent from here too.
	go func() {
		ping := time.NewTicker(pingEvery)
		expiry := time.NewTimer(time.Until(expires))
		defer ping.Stop()
		defer expiry.Stop()
		defer conn.Close() // closing makes the reader loop below fail, which removes the player

		for {
			select {
			case b, ok := <-send:
				if !ok { // the game loop closed send: the player was removed
					return
				}
				conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
				if err := conn.WriteMessage(websocket.TextMessage, b); err != nil {
					return
				}
			case <-ping.C: // heartbeat, write side
				conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
				if err := conn.WriteMessage(websocket.PingMessage, nil); err != nil {
					return
				}
			case <-expiry.C: // the JWT expired: this login is no longer valid
				conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
				conn.WriteMessage(websocket.CloseMessage,
					websocket.FormatCloseMessage(websocket.ClosePolicyViolation, "session expired"))
				return
			}
		}
	}()

	// reader loop (this goroutine)
	for {
		_, data, err := conn.ReadMessage()
		if err != nil {
			break
		}
		var m clientMsg
		if json.Unmarshal(data, &m) != nil {
			continue
		}
		switch m.T {
		case "input":
			inbox <- inMsg{kind: "input", player: p, F: m.F, B: m.B, L: m.L, R: m.R, Yaw: m.Yaw}
		case "guess":
			if len(m.Code) == CodeDigits {
				inbox <- inMsg{kind: "guess", player: p, Code: m.Code}
			}
		}
	}
	inbox <- inMsg{kind: "leave", player: p}
}

func envInt(k string, d int) int {
	if v, err := strconv.Atoi(os.Getenv(k)); err == nil {
		return v
	}
	return d
}

func main() {
	keyURL := os.Getenv("AUTH_PUBLIC_KEY_URL")
	if keyURL == "" {
		keyURL = "http://auth:8080/public-key"
	}
	var err error
	pubKey, err = fetchPublicKey(keyURL)
	if err != nil {
		log.Fatalf("could not fetch auth public key: %v", err)
	}

	bots := envInt("BOTS", 4)
	speed := float64(envInt("BOT_TYPING_TENTHS", 25)) / 10 // digits per second
	go runGame(bots, speed)

	r := gin.Default() // router with request logging and panic recovery
	r.SetTrustedProxies(nil)

	// Static client: only these three files are served.
	r.StaticFile("/", "./public/index.html")
	r.StaticFile("/game.js", "./public/game.js")
	r.StaticFile("/three.min.js", "./public/three.min.js")

	// WebSocket endpoint: handleWS is a plain net/http handler, WrapF lets Gin call it.
	r.GET("/ws", gin.WrapF(handleWS))

	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	log.Printf("Face-off prototype on http://localhost:%s (bots: %d, bot typing: %.1f digits/s)", port, bots, speed)
	log.Fatal(r.Run(":" + port))
}
