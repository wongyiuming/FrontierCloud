# frontiercloud architecture

## Business data

The application data volume stores files and directories in plaintext under
their original names. Each Compose project mounts the working directory for
its Master or storage node at `/app/data`. The service resolves media paths
under the media root. Administrative operations check the path, ownership
and file type. Recordings keep their service-assigned object IDs. A file
name alone never grants access.

SQLite schema version 19 tracks directories, resource IDs, ownership,
capacity, users, registration policy, music progress and operation state. Initialization
requires a fresh data volume. Startup rejects incompatible layouts and
databases. Plain has no
media keys, encrypted business files, path alias translation or legacy
data import.

For an existing generation 16, 17 or 18 Plain installation, the only supported
transition is an [offline conversion of a separate copy](migrations/README.md).
Keep the original data volume closed and intact.

## Public identity

The Master owns the accounts and the [registration policy](docs/public-authentication.md#registration-policy).
By default, a new user must enroll an authenticator at first login.
The registration transaction records password-only eligibility for new
accounts created while enrollment is optional. Changing the policy has no
effect on existing accounts. Registration and recovery never issue a
business session.

SQLite holds salted password verifiers, sealed factor seeds and one-use
recovery verifiers. Redis holds expiring challenges, sessions and delivery
bindings. The identity authority checks the session's authentication method
and credential epoch against the account. Voluntary enrollment removes
password-only eligibility and revokes earlier sessions in the same
transaction. Keep the matching `auth.key` in the private runtime
secrets volume. Never serve it as an application asset. The administrator
and the public user have separate cookies, authorities and lifecycles.

The identity authority stores one music bookmark per immutable user ID.
Its writer generation changes on takeover. A higher sequence within the
same generation may move the position backward. Every accepted write
commits the track, content version, directory context, millisecond offset,
duration and playback state together. It does not change play counts or
invalidate the shared catalog. Logout keeps the bookmark. Staging either
form of account deletion removes it in the account transaction.

Apply the [route policy](docs/public-auth-portal.md) before serving data,
redirects or conditional results. A paired ingress attests the entry point.
The Master still verifies the user and object. A browser Direct request
uses a separate header bound to its ticket. Storage consults the Master on
each new operation. Access fails closed if the check is unavailable.

## Nodes and access

- The HTTPS Master hosts administration, the catalog, the player and local
  storage. The bundled Nginx forwards requests over a dedicated Unix socket.
  Web obtains the client address from this trusted proxy. Keep internal file
  locations, the Web socket, Redis and data directories off the public network.
- Storage nodes use Direct or Relay transport. The Master manages capacity
  and routing for paired members. Reads depend on the caller's identity,
  resource version and routing policy. With Direct, the browser presents
  a time-limited credential to storage. With Relay, the ingress proxies the
  request. A credential authorizes only the specified operation and cannot
  decrypt files. Keep the selected transport when a node goes offline.
  Reservations and credential issuance use the negotiated set of operations.
  A successful heartbeat alone does not establish support for every operation.
- The server handles administrator login, sessions, CSRF protection, user
  identity and access to private recordings. TLS, node identity and mutual
  node authentication remain in place. The node vault protects private keys
  and pairing credentials. Administrators download TLS private keys through
  a dedicated protected channel. Keep sessions, admin keys, storage signatures,
  pairing bundles and private keys out of logs and diagnostics.
- A single Web process owns all writes to a given data set. Never run multiple
  Web replicas against the same data directory. Each administrative upload
  binds the owning node, path, length and SHA-256 digest. Verify integrity
  before publishing and settling the reservation. Use the reservation record
  to recover from cancellation or interruption.
- Batch download plans live briefly in the serving process. Request a new
  plan after a restart. Full administrative downloads reuse the existing
  content digest during transfer. Partial downloads follow HTTP Range
  semantics. A successful download record means the server finished sending
  the response. HEAD requests do not count as downloads.
- The host firewall component uses host networking and `NET_ADMIN`. The
  certificate agent manages ACME, renewal and publication independently.
  Recovery requires the admin key, node identities, certificates, SQLite
  database and original files.

## Browser

All frontend work MUST use HTML, CSS and native JavaScript. Use the DOM, CSS, Canvas, SVG and browser Web APIs. No JSX, TSX, frontend frameworks, framework runtimes or third-party rendering engines are shipped. This applies to public pages, players and administration.

The sole exception is optional Rust compiled to WebAssembly for the three
festival scenes on the public authentication and account portal. Forms,
navigation and all other pages remain native. The default lightweight
portal loads no festival code. No third-party scene engine is allowed.

The browser receives standard media responses and uses native media elements
or Media Source Extensions according to the format. Audio read-ahead respects
authorization, server cache directives, a 32 MiB limit and a maximum lifetime
of five minutes. Beyond these limits, the player reads a rolling window.
It cannot guarantee retention of a full track, cache hits across pages or
offline playback.

When switching tracks, cancel obsolete requests, release stale object URLs
and prevent late results from overriding the current selection. Catalog
refreshes reuse valid read-ahead data by stable resource identity without
extending its lifetime. Titles and counters for appended segments follow
the track actually playing. Recordings and administrative content have
their own access and caching rules independent of public playback.

## Operational boundaries

[Deployment and backups](README.md) · [SQLite schema](migrations/README.md) · [Protocol](protocol/v2/specification.md) · [Certificates](docs/storage-certificate-control.md) · [Logging](docs/log-export.md)

Build containers from this repository. The source and Go jobs have read-only
repository access. Only a separate job can publish Web and Nginx images to
GitHub Container Registry. It runs after both checks pass on a push to
`pre-release` or `main` in the upstream repository. Deployments are separate
from CI. Pin each node to the same reviewed revision and its image digests.

Use isolated test data for acceptance.
Compare the original paths and bytes before and after upload. Verify resumed
reads, permission denials, invalid credentials, recovery after network loss
and node identity after restart. Simulated certificate and browser tests
cannot establish behavior on carrier networks, with public certificate
authorities or in a particular vehicle browser.

## Certificate lifecycle and local intervention

The Master controller waits for the lifetime of the edge watcher on the shared
published volume before attempting the public serving handshake. No address
is exempted by the certificate controller. A node operator may request renewal through the agent's
private local socket, using the configured identity and automatic issuance
path. Web and the shared status socket cannot request renewal. Success requires
a new managed fingerprint verified at the advertised HTTPS endpoint.

## Public HTTPS and IP policy

The business edge serves HTTPS on TCP 443. Web uses the configured transport
to decide whether route errors can count as strikes. Browser requests for
unknown routes or unsupported methods still return 404 or 405 and appear in
access logs. On HTTPS these errors alone never trigger an IP ban.

The host monitor ignores incoming TCP 443 connection attempts for strike
accounting, even when the listener is down. The Master applies the same rule
to reports from older peers. This changes neither listener discovery nor
enforcement of existing bans, login limits or node authentication.
