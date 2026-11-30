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

## Objective 4

1. **Chosen category: Graphics and Interaction**  
   *Go beyond drawing shapes on a canvas. Examples: Using OpenGL or phaser.io to make a visually appealing app, spatial audio that lets users hear where other users are.*

   Built in `app/public/game.js` using custom GLSL shaders (`THREE.ShaderMaterial` + an off-screen `WebGLRenderTarget` post-processing pass) and Web Audio API 3D `HRTF` spatial audio (`PannerNode`), driven directly by live WebSocket `state` updates:
   - **Read-range cone & procedural surfaces**: Per-pixel brick/tile shaders cast a dynamic spotlight cone and pulsing boundary ring on the floor at the server's `readRange` (`6.0` tiles).
   - **Readable rim glow & GPU particles**: Opponents with readable codes get a Fresnel rim-glow shader, and tags spawn a 3D GPU particle burst at their coordinates.
   - **Post-processing**: Adds subtle bloom, a chromatic-aberration glitch effect during wrong-guess lockouts (`lockedMs`), crimson desaturation while eliminated (`deadMs`), and a tag flash.
   - **3D spatial audio**: Tracks your camera position and `yaw` to pan visible opponents' footsteps, code lock-on chimes, and tag explosions in 3D space (toggle with `M` or **Sound: On/Off**).
2. **Desktop App**: [for desktop app]
