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

## Live site results (https://cse312.peterlilley.dev, 7 Dec 2026)

All live runs were started from one laptop on campus Wi-Fi (eduroam), so all simulated players
shared that one connection. The server is a Raspberry Pi 4 reached through a Cloudflare Tunnel.

| Run | Players | Joined / dropped | States per player per s | Gap p50 / p99 / max | Verdict |
| --- | --- | --- | --- | --- | --- |
| 4706 | 30 | 30 / 0 | 30.0 | 33 / 104 ms / 3.96 s | FAIL (jitter) |
| - | 1 | 1 / 0 | 30.0 | 33 / 43 / 62 ms | PASS |
| 7304 | 30 | 27 / 27 | 21.7 | - | invalid (see below) |
| 8870 | 30 | 30 / 0 | 30.0 | 33 / 122 ms / 7.78 s | FAIL (jitter) |
| 6976 | 30 | 30 / 0 | 30.0 | 33 / 128 ms / 7.89 s | FAIL (jitter) |

- No updates were lost in the valid runs (every player got 30 a second), but with 30 players
  they arrived late in bursts, including freezes of about 4 s and 8 s. With 1 player the same
  connection is smooth. People playing during the runs noticed lag, on eduroam and on phone data.
- Run 7304 does not count: the laptop was tethered to a phone, so all 30 players went through one
  cellular link. The server closed connections whose heartbeat replies stopped arriving (they
  ended after exactly 30 s), which is the intended behaviour for dead connections.
- **The server is not the bottleneck.** The Pi's app logs during the runs: 0 slow ticks, about
  0.8-1.0 ms per tick (max ~8 ms) with 34 players, against a 33 ms budget; about 30% CPU per core
  while 30 accounts registered.
- Round trip from eduroam to the Pi through Cloudflare: about 75-180 ms, and the first hop
  (laptop to Cloudflare) alone varied from 56 to 550 ms. Movement waited for that round trip, which
  is what PR #15 (client-side prediction) addresses.
- No player was disconnected during a freeze. The app closes a connection it cannot write to for
  2 s, so the data left the server fine and was held up later (tunnel, Cloudflare or eduroam).
- Still unknown: what caused the multi-second freezes (eduroam Wi-Fi, the Cloudflare Tunnel, or
  the tester's shared connection). The tick logs at those times are clean.

### Reproduce it

1. Open https://cse312.peterlilley.dev on your phone and log in.
2. From `tools/loadtest`, run `go run . -url https://cse312.peterlilley.dev -players 30 -duration 3m -ramp 10s`.
3. Play for those 3 minutes and watch for stutters. Compare with `-players 1`.
4. Write down which network the tester and the player were on: the numbers depend on it.

The report lists every freeze of 0.5 s or more, grouped by when it happened, for example
`at 13:36:49 (18:36:49 UTC): 8 of 8 players, longest 4.79s`. Most or all players at once means a
shared cause (the tester's network, Cloudflare, the tunnel); one or two players means single
connections. Look up the UTC time in the server's logs. Note that TCP backs off after lost
packets, so a 3 s outage shows up as a freeze of about 5 s.

### What would tell us the cause of the freezes

- **Server owner, during a run:** `journalctl -fu cloudflared` for tunnel errors or reconnects,
  `docker compose logs -f app` for `slow tick` warnings, and whether the Pi is on Wi-Fi or Ethernet
  (`ip -br link`). Then run the same test on the Pi against `http://localhost:8080`: if that is
  smooth, everything left is network.
- **Anyone else:** play from a different network than the tester while the test runs. If you also
  freeze at the same moments, the cause is the tunnel or the Pi's connection; if only the tester
  does, it is the tester's network.
