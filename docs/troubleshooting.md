# Troubleshooting

Start here:

```bash
forgelink doctor --config ./forgelink.yml
curl -i http://localhost:8080/readyz
```

If webhook returns `invalid_signature`:

```bash
echo "$FORGELINK_SITE_WEBHOOK_SECRET" | wc -c
```

Check that Forgejo and ForgeLink use the same secret and that the payload is not modified by a proxy.

If events are ignored:

```bash
forgelink events list --config ./forgelink.yml
forgelink events show <event_id> --config ./forgelink.yml
```

Look at branch, tag, actor and changed paths in normalized JSON.

If deliveries fail:

```bash
curl -s http://localhost:8080/api/v1/deliveries?state=failed
forgelink deliveries replay <delivery_id> --config ./forgelink.yml --dry-run
```

If SQLite is locked or unavailable:

```bash
ls -lah "$(dirname ./data/forgelink.db)"
curl -i http://localhost:8080/readyz
```

Use a local disk volume for SQLite. Avoid network filesystems for the database file.
