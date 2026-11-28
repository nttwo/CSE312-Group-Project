# Hot Potato (CSE312 group project)
Spec: https://cse312.com/hw/project.html (source of truth)
Stack: <Go + Gin>, Postgres, nginx, Docker Compose

Rules
- Web framework required. No raw TCP sockets.
- Auth runs in its own container; nginx sends /register /login /logout to it.
- JWT signed with RS256; app verifies with the public key only. Reject alg none, HS256, expired.
- Server is the only source of truth: fuse time, words, pickups, who holds the bomb.
  Never send the exact fuse time. Send decoys exactly like real players.
- Escape all user text in HTML. bcrypt for passwords. No DB port exposed.

How to work with me
- I am a student and must explain every line in an interview.
- Small steps. Show a plan first, wait for my OK, then code.
- After each step: explain what changed and why, in plain words, and how to test it.
- Don't add libraries without asking.