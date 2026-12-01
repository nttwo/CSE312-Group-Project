package main

// game.go: the world and the rules. Only the game loop goroutine (hub.go) touches this state,
// so nothing here needs a lock.

import (
	"fmt"
	"math"
	"math/rand"
	"sort"
	"strings"
	"time"
)

const (
	TickRate      = 30                      // simulation steps per second
	MoveSpeed     = 3.0                     // tiles per second
	Radius        = 0.3                     // player radius in tiles
	SeeRange      = 25.0                    // how far the server sends you other players
	SeeHalfAngle  = 80.0                    // degrees either side of where you look (wider than the camera, to avoid pop-in)
	ReadRange     = 6.0                     // how close you must be to read a code
	ReadAimHalf   = 25.0                    // the target must be near the middle of your view
	ReadFaceHalf  = 60.0                    // YOU must be in front of the target (the code is on their forehead)
	Lockout       = 1500 * time.Millisecond // first wrong guess; it doubles for each wrong guess in a row
	LockoutMax    = 6 * time.Second         // the doubling stops here
	StreakReset   = 20 * time.Second        // this long without a wrong guess and the next lockout is short again
	DossierTTL    = 60 * time.Second        // a code you read stays usable this long (if it is still theirs)
	RespawnDelay  = 2 * time.Second         // show the eliminated player a countdown before respawning
	CodeDigits    = 4
	MinCodeDigits = 1
	MaxCodeDigits = CodeDigits + 1
	ModDuration   = 8 * time.Second
	CoverDuration = 3 * time.Second
	DashDuration  = 6 * time.Second
	SonarDuration = 4 * time.Second
	DashMult      = 1.6
	SonarRange    = 14.0
	LavaWait      = 4 * time.Second
	PickupRadius  = 0.70
	PickupRespawn = 12 * time.Second

	// KickedCloseCode is the WebSocket close code sent to a connection that was replaced by a newer
	// connection of the same user. 4000-4999 are free for apps to define (1008 = session expired).
	KickedCloseCode = 4001
)

var pickupKinds = []string{"plus1", "cover", "reroll", "dash", "sonar"}

type Pickup struct {
	ID   int     `json:"id"`
	Kind string  `json:"kind"`
	X    float64 `json:"x"`
	Y    float64 `json:"y"`
}

type pendingPickupSpawn struct {
	At   time.Time
	Kind string
}

type LavaPatch struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	R float64 `json:"r"`
}

// knownCode is one entry in a player's dossier: a code they read, and when they last read it.
type knownCode struct {
	Code   string
	SeenAt time.Time
}

// Maps: '#' is a wall tile, '.' is floor. The server picks one at startup (MAP setting, see
// selectMap) and sends it to every client in the welcome message, so both use the same map.

// mazeMap is the original prototype maze. The rule tests in game_test.go use its coordinates.
var mazeMap = []string{
	"######################",
	"#.......#............#",
	"#.##.##.#.####.####..#",
	"#.#.....#....#....#..#",
	"#.#.###.####.#.##.#..#",
	"#...#..........#.....#",
	"###.#.##.####..#.###.#",
	"#.....#....#.......#.#",
	"#.###.#.##.#.#####.#.#",
	"#...#...#........#...#",
	"#.#.###.#.######.###.#",
	"#.#.........#........#",
	"#.####.####.#.######.#",
	"#....................#",
	"######################",
}

