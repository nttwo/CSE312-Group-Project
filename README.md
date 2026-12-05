# CSE312-Group-Project
CSE312 2026 - Group Project

Deployment link: [cse312.peterlilley.dev](https://cse312.peterlilley.dev)

## Run locally

Needs Docker with Docker Compose. From the repo root, copy the example env file first (one time):

```
cp .env.example .env
docker compose up --build
```

Then open http://localhost:8080/ (or run `curl -i http://localhost:8080/`).
To play against another person, open a second browser window and log in with a second account (one active session per username).

Stop it with `docker compose down` (add `-v` to also delete the database volume).

Services:
- `nginx`: reverse proxy, the only service with a published port (8080). Config: [nginx/default.conf](nginx/default.conf), mounted automatically at `/etc/nginx/conf.d/default.conf` by `docker-compose.yml`.
  `/register`, `/login`, `/logout`, and `/me` go to `auth`; `/ws` is forwarded as a WebSocket to `app`; everything else goes to `app`.
- `auth`: Go + Gin authentication service (port 8080 inside the compose network), managing user registration/login (`bcrypt` + Postgres), persistent RS256 signing keys (`auth_keys`), and JWT cookies.
- `app`: Go server using the Gin web framework, on port 8080 inside the compose network, reachable only through nginx.
  It serves the game page on `/` and the authenticated game connection on `/ws` (gorilla/websocket, verified via `auth`'s RS256 public key).
- `db`: Postgres, reachable only from inside the compose network (no published port).

## Production / HTTPS (WSS)

1. In `.env`, replace `POSTGRES_PASSWORD=changeMe` with a strong random password and set `PUBLIC_ORIGIN=https://<your-domain>`.
2. Keep `docker compose up -d --build` running behind an HTTPS-terminating host `nginx` (see [nginx/prod.conf.example](nginx/prod.conf.example) for redirecting HTTP -> HTTPS, TLS certs, and forwarding `WSS` on `/ws` + `X-Forwarded-Proto: https`).

Settings (in `docker-compose.yml` / `.env`):
- `BOTS`: how many bots join, 0 to 8 (default 4).
- `BOT_TYPING_TENTHS`: bot typing speed in tenths of a digit per second (default 25 = 2.5 digits/s).
- `MAP`: `plaza` (default) or `maze`.
- `PUBLIC_ORIGIN`: comma-separated allowed WebSocket origins from `.env`.

Run the game rule & auth tests (needs Go 1.22+): `cd app` then `go test -race ./...`

## Controls

- Click the game to look with the mouse, Esc to let go. WASD (or arrow up/down) to move, arrow left/right to turn.
- Type digits to guess. Backspace deletes.
- Press `M` (or click **Sound: On/Off**) to toggle 3D audio.
- Press ` (backtick) to see the exact JSON the server sends you every tick.
- Phone: drag the left half to walk, drag the right half to turn, tap the number pad.

## Objective 4

1. **Chosen category: Graphics and Interaction**  
   *Go beyond drawing shapes on a canvas. Examples: Using OpenGL or phaser.io to make a visually appealing app, spatial audio that lets users hear where other users are.*

   Face-Off runs as a 3D first-person arena built with **Three.js / WebGL** (OpenGL in the browser), three custom **GLSL shader pipelines**, a GPU particle system, and synthesized **Web Audio API 3D spatial audio (`HRTF`)**. Every visual and audio effect is driven live by the Objective 3 WebSocket game loop (player positions, facing angles, code readability, lava hits, powerups, and Sonar pings), and can be tested right away after `docker compose up --build` (the default AI bots move, duel, and trigger audio/shader effects even when testing solo):

   - **Procedural Surfaces & Flashlight Lighting Shader (GLSL)**: Rather than loading static image textures, the floor, walls, and ceiling are generated mathematically per pixel on the GPU—checkerboard wet tiles, staggered brick walls with mortar grooves and subtle per-brick shading, a gridded ceiling, and a glowing ring at the arena center. Ambient light is kept intentionally dim with distance fog so your **first-person flashlight spotlight cone** actually matters: surfaces brighten and catch glossy highlights (**Blinn-Phong specular reflections**) inside your beam, while a pulsing orange arc marks the exact distance where opponent codes become readable.
   - **Animated Lava Hazard Shader (GLSL)**: Up to 24 molten lava pools (across open rooms and narrow choke tunnels) render directly inside the floor shader with multi-layered magma ripples and glowing rims.
   - **Character Rim-Lighting Shader (Fresnel Glow)**: Opponent avatars use a custom shaded material with directional lighting plus a **Fresnel edge glow**. Normally they have a subtle cool rim outline, but as soon as you face their code within read range, their edges pulse bright orange alongside a glowing target ring on the floor.
   - **Full-Screen Post-Processing Pass**: The 3D scene renders first to an off-screen texture, then runs through a custom screen shader adding soft **bloom** around neon glow, a subtle edge **vignette**, and live gameplay feedback—RGB color-splitting (**chromatic aberration**) and wave glitch distortion on wrong-guess lockouts, red heat shimmer and pulsing edges when stepping in lava, red desaturation while waiting to respawn, and subtle field-of-view surges on tags and speed dashes.
   - **GPU Particle System & Optimized 40–50 Player Rendering**: Tag eliminations and powerup pickups burst into additive-blended 3D sparks simulated directly in a vertex/fragment shader with gravity and fade-out. To stay smooth for 40–50 concurrent players, all maze walls render in a single instanced draw call and powerup crystals share cached geometries, materials, and floating label sprites.
   - **3D Spatial Audio (`HRTF`) & Interactive HUD**: All game sounds—two-layer footsteps, code lock-on chimes, lockout buzzes, powerup tones, Sonar Ping sweeps, and tag explosions—are synthesized in real time via the **Web Audio API** (no audio files). Remote sounds pass through 3D `HRTF` audio panners synced to your camera position and facing angle so you can hear footsteps or tags left, right, in front of, or behind you (toggleable anytime with `M` or **Sound: On/Off**). A live Sonar radar ring and non-blocking top banner announce kills and active powerup timers without obstructing your crosshair.

2. **Desktop App**:

   Face-Off is packaged as a PWA and published to the Microsoft Store for download:

   <a href="https://apps.microsoft.com/detail/9nj5kvwc06sb" target="_self" >
       <img src="https://get.microsoft.com/images/en-us%20dark.svg" width="250"/>
   </a>
