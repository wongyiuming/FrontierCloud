# frontiercloud

FrontierCloud is a standalone media service written in Go. It stores
media, lyrics, cover art, recordings, and their directories in plaintext. The
player reads media directly over HTTPS and supports HTTP Range requests,
preloading, and recovery from interrupted transfers. Plain has no media key
distribution, browser-side media decryption, or decryption service worker.
Administrator login, user sessions, resource permissions, node authentication,
and HTTPS remain in place.

**Deployment scope.** The installation commands below assume a fresh data
directory, database and volumes. Plain cannot read legacy ciphertext or
upgrade a live volume. Use the [offline copy procedure](migrations/README.md)
only for the same Plain generation 16, 17 or 18 installation. Keep the source
intact. Generation 19 adds the registration policy and preserves existing
accounts, authenticator bindings and music bookmarks. Rehearse
the conversion on every node and retain the matching authentication key.
Run the same reviewed commit on every node. Test pre-release builds in
isolation.

The home page remains public. Music, video, karaoke, recordings and the
personal center require a public account. Register at `/auth/register`,
then sign in at `/auth`. By default, the first login requires authenticator
enrollment. Save the one-time recovery codes privately when you enroll.
Keep a protected backup of the matching runtime `auth.key`
separate from the database and media.
An administrator login grants no public session. The optional festival
scenes start disabled. See [access and settings](docs/public-auth-portal.md).