// plazaMap is a 51x31 tactical arena (1,251 floor tiles for 40-50 players), mirrored left-right
// and top-bottom so no area is better than its mirror image. North/south halls give sightlines;
// corner rooms and wings have pillars for cover; 1-tile tunnels carry lava hazards; central plaza
// and 4-tile diagonal flanks keep movement flowing without bottlenecks.
var plazaMap = []string{
	"###################################################",
	"#...........#.........................#...........#",
	"#...........#.........................#...........#",
	"#...##......#............#............#......##...#",
	"#...##...........##.............##...........##...#",
	"#................##.............##................#",
	"#.......#...#.........................#...#.......#",
	"#...........#.........................#...........#",
	"#...........#.........................#...........#",
	"#####.#######....###.#########.###....#######.#####",
	"#...........#....#...............#....#...........#",
	"#...........#....#...............#....#...........#",
	"#...........#........#.......#........#...........#",
	"#....#......#.........................#......#....#",
	"#.................................................#",
	"#.......#.................................#.......#",
	"#.................................................#",
	"#....#......#.........................#......#....#",
	"#...........#........#.......#........#...........#",
	"#...........#....#...............#....#...........#",
	"#...........#....#...............#....#...........#",
	"#####.#######....###.#########.###....#######.#####",
	"#...........#.........................#...........#",
	"#...........#.........................#...........#",
	"#.......#...#.........................#...#.......#",
	"#................##.............##................#",
	"#...##...........##.............##...........##...#",
	"#...##......#............#............#......##...#",
	"#...........#.........................#...........#",
	"#...........#.........................#...........#",
	"###################################################",
}

// maps lists every map the MAP setting can choose.
var maps = map[string][]string{"maze": mazeMap, "plaza": plazaMap}

const defaultMap = "plaza"

// MapRows is the map in play. It stays mazeMap until main() calls selectMap,
// which is why the tests (which never run main) play on the maze.
var MapRows = mazeMap

// selectMap returns the map called name ("" means defaultMap), or an error listing the choices.
func selectMap(name string) (string, []string, error) {
	name = strings.ToLower(strings.TrimSpace(name))
	if name == "" {
		name = defaultMap
	}
	m, ok := maps[name]
	if !ok {
		names := make([]string, 0, len(maps))
		for n := range maps {
			names = append(names, n)
		}
		sort.Strings(names)
		return "", nil, fmt.Errorf("MAP=%q is not a map; choose one of: %s", name, strings.Join(names, ", "))
	}
	return name, m, nil
}

type Player struct {
	ID        int
	Name      string
	X, Y      float64 // position in tiles (x = column, y = row)
	Yaw       float64 // facing angle in radians; forward = (cos Yaw, sin Yaw)
	Code      string
	Score     int
	Tagged    int
	Spawns    int       // goes up on every respawn, so the client knows to take the new facing direction
	DeadUntil time.Time // nonzero while waiting for the two-second respawn
	KilledBy  string    // shown only to the eliminated player during the countdown

	// latest input from the client
	Fwd, Back, Left, Right bool
	LockedUntil            time.Time

	// The dossier: codes this player has read, by target ID. Server-only: never sent to any client,
	// so players still have to remember the digits themselves.
	Known map[int]knownCode

	WrongStreak int       // wrong guesses in a row (sets the next lockout length)
	LastWrong   time.Time // when the last wrong guess happened

	CodeMod     int       // offset from CodeDigits (-3..+1), giving 1..5 digit codes
	ModUntil    time.Time // when CodeMod resets back to 0
	LavaUntil   time.Time // cooldown before lava shrinks CodeMod again
	CoverUntil  time.Time
	DashUntil   time.Time
	SonarUntil  time.Time
	Covered     bool
	Dashing     bool
	SonarActive bool
	LastPickup  string

	Bot  *BotBrain   // nil for humans
	Send chan []byte // nil for bots

	// KickReason is set by the game loop just BEFORE it closes Send, when a newer connection of the
	// same user replaces this one. The writer goroutine reads it only AFTER it sees Send closed.
	// Go guarantees writes made before close(ch) are visible to a goroutine that has seen ch
	// closed, so no lock is needed.
	KickReason string
}

type World struct {
	Players       map[int]*Player
	nextID        int
	Events        []string // things that happened this tick, sent to everyone
	Pickups       []Pickup
	Lava          []LavaPatch
	nextPickupID  int
	pendingPickup []pendingPickupSpawn
}

