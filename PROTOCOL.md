# PROTOCOL.md (v1)

The contract between the auth service (wchen222), the game server (nttwo, `app/*.go`) and the
browser client (petelilley, `app/public/`). Message shapes are taken from `app/main.go` and
`app/public/game.js`.

**Change rule:** if you change a message, route, claim or env var, change this file in the same PR,
and both other teammates must approve it. Every change must also comply with `SECURITY.md` and must not introduce any security concern listed there.

Labels used below:
- **TODO** = not decided yet.
- **PLANNED** = decided, but the code does not do it yet. Don't rely on it until it lands.

## 1. Routes (through nginx, the only published port)

| Path | Goes to | Notes |
| --- | --- | --- |
| `POST /register` | auth | JSON `{"username","password"}` (`Content-Type: application/json`) |
| `POST /login` | auth | JSON `{"username","password"}`; sets the `token` cookie and returns `csrfToken` on success |
| `POST /logout` | auth | requires `X-CSRF-Token` header matching JWT `csrf` claim; clears `token` cookie |
| `GET /me` | auth | verifies `token` cookie; returns `{"authenticated":true,"username","csrfToken"}` or 401 |
| `GET /`, `/game.js`, `/three.min.js` | app | only these static files are served; anything else is 404 |
| `GET /ws` | app | WebSocket upgrade (section 3) |

The home page `/` renders the login/register form inline when `GET /me` returns 401, and shows `"Logged in as <username>"` with Play / Log out controls when authenticated.

**Usernames.** Auth enforces 1-12 characters of `A-Z a-z 0-9 _` at register, matching `app/main.go`.
The game takes the username strictly from the verified JWT `sub` claim.

## 2. The JWT

| Item | Value |
| --- | --- |
| Algorithm | RS256 only. Header `{"alg":"RS256","typ":"JWT"}` |
| Cookie name | `token` |
| Cookie flags | `HttpOnly; SameSite=Strict; Path=/`, plus `Secure` when HTTPS (`X-Forwarded-Proto: https`, `Origin: https://...`, or `COOKIE_SECURE=true`) |
| Claims | `iss` = `"faceoff-auth"`, `sub` = username (string), `csrf` = 256-bit random hex, `iat`, `exp` (required) |
| Lifetime | `24h` |
| Private key | Only inside the auth container (`auth_keys:/keys`). Survives restarts. Never committed |
| Public key | Internal-only `GET http://auth:8080/public-key` (`AUTH_PUBLIC_KEY_URL`, not exposed by nginx). Fetched once by `app` on startup and cached in memory |

Notes:
- **`Secure` on localhost.** Chrome and Firefox accept `Secure` cookies on `http://localhost`, but Safari doesn't, so local login can fail in Safari. Auth sets `Secure` only on HTTPS (`X-Forwarded-Proto: https`, `Origin: https://...`) or when `COOKIE_SECURE=true`.
- The app never calls auth or the database to check a token. It only verifies with the cached public key.

## 3. WebSocket handshake (`GET /ws`)

URL: `ws://<host>/ws` locally, `wss://<host>/ws` when deployed.

**Check order** (both checks run in `handleWS` **before** `upgrader.Upgrade`, and `CheckOrigin` enforces the same origin rule):
1. The `Origin` header must be `http` or `https`, its host must equal `Host`, and `http://` origins are rejected when `X-Forwarded-Proto: https`. If not, or if `Origin` is missing: **403**.
2. The `token` cookie must be present and valid (`RS256`, `iss=faceoff-auth`, good signature, `exp` in the future). If not: **401**. This covers a missing cookie, `alg: none`, `HS256`, tampering, wrong issuer, and expiry.
3. The username is taken strictly from `sub` (no `?name=` query param or client message may set a username).

**After the upgrade:**
- Every message, in both directions, is one **text** frame holding one JSON object with a type field `t`.
- The server reads at most **1024 bytes** per message (`SetReadLimit(1024)`). A bigger message closes the connection.
- Invalid JSON and unknown `t` values are ignored. There are no error messages to the client.
- Heartbeat: the server pings every **20 s** and drops the connection if no pong arrives within **30 s**. Browsers answer pings automatically.
- **One connection per username.** If a user connects while a connection of theirs is already in the game, the **older** connection is removed (usernames are compared case-insensitively, and auth refuses to register bot names, so a user can never replace a bot) from the game and closed with close code **4001** (reason `"replaced by a newer connection"`); the newer one joins as a fresh player. Bots are never replaced, even if a user has a bot's name.
- Close codes the server sends:

  | Code | Meaning | Client should |
  | --- | --- | --- |
  | `1008` | The login (JWT) expired | Ask the user to log in again |
  | `4001` | Replaced by a newer connection of the same user (another tab or device) | Say "You joined from another tab or device"; don't reconnect automatically, or the two tabs would keep replacing each other |

