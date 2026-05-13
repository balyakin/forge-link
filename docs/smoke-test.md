# Smoke Test

1. Start a fake provider:

```bash
nc -lk 9090
```

2. Configure `GENERIC_CI_WEBHOOK_URL=http://localhost:9090/build` and start ForgeLink:

```bash
forgelink serve --config ./forgelink.yml
```

3. Simulate through the CLI:

```bash
forgelink simulate push --config ./forgelink.yml --repo site --payload examples/forgejo-webhook-push.json
```

4. Open `http://localhost:8080/events` and confirm the event and delivery.

5. Curl-based webhook:

```bash
payload=examples/forgejo-webhook-push.json
secret="${FORGELINK_SITE_WEBHOOK_SECRET}"
signature="$(openssl dgst -sha256 -hmac "${secret}" "${payload}" | awk '{print $2}')"

curl -i \
  -X POST "http://localhost:8080/hooks/forgejo/site" \
  -H "Content-Type: application/json" \
  -H "X-Forgejo-Event: push" \
  -H "X-Forgejo-Delivery: smoke-test-001" \
  -H "X-Forgejo-Signature: ${signature}" \
  --data-binary "@${payload}"
```

6. Check metrics:

```bash
curl -s http://localhost:8080/api/v1/metrics
curl -s http://localhost:8080/metrics
```