func NewWorld() *World { return &World{Players: map[int]*Player{}, nextID: 1, nextPickupID: 1} }

func isWall(x, y float64) bool {
	r, c := int(math.Floor(y)), int(math.Floor(x))
	if r < 0 || r >= len(MapRows) || c < 0 || c >= len(MapRows[0]) {
		return true
	}
	return MapRows[r][c] == '#'
}

// A circle of radius Radius at (x, y) hits a wall if any of its 4 "corners" is in a wall tile.
func blocked(x, y float64) bool {
	return isWall(x-Radius, y-Radius) || isWall(x+Radius, y-Radius) ||
		isWall(x-Radius, y+Radius) || isWall(x+Radius, y+Radius)
}

// Line of sight: walk along the segment in small steps and stop at the first wall tile.
func lineOfSight(ax, ay, bx, by float64) bool {
	d := math.Hypot(bx-ax, by-ay)
	steps := int(d / 0.1)
	for i := 1; i < steps; i++ {
		t := float64(i) / float64(steps)
		if isWall(ax+(bx-ax)*t, ay+(by-ay)*t) {
			return false
		}
	}
	return true
}

func angleDiff(a, b float64) float64 {
	d := math.Mod(a-b+math.Pi, 2*math.Pi)
	if d < 0 {
		d += 2 * math.Pi
	}
	return math.Abs(d - math.Pi)
}

func rad(deg float64) float64 { return deg * math.Pi / 180 }

// canSee: should the server send player t to viewer v at all? (interest management)
func canSee(v, t *Player) bool {
	if !v.DeadUntil.IsZero() || !t.DeadUntil.IsZero() {
		return false
	}
	if math.Hypot(t.X-v.X, t.Y-v.Y) > SeeRange {
		return false
	}
	if angleDiff(math.Atan2(t.Y-v.Y, t.X-v.X), v.Yaw) > rad(SeeHalfAngle) {
		return false
	}
	return lineOfSight(v.X, v.Y, t.X, t.Y)
}

// canRead: may viewer v know target t's code right now? This is THE rule of the game.
func canRead(v, t *Player) bool {
	if !v.DeadUntil.IsZero() || !t.DeadUntil.IsZero() || t.Covered {
		return false
	}
	if math.Hypot(t.X-v.X, t.Y-v.Y) > ReadRange {
		return false
	}
	if angleDiff(math.Atan2(t.Y-v.Y, t.X-v.X), v.Yaw) > rad(ReadAimHalf) { // v is looking at t
		return false
	}
	if angleDiff(math.Atan2(v.Y-t.Y, v.X-t.X), t.Yaw) > rad(ReadFaceHalf) { // t is facing v
		return false
	}
	return lineOfSight(v.X, v.Y, t.X, t.Y)
}

func (w *World) codeDigitsFor(p *Player) int {
	n := CodeDigits + p.CodeMod
	if n < MinCodeDigits {
		return MinCodeDigits
	}
	if n > MaxCodeDigits {
		return MaxCodeDigits
	}
	return n
}

func (w *World) codeTaken(c string) bool {
	for _, p := range w.Players {
		if p.Code == c {
			return true
		}
	}
	return false
}

func (w *World) newCodeOfLength(length int) string {
	if length < MinCodeDigits {
		length = MinCodeDigits
	}
	if length > MaxCodeDigits {
		length = MaxCodeDigits
	}
	// When down to 1 digit (only 10 codes), try all 10 in shuffled order before falling back to 2 digits
	// so 40-50 players can never deadlock.
	if length == 1 {
		for _, d := range rand.Perm(10) {
			c := fmt.Sprintf("%d", d)
			if !w.codeTaken(c) {
				return c
			}
		}
		length = 2
	}
	maxVal := int(math.Pow10(length))
	for {
		c := fmt.Sprintf("%0*d", length, rand.Intn(maxVal))
		if !w.codeTaken(c) {
			return c
		}
	}
}

