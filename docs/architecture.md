# Architecture

```text
Forgejo/Gitea webhook
  -> POST /hooks/forgejo/{repo_config_id}
  -> verify HMAC
  -> normalize event
  -> match rules
  -> enqueue deliveries
  -> worker
  -> provider adapter
  -> update delivery state
  -> report commit status
```

Layers:

- `internal/server` parses HTTP input and renders JSON/templates.
- `internal/app` owns webhook processing and replay orchestration.
- `internal/db` owns SQLite access and migrations.
- `internal/events` owns normalization and matching helpers.
- `internal/queue` owns retry workers and state transitions.
- `internal/adapters` owns provider HTTP details.
- `internal/forge` owns Forgejo/Gitea commit status calls.

Provider adapters only expose the common adapter interface, so adding a provider does not change the database schema or webhook normalization.
