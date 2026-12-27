# Optional OTLP log export

Export is off by default. Each site or storage project can send selected
events to its own collector. Web sends OTLP/HTTP binary protobuf over HTTPS
with `Content-Type: application/x-protobuf`. It opens no inbound port and
provides no log search API. Docker still collects and rotates local logs.
Each site service uses the Docker `json-file` driver with up to three 10 MiB
files. Storage Web keeps the same settings. Other storage containers use
up to two 5 MiB files each, including the host port monitor and initializers.
Rotation settings apply when Docker creates the container.

## Certificate and control events

Web emits `automatic TLS status changed` when the controller state, serving
proof, error or certificate changes. Look for `serving_edge_pending` while the
Master edge is absent, then `ACTIVE` after the public handshake succeeds.
A failed controller poll clears both readiness and certificate agreement.
The exporter sends a bounded stage and error type without a subject or
fingerprint. The local certificate agent logs individual operator requests.

A repeated node probe failure is logged on first occurrence or a change
of cause. On failure or recovery, `frontiercloud.failed_attempts` reports the
running total of failed probes. Only a successful active heartbeat confirms
recovery. Failed revocation retries have a separate count. When a retry
succeeds after a logged failure, look for `peer revocation acknowledged`.

Host observation delivery failures, socket disconnects and subsequent
delivery recovery report `frontiercloud.dropped`.
This running total spans socket reconnects until a delivery succeeds.
Do not add the reports together. Collector drops are counted separately.
Heartbeat scheduling and health updates continue during a log gap.

## Configure a running project

Work in the installed project directory with its original `.env`, Compose
files and volumes. If the collector needs authentication, install
the headers **before** enabling export. Skip this step for an anonymous receiver.

### Store collector credentials

Several containers read `.env`. Keep credentials out of it. Use the existing
Web secrets volume and the file `/run/frontiercloud-secrets/otlp_logs_headers`
owned by `10001:10001` with mode `0600`. Web reads the file at startup.

Run this block in a private terminal on the Docker host with Python 3.
For Basic authentication enter a username and password. For Bearer press
Enter at the username prompt, then enter the token alone. Input stays hidden.
The script passes the header through standard input to `docker compose exec -T web`
and replaces the file atomically. Credentials stay out of arguments and shell history.

```bash
python3 - <<'PY'
import base64, getpass, subprocess, warnings
from urllib.parse import quote

warnings.simplefilter("error", getpass.GetPassWarning)
user = getpass.getpass("Basic username (empty for Bearer): ")
secret = getpass.getpass("Password: " if user else "Bearer token: ")
if not secret or ":" in user:
    raise SystemExit("Supply a secret and omit colons from the username.")
if user:
    auth = "Basic " + base64.b64encode(f"{user}:{secret}".encode()).decode()
else:
    auth = "Bearer " + secret
data = ("Authorization=" + quote(auth, safe="")).encode()
if len(data) > 8192:
    raise SystemExit("The encoded header exceeds 8 KiB.")
write = """
cd /run/frontiercloud-secrets
umask 077
tmp=$(mktemp .otlp.XXXXXXXX)
trap 'rm -f "$tmp"' EXIT
cat > "$tmp"
chmod 0600 "$tmp"
mv -fT "$tmp" otlp_logs_headers
"""
subprocess.run(["docker", "compose", "exec", "-T", "web", "sh", "-ec", write],
               input=data, check=True)
PY
```

For custom headers use a single line of comma-separated `name=value` pairs
up to 8 KiB. Percent-encode each value, including spaces (`%20`) and commas
(`%2C`). Use each header once. For a directly managed Web process,
`OTEL_EXPORTER_OTLP_LOGS_HEADERS` accepts the same encoding. Choose one
source only. Supplying both disables export.

### Enable and verify

Add the following settings to the project's `.env`. Replace the example with
the collector's full HTTPS logs write URL. Web uses the exact path and never
follows redirects. Omit credentials, query strings and fragments. Use a
distinct, non-sensitive `INSTANCE_NAME` per project or omit it.

