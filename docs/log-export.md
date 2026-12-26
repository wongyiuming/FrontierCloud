# Optional OTLP log export

Export is off by default. Each site or storage project can send selected
events to its own collector. Web sends OTLP/HTTP binary protobuf over HTTPS
with `Content-Type: application/x-protobuf`. It opens no inbound port and
provides no log search API. Docker still collects and rotates local logs.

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
quiet. Web honors `LOG_LEVEL` and emits request completions at `INFO`.

## Scope and delivery

Web exports selected Go runtime messages and safe error categories. Other
messages use a fixed label. The built-in site Nginx sends access events to
Web over a private Unix datagram socket. Request fields include a bounded
method, route template or category, HTTP status and duration in milliseconds.
Raw paths, queries, headers, client IPs and request IDs stay out of exports.
The exporter never reads Docker logs, CLI output, storage pairing packages,
certificate or host monitor output, or SQLite business audits.

Delivery is best effort. Web queues up to 256 events in memory and flushes
up to 64 per batch every two seconds or when full. One retry on a transport
failure or HTTP 429, 502, 503 or 504 can produce duplicates. Partial success
is never replayed. Overload, rejection or shutdown can lose events. There is
no disk backlog. Collector outages leave requests and local logging running.

Check private Web logs for `OTLP log export disabled`, `Nginx log export unavailable`
or `OTLP log records dropped`. Verify the URL, receiver trust chain and header
source. Generate pairing packages only on demand with `storage-pair` in a private terminal. The running service does not print them.

To rotate credentials, rerun the script and run `docker compose restart web`.
To disable export, remove the endpoint from `.env` and recreate the same
containers as above. Keep the project volumes intact.
The header file persists. Before switching collectors, replace it or remove
only `otlp_logs_headers` for an anonymous receiver.
