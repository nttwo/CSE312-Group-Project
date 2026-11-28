@AGENTS.md

#  FaceOff (CSE312 group project)
Spec: https://cse312.com/hw/project.html (source of truth)
Stack: <Go + Gin>, Postgres, nginx, Docker Compose
Production: https://cse312.peterlilley.dev (deployed by teammate Peter Lilley). Local: http://localhost:8080.
Never hard-code the domain in code; read it from config.

.env / .env.example, for anything that needs it, e.g. PUBLIC_ORIGIN=https://cse312.peterlilley.dev.

Rules
- Web framework required. No raw TCP sockets.
- Auth runs in its own container; nginx sends /register /login /logout to it.
- JWT signed with RS256; app verifies with the public key only. Reject alg none, HS256, expired.
- Escape all user text in HTML. bcrypt for passwords. No DB port exposed.

How to work with me
- I am a student and must explain every line in an interview.
- Small steps. Show a plan first, wait for my OK, then code.
- After each step: explain what changed and why, in plain words, and how to test it.
- Don't add libraries without asking.