## 4. Client to server

### `input`

The client sends this **every 50 ms (20 times a second), always**, even when nothing changed (`setInterval(sendInput, 50)` in `game.js`).

```json
{"t":"input","f":true,"b":false,"l":false,"r":false,"yaw":1.57}
```

| Field | Type | Meaning |
|---|---|---|
| `t` | string | Always `"input"` |
| `f` | bool | Move forward is held |
| `b` | bool | Move back is held |
| `l` | bool | Strafe left is held |
| `r` | bool | Strafe right is held |
| `yaw` | number (radians) | Where the player looks. Forward is `(cos yaw, sin yaw)` |

Server rules:
- The server moves the player. The client never sends a position.
- `yaw` is ignored if it is NaN or infinite. Otherwise the server trusts it as sent (see Open questions).
- Input from a dead player has no effect: respawn resets the movement keys and picks a new `yaw`.

### `guess`

Sent when the player has typed a full code.

```json
{"t":"guess","code":"427"}
```

| Field | Type | Meaning |
|---|---|---|
| `t` | string | Always `"guess"` |
| `code` | string | The typed code |

Server rules:
- There is **no target field**. The server looks for a player you can read right now (`canRead`) who wears that code.
- Today the guess is dropped unless `code` is `1` to `CodeDigits+1` (`5`) ASCII digits (`0-9`). Non-digits such as `"aaaa"` are dropped cleanly without costing a lockout.
- A wrong guess locks the player out briefly (`lockedMs`).
- A guess sent while you are **dead or still locked out** is ignored completely: no tag, no new lockout, no event.
- There is no direct reply. The result shows up in the next `state` (`events`, `score`, `lockedMs`). So the client can't tell an ignored guess from a guess that missed, except that `lockedMs` doesn't restart.

## 5. Server to client

### `welcome`

Sent once, right after the connection opens, before any `state`.

```json
{"t":"welcome","id":5,"map":["######","#....#","######"],"readRange":6,"digits":4,"lava":[{"x":11.5,"y":7.5,"r":0.95}]}
```

| Field | Type | Meaning |
|---|---|---|
| `t` | string | Always `"welcome"` |
| `id` | int | Your player id. Matches `you.id` in `state` |
| `map` | array of strings | The maze, one string per row. `#` = wall, `.` = floor. Row index = y, character index = x |
| `readRange` | number | How close (tiles) you must be to read a code (`ReadRange`, 6.0) |
| `digits` | int | Base code length (`CodeDigits`, 4) |
| `lava` | array | Static circular floor lava patches `{x, y, r}` that reduce code length by 1 down to 1 digit. **Key left out** if none |

### `state`

Sent every tick, 30 times a second (`TickRate`). Each player gets **their own** message, containing only what that player may know. If a client is too slow, the server drops frames for that client instead of waiting.

Example while alive. `killedBy` is absent, and so are `events` and `board` on ticks with nothing to report:

```json
{
  "t": "state",
  "you": {"id":5,"x":3.5,"y":7.25,"code":"427","score":2,"lockedMs":0,"yaw":1.57,"spawns":1,"deadMs":0},
  "players": [{"id":2,"name":"Bot1","x":5.1,"y":7.0,"yaw":3.14,"code":"081"}],
  "events": ["test read 081 and tagged Bot1"],
  "board": [{"name":"test","score":2,"tagged":0,"bot":false}]
}
```

Example while dead:

```json
{"t":"state","you":{"id":5,"x":3.5,"y":7.25,"code":"","score":2,"lockedMs":0,"yaw":1.57,"spawns":1,"deadMs":1400,"killedBy":"Bot1"},"players":[]}
```

| Field | Type | Meaning |
|---|---|---|
| `t` | string | Always `"state"` |
| `you` | object | You, as in the next table. Always present |
| `players` | array | Other players you can see (`canSee`). Always present, may be `[]`. Players behind you or behind a wall are left out entirely |
| `pickups` | array | Active powerup pickups `{id, kind, x, y}` (`plus1`, `cover`, `reroll`, `dash`, `sonar`). **Key left out** when none |
| `sonar` | array | Directional `{ang, dist}` pings (no IDs/names/codes) within `14` tiles while Sonar Ping is active. **Key left out** otherwise |
| `events` | array of strings | What happened since the last tick. **Key left out** when there are none |
| `board` | array | Scoreboard, sent once a second (every 30th tick). **Key left out** otherwise |

