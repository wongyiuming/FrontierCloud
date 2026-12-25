# Installing FrontierCloud-Gin-Plain

Use a new project directory, a new empty data directory and new Docker volumes
for **each** node. Keep the project name, data path and credentials separate
from every other installation. Never attach an existing media tree, database or
secret volume from a different project. There is no import or conversion step.

## Host requirements

- Use a dedicated Linux amd64 host per role, rootful Docker Engine and a Compose
  plugin supporting optional `env_file` entries, `start_interval` and
  `gw_priority`. Local builds need the source tree, build dependencies and
  container base images. The Master also uses Redis and coturn.
- Use a public DNS name or public IP and a valid system clock. Ensure each host
  can reach its advertised HTTPS origin and the peer origins it will use.
  Keep TCP 80 available for HTTP-01 issuance and renewal. Keep TLS enabled.
- Both Compose projects run `host-port-monitor` as root with host networking
  and `NET_ADMIN`. It needs IPv4 and IPv6 socket tables, compatible `iptables`
  and `ip6tables` Docker NAT chains and NFLOG group 57010. Host-wide IP bans
  can also affect SSH. Review the firewall and arrange independent console
  access before starting.
- Initializers prepare the data and secret directories as root. Use a local
  filesystem supporting Linux permissions and file locking. The web process
  runs as UID/GID 10001. Restrict host access to the data, logs and backups.
  Anyone with filesystem access to the media can read the original bytes.

| Role | Compose file | Default inbound ports | Default host data path |
| --- | --- | --- | --- |
| Master | [docker-compose.yaml](../../docker-compose.yaml) | TCP 80, 443, 3478 and UDP 3478 | `./plain-data` |
| Direct storage | [docker-compose.storage.yaml](../../docker-compose.storage.yaml) | TCP 80, 443 and UDP 3478 | `./plain-storage-data` |
| Relay storage | [docker-compose.storage.yaml](../../docker-compose.storage.yaml) | TCP 80, TCP 8443 from the Master and UDP 3478 | `./plain-storage-data` |

## Master startup

In a fresh source directory, copy [.env.example](../../.env.example) to `.env`.
Set `SERVER_NAME` to the public host without a scheme or port. Check the
resolved paths and project name, especially if the shell already exports
Compose variables. The default project is `frontiercloud-gin-plain`.

```sh
docker compose -f docker-compose.yaml config --quiet
docker compose -f docker-compose.yaml build
docker compose -f docker-compose.yaml up -d
docker compose -f docker-compose.yaml ps
docker compose -f docker-compose.yaml exec -T web /app/frontiercloud certificate-ready
```

The last check can fail during certificate issuance. Inspect
[service status](native-observability.md) and wait for verified HTTPS before
using the console. On a trusted private terminal, obtain the initial Admin key
with `docker compose -f docker-compose.yaml exec -T web cat /run/frontiercloud-secrets/admin_key`.
Open `https://<host>/api/v1/media/admin/login`. Keep the key in a secret store
and out of logs, tickets and HTTP example files.

## Storage startup

On a separate host, copy [.env.storage.example](../../.env.storage.example)
to `.env`. Use its dedicated `frontiercloud-plain-storage` project. Set
`SERVER_NAME` to the storage host and `STORAGE_ENDPOINT` to its HTTPS origin.
For Direct, use an origin such as `https://storage.example.com`. For Relay,
set `STORAGE_TRANSPORT=relay`, `STORAGE_PORT=8443` and include `:8443` in the
origin. The origin has no path, credentials, query or fragment.

```sh
docker compose -f docker-compose.storage.yaml config --quiet
docker compose -f docker-compose.storage.yaml build
docker compose -f docker-compose.storage.yaml up -d
docker compose -f docker-compose.storage.yaml ps
docker compose -f docker-compose.storage.yaml exec -T web /app/frontiercloud certificate-ready
docker compose -f docker-compose.storage.yaml exec -T web /app/frontiercloud storage-status
```

Once HTTPS is ready, run the following on a private terminal to obtain a
one-time pairing package for the Master.

```sh
docker compose -f docker-compose.storage.yaml exec -T web /app/frontiercloud storage-pair
```

Import the package in the Master's authenticated node console within five
minutes. Check the active relationship, transport and available allocation
before selecting the node for an upload. See [pairing](specification.md#5-pairing-lifecycle).
The storage-only service has no local business Admin console.

## SQLite and local state

The first web startup creates `/app/data/frontiercloud.db` and installs the
[Plain SQLite schema](../../migrations/README.md) in one transaction. Leave the
database absent on a fresh deployment. The bootstrap records the local identity
and promotes it to Master with an initial 1 GiB allocation or to Follower for
storage. Leave room for the physical free-space reserve, SQLite and staging.

Later starts check the existing schema and node state. A missing database with
existing node state or an incompatible data layout requires investigation.
Stop and verify the mounted project and volumes. Never remove checks, marker
files, database sidecars or credentials to force a new initialization.

Media and lyrics use the original bytes and ordinary directory names below
`/app/data/media/music`, `/app/data/media/vido` and `/app/data/media/lyrics`.
User recordings are private under `/app/data/recordings`. Keep these paths,
SQLite and `/run/frontiercloud-secrets` under their respective node's control.
Use the application to manage contents so ownership, metadata and capacity
accounting remain consistent. See [local maintenance](native-maintenance.md).
