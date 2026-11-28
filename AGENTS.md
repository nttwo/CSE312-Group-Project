# AGENTS.md

CSE 312 multiplayer browser game. Official requirements: https://cse312.com/hw/project.html
The spec is the source of truth. If this file and the spec disagree, the spec wins; flag it.

## Rules for all agents

1. Inspect the repository and relevant contracts first.
2. State the files you intend to change before editing.
3. Stay within the assigned task and ownership area.
4. Never silently change shared API or message contracts.
5. Do not rewrite another teammate's component.
6. Preserve working behavior and add regression tests.
7. Never hardcode secrets or commit credentials.
8. Do not commit, push, merge, or deploy automatically.
9. Report tests actually run and any failures.
10. Explain cross-component dependencies and blockers.

## Project facts

- Game: Face-Off. Each player has a 3-digit code on their forehead, readable only up close and face to face. Typing someone's code tags them.
- Stack: Go + Gin (required web framework), gorilla/websocket, Postgres, nginx, Docker Compose.
- Production: https://cse312.peterlilley.dev. Local: http://localhost:8080 via `docker compose up --build`.
- Never hardcode the domain in code. Read it from config or env (`.env`, documented in `.env.example`).
- The server is the only source of truth for positions, codes, hits and scores. The client only sends input.

## Ownership

Edit only your own area. Changes to shared files go through a PR that both other teammates approve.

| Area | Owner | Objective |
| --- | --- | --- |
| `auth/` (auth service, users table, JWT signing key) | Teammate 1 | 2 |
| Login and register pages (`app/public/auth/` or served by `auth/`) | Teammate 1 | 2 |
| `tools/loadtest/` (bot swarm, Objective 4 benchmark runs) | Teammate 1 | 4 (support) |
| Security audit, `nosniff` check, secret scan | Teammate 1 | all |
| `app/` Go server: Gin, `/ws`, JWT verify, game loop, rules, bots, Objective 4 algorithm | Tin | 3, 4 |
| `app/public/` game client: Three.js, controls, HUD, mobile | Teammate 2 | 3 |
| `docker-compose.yml`, `nginx/`, domain, HTTPS, README deploy steps | Teammate 2 | 1 |
| Postgres container and schema | Teammate 1 (users); ask before adding tables | 1, 2 |

Shared contracts, which need a team PR to change:
- `PROTOCOL.md`: every WebSocket message and field, the JWT claims, cookie name, ports and env vars, and how the public key reaches the app (mounted file or shared volume).
- `AGENTS.md`: this file.

## Security rules (any miss zeroes the 80 objective points)

- Every response carries `X-Content-Type-Options: nosniff`, including static files and errors.
- Escape all user-supplied text before it goes into HTML. Never use `innerHTML` with user text.
- Passwords use bcrypt (salted). Never store or log plain passwords or tokens.
- The database publishes no port. Only nginx publishes a port.
- JWTs are RS256 only, verified with the public key. Reject `alg: none`, HS256 and expired or tampered tokens. `exp` is required. Signing keys persist across restarts and are never committed.
- `/register`, `/login` and `/logout` go to the auth container, never to the app.
- The WebSocket handshake checks Origin and verifies the JWT before upgrading. The username comes ONLY from the verified JWT, never from the URL, a query parameter or a client message.
- Hidden information stays hidden. A player's code is sent only when `canRead` allows it, and a guess message carries only the code, never a target.
- Limit message size and drop dead connections with a heartbeat.
- HTTP redirects to HTTPS on the same path.

## How to verify before saying "done"

- `go vet ./...` and `go test -race ./...` in the Go folders you touched.
- `docker compose up --build`, then `curl -I http://localhost:8080/` shows 200 and `nosniff`.
- For auth or handshake changes, run the JWT attack tests (none, HS256, expired, tampered).
- Say which of these you ran and paste any failures.
