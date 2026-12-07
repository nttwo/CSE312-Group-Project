# Load test

Simulates real players over WebSockets to check the server can handle a live demo.
Each simulated player registers and logs in (through `auth`), connects to `/ws` with the login
cookie, sends input 20 times a second like `game.js`, guesses a random 4-digit code every few
seconds, and stays connected for the whole run. Only needs Go (1.22+) and gorilla/websocket.

```
cd tools/loadtest
go run . -url http://localhost:8080 -players 30 -duration 3m
```

Flags: `-url` (site to test), `-players` (default 30), `-duration` (default 3m),
`-ramp` (joins are spread over this time, default 6s).

It prints a PASS/FAIL verdict. PASS means every player joined and stayed connected, the worst
player still got at least 27 state messages a second (the server sends 30), and 99% of the gaps
between messages were under 60 ms. While it runs, also watch the server:

```
docker compose logs -f app     # "ticks in the last minute" summary and "slow tick" warnings
docker stats                   # CPU and memory per container
```

**Against the live site** (deployer only): every run creates real accounts named `lt<run>_<nn>`,
so delete them afterwards if you don't want them on the leaderboard.

```
go run . -url https://cse312.peterlilley.dev -players 30 -duration 3m
```

## Results (local Docker on a 12-CPU laptop, 4 bots on, 7 Dec 2026)

| Players | Joined / dropped | States per player per s | Gap p50 / p99 / max | App CPU avg / max | Tick avg |
| --- | --- | --- | --- | --- | --- |
| 30 | 30 / 0 | 29.7 | 33 / 59 / 841 ms | 17% / 47% | 0.7 ms |
| 60 | 60 / 0 | 30.0 | 33 / 44 / 245 ms | 32% / 59% | 1.9 ms |

The tick budget is 33 ms, so even at 60 players the game loop uses about 6% of it.
Each player downloads about 17-19 KB/s. The rare long gaps came from short pauses of the
whole Docker VM (a 38 ms one happened with only the 4 bots connected), not from game work.

## Live site results (https://cse312.peterlilley.dev, run from one home connection, 7 Dec 2026)

| Players | Joined / dropped | States per player per s | Gap p50 / p99 / max | Verdict |
| --- | --- | --- | --- | --- |
| 1 | 1 / 0 | 30.0 | 33 / 43 / 62 ms | PASS |
| 30 | 30 / 0 | 30.0 | 33 / 104 ms / 3.96 s | FAIL (jitter) |

With 30 players, a person playing on the live site at the same time noticed lag.
No updates were lost (every player still got 30 a second), but they arrived late in bursts,
including at least one freeze of about 4 seconds. With 1 player the same connection is smooth,
so the lag depends on load. Still unknown: whether the cause is the live server (CPU size),
Cloudflare, or all 30 test players sharing one home connection.

### Reproduce it

1. Open https://cse312.peterlilley.dev on your phone and log in.
2. From `tools/loadtest`, run `go run . -url https://cse312.peterlilley.dev -players 30 -duration 3m -ramp 10s`.
3. Play for those 3 minutes and watch for stutters. Compare with `-players 1`.

### What would tell us the cause

- **Server owner:** during the run, watch `docker compose logs -f app` for `slow tick` warnings and
  the `ticks in the last minute` summary, and `docker stats` / `top` for CPU. Slow ticks or a CPU at
  100% mean the server is too small; quiet logs mean the delay is in the network or Cloudflare.
- **Anyone else:** play from your own connection (not the tester's Wi-Fi) while someone else runs the
  test. If you also lag, the server or Cloudflare is the cause; if only the tester lags, it is their network.
