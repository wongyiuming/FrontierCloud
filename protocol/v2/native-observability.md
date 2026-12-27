# Checking a Plain node

## Service checks

Use the project's current directory and environment. For a storage node use
`-f docker-compose.storage.yaml` in every command. The following checks read
service state without changing a relationship or starting a pairing session.

```sh
docker compose -f docker-compose.yaml ps
docker compose -f docker-compose.yaml logs --tail 80 web certificate-agent host-port-monitor
docker compose -f docker-compose.yaml exec -T web /app/frontiercloud certificate-status
docker compose -f docker-compose.yaml exec -T web /app/frontiercloud certificate-ready
```

With TLS enabled, `certificate-ready` requires a running controller, verified
HTTPS and a matching serving certificate. If it fails, check the advertised host,
DNS and routing, HTTP-01 reachability, clock and certificate-agent logs before
using Admin or pairing. See [host requirements](native-deployment.md#host-requirements).

| HTTPS request | Result |
| --- | --- |
| `GET /health/live` | HTTP 200 with `status=healthy` and a timestamp when the handler can serve requests. |
| `GET /health/ready` | Checks the database and Redis when configured within a two-second budget. HTTP 200 means ready. HTTP 503 includes dependency status in `checks`. |
| `GET /health` or `GET /api/v1/health` | Aliases of the readiness handler. |
| `GET /metrics` | On a node exposing metrics, supply one `Authorization: Bearer <token>` header using the current `metrics_token` secret. Missing or invalid credentials yield 404. |

HTTP metrics include request counts, latency, requests in progress and recovered
exceptions. Dependency gauges reflect readiness observations. Check HTTPS
separately before testing transfer paths. Keep credentials, cookies, pairing
packages, personal file paths and capability-bearing URLs out of shared reports.

## Authenticated node and storage checks

On the Master use the HTTPS management origin and an active Admin session.

- `GET /api/v1/media/admin/status` reports the session kind, node role, limits
  and CSRF cookie name.
- `GET /api/v1/media/admin/nodes` returns node status and the Master's storage pool.
  `GET /api/v1/media/admin/nodes/observability` reports the observed relationship
  and heartbeat state. Check effective settings after changing a desired mode.
- `GET /api/v1/media/admin/storage-pool` returns the current upload destinations.
  Use the selected `member_id` from `upload_destinations`. Free space and
  allocation can change before the Master reserves a file.

On a storage-only node inspect the local relationship in a trusted terminal.

```sh
docker compose -f docker-compose.storage.yaml exec -T web /app/frontiercloud storage-status
```

If storage stays unavailable, check both peers' verified origins, relationship
state, last successful outbound heartbeat, transport mode and available space.
A running process alone does not prove that an upload reached its owner.
For an interrupted deployment, check [local maintenance](native-maintenance.md)
before restarting. Keep the database, data tree and secret volumes intact.

## Host policy synchronization

Storage sends the digest of its last successfully installed complete policy
with the next authenticated challenge. An unchanged response carries a signed
`unchanged_sha256` bound to the fresh nonce, master, relationship, node and
generation. The digest covers the ban list and port rules together. A first
fetch, restart, failed local install or changed policy requires the full signed
snapshot. A failed request leaves the last complete policy in effect.
