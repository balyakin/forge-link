# Release Checklist

```bash
gofmt -w .
go test ./...
go test -race ./...
go build ./cmd/forgelink
docker build -t forgelink:local .
```

Manual checks:

- Fresh quick start works.
- Invalid config fails with a clear error.
- Missing env var fails with a clear error.
- Invalid webhook signature is rejected.
- Valid simulated push triggers a fake provider.
- Dashboard opens.
- README commands are current.
- No secrets appear in logs or dashboard.
- Example config matches schema.
