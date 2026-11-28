# SECURITY.md

Every change to this repository must avoid violating any item below. Any miss can zero out project security points.

## 1. Secrets & Credentials
- **No secrets in code, Dockerfiles, or Compose**: Never commit or hardcode database passwords, private keys, API keys, or client secrets in source files, `Dockerfile`s, or `docker-compose.yml` (no `:-devpassword` fallbacks).
- **Use `.env` locally, `.env.example` in Git**: Keep `.env` ignored in `.gitignore` and never commit it. Commit `.env.example` with placeholder values (e.g. `changeMe`), and replace placeholders with strong secrets on deployed servers.
- **Private keys stay private**: Never commit `*.pem` or `*.key` files. The RSA private key lives only inside `auth`'s persistent volume (`auth_keys:/keys`) and is never shared with `app` or exposed over HTTP.

## 2. Database & Password Storage
- **No exposed database port**: Postgres (`db`) must never publish a host port in `docker-compose.yml`. Only `nginx` publishes a port.
- **Salted password hashes only**: Store passwords only as salted `bcrypt` hashes (`bcrypt.DefaultCost` or higher). Never store or log plaintext passwords.
- **Strong password policy**: Require 8–72 UTF-8 bytes with uppercase, lowercase, and numeric characters, and perform constant-time/dummy verification on unknown users to avoid timing leaks.
- **SQL injection protection**: Every database query must use parameterized placeholders (`$1`, `$2`, ...). Never concatenate user input into SQL strings.

## 3. JWT & Authentication Architecture
- **Auth isolation**: `/register`, `/login`, `/logout`, and `/me` are routed exclusively by `nginx` to `auth`, never to `app`.
- **RS256 verification only**: `app` verifies JWTs locally using only the RSA public key fetched from `auth` (`GET /public-key`, internal-only), with zero calls to `auth` or Postgres per request.
- **Strict token validation**: Require `alg: RS256`, `iss: faceoff-auth`, `sub` (non-empty), and `exp` (not expired). Reject `alg: none`, `HS256` key-confusion attacks, wrong issuers, missing `exp`, expired tokens, and tampered signatures.
- **No plaintext tokens in DB**: Auth tokens are stateless JWTs and are not stored in Postgres.

## 4. Cookies, XSRF, & WebSocket Security
- **Cookie directives**: Store the JWT in a cookie named `token` with `HttpOnly`, `SameSite=Strict`, `Path=/`, `MaxAge` matching JWT lifetime, and `Secure` when served over HTTPS.
- **XSRF / CSRF protection**:
  - Require `Content-Type: application/json` (`415` otherwise) on `/register` and `/login`, and reject `Sec-Fetch-Site: cross-site` or cross-origin `Origin` headers (`403`).
  - Bind a random 256-bit `csrf` claim inside the JWT and require a matching `X-CSRF-Token` header on `POST /logout` (verified with constant-time comparison).
- **Cross-Site WebSocket Hijacking (CSWSH)**: Check `Origin` before upgrading `/ws` (`403` if missing, non-HTTP(S), mismatched host, or HTTP origin on HTTPS request), and verify the `token` cookie before upgrading (`401` if invalid/missing).
- **Server as source of truth**: Take the player's username strictly from the verified JWT `sub` claim—never from URL query parameters or client WebSocket messages.

## 5. XSS, HTML Escaping, & HTTP Headers
- **Escape all user text**: Restrict usernames to `^[A-Za-z0-9_]{1,12}$` and render all usernames, events, and errors in the browser via `.textContent` (never `innerHTML`).
- **MIME sniffing & security headers**: Every response from `nginx` (including static files and errors) must carry `X-Content-Type-Options: nosniff`, `X-Frame-Options: DENY`, `Referrer-Policy: same-origin`, and a `Content-Security-Policy` with `script-src 'self'` (no `'unsafe-inline'` or `'unsafe-eval'` scripts).