```dotenv
OTEL_EXPORTER_OTLP_LOGS_ENDPOINT=https://collector.example.com/v1/logs
INSTANCE_NAME=site-01
```

With the other services running, recreate the affected containers. Expect a
brief interruption. Run the first command for a site or the second for storage.

```bash
# Site
docker compose up -d --no-deps --no-build --pull never --force-recreate --wait --wait-timeout 600 web nginx
# Storage
docker compose up -d --no-deps --no-build --pull never --force-recreate --wait --wait-timeout 600 web
```

Open the catalog or play a track from that storage node. At the receiver,
filter on `service.name=frontiercloud`, `frontiercloud.role` (`master`,
`standalone`, `direct` or `relay`) and, if set, `service.instance.id`.
Look for `request_completed` with `component=web` or `component=nginx`.
One site request can produce both records. Successful health checks may be
quiet. Web honors `LOG_LEVEL`. The optional Nginx feed is independent of
Web's level filter.

## Reading a transfer

Filter by `http.route`, method, status and `duration_ms`. Named routes distinguish
catalog reads, streaming, playback accounting, heartbeats, certificate
control and host policy synchronization. Other routes use fixed categories.
Group Web and Nginx separately. `http.response.body.size` counts body bytes written
by that component. With Nginx offload Web can send zero bytes to the edge
while Nginx serves the file. `frontiercloud.range_requested` only indicates that
the request had a Range header. No raw byte range is exported.

- A 5xx response is recorded at `ERROR`. Routine 4xx responses remain
  `INFO`. A successful status alone does not establish a complete transfer.
- `request_interrupted` keeps the HTTP status even if headers were already
  committed. For Web, `error.type` distinguishes `short_body`, `aborted` and
  `timeout` from `cancelled` and `connection_closed`. The latter two remain
  informational because a track change or seek can cancel an earlier read.
- For a proxied body outside Gin, `public ingress response interrupted`
  distinguishes `upstream_read`, `downstream_write`, `timeout` and `cancelled`.
- Nginx reports 499 as `cancelled`. A 2xx response missing its completion
  marker is `incomplete`. Neither event identifies the root cause. Server
  writes cannot establish whether a browser buffered, decoded or played audio.

For `node control probe failed` and `Storage host IP policy sync unavailable`, inspect `error.type` and,
when present, `frontiercloud.direction` and `frontiercloud.mode`. Look for the corresponding
recovery event. Some ingress diagnostics include `frontiercloud.stage`.
Other selected messages cover audit writes, upload recovery and recording
cleanup failures. Unknown message text becomes `runtime diagnostic`.

## Privacy and delivery

The built-in site Nginx sends bounded access events to Web over a private
Unix datagram socket. Raw paths, queries, headers, client IPs, user agents,
request IDs and relationship IDs stay out of exports. Detailed local access
logs can include client IPs and user agents. Keep them private. The exporter
never reads Docker logs, CLI output, certificate or host monitor output,
or SQLite business audits. Generate pairing packages only on demand with
`storage-pair` in a private terminal. The running service does not print them.

Delivery is best effort. Web queues up to 256 events in memory and flushes
up to 64 per batch every two seconds or when full. One retry on a transport
failure or HTTP 429, 502, 503 or 504 can produce duplicates. Partial success
is never replayed. Overload, rejection or shutdown can lose events. There is
no disk backlog. Collector outages leave requests and local logging running.

Check private Web logs for `OTLP log export disabled`, `Nginx log export unavailable`
or `OTLP log records dropped`. Drop warnings are local and limited to one per
minute. `count` includes `queue_full`. `last_delivery_failure` describes
the most recent failed batch in that report and is empty for queue overflow
alone. For `http_401` or `http_403` verify the write credential. For `transport`
verify endpoint reachability and certificate trust. `http_429` indicates
receiver throttling. `partial_success` and `invalid_response` require checking
the collector's ingest diagnostics. Web never repeats its response text.

To rotate credentials, rerun the script and run `docker compose restart web`.
To disable export, remove the endpoint from `.env` and recreate the same
containers as above. Keep the project volumes intact.
The header file persists. Before switching collectors, replace it or remove
only `otlp_logs_headers` for an anonymous receiver.
