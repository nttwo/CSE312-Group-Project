package main

// bots.go: simple server-side bots, so one person can test alone.
// Bots follow exactly the same rules as humans: they can only guess codes they canRead.

import (
	"math"
	"math/rand"
	"time"
)

type BotBrain struct {
	Path      [][2]int // tiles to walk through, from a breadth-first search
	TargetID  int      // who the bot is currently reading
	Progress  float64  // digits "typed" so far
	ReactLeft float64  // seconds before it starts typing
	TypeSpeed float64  // digits per second
}

var botNames = []string{"Waffle", "Noodle", "Pickle", "Gizmo", "Bean", "Toast", "Kazoo", "Spork"}

// bfs returns the tile path from (sr, sc) to (tr, tc) through floor tiles.
func bfs(sr, sc, tr, tc int) [][2]int {
	rows, cols := len(MapRows), len(MapRows[0])
	prev := make([][2]int, rows*cols)
	seen := make([]bool, rows*cols)
	q := [][2]int{{sr, sc}}
	seen[sr*cols+sc] = true
	for len(q) > 0 {
		cur := q[0]
		q = q[1:]
		if cur[0] == tr && cur[1] == tc {
			var path [][2]int
			for at := cur; at != [2]int{sr, sc}; at = prev[at[0]*cols+at[1]] {
				path = append([][2]int{at}, path...)
			}
			return path
		}
		for _, d := range [][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
			r, c := cur[0]+d[0], cur[1]+d[1]
			if r >= 0 && r < rows && c >= 0 && c < cols && !seen[r*cols+c] && MapRows[r][c] != '#' {
				seen[r*cols+c] = true
				prev[r*cols+c] = cur
				q = append(q, [2]int{r, c})
			}
		}
	}
	return nil
}

func randomFloor() (int, int) {
	for {
		r, c := rand.Intn(len(MapRows)), rand.Intn(len(MapRows[0]))
		if MapRows[r][c] != '#' {
			return r, c
		}
	}
}

func turnToward(p *Player, want, rate, dt float64) {
	d := math.Mod(want-p.Yaw+3*math.Pi, 2*math.Pi) - math.Pi
	step := rate * dt
	if math.Abs(d) <= step {
		p.Yaw = want
	} else if d > 0 {
		p.Yaw += step
	} else {
		p.Yaw -= step
	}
}

func (w *World) thinkBot(b *Player, dt float64, now time.Time) {
	br := b.Bot
	b.Fwd, b.Back, b.Left, b.Right = false, false, false, false

	// 1. Is there someone I can see? Turn to face them. That starts a duel: we can now both read each other.
	var seen *Player
	best := math.MaxFloat64
	for _, o := range w.Players {
		if o != b && canSee(b, o) {
			if d := math.Hypot(o.X-b.X, o.Y-b.Y); d < best {
				best, seen = d, o
			}
		}
	}

	if seen != nil && best < 9 {
		turnToward(b, math.Atan2(seen.Y-b.Y, seen.X-b.X), 4.0, dt)
		if best > ReadRange*0.7 {
			b.Fwd = true // walk closer to read
		} else if rand.Float64() < dt*1.5 {
			b.Left = rand.Intn(2) == 0 // a little strafing so they are not sitting ducks
			b.Right = !b.Left
		}
		br.Path = nil
	} else {
		// 2. Nobody around: wander through the maze.
		if len(br.Path) == 0 {
			r, c := randomFloor()
			br.Path = bfs(int(b.Y), int(b.X), r, c)
		}
		if len(br.Path) > 0 {
			next := br.Path[0]
			tx, ty := float64(next[1])+0.5, float64(next[0])+0.5
			if math.Hypot(tx-b.X, ty-b.Y) < 0.15 {
				br.Path = br.Path[1:]
			} else {
				turnToward(b, math.Atan2(ty-b.Y, tx-b.X), 6.0, dt)
				b.Fwd = angleDiff(math.Atan2(ty-b.Y, tx-b.X), b.Yaw) < 0.6
			}
		}
	}

	// 3. Typing: if I can read someone, react, then type their code one digit at a time.
	var target *Player
	for _, o := range w.Players {
		if o != b && canRead(b, o) {
			target = o
			break
		}
	}
	if target == nil || now.Before(b.LockedUntil) {
		br.TargetID, br.Progress = 0, 0
		return
	}
	if target.ID != br.TargetID {
		br.TargetID, br.Progress, br.ReactLeft = target.ID, 0, 0.35+rand.Float64()*0.4
	}
	if br.ReactLeft > 0 {
		br.ReactLeft -= dt
		return
	}
	br.Progress += br.TypeSpeed * dt
	if br.Progress >= float64(len(target.Code)) {
		code := target.Code
		if rand.Float64() < 0.1 { // bots fumble sometimes
			code = w.newCodeOfLength(len(target.Code))
		}
		w.Guess(b, code, now)
		br.TargetID, br.Progress = 0, 0
	}
}
