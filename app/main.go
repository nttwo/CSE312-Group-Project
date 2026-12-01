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
	"fmt"
	"log"
	"math"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
)

type joinReply struct {
	player *Player
	lava   []LavaPatch
}

type inMsg struct {
	kind   string // "join", "leave", "input", "guess"
	name   string
	send   chan []byte
	reply  chan joinReply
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
	CodeMod  int     `json:"codeMod,omitempty"`
	ModMs    int64   `json:"modMs,omitempty"`
	CoverMs  int64   `json:"coverMs,omitempty"`
	DashMs   int64   `json:"dashMs,omitempty"`
	SonarMs  int64   `json:"sonarMs,omitempty"`
	Picked   string  `json:"picked,omitempty"`
	Score    int     `json:"score"`
	LockedMs int64   `json:"lockedMs"`
	Yaw      float64 `json:"yaw"`
	Spawns   int     `json:"spawns"`
	DeadMs   int64   `json:"deadMs"`
	KilledBy string  `json:"killedBy,omitempty"`
}
type sonarPing struct {
	Ang  float64 `json:"ang"`
	Dist float64 `json:"dist"`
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
	Pickups []Pickup     `json:"pickups,omitempty"`
	Sonar   []sonarPing  `json:"sonar,omitempty"`
	Events  []string     `json:"events,omitempty"`
	Board   []scoreRow   `json:"board,omitempty"`
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }

