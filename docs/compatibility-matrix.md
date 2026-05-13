# Compatibility Matrix

| forge product | forge version | ForgeLink version | webhook events tested | commit status API tested | notes and known limitations |
|---|---:|---:|---|---|---|
| Forgejo | pending local validation | 1.0.0 | push, tag_push, pull_request, ping | fake API only | Uses documented HMAC and status endpoint shape. |
| Gitea | pending local validation | 1.0.0 | push, tag_push, pull_request, ping | fake API only | Uses Gitea-compatible headers when present. |

Run the smoke test after upgrading Forgejo/Gitea and update this matrix with the exact version tested.
