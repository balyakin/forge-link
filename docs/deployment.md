# Deployment

Build locally:

```bash
go build ./cmd/forgelink
```

Run with Docker Compose:

```bash
cp examples/vercel-only.yml forgelink.yml
cp .env.example .env
docker compose up --build
```

Recommended reverse proxy settings:

- terminate TLS at the proxy;
- pass `X-Forwarded-For`;
- configure `server.trusted_proxy_cidrs` with the proxy IP/CIDR;
- keep dashboard Basic Auth enabled when binding outside loopback.

SQLite data should live on a persistent volume, for example `/var/lib/forgelink/forgelink.db`.