func (w *World) newCode() string {
	return w.newCodeOfLength(CodeDigits)
}

// assignFreshCode gives p a new unique code matching their current modifier, different from their previous one.
func (w *World) assignFreshCode(p *Player) {
	previousCode := p.Code
	digits := w.codeDigitsFor(p)
	p.Code = ""
	for {
		c := w.newCodeOfLength(digits)
		if c != previousCode {
			p.Code = c
			return
		}
	}
}

// Respawn on a random floor tile, preferring one far from everybody else and clear of lava.
func (w *World) respawn(p *Player) {
	p.DeadUntil = time.Time{}
	p.KilledBy = ""
	p.LockedUntil = time.Time{}
	p.CodeMod = 0
	p.ModUntil = time.Time{}
	p.LavaUntil = time.Time{}
	p.CoverUntil = time.Time{}
	p.DashUntil = time.Time{}
	p.SonarUntil = time.Time{}
	p.Covered = false
	p.Dashing = false
	p.SonarActive = false
	p.LastPickup = ""
	p.Fwd, p.Back, p.Left, p.Right = false, false, false, false
	if p.Bot != nil {
		*p.Bot = BotBrain{TypeSpeed: p.Bot.TypeSpeed}
	}
	bestX, bestY, bestD := 1.5, 1.5, -1.0
	for try := 0; try < 30; try++ {
		r, c := rand.Intn(len(MapRows)), rand.Intn(len(MapRows[0]))
		if MapRows[r][c] == '#' {
			continue
		}
		x, y := float64(c)+0.5, float64(r)+0.5
		if w.inLava(x, y, 0.5) {
			continue
		}
		near := 99.0
		for _, o := range w.Players {
			if o != p {
				near = math.Min(near, math.Hypot(o.X-x, o.Y-y))
			}
		}
		if near > bestD {
			bestX, bestY, bestD = x, y, near
		}
	}
	p.X, p.Y = bestX, bestY
	// face the longest open corridor, not a wall
	bestRun := -1
	for _, a := range []float64{0, math.Pi / 2, math.Pi, -math.Pi / 2} {
		run := 0
		for run < 20 && !isWall(p.X+math.Cos(a)*float64(run+1), p.Y+math.Sin(a)*float64(run+1)) {
			run++
		}
		if run > bestRun {
			bestRun, p.Yaw = run, a
		}
	}
	p.Spawns++
	w.assignFreshCode(p)
}

func (w *World) inLava(x, y, pad float64) bool {
	for _, lv := range w.Lava {
		if math.Hypot(x-lv.X, y-lv.Y) <= lv.R+pad {
			return true
		}
	}
	return false
}

func (w *World) spawnOnePickup(kind string) {
	if kind == "" {
		kind = pickupKinds[rand.Intn(len(pickupKinds))]
	}
	for try := 0; try < 60; try++ {
		r, c := rand.Intn(len(MapRows)), rand.Intn(len(MapRows[0]))
		if MapRows[r][c] == '#' {
			continue
		}
		x, y := float64(c)+0.5, float64(r)+0.5
		if w.inLava(x, y, 0.7) {
			continue
		}
		dup := false
		for _, pk := range w.Pickups {
			if math.Hypot(x-pk.X, y-pk.Y) < 2.0 {
				dup = true
				break
			}
		}
		if !dup {
			w.Pickups = append(w.Pickups, Pickup{ID: w.nextPickupID, Kind: kind, X: x, Y: y})
			w.nextPickupID++
			return
		}
	}
}

