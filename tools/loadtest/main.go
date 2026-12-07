// loadtest: simulates N Face-Off players over real WebSockets, the way browsers play,
// and reports whether the server keeps up.
//
// Each player registers and logs in through /register and /login (auth), connects to /ws with
// the login cookie, sends "input" 20 times a second like game.js (walking and turning), makes a
// 4-digit guess every few seconds, and answers the server's pings. Players join over a few
// seconds, like a room of people scanning a QR code.
//
// Usage (from tools/loadtest):
//
//	go run . -url http://localhost:8080 -players 30 -duration 3m
//
// Against the live site, run by the deployer (it creates real accounts named lt<run>_<n>):
//
//	go run . -url https://cse312.peterlilley.dev -players 30 -duration 3m
//
// Healthy results: about 30 state messages per player per second, a 99th-percentile gap between
// messages under 60 ms, and no failed connections or disconnects. Also watch the app's logs for
// "slow tick" warnings and the once-a-minute tick summary.
package main

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"math"
	mrand "math/rand"
	"net/http"
	"net/url"
	"os"
	"sort"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// stats is what one simulated player measured.
type stats struct {
	joined    bool
	err       string // why it failed to join or was disconnected early
	closeCode int    // WebSocket close code if the server closed the connection
	stateMsgs int
	bytes     int64
	gaps      []time.Duration // time between consecutive state messages
	freezes   []freeze        // gaps of at least freezeMin, with when they started
	connected time.Duration
	tags      int // times this player was tagged (from deadMs going above 0)
}

// A freeze is a gap between state messages of at least freezeMin.
type freeze struct {
	player int
	start  time.Time // when the last message before the freeze arrived
	length time.Duration
}

const freezeMin = 500 * time.Millisecond

func main() {
	base := flag.String("url", "http://localhost:8080", "site to test (http or https)")
	players := flag.Int("players", 30, "number of simulated players")
	duration := flag.Duration("duration", 3*time.Minute, "how long each player stays connected")
	ramp := flag.Duration("ramp", 6*time.Second, "players join spread over this time")
	flag.Parse()

	u, err := url.Parse(*base)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		fmt.Fprintln(os.Stderr, "bad -url:", *base)
		os.Exit(2)
	}
	origin := u.Scheme + "://" + u.Host
	wsURL := map[string]string{"http": "ws", "https": "wss"}[u.Scheme] + "://" + u.Host + "/ws"
	run := fmt.Sprintf("%04d", mrand.Intn(10000)) // keeps usernames unique between runs

	fmt.Printf("load test: %d players for %v against %s (run %s)\n", *players, *duration, origin, run)
	results := make([]*stats, *players)
	var wg sync.WaitGroup
	for i := 0; i < *players; i++ {
		results[i] = &stats{}
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			time.Sleep(time.Duration(i) * *ramp / time.Duration(*players)) // stagger the joins
			name := fmt.Sprintf("lt%s_%02d", run, i)                       // at most 12 characters
			play(origin, wsURL, name, *duration, results[i], i)
		}(i)
	}
	wg.Wait()
	report(results, *duration)
}

// randomPassword meets auth's rules: 8-72 bytes with an uppercase letter, a lowercase letter and a digit.
func randomPassword() string {
	b := make([]byte, 8)
	rand.Read(b)
	return fmt.Sprintf("Lt%xZ9", b)
}

// login registers the account (a "taken" answer is fine) and returns the token cookie's value.
func login(origin, name string) (string, error) {
	pass := randomPassword()
	body, _ := json.Marshal(map[string]string{"username": name, "password": pass})
	post := func(path string) (*http.Response, error) {
		req, _ := http.NewRequest(http.MethodPost, origin+path, bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", origin) // auth refuses requests from other sites
		return http.DefaultClient.Do(req)
	}
	res, err := post("/register")
	if err != nil {
		return "", err
	}
	res.Body.Close()
	if res.StatusCode != http.StatusCreated {
		return "", fmt.Errorf("register: HTTP %d", res.StatusCode)
	}
	res, err = post("/login")
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return "", fmt.Errorf("login: HTTP %d", res.StatusCode)
	}
	for _, c := range res.Cookies() {
		if c.Name == "token" {
			return c.Value, nil
		}
	}
	return "", errors.New("login: no token cookie")
}

