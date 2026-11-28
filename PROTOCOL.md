# PROTOCOL.md (v1)

The contract between the auth service (Teammate 1), the game server (Tin, `app/*.go`) and the
browser client (Teammate 2, `app/public/`). Message shapes are taken from `app/main.go` and
`app/public/game.js`.

**Change rule:** if you change a message, route, claim or env var, change this file in the same PR,
and both other teammates must approve it.

Labels used below:
- **TODO** = not decided yet.
- **PLANNED** = decided, but the code does not do it yet. Don't rely on it until it lands.

## 1. Routes (through nginx, the only published port)

| Path | Goes to | Notes |
| --- | --- | --- |
| `POST /register` | auth | fields `username`, `password`. TODO: form or JSON |
| `POST /login` | auth | sets the `token` cookie on success |
| `POST /logout` | auth | clears the `token` cookie |
| `GET /`, `/game.js`, `/three.min.js` | app | only these static files are served; anything else is 404 |
| `GET /ws` | app | WebSocket upgrade (section 3) |

TODO: what `/` does with no cookie (suggest: redirect to the login page).

**Usernames.** Auth checks them at register: 3-16 characters of `A-Z a-z 0-9 _` (TODO confirm).
The game trusts the name inside a valid token, so this check is the only one.
Don't copy the prototype's 12-character cut in `handleWS`. It goes away once the name comes from the token.

## 2. The JWT

| Item | Value |
| --- | --- |
| Algorithm | RS256 only. Header `{"alg":"RS256","typ":"JWT"}` |
| Cookie name | `token` |
| Cookie flags | `HttpOnly; SameSite=Strict; Path=/`, plus `Secure` when deployed (see note) |
| Claims | `sub` = username (string), `iat`, `exp` (required) |
| Lifetime | TODO (suggest 24 h) |
| Private key | Only inside the auth container. Kept in a named volume so it survives restarts. Never committed |
| Public key | Auth writes `public.pem` to the shared volume `jwt_keys`. It is mounted read-only into app at `JWT_PUBLIC_KEY_PATH` (default `/keys/public.pem`) |

Notes:
- **`Secure` on localhost.** Chrome and Firefox accept `Secure` cookies on `http://localhost`, but Safari doesn't, so local login can fail in Safari. Auth sets `Secure` only when `COOKIE_SECURE=true`. That is `true` on the server and unset locally.
- The app never calls auth or the database to check a token. It only verifies with the public key.

## 3. WebSocket handshake (`GET /ws`)

URL: `ws://<host>/ws` locally, `wss://<host>/ws` when deployed.

**PLANNED order.** These checks happen in the handler **before** `upgrader.Upgrade` is called, so a bad token can get a real 401:
1. The `Origin` header's host must equal `Host`. If not, or if there is no `Origin` header: **403**.
   TODO: keep comparing with `Host`, or compare with `PUBLIC_ORIGIN` (section 6) instead.
2. The `token` cookie must be present and valid (RS256, good signature, `exp` in the future). If not: **401**. This covers a missing cookie, `alg: none`, HS256, tampering and expiry.
3. The username is taken from `sub`.

**Today:** the Origin check happens inside `Upgrade` (`CheckOrigin`) and also returns 403. A request with no `Origin` header also gets 403, which includes curl, Postman and most scripts unless you add one, e.g. `-H "Origin: http://localhost:8080"`. Comparing with `Host` works locally and deployed because nginx forwards `Host $http_host`, which keeps the port. There is no token check yet, and the name comes from `/ws?name=<name>`. That parameter is removed when step 2 lands. Once it is, no message or URL may carry a name or username.

**After the upgrade:**
- Every message, in both directions, is one **text** frame holding one JSON object with a type field `t`.
- The server reads at most **1024 bytes** per message (`SetReadLimit(1024)`). A bigger message closes the connection.
- Invalid JSON and unknown `t` values are ignored. There are no error messages to the client.
- Heartbeat: **PLANNED**, nothing exists yet. Proposal: the server pings every 20 s and closes the connection after 30 s with no pong.
- One connection per username: **TODO**. Suggestion: a new connection kicks the old one.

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
- Today the guess is dropped unless `code` is exactly `CodeDigits` (3) characters long. Non-digits such as `"abc"` get through and count as a wrong guess.
- **PLANNED:** the server also drops a code that isn't all digits `0-9`, so it doesn't cost the sender a lockout.
- A wrong guess locks the player out briefly (`lockedMs`).
- A guess sent while you are **dead or still locked out** is ignored completely: no tag, no new lockout, no event.
- There is no direct reply. The result shows up in the next `state` (`events`, `score`, `lockedMs`). So the client can't tell an ignored guess from a guess that missed, except that `lockedMs` doesn't restart.

## 5. Server to client

### `welcome`

Sent once, right after the connection opens, before any `state`.

```json
{"t":"welcome","id":5,"map":["######","#....#","######"],"readRange":6,"digits":3}
```

| Field | Type | Meaning |
|---|---|---|
| `t` | string | Always `"welcome"` |
| `id` | int | Your player id. Matches `you.id` in `state` |
| `map` | array of strings | The maze, one string per row. `#` = wall, `.` = floor. Row index = y, character index = x |
| `readRange` | number | How close (tiles) you must be to read a code (`ReadRange`, 6.0) |
| `digits` | int | Code length (`CodeDigits`, 3) |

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
| `events` | array of strings | What happened since the last tick. **Key left out** when there are none |
| `board` | array | Scoreboard, sent once a second (every 30th tick). **Key left out** otherwise |

`you`:

| Field | Type | Meaning |
|---|---|---|
| `id` | int | Your player id |
| `x`, `y` | number | Position in tiles, rounded to 2 decimals |
| `code` | string | Your own code. `""` while dead |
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
| `PORT` | app | 8080 | Port inside the compose network |
| `JWT_PUBLIC_KEY_PATH` | app | `/keys/public.pem` | PLANNED |
| `COOKIE_SECURE` | auth | unset (false) | `true` on the deployed server |
| `PUBLIC_ORIGIN` | TODO | `http://localhost:8080` locally, `https://cse312.peterlilley.dev` deployed | The site's own origin, read from config, never hard-coded. TODO: which services use it (e.g. the `/ws` origin check, redirects after login) |
| `POSTGRES_USER`, `POSTGRES_PASSWORD`, `POSTGRES_DB` | db, auth | see below | see below |

**Database credentials.**
- **Today:** `docker-compose.yml` hard-codes `POSTGRES_USER: hotpotato`, `POSTGRES_PASSWORD: devpassword`, `POSTGRES_DB: hotpotato`.
- **PLANNED:** graders clone the repo and run `docker compose up` with no `.env`, and Postgres won't start without a password. So `docker-compose.yml` keeps a committed default that only works locally, in the form `${POSTGRES_PASSWORD:-devpassword}`, which means "the value from `.env` if set, otherwise `devpassword`". On the deployed server, a real `.env`, which is never committed, overrides it. A committed `.env.example` lists every variable with its local value. The database publishes no port, so the default can't be reached from outside.

## 7. Open questions

- TODO: rate limit on `guess` beyond the lockout.
- TODO: cap on how fast `yaw` can change, since the server trusts it as sent.
- TODO: error messages from the server to the client. Today there are none; bad messages are silently ignored.
- TODO: respawn `yaw` race. At respawn the server picks a new `yaw`, but the client keeps sending its old `yaw` every 50 ms until it sees `spawns` change. One stale `input` can overwrite the server's choice. A possible fix: the server ignores `yaw` from input for a short time (e.g. 200 ms) after a respawn.