// spawnHazards initializes lava patches and powerup pickups on open floor tiles.
func (w *World) spawnHazards() {
	w.Lava = nil
	if len(MapRows[0]) >= 30 {
		// Plaza arena (51x31): 4 diagonal flank pools, 8 narrow 1-tile choke tunnels,
		// 4 hall/wing pools, and 4 central plaza ring hazards (20 symmetric patches total).
		candidates := []LavaPatch{
			{X: 15.5, Y: 11.5, R: 0.95},
			{X: 35.5, Y: 11.5, R: 0.95},
			{X: 15.5, Y: 19.5, R: 0.95},
			{X: 35.5, Y: 19.5, R: 0.95},
			{X: 5.5, Y: 9.5, R: 0.56},
			{X: 45.5, Y: 9.5, R: 0.56},
			{X: 5.5, Y: 21.5, R: 0.56},
			{X: 45.5, Y: 21.5, R: 0.56},
			{X: 20.5, Y: 9.5, R: 0.56},
			{X: 30.5, Y: 9.5, R: 0.56},
			{X: 20.5, Y: 21.5, R: 0.56},
			{X: 30.5, Y: 21.5, R: 0.56},
			{X: 25.5, Y: 5.5, R: 1.05},
			{X: 25.5, Y: 25.5, R: 1.05},
			{X: 3.5, Y: 15.5, R: 0.95},
			{X: 47.5, Y: 15.5, R: 0.95},
			{X: 23.5, Y: 13.5, R: 0.85},
			{X: 27.5, Y: 13.5, R: 0.85},
			{X: 23.5, Y: 17.5, R: 0.85},
			{X: 27.5, Y: 17.5, R: 0.85},
		}
		for _, lv := range candidates {
			if !isWall(lv.X, lv.Y) {
				w.Lava = append(w.Lava, lv)
			}
		}
	} else {
		// Maze fallback: keep pools away from row 13 rule tests.
		for _, lv := range []LavaPatch{{X: 11.5, Y: 5.5, R: 0.85}, {X: 16.5, Y: 9.5, R: 0.85}} {
			if !isWall(lv.X, lv.Y) {
				w.Lava = append(w.Lava, lv)
			}
		}
	}
	count := len(pickupKinds) * 2
	if len(MapRows[0]) < 40 {
		count = len(pickupKinds)
	}
	if len(MapRows[0]) < 25 {
		count = 3
	}
	for i := 0; i < count; i++ {
		w.spawnOnePickup(pickupKinds[i%len(pickupKinds)])
	}
}

func (w *World) applyPickup(p *Player, kind string, now time.Time) {
	p.LastPickup = kind
	switch kind {
	case "plus1":
		if p.CodeMod < 1 {
			p.CodeMod++
		}
		p.ModUntil = now.Add(ModDuration)
		w.assignFreshCode(p)
		w.Events = append(w.Events, p.Name+" picked up +1 Digit")
	case "cover":
		p.CoverUntil = now.Add(CoverDuration)
		p.Covered = true
		w.Events = append(w.Events, p.Name+" picked up Code Cover")
	case "reroll":
		w.assignFreshCode(p)
		w.Events = append(w.Events, p.Name+" scrambled their code")
	case "dash":
		p.DashUntil = now.Add(DashDuration)
		p.Dashing = true
		w.Events = append(w.Events, p.Name+" picked up Dash")
	case "sonar":
		p.SonarUntil = now.Add(SonarDuration)
		p.SonarActive = true
		w.Events = append(w.Events, p.Name+" activated Sonar Ping")
	}
}