Public users can close and reopen the browser without signing in again
if the same profile retains the site's cookies and the session is valid.
[Active use renews the 90-day idle timeout](docs/public-authentication.md#public-session-lifetime).
Sign out before handing a shared device to someone else.

Anyone with access to the disk or a backup can read the files. Restrict access
to the host, snapshots, and backups. Never serve the data directory as a
static website.

## Online installation

Use a dedicated Linux x86-64 host with Bash, Docker Engine and Docker Compose v2.
We recommend Compose 2.40.3 or later. The public images on `ghcr.io` require
no sign-in, Git checkout or local compilation. The Master also pulls Redis
and coturn from Docker Hub.

**Press Enter for the latest published `main` image.** For isolated testing,
choose `pre-release`. A channel becomes available after its first successful
image publication. The installer reads the Web image's commit, pulls the
matching Nginx image for the Master and copies the Compose template from Web
without running it. It saves the commit and image digests in `.env`. Restarts
use those digests even if the channel advances. For each additional node,
enter the Master's full `FRONTIERCLOUD_REVISION` value at the version prompt.

| Role | Inbound ports | Data directory |
| --- | --- | --- |
| Master (`site`) | TCP 80, 443, 3478 and UDP 3478 | `./plain-data` |
| Direct storage (`direct`) | TCP 80, 443 and UDP 3478 | `./plain-storage-data` |
| Relay storage (`relay`) | TCP 80, TCP 8443 from the Master, and UDP 3478 | `./plain-storage-data` |

Point the public DNS name at this host or use its public IPv4 address. Keep
TCP 80 open for both initial HTTP-01 validation and certificate renewal. Each
host must be able to reach its own public HTTPS endpoint. The installer binds
to IPv4. See [TLS and networking](docs/storage-certificate-control.md) for
dual-stack deployments.

The host firewall service uses host networking and `NET_ADMIN` to read Docker
NAT rules and enforce IP bans. Confirm that the host allows this. Check for
conflicting Compose project names or volumes and for environment variables
that could override the Compose configuration.

On **each new host**, paste the entire block once in a clean working
directory. This creates `frontiercloud-plain-<role>`. Use the
[recovery procedure](#recreating-containers-updates-and-recovery) for an
existing deployment.

```bash
(
  set -euo pipefail
  umask 077
  fail() { echo "$*" >&2; exit 1; }
  docker compose version
  read -rp 'Role (site, direct, relay) [site] > ' role </dev/tty
  role="${role,,}"
  role="${role:-site}"
  case "$role" in
    site) project=frontiercloud-gin-plain; file=docker-compose.yaml ;;
    direct|relay) project=frontiercloud-plain-storage; file=docker-compose.storage.yaml ;;
    *) fail 'Invalid role' ;;
  esac
  read -rp 'Public DNS name or IPv4 address > ' host </dev/tty
  [[ "$host" =~ ^[a-zA-Z0-9][a-zA-Z0-9.-]*$ ]] || fail 'Invalid host'
  read -rp 'Version (main, pre-release or full commit) [main] > ' tag </dev/tty
  tag="${tag:-main}"
  if [[ "$tag" =~ ^[0-9a-f]{40}$ ]]; then tag="sha-$tag"; fi
  [[ "$tag" =~ ^(main|pre-release|sha-[0-9a-f]{40})$ ]] || fail 'Invalid version'

  dir="frontiercloud-plain-$role"
  [[ ! -e "$dir" && ! -L "$dir" ]] || fail "Directory exists: $dir"
  for key in COMPOSE_FILE COMPOSE_PROJECT_NAME COMPOSE_ENV_FILES COMPOSE_DISABLE_ENV_FILE \
             DATA_DIRECTORY FRONTIERCLOUD_WEB_IMAGE FRONTIERCLOUD_NGINX_IMAGE FRONTIERCLOUD_REVISION \
             TLS_ENABLED SERVER_NAME STORAGE_TRANSPORT STORAGE_PORT STORAGE_ENDPOINT; do
    [[ ! -v "$key" ]] || fail "Unset $key before installing"
  done
  containers=$(docker ps -aq --filter "label=com.docker.compose.project=$project")
  volumes=$(docker volume ls -q --filter "name=${project}_")
  [[ -z "$containers$volumes" ]] || fail "Existing containers or volumes for $project"

  pull_image() {
    local repo="ghcr.io/wongyiuming/frontiercloud-$1" refs ref
    docker pull "$repo:$2" >&2 || return 1
    refs=$(docker image inspect -f '{{range .RepoDigests}}{{println .}}{{end}}' "$repo:$2") || return 1
    while read -r ref; do
      if [[ "${ref%@*}" == "$repo" && "${ref#*@}" =~ ^sha256:[0-9a-f]{64}$ ]]; then
        echo "$ref"
        return
      fi
    done <<<"$refs"
    fail "Missing digest for $repo:$2"
  }
  revision() { docker image inspect -f '{{index .Config.Labels "frontiercloud.revision"}}' "$1"; }
  web=$(pull_image web "$tag")
  rev=$(revision "$web")
  [[ "$rev" =~ ^[0-9a-f]{40}$ ]] || fail 'Invalid Web revision'
  [[ "$tag" != sha-* || "$tag" == "sha-$rev" ]] || fail 'Web revision mismatch'
  if [[ "$role" == site ]]; then
    nginx=$(pull_image nginx "sha-$rev")
    [[ "$(revision "$nginx")" == "$rev" ]] || fail 'Nginx revision mismatch'
  fi

  mkdir "$dir"
  cd "./$dir"
  cid=$(docker create --pull never "$web")
  trap 'docker rm "$cid" >/dev/null' EXIT
  docker cp "$cid:/app/deploy/$file" "$file"
  {
    printf 'COMPOSE_FILE=%s\nFRONTIERCLOUD_REVISION=%s\nFRONTIERCLOUD_WEB_IMAGE=%s\n' "$file" "$rev" "$web"
    printf 'TLS_ENABLED=true\nSERVER_NAME=%s\n' "$host"
    if [[ "$role" == site ]]; then
      printf 'FRONTIERCLOUD_NGINX_IMAGE=%s\n' "$nginx"
    else
      printf 'STORAGE_TRANSPORT=%s\n' "$role"
      if [[ "$role" == direct ]]; then
        printf 'STORAGE_ENDPOINT=https://%s\n' "$host"
      else
        printf 'STORAGE_ENDPOINT=https://%s:8443\nSTORAGE_PORT=8443\n' "$host"
      fi
    fi
  } >.env
  docker compose config -q
  docker compose config --services | grep -Fx host-port-monitor
  if [[ "$role" == site ]]; then docker compose pull redis stun; fi
  docker compose up -d --pull never --no-build --wait
  docker compose ps -a
  echo "FRONTIERCLOUD_REVISION=$rev"
)
```

## First login and pairing

Use the project directory for the installed role. The initialization
containers should exit with status 0. The certificate may take some time to
become ready. Run the following commands only in a private terminal. Keep the
administrator key and pairing packages out of chats, support tickets, and logs.

```bash
cd frontiercloud-plain-site
docker compose exec -T web /app/frontiercloud certificate-ready
docker compose exec -T web cat /run/frontiercloud-secrets/admin_key
```

Open `https://site.example.org/` with your own hostname. The administrator
login path is `/api/v1/media/admin/login`. A new Master starts with a local
quota of 1 GiB. Writes must also leave 1 GiB of free disk space. Use the
admin interface to manage directories and select a writable node for each
upload. Test playback, seeking, and track changes in a browser without an
administrator session.

To configure two-factor authentication (2FA), open `公共用户认证管理` in
the Master's AdminGUI. Set `新用户注册后强制绑定两步验证（2FA）` and choose
`保存注册策略`. Clearing the checkbox allows new users to sign in with a
password and enable 2FA later in `个人中心`. The [registration policy](docs/public-authentication.md#registration-policy)
applies only to accounts created after the change. Existing accounts keep
their login requirements.

Run the following commands on each unpaired storage host. For Relay, replace
the first command with `cd frontiercloud-plain-relay`. Storage nodes do not
serve the admin interface.

```bash
cd frontiercloud-plain-direct
docker compose exec -T web /app/frontiercloud certificate-ready
docker compose exec -T web /app/frontiercloud storage-status
docker compose exec -T web /app/frontiercloud storage-pair
```

Send the single-use pairing package to the Master administrator over a private
channel. The administrator completes pairing, enables the storage node, and
allocates capacity. Upload a file to each configured destination (local,
Direct, or Relay), play it from the user page, and check the Range requests.
Direct clients must be able to reach the storage hostname. The selected public
ingress proxies Relay reads. A network failure does not change the policy.

### Changing the public ingress or read transport

Keep the Master admin URL available throughout the change. Record the current
public URL and each owner's non-ingress policy. These are separate settings.
The selected ingress always reads its own media locally.

1. On a paired HTTPS storage node, set `FOLLOWER_INGRESS_ORIGIN` in `.env` to
   its verified public origin, for example `https://storage.example.org` on
   port 443. Recreate the affected services at the installed version. Wait for
   the heartbeat and check the ingress candidate in the Master's AdminGUI. Advertising a
   candidate leaves the active site unchanged.
2. Before moving the public site, save a non-ingress policy for the Master.
   For Direct, set `MASTER_RESOURCE_ORIGIN` on the Master to its verified
   client-facing HTTPS origin, for example `https://site.example.org`.
   Recreate the affected services and verify the policy is applied. A saved
   choice alone does not establish a working media route.
3. Select the public ingress. Use the new URL and sign in there. Cookies
   belong to the host that issued them. Check the account, listening position
   and playback from each owner. A fresh directory request should report
   the effective transport. Verify the actual destination and Range response.
4. To change only the media path, save the owner's non-ingress policy and
   wait for its acknowledgement. Pairing and recording placement are separate.
   If a change fails, use the Master admin URL to reselect the original ingress
   and restore the previous policies. Confirm playback before removing any
   candidate configuration.

## Build from source

For a local build, use a fresh checkout of the reviewed commit and a clean
Docker host. The Dockerfiles fetch base images, Go modules, Rust toolchains
and OS packages. Follow the [role configuration](#configure-a-source-build)
below. Leave `FRONTIERCLOUD_WEB_IMAGE` and `FRONTIERCLOUD_NGINX_IMAGE` unset
so Compose uses the local tags. From the checkout, run

```bash
docker compose config -q
FRONTIERCLOUD_REVISION="$(git rev-parse HEAD)" docker compose build
docker compose up -d --no-build --wait
```

### Offline build

Prepare the kit on an online machine with the same CPU architecture as the
target host. Install Docker and Python 3.12, then run this command from the
repository root. The destination directory must not already exist.

```bash
python3 -m scripts.offline_build prepare "$HOME/plain-kit"
```

Transfer the entire `plain-kit` directory to the offline Docker host through a
trusted channel. The following commands build the Master from the pinned
source and dependencies in the kit. To build a storage node, append
`--storage` to the Python build command.

```bash
cd "$HOME/plain-kit"
python3 -m scripts.offline_build build "$HOME/plain-install"
cd "$HOME/plain-install"
```

The kit includes the Rust toolchain and WASM target for all three optional
scenes. Preparing it needs a connection. The actual compilation uses
isolated build networks. Public certificate issuance and
renewal still require network access, as does communication between nodes.
On a fully disconnected host, only limited Standalone mode is available.
Use the Master configuration with `TLS_ENABLED=false` and
`SERVER_NAME=localhost` in an isolated environment. This mode cannot verify
HTTPS administration or node pairing.

### Configure a source build

- For the Master, copy `.env.example` to `.env` and set `SERVER_NAME`.
- For storage, copy `.env.storage.example` to `.env`. Set `SERVER_NAME`,
  `STORAGE_ENDPOINT`, and the transport settings. Add
  `COMPOSE_FILE=docker-compose.storage.yaml` to `.env`.

Verify that `docker compose config --services` includes `host-port-monitor`.
For the offline kit, start the services with
`docker compose up -d --pull never --no-build --wait`.

## Operations

### IP policy

Check the Master and each paired storage node after installation, a restart
or a rollout. Use the same project directory, Compose files and profiles
used to start the services.

```bash
docker compose ps -a host-port-monitor web
docker compose exec -T host-port-monitor /app/frontiercloud-host-security healthcheck
```

Expect a healthy monitor and exit code 0 on **each** host. The check reads
the running watcher's report. It requires recent host addresses, working
packet capture, a connected Web receiver and successful local firewall
synchronization. A storage container checks capture and its Web receiver
at startup because it has no Master policy until pairing. Run the full
check above after pairing. It does not generate traffic, create a ban or
verify downstream storage delivery to the Master. The Master panel reports
its own monitor only. The active ban count includes
permanent bans and is independent of monitor health and traffic volume.

If the monitor is missing, inspect the effective Compose service list and
remove overrides that hide it or clear Web's `HOST_SECURITY_STATUS_FILE`.
Both containers must share the status volume. Check the host networking
and Netfilter prerequisites before starting the monitor. If a required
check fails, stop the rollout and preserve the prior deployment and data.
A disabled monitor cannot reconstruct events it missed.

The Master logs HTTPS 404 and 405 responses without counting them as IP
strikes. A `threshold` of 0 in the admin API means this counter is disabled.
HTTP-only deployments still use `SECURITY_INVALID_API_LIMIT`.

All nodes ignore connection attempts on TCP 443 when counting port strikes,
even during restarts. Historical probes on 443 do not count toward the
strike window for other ports. Entries marked `:443` or `/unmatched` in
the ban history cannot escalate strikes on other ports to a permanent ban.
Existing bans remain in effect. If you confirm a false positive, lift the
individual ban in the IP security section of the admin interface. You do
not need to allowlist the user or the entire port.

### Troubleshooting

- Check `docker compose ps -a` and
  `docker compose logs --tail 80 certificate-agent host-port-monitor web`.
  Retrieve pairing packages only as needed in a private terminal. Startup
  logs never include them.
- For certificate errors, check DNS, the host's access to its own public
  endpoint, firewall rules, and the system clock. Read
  [Operator renewal](docs/storage-certificate-control.md#operator-renewal)
  before forcing issuance, which consumes CA quota. If manual renewal is
  necessary, run
  `docker compose exec -T certificate-agent /app/frontiercloud certificate-renew`
  on the affected node.
- If an upload runs out of space, check the quota, free space on the
  filesystem, and outstanding reservations.

### Recreating containers, updates, and recovery

- To recreate containers at the same version, run
  `docker compose up -d --pull never --no-build --force-recreate`. Preserve the project
  name, configuration, data directory, and volumes for keys and certificates.
  Never use `down -v`. Only one Web process may write to each data directory.
- Before an update, stop writes and shut down the services. Back up `.env`,
  the matching Compose file, the entire data directory, all named volumes,
  the corresponding commit ID and the images while the services are offline.
- Run the same commit on the Master and all storage nodes. When starting in
  stages, start the Master first, then storage. New storage nodes request IP
  policy synchronization by digest. Older Masters do not recognize this
  request. Confirm that all nodes have synchronized their policies before
  admitting traffic.
- A still-valid seven-day public session can renew under the new policy
  without a database migration. If you roll back to the seven-day build,
  it rejects sessions with more than seven days remaining. Affected users
  must sign in again.
- To roll back, stop storage first, then the Master. Restore the previous
  version across all nodes. For recovery, stop the services and restore a
  complete snapshot from a single point in time with the matching software
  version and original project name. Verify node identities, directories,
  original files, and permissions before reopening traffic. Never use an
  older binary to open a database from another version.
- The [generation 16 rollback](migrations/README.md) requires the original
  stopped database, matching protected secrets and a fresh isolated Redis.
  Keep all public traffic blocked. Generation 16 permits anonymous media reads
  and cannot enforce this portal's authentication policy.

## Further reading

- [Architecture](ARCHITECTURE.md)
- [Public accounts and recovery](docs/public-authentication.md)
- [Portal verification and coverage limits](docs/portal-acceptance.md)
- [Optional festival scenes](docs/festival-renderer.md)
- [Development and testing](CONTRIBUTING.md)
- [Log export](docs/log-export.md)
- [Storage node retirement](docs/node-safe-retirement.md)
- [Node protocol](protocol/v2/specification.md)
