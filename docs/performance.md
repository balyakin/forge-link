# Performance

Baseline target: 50 accepted webhooks per second on a 1 CPU VPS with SQLite WAL enabled and a local SSD volume.

Benchmark outline:

```bash
go test ./...
forgelink serve --config ./forgelink.yml
```

Then send signed requests from another shell using a load tool such as `hey` or `wrk`. Keep provider destinations disabled or pointed at a local fake server when measuring webhook ingestion.

Watch:

```bash
curl -s http://localhost:8080/api/v1/metrics
```

SQLite should use a local filesystem. Network filesystems can dominate write latency and produce lock errors.