// play is one simulated player: log in, connect, play for d, and record what it measured.
func play(origin, wsURL, name string, d time.Duration, st *stats, id int) {
	token, err := login(origin, name)
	if err != nil {
		st.err = err.Error()
		return
	}
	h := http.Header{}
	h.Set("Origin", origin)
	h.Set("Cookie", "token="+token)
	conn, res, err := websocket.DefaultDialer.Dial(wsURL, h)
	if err != nil {
		if res != nil {
			err = fmt.Errorf("websocket: HTTP %d", res.StatusCode)
		}
		st.err = err.Error()
		return
	}
	defer conn.Close()
	st.joined = true
	start := time.Now()
	end := start.Add(d)

	// Writer: the only goroutine that sends messages (pongs are sent by gorilla's ping handler,
	// which is safe to run alongside). Inputs 20 times a second, like game.js.
	done := make(chan struct{})
	go func() {
		tick := time.NewTicker(50 * time.Millisecond)
		defer tick.Stop()
		yaw := mrand.Float64() * 2 * math.Pi
		var f, b, l, r bool
		nextKeys, nextGuess := time.Now(), time.Now().Add(time.Duration(2+mrand.Intn(5))*time.Second)
		for {
			select {
			case <-done:
				return
			case now := <-tick.C:
				if now.After(nextKeys) { // change what we hold every 0.5-2 s, mostly walking forward
					f, b = mrand.Float64() < 0.8, mrand.Float64() < 0.1
					l, r = mrand.Float64() < 0.2, mrand.Float64() < 0.2
					nextKeys = now.Add(time.Duration(500+mrand.Intn(1500)) * time.Millisecond)
				}
				yaw += (mrand.Float64() - 0.5) * 0.3 // keep turning a little, like a mouse
				msg := map[string]any{"t": "input", "f": f, "b": b, "l": l, "r": r, "yaw": math.Round(yaw*100) / 100}
				if now.After(nextGuess) {
					msg = map[string]any{"t": "guess", "code": fmt.Sprintf("%04d", mrand.Intn(10000))}
					nextGuess = now.Add(time.Duration(3+mrand.Intn(5)) * time.Second)
				}
				if conn.WriteJSON(msg) != nil {
					return
				}
			}
		}
	}()
	defer close(done)

	// Reader (this goroutine): count state messages, bytes, and the gaps between states.
	var last time.Time
	wasDead := false
	for time.Now().Before(end) {
		conn.SetReadDeadline(end)
		_, data, err := conn.ReadMessage()
		if err != nil {
			if time.Now().Before(end.Add(-time.Second)) { // ended early: the server dropped us
				var ce *websocket.CloseError
				if errors.As(err, &ce) {
					st.closeCode = ce.Code
				}
				st.err = "disconnected: " + err.Error()
			}
			break
		}
		st.bytes += int64(len(data))
		if !bytes.Contains(data[:min(len(data), 16)], []byte(`"state"`)) {
			continue // welcome or anything else
		}
		now := time.Now()
		st.stateMsgs++
		if !last.IsZero() {
			st.gaps = append(st.gaps, now.Sub(last))
			if now.Sub(last) >= freezeMin {
				st.freezes = append(st.freezes, freeze{id, last, now.Sub(last)})
			}
		}
		last = now
		dead := bytes.Contains(data, []byte(`"deadMs":`)) && !bytes.Contains(data, []byte(`"deadMs":0`))
		if dead && !wasDead {
			st.tags++
		}
		wasDead = dead
	}
	st.connected = time.Since(start)
}

