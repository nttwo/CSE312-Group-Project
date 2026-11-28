# CSE312-Group-Project
CSE312 2026 - Group Project

## Run locally

Needs Docker with Docker Compose. From the repo root, copy the example env file first (one time):

```
cp .env.example .env
docker compose up --build
```

Then open http://localhost:8080/ (or run `curl -i http://localhost:8080/`).
To play against another person, open a second browser window.

Stop it with `docker compose down` (add `-v` to also delete the database volume).

Services:
- `nginx`: reverse proxy, the only service with a published port (8080). Config: `nginx/default.conf`.
  `/register`, `/login`, `/logout`, and `/me` go to `auth`; `/ws` is forwarded as a WebSocket to `app`; everything else goes to `app`.
- `auth`: Go + Gin authentication service (port 8080 inside the compose network), managing user registration/login (`bcrypt` + Postgres), persistent RS256 signing keys (`auth_keys`), and JWT cookies.
- `app`: Go server using the Gin web framework, on port 8080 inside the compose network, reachable only through nginx.
  It serves the game page on `/` and the authenticated game connection on `/ws` (gorilla/websocket, verified via `auth`'s RS256 public key).
- `db`: Postgres, reachable only from inside the compose network (no published port).

Settings (in `docker-compose.yml`, under `app`):
- `BOTS`: how many bots join, 0 to 8 (default 4).
- `BOT_TYPING_TENTHS`: bot typing speed in tenths of a digit per second (default 25 = 2.5 digits/s).

Run the game rule tests (needs Go 1.22+): `cd app` then `go test ./...`

## Controls

- Click the game to look with the mouse, Esc to let go. WASD (or arrow up/down) to move, arrow left/right to turn.
- Type digits to guess. Backspace deletes.
- Press ` (backtick) to see the exact JSON the server sends you every tick.
- Phone: drag the left half to walk, drag the right half to turn, tap the number pad.