// advanceModifiers handles buff/debuff expiry, pickup collection/respawn, and lava hits.
func (w *World) advanceModifiers(now time.Time) {
	// Respawn consumed pickups
	keptPending := w.pendingPickup[:0]
	for _, pending := range w.pendingPickup {
		if !now.Before(pending.At) {
			w.spawnOnePickup(pending.Kind)
		} else {
			keptPending = append(keptPending, pending)
		}
	}
	w.pendingPickup = keptPending

	for _, p := range w.Players {
		if !p.DeadUntil.IsZero() {
			continue
		}
		if p.CodeMod != 0 && !p.ModUntil.IsZero() && !now.Before(p.ModUntil) {
			p.CodeMod = 0
			p.ModUntil = time.Time{}
			w.assignFreshCode(p)
			if p.Send != nil {
				w.Events = append(w.Events, p.Name+"'s code length returned to normal")
			}
		}
		p.Covered = !p.CoverUntil.IsZero() && now.Before(p.CoverUntil)
		if !p.Covered {
			p.CoverUntil = time.Time{}
		}
		p.Dashing = !p.DashUntil.IsZero() && now.Before(p.DashUntil)
		if !p.Dashing {
			p.DashUntil = time.Time{}
		}
		p.SonarActive = !p.SonarUntil.IsZero() && now.Before(p.SonarUntil)
		if !p.SonarActive {
			p.SonarUntil = time.Time{}
		}

		// Pickups
		for i := 0; i < len(w.Pickups); i++ {
			pk := w.Pickups[i]
			if math.Hypot(p.X-pk.X, p.Y-pk.Y) <= PickupRadius {
				w.Pickups = append(w.Pickups[:i], w.Pickups[i+1:]...)
				w.pendingPickup = append(w.pendingPickup, pendingPickupSpawn{At: now.Add(PickupRespawn), Kind: pk.Kind})
				w.applyPickup(p, pk.Kind, now)
				break
			}
		}
		// Lava (-1 digit down to MinCodeDigits=1)
		for _, lv := range w.Lava {
			if math.Hypot(p.X-lv.X, p.Y-lv.Y) <= lv.R && !now.Before(p.LavaUntil) {
				p.LavaUntil = now.Add(LavaWait)
				p.ModUntil = now.Add(ModDuration)
				if w.codeDigitsFor(p) > MinCodeDigits {
					p.CodeMod--
					w.assignFreshCode(p)
					w.Events = append(w.Events, fmt.Sprintf("%s stepped in lava (-1 digit)", p.Name))
				}
				break
			}
		}
	}
}

// advanceRespawns is called by the single game-loop goroutine each simulation tick.
// Players stay out of movement, vision and combat until their countdown expires.
func (w *World) advanceRespawns(now time.Time) {
	for _, p := range w.Players {
		if !p.DeadUntil.IsZero() && !now.Before(p.DeadUntil) {
			w.respawn(p)
		}
	}
}

func (w *World) AddPlayer(name string, send chan []byte, bot *BotBrain) *Player {
	p := &Player{ID: w.nextID, Name: name, Send: send, Bot: bot}
	w.nextID++
	w.Players[p.ID] = p
	w.respawn(p)
	w.Events = append(w.Events, name+" joined")
	return p
}

func (w *World) move(p *Player, dt float64) {
	if !p.DeadUntil.IsZero() {
		return
	}
	fx, fy := math.Cos(p.Yaw), math.Sin(p.Yaw) // forward
	rx, ry := -fy, fx                          // right
	var dx, dy float64
	if p.Fwd {
		dx, dy = dx+fx, dy+fy
	}
	if p.Back {
		dx, dy = dx-fx, dy-fy
	}
	if p.Right {
		dx, dy = dx+rx, dy+ry
	}
	if p.Left {
		dx, dy = dx-rx, dy-ry
	}
	l := math.Hypot(dx, dy)
	if l == 0 {
		return
	}
	speed := MoveSpeed
	if p.Dashing {
		speed *= DashMult
	}
	nx := p.X + dx/l*speed*dt
	ny := p.Y + dy/l*speed*dt
	if !blocked(nx, p.Y) { // move one axis at a time so you slide along walls
		p.X = nx
	}
	if !blocked(p.X, ny) {
		p.Y = ny
	}
}