func pct(sorted []time.Duration, p float64) time.Duration {
	if len(sorted) == 0 {
		return 0
	}
	return sorted[int(math.Min(float64(len(sorted)-1), p*float64(len(sorted))))]
}

func report(results []*stats, d time.Duration) {
	var joined, failed, dropped, tags int
	var allGaps []time.Duration
	var rates []float64
	var bytesPerSec []float64
	reasons := map[string]int{}
	var allFreezes []freeze
	for _, st := range results {
		if !st.joined {
			failed++
			reasons[st.err]++
			continue
		}
		joined++
		tags += st.tags
		if st.err != "" {
			dropped++
			reasons[fmt.Sprintf("%s (close code %d)", st.err, st.closeCode)]++
		}
		secs := st.connected.Seconds()
		rates = append(rates, float64(st.stateMsgs)/secs)
		bytesPerSec = append(bytesPerSec, float64(st.bytes)/secs)
		allGaps = append(allGaps, st.gaps...)
		allFreezes = append(allFreezes, st.freezes...)
	}
	sort.Slice(allGaps, func(i, j int) bool { return allGaps[i] < allGaps[j] })
	sort.Float64s(rates)
	avg := func(xs []float64) float64 {
		s := 0.0
		for _, x := range xs {
			s += x
		}
		if len(xs) == 0 {
			return 0
		}
		return s / float64(len(xs))
	}

	fmt.Println()
	fmt.Printf("players joined:            %d of %d\n", joined, len(results))
	fmt.Printf("failed to join:            %d\n", failed)
	fmt.Printf("disconnected early:        %d\n", dropped)
	for r, n := range reasons {
		fmt.Printf("  %dx %s\n", n, r)
	}
	if joined == 0 {
		os.Exit(1)
	}
	fmt.Printf("state msgs / player / s:   avg %.1f, worst player %.1f   (healthy: about 30)\n", avg(rates), rates[0])
	fmt.Printf("gap between states:        p50 %v, p99 %v, max %v   (healthy p99: under 60ms)\n",
		pct(allGaps, .50).Round(time.Millisecond), pct(allGaps, .99).Round(time.Millisecond), pct(allGaps, 1).Round(time.Millisecond))
	fmt.Printf("download per player:       avg %.1f KB/s\n", avg(bytesPerSec)/1024)
	fmt.Printf("times tagged (all players): %d   (shows the game was really played)\n", tags)

	reportFreezes(allFreezes, joined)

	ok := failed == 0 && dropped == 0 && rates[0] >= 27 && pct(allGaps, .99) < 60*time.Millisecond
	verdict := map[bool]string{true: "PASS", false: "FAIL"}[ok]
	fmt.Printf("\nverdict: %s (also check the app logs for slow ticks)\n", verdict)

	if !ok {
		os.Exit(1)
	}
}

// reportFreezes groups freezes that started within 2 s of each other and prints when each group
// happened and how many players it hit. Many players at the same moment means a shared cause
// (the tester's network, Cloudflare, the tunnel, the server); one or two means single connections.
// Times are printed in UTC too, to match the server's logs.
func reportFreezes(fs []freeze, joined int) {
	fmt.Printf("freezes of %v or more:     %d\n", freezeMin, len(fs))
	sort.Slice(fs, func(i, j int) bool { return fs[i].start.Before(fs[j].start) })
	for i := 0; i < len(fs); {
		first, players, longest := fs[i].start, map[int]bool{}, time.Duration(0)
		for ; i < len(fs) && fs[i].start.Sub(first) <= 2*time.Second; i++ {
			players[fs[i].player] = true
			longest = max(longest, fs[i].length)
		}
		fmt.Printf("  at %s (%s UTC): %d of %d players, longest %v\n",
			first.Format("15:04:05"), first.UTC().Format("15:04:05"), len(players), joined, longest.Round(10*time.Millisecond))
	}
}
