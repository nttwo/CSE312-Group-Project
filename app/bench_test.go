package main

// bench_test.go: how long one game tick takes with many players.
// Run: go test -run=^$ -bench=Tick -benchtime=2s
// The budget is 1/TickRate = 33 ms per tick; anything near that makes the game stutter.

import (
	"fmt"
	"math"
	"math/rand"
	"testing"
	"time"
)

func BenchmarkTick(b *testing.B) {
	for _, mapName := range []string{"maze", "plaza"} {
		for _, crowded := range []bool{false, true} {
			for _, humans := range []int{10, 25, 50, 100} {
				layout := "spread"
				if crowded {
					layout = "crowded"
				}
				name := fmt.Sprintf("%s/%s/players=%d", mapName, layout, humans)
				b.Run(name, func(b *testing.B) {
					old := MapRows
					MapRows = maps[mapName] // play on this map; put the old one back afterwards
					b.Cleanup(func() { MapRows = old })
					benchTick(b, humans, crowded)
				})
			}
		}
	}
}

// benchTick times one tick (simulate + broadcast) with the default 4 bots plus `humans` players.
// spread: players start where respawn puts them (far apart) and look in random directions.
// crowded: everyone stands on a random floor tile and looks straight at another random player,
// which is close to the worst case for canSee/canRead.
func benchTick(b *testing.B, humans int, crowded bool) {
	w := NewWorld()
	for i := 0; i < 4; i++ {
		w.AddPlayer(botNames[i], nil, &BotBrain{TypeSpeed: 2.5})
	}
	var sends []chan []byte
	var all []*Player
	for i := 0; i < humans; i++ {
		ch := make(chan []byte, 1)
		p := w.AddPlayer(fmt.Sprintf("p%d", i), ch, nil)
		p.Yaw = rand.Float64()*2*math.Pi - math.Pi // look in a random direction
		sends = append(sends, ch)
		all = append(all, p)
	}
	if crowded {
		for _, p := range all {
			r, c := randomFloor()
			p.X, p.Y = float64(c)+0.5, float64(r)+0.5
		}
		for _, p := range all {
			t := all[rand.Intn(len(all))]
			p.Yaw = math.Atan2(t.Y-p.Y, t.X-p.X) // look at someone
		}
	}
	w.Events = nil

	// How crowded is it? Average number of other players each human is sent.
	seen := 0
	for _, me := range all {
		for _, o := range w.Players {
			if o != me && canSee(me, o) {
				seen++
			}
		}
	}

	now := time.Unix(1_000_000, 0)
	const dt = 1.0 / TickRate
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		now = now.Add(time.Second / TickRate)
		w.simulate(now, dt)
		w.broadcast(now, i%TickRate == 0)
		for _, ch := range sends { // play the writer goroutines: take the frame
			select {
			case <-ch:
			default:
			}
		}
	}
	b.ReportMetric(float64(seen)/float64(humans), "visible/player") // after the loop: ResetTimer clears metrics
}