func runGame(numBots int, botSpeed float64) {
	w := NewWorld()
	w.spawnHazards()
	for i := 0; i < numBots && i < len(botNames); i++ {
		w.AddPlayer(botNames[i], nil, &BotBrain{TypeSpeed: botSpeed})
	}
	w.Events = nil

	ticker := time.NewTicker(time.Second / TickRate)
	last := time.Now()
	tick := 0
	var stats tickStats
	for {
		select {
		case m := <-inbox:
			switch m.kind {
			case "join":
				// Enforce one active session per human username (case-insensitive) without evicting AI bots.
				kickExistingHumans(w, m.name)
				m.reply <- joinReply{player: w.AddPlayer(m.name, m.send, nil), lava: w.Lava}
			case "leave":
				if _, ok := w.Players[m.player.ID]; ok {
					delete(w.Players, m.player.ID)
					w.forgetPlayer(m.player.ID)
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
			start := time.Now()
			w.simulate(now, dt)
			w.broadcast(now, tick%TickRate == 0) // scoreboard once a second
			stats.record(time.Since(start), len(w.Players), now)
		}
	}
}

// slowTick is when a tick counts as slow. The budget is 1/TickRate (33 ms); past it, ticks are skipped.
const slowTick = 20 * time.Millisecond

// kickExistingHumans removes any existing human player matching name (case-insensitive)
// so each account only holds one live session, while never deleting server-side AI bots.
func kickExistingHumans(w *World, name string) {
	for id, existing := range w.Players {
		if existing.Bot == nil && strings.EqualFold(existing.Name, name) {
			delete(w.Players, id)
			w.forgetPlayer(id)
			if existing.Send != nil {
				close(existing.Send)
				w.Events = append(w.Events, existing.Name+" left")
			}
		}
	}
}

// tickStats measures how long ticks take and logs it, so a load test or a live demo shows whether
// the server keeps up. It is used only by the game goroutine, so it needs no lock.
type tickStats struct {
	count, slow int
	total, max  time.Duration
	since       time.Time // start of the current one-minute window
}

func (s *tickStats) record(took time.Duration, players int, now time.Time) {
	if s.since.IsZero() {
		s.since = now
	}
	s.count++
	s.total += took
	if took > s.max {
		s.max = took
	}
	if took > slowTick {
		s.slow++
		if s.slow == 1 { // warn once per minute, not 30 times a second
			log.Printf("WARNING: slow tick: %v with %d players (budget %v)",
				took.Round(time.Microsecond), players, time.Second/TickRate)
		}
	}
	if now.Sub(s.since) >= time.Minute {
		log.Printf("ticks in the last minute: %d, avg %v, max %v, slow %d, players now %d",
			s.count, (s.total / time.Duration(s.count)).Round(time.Microsecond),
			s.max.Round(time.Microsecond), s.slow, players)
		*s = tickStats{since: now}
	}
}

// simulate advances the world by dt seconds: respawns, bot decisions and movement.
func (w *World) simulate(now time.Time, dt float64) {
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
	w.advanceModifiers(now)
	w.learnCodes(now) // after moving, so dossiers match what players can read this tick
}

// broadcast builds each human player's own state message (only what they may know)
// and hands it to their writer goroutine. withBoard adds the scoreboard.
func (w *World) broadcast(now time.Time, withBoard bool) {
	var board []scoreRow
	if withBoard {
		for _, p := range w.Players {
			board = append(board, scoreRow{p.Name, p.Score, p.Tagged, p.Bot != nil})
		}
	}
	for _, me := range w.Players {
		if me.Send == nil {
			continue
		}
		msg := stateMsg{T: "state", Pickups: w.Pickups, Events: w.Events, Board: board}
		msg.You = youView{
			ID: me.ID, X: round2(me.X), Y: round2(me.Y),
			Code: me.Code, CodeMod: me.CodeMod, Picked: me.LastPickup, Score: me.Score, Yaw: round2(me.Yaw), Spawns: me.Spawns,
		}
		me.LastPickup = ""
		if me.CodeMod != 0 && !me.ModUntil.IsZero() {
			if left := me.ModUntil.Sub(now); left > 0 {
				msg.You.ModMs = left.Milliseconds()
			}
		}
		if me.Covered {
			msg.You.CoverMs = me.CoverUntil.Sub(now).Milliseconds()
		}
		if me.Dashing {
			msg.You.DashMs = me.DashUntil.Sub(now).Milliseconds()
		}
		if me.SonarActive {
			msg.You.SonarMs = me.SonarUntil.Sub(now).Milliseconds()
			for _, o := range w.Players {
				if o == me || !o.DeadUntil.IsZero() {
					continue
				}
				if d := math.Hypot(o.X-me.X, o.Y-me.Y); d <= SonarRange {
					msg.Sonar = append(msg.Sonar, sonarPing{
						Ang:  round2(math.Atan2(o.Y-me.Y, o.X-me.X)),
						Dist: round2(d),
					})
				}
			}
			sort.Slice(msg.Sonar, func(i, j int) bool { return msg.Sonar[i].Dist < msg.Sonar[j].Dist })
			if len(msg.Sonar) > 12 {
				msg.Sonar = msg.Sonar[:12]
			}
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

// allowedOrigins holds the exact origins (scheme://host[:port]) whose pages may open /ws.
// It is read once from PUBLIC_ORIGIN at startup, because the site's origin changes between
// localhost and the deployed domain. Empty means PUBLIC_ORIGIN is not set (see validOrigin).
var allowedOrigins map[string]bool

// normalizeOrigin turns " HTTPS://Example.com:443/ " into "https://example.com:443".
// It returns ok=false for anything that is not exactly http(s)://host[:port]:
// an empty value, "null", a path, a query, or a username.
func normalizeOrigin(s string) (string, bool) {
	s = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(s), "/"))
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" ||
		u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return "", false
	}
	return u.Scheme + "://" + u.Host, true
}

// parseAllowedOrigins reads a comma-separated list like
// "http://localhost:8080,https://cse312.peterlilley.dev". A bad entry is an error, so a typo
// in .env stops the server at startup instead of silently blocking every player.
func parseAllowedOrigins(list string) (map[string]bool, error) {
	set := map[string]bool{}
	for _, part := range strings.Split(list, ",") {
		if strings.TrimSpace(part) == "" {
			continue // allow a trailing comma
		}
		o, ok := normalizeOrigin(part)
		if !ok {
			return nil, fmt.Errorf("PUBLIC_ORIGIN: %q is not an origin like https://example.com", strings.TrimSpace(part))
		}
		set[o] = true
	}
	if len(set) == 0 {
		return nil, fmt.Errorf("PUBLIC_ORIGIN is set but lists no origins")
	}
	return set, nil
}

// validOrigin decides whether the page that opened this WebSocket is our own site.
// Browsers always send Origin on a WebSocket handshake, and page scripts cannot change it.
func validOrigin(r *http.Request) bool {
	origin, ok := normalizeOrigin(r.Header.Get("Origin"))
	if !ok {
		return false // missing, "null", or not http(s)://host
	}
	if len(allowedOrigins) > 0 {
		return allowedOrigins[origin] // exact match: scheme, host and port
	}
	// Fallback when PUBLIC_ORIGIN is not set: the page must come from the host this request
	// was sent to (nginx forwards the browser's Host with its port).
	u, _ := url.Parse(origin)
	if u.Host != strings.ToLower(r.Host) {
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
	reply := make(chan joinReply)
	inbox <- inMsg{kind: "join", name: name, send: send, reply: reply}
	joined := <-reply
	p := joined.player

	// first message: the map and the rules, so the client can draw the maze
	hello, _ := json.Marshal(map[string]any{"t": "welcome", "id": p.ID, "map": MapRows,
		"readRange": ReadRange, "digits": CodeDigits, "lava": joined.lava})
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
				if !ok { // the game loop closed send: either removed or replaced by a newer connection
					conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
					_ = conn.WriteMessage(websocket.CloseMessage,
						websocket.FormatCloseMessage(websocket.ClosePolicyViolation, "replaced by another session"))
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
	limit := newRateLimiter(msgRate, msgBurst, time.Now())
	for {
		_, data, err := conn.ReadMessage()
		if err != nil {
			break
		}
		if !limit.allow(time.Now()) {
			continue // over the per-connection message limit: drop it silently
		}
		var m clientMsg
		if json.Unmarshal(data, &m) != nil {
			continue
		}
		switch m.T {
		case "input":
			inbox <- inMsg{kind: "input", player: p, F: m.F, B: m.B, L: m.L, R: m.R, Yaw: m.Yaw}
		case "guess":
			// Allow variable length codes (MinCodeDigits..MaxCodeDigits) from powerups/lava.
			if len(m.Code) >= MinCodeDigits && len(m.Code) <= MaxCodeDigits && allDigits(m.Code) {
				inbox <- inMsg{kind: "guess", player: p, Code: m.Code}
			}
		}
	}
	inbox <- inMsg{kind: "leave", player: p}
}

// allDigits reports whether s is non-empty and every byte is an ASCII digit 0-9.
// (Checking bytes, not runes, means full-width digits like "１" are rejected too.)
func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// Per-connection message limit. The client sends 20 inputs a second, so 40 leaves plenty of room.
const (
	msgRate  = 40.0 // tokens added per second
	msgBurst = 40.0 // most tokens the bucket can hold
)

// rateLimiter is a token bucket: each message spends one token, and tokens refill at a steady
// rate up to a maximum. Each connection has its own, used only by its reader goroutine (no locks).
// Time is passed in, so tests can use made-up times instead of sleeping.
type rateLimiter struct {
	tokens, rate, burst float64
	last                time.Time
}

func newRateLimiter(rate, burst float64, now time.Time) *rateLimiter {
	return &rateLimiter{tokens: burst, rate: rate, burst: burst, last: now}
}

// allow refills the bucket for the time since the last call, then spends one token if there is one.
func (l *rateLimiter) allow(now time.Time) bool {
	l.tokens += now.Sub(l.last).Seconds() * l.rate
	if l.tokens > l.burst {
		l.tokens = l.burst
	}
	l.last = now
	if l.tokens < 1 {
		return false
	}
	l.tokens--
	return true
}

func envInt(k string, d int) int {
	if v, err := strconv.Atoi(os.Getenv(k)); err == nil {
		return v
	}
	return d
}

// registerStatic serves the client files. Each file is listed by name so nothing
// else in ./public is exposed by accident.
func registerStatic(r *gin.Engine) {
	r.StaticFile("/", "./public/index.html")
	r.StaticFile("/game.js", "./public/game.js")
	r.StaticFile("/three.min.js", "./public/three.min.js")
	// PWA files: the manifest makes the site installable as an app (e.g. Microsoft Store).
	r.StaticFile("/manifest.json", "./public/manifest.json")
	// Service worker: must be served from the root so it can control the whole site.
	r.StaticFile("/sw.js", "./public/sw.js")
	// App icons. Static (not StaticFS) with listing off: /icons/ itself returns 404.
	r.Static("/icons", "./public/icons")
}

func main() {
	var err error
	// Allowed origins for /ws (checked first, so a typo in .env fails fast).
	if v := strings.TrimSpace(os.Getenv("PUBLIC_ORIGIN")); v != "" {
		allowedOrigins, err = parseAllowedOrigins(v)
		if err != nil {
			log.Fatal(err)
		}
		log.Printf("WebSocket origins allowed: %s", v)
	} else {
		log.Printf("WARNING: PUBLIC_ORIGIN is not set; /ws falls back to requiring Origin's host to equal the Host header")
	}

	// Which map to play (MAP setting; default plaza). Chosen once: the client builds it once per page load.
	mapName, mapRows, err := selectMap(os.Getenv("MAP"))
	if err != nil {
		log.Fatal(err)
	}
	MapRows = mapRows
	log.Printf("map: %s (%d x %d tiles)", mapName, len(MapRows[0]), len(MapRows))

	keyURL := os.Getenv("AUTH_PUBLIC_KEY_URL")
	if keyURL == "" {
		keyURL = "http://auth:8080/public-key"
	}
	pubKey, err = fetchPublicKey(keyURL)
	if err != nil {
		log.Fatalf("could not fetch auth public key: %v", err)
	}

	bots := envInt("BOTS", 4)
	speed := float64(envInt("BOT_TYPING_TENTHS", 25)) / 10 // digits per second
	go runGame(bots, speed)

	r := gin.Default() // router with request logging and panic recovery
	r.SetTrustedProxies(nil)

	registerStatic(r)

	// WebSocket endpoint: handleWS is a plain net/http handler, WrapF lets Gin call it.
	r.GET("/ws", gin.WrapF(handleWS))

	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	log.Printf("Face-off prototype on http://localhost:%s (bots: %d, bot typing: %.1f digits/s)", port, bots, speed)
	log.Fatal(r.Run(":" + port))
}