// Guess is the whole combat system. The message only carries the code, never a target:
// the server looks for someone YOU can read right now who wears that code.
func (w *World) Guess(p *Player, code string, now time.Time) {
	if !p.DeadUntil.IsZero() || now.Before(p.LockedUntil) {
		return // dead or still locked out: ignore it
	}
	for _, t := range w.Players {
		if t != p && t.DeadUntil.IsZero() && t.Code == code && knows(p, t, now) {
			p.Score++
			t.Tagged++
			w.Events = append(w.Events, fmt.Sprintf("%s read %s and tagged %s", p.Name, code, t.Name))
			t.DeadUntil = now.Add(RespawnDelay)
			t.KilledBy = p.Name
			t.Fwd, t.Back, t.Left, t.Right = false, false, false, false
			p.WrongStreak = 0    // a hit forgives earlier mistakes
			w.assignFreshCode(p) // rotate the tagger's code so the tagged player can't respawn and execute them with the old one
			return
		}
	}

	// Wrong guess: the lockout doubles for each wrong guess in a row (1.5 s, 3 s, 6 s, 6 s, ...),
	// because players can now execute from anywhere and guessing must not be cheap.
	if now.Sub(p.LastWrong) > StreakReset {
		p.WrongStreak = 0
	}
	p.WrongStreak++
	p.LastWrong = now
	p.LockedUntil = now.Add(lockoutFor(p.WrongStreak))
	if p.Bot == nil {
		w.Events = append(w.Events, p.Name+" guessed wrong")
	}
}

// lockoutFor returns the lockout after the streak-th wrong guess in a row.
func lockoutFor(streak int) time.Duration {
	d := Lockout
	for i := 1; i < streak && d < LockoutMax; i++ {
		d *= 2
	}
	if d > LockoutMax {
		d = LockoutMax
	}
	return d
}

// knows reports whether p may use t's current code: p can read t right now, or p read this same
// code within DossierTTL. Distance doesn't matter for the second case: that is "execute from anywhere".
func knows(p, t *Player, now time.Time) bool {
	if canRead(p, t) {
		return true
	}
	k, ok := p.Known[t.ID]
	return ok && k.Code == t.Code && now.Sub(k.SeenAt) <= DossierTTL
}

// join adds a human player. One connection per username: if a human with the same name
// (ignoring case, like auth does) is already playing, that older connection is removed first and told why (KickReason).
// Bots are never replaced, even if a user registered a bot's name.
func (w *World) join(name string, send chan []byte) *Player {
	for _, old := range w.Players {
		if old.Send != nil && strings.EqualFold(old.Name, name) { // Tin == tin: one account
			old.KickReason = "replaced by a newer connection"
			w.remove(old)
		}
	}
	return w.AddPlayer(name, send, nil)
}

// remove takes a human player out of the game: out of the world and everyone's dossier, and
// closes their Send channel so their writer goroutine ends the connection. Calling it again for
// a player who is already gone does nothing, so a late "leave" can't close Send twice (a panic).
func (w *World) remove(p *Player) {
	if w.Players[p.ID] != p { // not in the world (a missing ID gives nil)
		return
	}
	delete(w.Players, p.ID)
	w.forgetPlayer(p.ID)
	close(p.Send)
	w.Events = append(w.Events, p.Name+" left")
}

// forgetPlayer removes a player who left from everyone's dossier. IDs are never reused,
// so without this, dossiers would keep growing on a long-running server.
func (w *World) forgetPlayer(id int) {
	for _, p := range w.Players {
		delete(p.Known, id)
	}
}

// learnCodes adds every code each player can read right now to their dossier.
// It runs every tick, from the game loop goroutine only (no locks needed).
func (w *World) learnCodes(now time.Time) {
	for _, p := range w.Players {
		for _, t := range w.Players {
			if t == p || !canRead(p, t) {
				continue
			}
			if p.Known == nil {
				p.Known = map[int]knownCode{}
			}
			p.Known[t.ID] = knownCode{Code: t.Code, SeenAt: now}
		}
	}
}
