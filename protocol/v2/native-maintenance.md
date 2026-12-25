# Offline maintenance for one Plain node

Use the Admin maintenance page for a public maintenance notice while keeping
Admin available. For an offline inspection of an initialized node, the CLI
can block participating Go processes sharing the same local `DATA_ROOT`.
Coordinate remote nodes, direct SQLite clients and any other writers
separately. The CLI cannot guarantee cluster-wide inactivity.

## Enter and inspect

Work in the node's original Plain directory with its current `.env`, project
name, image and mounts. These examples use the Master. On a storage host use
`-f docker-compose.storage.yaml` throughout. Stop incoming work and let
transfers finish. Run a one-off container because the serving process can exit
as the gate closes.

```sh
docker compose -f docker-compose.yaml run --rm --no-deps --pull never web maintenance enter --wait-seconds 30
docker compose -f docker-compose.yaml run --rm --no-deps --pull never web maintenance status --wait-seconds 30
```

The wait is 1–300 seconds, default 30. Check each exit code and report before
continuing. A successful `enter` persists `.frontiercloud-native-maintenance`,
obtains an exclusive runtime lease and inspects the existing SQLite database
read-only. The marker blocks new participants until a successful resume.
Inspection neither creates a missing database nor initializes a schema.

| Report field | Interpretation |
| --- | --- |
| `enabled` | The persistent local gate was closed at the time of inspection. |
| `native_quiescent` | The command inspected the database under the exclusive lease. This observation applies only to that check. |
| `database` | Logical diagnostics when an inspection ran. Outstanding reservations and operations still need normal recovery. |
| `scope`, `pending_gates`, `restore_ready` | The check covers local participants only. A successful check leaves `restore_ready` false. |

With an open gate, `status` returns no database snapshot. With a closed gate,
require both `enabled` and `native_quiescent` before relying on the check.
Keep the node's volumes, database, sidecars, identity and secrets together.
Protect any offline backups like the original files, which contain ordinary
readable media, lyrics and recordings.

## Resume

Finish local work and account for writers before reopening the gate. Run each
command only after the preceding command succeeds.

```sh
docker compose -f docker-compose.yaml run --rm --no-deps --pull never web maintenance resume --wait-seconds 30
docker compose -f docker-compose.yaml up -d --no-build
docker compose -f docker-compose.yaml ps
docker compose -f docker-compose.yaml exec -T web /app/frontiercloud certificate-ready
```

`resume` checks the existing database and clears the marker. A process can start
as soon as the gate opens. Check [readiness and node status](native-observability.md)
before restoring traffic.

## Failed or interrupted checks

A timeout or inspection error can leave the marker active. Recheck `status`
with the same mounts and inspect the logs for active processes, an incomplete
first startup, a missing volume or an incompatible schema. An interrupted
first startup belongs to the bootstrap workflow. Keep its original configuration
and state intact for retry. Do not delete the marker, `.native-runtime.lock`,
`.native-maintenance-control.lock` or any pending operations. Start a new
installation only on separate, empty volumes as described in
[deployment](native-deployment.md).
