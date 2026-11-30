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
	TickRate     = 30   // simulation steps per second
	MoveSpeed    = 3.0  // tiles per second
	Radius       = 0.3  // player radius in tiles
	SeeRange     = 25.0 // how far the server sends you other players
	SeeHalfAngle = 80.0 // degrees either side of where you look (wider than the camera, to avoid pop-in)
	ReadRange    = 6.0  // how close you must be to read a code
	ReadAimHalf  = 25.0 // the target must be near the middle of your view
	ReadFaceHalf = 60.0 // YOU must be in front of the target (the code is on their forehead)
	Lockout      = 1500 * time.Millisecond
	RespawnDelay = 2 * time.Second // show the eliminated player a countdown before respawning
	CodeDigits   = 3
)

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

// plazaMap is a tactical arena, mirrored left-right and top-bottom so no area is better than its
// mirror image. North and south halls give long sightlines; the corner rooms are close quarters
// with pillars to hide your face behind; 1-tile doorways are chokepoints; the central plaza is
// the contested area, with pillars as cover; gaps beside the plaza are flanking routes.
var plazaMap = []string{
	"###################################",
	"#.......#.................#.......#",
	"#.......#.................#.......#",
	"#..##...#...##.......##...#...##..#",
	"#..##.......#.........#.......##..#",
	"#.......#...#.........#...#.......#",
	"###.#####...##.#####.##...#####.###",
	"#.......#.................#.......#",
	"#.......#.....#.....#.....#.......#",
	"#...#.........#.....#.........#...#",
	"#...#............#............#...#",
	"#...#.........#.....#.........#...#",
	"#.......#.....#.....#.....#.......#",
	"#.......#.................#.......#",
	"###.#####...##.#####.##...#####.###",
	"#.......#...#.........#...#.......#",
	"#..##.......#.........#.......##..#",
	"#..##...#...##.......##...#...##..#",
	"#.......#.................#.......#",
	"#.......#.................#.......#",
	"###################################",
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

	Bot  *BotBrain   // nil for humans
	Send chan []byte // nil for bots
}

type World struct {
	Players map[int]*Player
	nextID  int
	Events  []string // things that happened this tick, sent to everyone
}

func NewWorld() *World { return &World{Players: map[int]*Player{}, nextID: 1} }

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
	if !v.DeadUntil.IsZero() || !t.DeadUntil.IsZero() {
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

func (w *World) newCode() string {
	for {
		c := fmt.Sprintf("%0*d", CodeDigits, rand.Intn(int(math.Pow10(CodeDigits))))
		taken := false
		for _, p := range w.Players {
			if p.Code == c {
				taken = true
			}
		}
		if !taken {
			return c
		}
	}
}

// Respawn on a random floor tile, preferring one far from everybody else.
func (w *World) respawn(p *Player) {
	previousCode := p.Code
	p.DeadUntil = time.Time{}
	p.KilledBy = ""
	p.LockedUntil = time.Time{}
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
	p.Code = ""
	for {
		p.Code = w.newCode()
		if p.Code != previousCode {
			break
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
	nx := p.X + dx/l*MoveSpeed*dt
	ny := p.Y + dy/l*MoveSpeed*dt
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
		if t != p && t.Code == code && canRead(p, t) {
			p.Score++
			t.Tagged++
			w.Events = append(w.Events, fmt.Sprintf("%s read %s and tagged %s", p.Name, code, t.Name))
			t.DeadUntil = now.Add(RespawnDelay)
			t.KilledBy = p.Name
			t.Fwd, t.Back, t.Left, t.Right = false, false, false, false
			return
		}
	}
	p.LockedUntil = now.Add(Lockout)
	if p.Bot == nil {
		w.Events = append(w.Events, p.Name+" guessed wrong")
	}
}