`you`:

| Field | Type | Meaning |
|---|---|---|
| `id` | int | Your player id |
| `x`, `y` | number | Position in tiles, rounded to 2 decimals |
| `code` | string | Your own code. `""` while dead |
| `codeMod` | int | Active code-length modifier (`-3`..`+1`). **Key left out** when `0` |
| `modMs` | int | ms left before `codeMod` resets to `0`. **Key left out** when `0` |
| `coverMs` | int | ms left on Code Cover (`3s` hidden code). **Key left out** when `0` |
| `dashMs` | int | ms left on Dash (`6s` speed boost). **Key left out** when `0` |
| `sonarMs` | int | ms left on Sonar Ping (`4s` radar). **Key left out** when `0` |
| `picked` | string | Powerup `kind` picked up this tick (`plus1`, `cover`, `reroll`, `dash`, `sonar`). **Key left out** otherwise |
| `score` | int | Your score |
| `lockedMs` | int | ms left in the wrong-guess lockout, `0` if none |
| `yaw` | number | Facing angle (radians) as the server has it, 2 decimals |
| `spawns` | int | Goes up on every respawn. When it changes, the client takes the server's `yaw` (`game.js`). Not fully reliable yet, see Open questions |
| `deadMs` | int | ms until respawn, `0` when alive |
| `killedBy` | string | Who tagged you. **Key only present while dead** |

Each entry in `players`:

| Field | Type | Meaning |
|---|---|---|
| `id` | int | Player id |
| `name` | string | Player name |
| `x`, `y` | number | Position in tiles, 2 decimals |
| `yaw` | number | Facing angle (radians), 2 decimals |
| `code` | string | Their code. **Key only present when you can read them right now** (`canRead`) |

Each entry in `board`:

| Field | Type | Meaning |
|---|---|---|
| `name` | string | Player name |
| `score` | int | Their score |
| `tagged` | int | Times they were tagged |
| `bot` | bool | `true` for a server bot |

Current `events` strings:
- `"<name> joined"`
- `"<name> left"`
- `"<name> read <code> and tagged <name>"`
- `"<name> guessed wrong"` (humans only; a bot that fumbles is locked out with no event)

Rules for the client:
- Keys marked "left out" or "only present" may be missing. Check for them; never assume they exist.
- Names and events are user text. Insert them with `textContent`, never `innerHTML`.

TODO: keep `events` as free text, or switch to objects like `{"type":"tag","by":"...","target":"..."}`.
TODO (Objective 4): extra debug fields for the grid overlay, e.g. `debug.cells`.

## 6. Environment variables

| Name | Used by | Default | Meaning |
| --- | --- | --- | --- |
| `BOTS` | app | 4 | Bots that join (0-8) |
| `BOT_TYPING_TENTHS` | app | 25 | Bot typing speed, tenths of a digit per second |
| `PORT` | app, auth | 8080 | Port inside the compose network |
| `AUTH_PUBLIC_KEY_URL` | app | `http://auth:8080/public-key` | Internal URL fetched once by `app` at startup |
| `KEY_DIR` | auth | `/keys` | Directory for persistent RSA keypair (`private.pem`, `public.pem`) |
| `COOKIE_SECURE` | auth | unset (auto-detected) | Force `Secure` cookie flag if `true` |
| `PUBLIC_ORIGIN` | TODO | `http://localhost:8080` locally, `https://cse312.peterlilley.dev` deployed | The site's own origin, read from config, never hard-coded. |
| `POSTGRES_USER`, `POSTGRES_PASSWORD`, `POSTGRES_DB` | db, auth | `.env` (from `.env.example`) | Required via `.env` (no secrets or fallbacks in `docker-compose.yml`) |

**Database credentials (see `SECURITY.md`).**
- No password or fallback secret (such as `:-devpassword`) may appear in `docker-compose.yml` or source code.
- `.env.example` is committed with placeholder values (`changeMe`). Copy `cp .env.example .env` locally before running `docker compose up --build`; `.env` stays gitignored and is replaced with a strong password in production. The database publishes no port.

## 7. Open questions

- TODO: rate limit on `guess` beyond the lockout.
- TODO: cap on how fast `yaw` can change, since the server trusts it as sent.
- TODO: error messages from the server to the client. Today there are none; bad messages are silently ignored.
- TODO: respawn `yaw` race. At respawn the server picks a new `yaw`, but the client keeps sending its old `yaw` every 50 ms until it sees `spawns` change. One stale `input` can overwrite the server's choice. A possible fix: the server ignores `yaw` from input for a short time (e.g. 200 ms) after a respawn.
