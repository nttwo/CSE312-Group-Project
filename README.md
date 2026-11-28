# CSE312-Group-Project
CSE312 2026 - Group Project

## Run locally

```
docker compose up --build
```

Then open http://localhost:8080/ (or run `curl -i http://localhost:8080/`).

Services:
- `nginx`: reverse proxy, the only service with a published port (8080). Config: `nginx/default.conf`.
- `app`: FastAPI app on port 8000, reachable only through nginx.
- `db`: Postgres, reachable only from inside the compose network.
