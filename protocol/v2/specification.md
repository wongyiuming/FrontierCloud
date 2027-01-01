# frontiercloud protocol v2

## 1. Scope and compatibility

Plain uses Gin, SQLite and an independent set of node identities and data
volumes. See [deployment](native-deployment.md) for first startup. Business
files and directory names remain readable on their owning node. HTTPS,
account and Admin sessions, node authentication and file integrity checks
remain mandatory at their respective boundaries.

The node contract covers identity, pairing, confirmation, relationship
authentication, heartbeat, revocation, media transfers and storage and
recording control under `/internal/v1/`. The signed messages described here
carry `protocol: 2` or `v: 2`. Never send SQLite paths, database credentials or
transaction details to another node. Pair only nodes installed for this Plain
deployment. Shared wire fixtures confer no authority over another installation.

### Capability negotiation

Signed identities and authenticated heartbeats may include `capabilities`,
a list of at most 64 unique ASCII identifiers matching
`[a-z0-9][a-z0-9._-]{0,63}`. Authenticate the peer before negotiation. Reject
malformed lists before applying configuration or marking the peer reachable.
Select only capabilities implemented by both peers. A feature name by itself
grants no role, relationship or resource permission.

An absent field gives the v2 baseline of `media-v2`, `node-auth-v2`,
`recordings-v2` and `storage-v2`. An explicit empty list offers no operations.
The Plain runtime also advertises `native-transport-apply-v1` and
`session-delivery-v1`. Browser Direct media and recording grants require
explicit support for session delivery. A legacy heartbeat cannot enable
these grants. Upgrade every owner and ingress with its Master before
opening access. Never redirect an old public ticket to a new owner or
change transport to compensate for a missing capability. See
[negotiation vectors](vectors/capabilities.json).

## 2. Transport

- Node control traffic MUST use HTTPS with normal certificate verification.
- Node origins are HTTPS roots without user info, query, or fragment. The
  canonical origin omits port 443 and a trailing slash.
- Clients MUST NOT follow redirects for control requests.
- Control requests and responses are JSON objects. An empty authenticated GET
  has an empty body. A JSON request body uses canonical JSON.
- Ordinary control bodies and responses are limited to 512 KiB. The existing
  recording-stat response exception is limited to 5 MiB.
- The path used by authentication is the exact path plus the exact query string,
  for example `/internal/v1/heartbeat?probe=2`.
- The current success contract is HTTP 200 with a JSON object. Non-200 responses
  are failures. Callers MUST NOT depend on localized error text.

## 3. Primitive encodings

### 3.1 Identifiers

- A node, relationship, nonce, request, trace, or recording identifier is 32
  lowercase hexadecimal characters unless an endpoint says otherwise.
- A media or object identifier is 64 lowercase hexadecimal characters.
- Node relationship credentials decode to exactly 48 bytes.

### 3.2 Base64URL

Binary protocol values use RFC 4648 Base64URL without `=` padding. Decoders add
padding only for decoding and reject characters outside `A-Z`, `a-z`, `0-9`,
`_`, and `-`.

### 3.3 Canonical JSON

Produce canonical JSON bytes with these rules.

1. Encode as UTF-8.
2. Sort every object by key in ascending Unicode order.
3. Emit no insignificant whitespace.
4. Emit Unicode characters directly rather than ASCII or HTML escaping them,
   except for escaping required by JSON itself.
5. Reject NaN and positive or negative infinity.
6. Preserve the distinction between JSON integers and binary64 floating-point
   values. `1` encodes as `1`, while `1.0` encodes as `1.0`. Finite floats use
   their shortest round-trippable decimal representation, fixed notation for
   decimal exponents -4 through 15, otherwise scientific notation with a sign
   and at least two exponent digits. Negative floating-point zero is `-0.0`.
   Wire decoders must preserve integer precision and numeric type.

Signatures and token MACs operate on these exact bytes. See `vectors/canonical-json.json`.

## 4. Ed25519 identity envelopes

A node private key is 32 raw Ed25519 bytes encoded with unpadded Base64URL. Its
public key uses the same representation. A signed envelope has the following shape.

```json
{"payload": {"...": "..."}, "signature": "base64url-ed25519-signature"}
```

The signature input is `canonical_json(payload)`. Verifiers MUST validate the
signature before trusting or interpreting the payload.

`GET /internal/v1/identity?challenge=<32-lower-hex>` returns a signed identity
payload with the following fields.

- `node_id`, `role`, `endpoint`, and `public_key`
- the exact caller-provided `challenge`
- `protocol` equal to 2
- `app_version`

Responses use `Cache-Control: no-store`. Roles are `Standalone`, `Master`, and
`Follower`. A non-Standalone identity endpoint must match the HTTPS origin used
to reach it.

## 5. Pairing lifecycle

Only a Follower issues a one-time pairing package. The package is an Ed25519
envelope whose payload contains `node_id`, `endpoint`, `public_key`, `token`,
`nonce`, `expires_at`, and `protocol`. It expires after 300 seconds.

The Master imports that package, verifies the Follower identity over HTTPS,
creates a 32-hex relationship id and a 48-byte credential, then sends the pairing request.

`POST /internal/v1/pair`

```json
{
  "package": {"payload": {}, "signature": "..."},
  "relationship_id": "...",
  "credential": "...",
  "master": {"payload": {}, "signature": "..."}
}
```

The Follower verifies the package, its one-time state, and the Master's signed
identity before creating a pending upstream relationship. A successful response
is `{"state":"pending","protocol":2}`.

The Master authenticates `POST /internal/v1/confirm` using the pending
relationship. The Follower activates it and returns
`{"state":"active","protocol":2}`. Pairing packages cannot be reused, and a
Follower has at most one non-revoked upstream Master.

`POST /internal/v1/revoke` is authenticated and idempotently records peer
acknowledgement for an already-revoked relationship. It returns
`{"state":"revoked","protocol":2}`. A revoked credential cannot authenticate
ordinary control calls.

## 6. Relationship authentication

Every protected control request carries these headers.

- `X-Node-Relationship`: 32-lower-hex relationship id
- `X-Node-Time`: Unix time in decimal seconds
- `X-Node-Nonce`: 32-lower-hex fresh nonce
- `X-Node-Signature`: lowercase hexadecimal HMAC-SHA256

The MAC key is the decoded 48-byte relationship credential. The signing input
is UTF-8 bytes of six lines with no trailing newline.

```text
relationship_id
timestamp
nonce
UPPERCASE_HTTP_METHOD
exact_path_and_query
lowercase_hex_sha256_of_body
```

Receivers accept timestamps at most 60 seconds from their current time and MUST
atomically reject a nonce previously accepted for that relationship. Method,
query, and body bytes are therefore authenticated. See `vectors/node-auth.json`.

## 7. Heartbeat

`POST /internal/v1/heartbeat` is relationship-authenticated. A Master may send
the Follower its selected transfer `mode` (`Relay` or `Direct`) and resource
configuration. A Follower rejects configuration arriving in the wrong
relationship direction. Every response contains `app_version` and `protocol`.
A Follower also returns its resource and storage-capacity summary.

An incoming heartbeat does not by itself mark a peer reachable. Reachability is
established by that node's own successful outbound probe. The nominal interval
is 30 seconds and the offline threshold is 120 seconds.

## 8. Capability tokens

Media, storage and recording capabilities use the following format.

```text
base64url(canonical_json(payload)) + "." +
base64url(HMAC-SHA256(credential, encoded_payload_ascii))
```

They expire 300 seconds after issue. Verifiers require `v == 2`, `e > now`, and
reject expiries more than 60 seconds beyond the normal lifetime. They also bind
the relationship, Master, owning node/user, object, and operation as shown by
the following fixtures.

- `vectors/media-token.json`
- `vectors/storage-token.json`
- `vectors/recording-token.json`

The vectors above document the base encodings. A valid signature alone
no longer authorizes a media or recording transfer. The signed payload
must also carry `kind`. Reject a missing or unknown kind on these routes.
Keep tokens, holder values and redirected URLs out of logs.

- `service-v3` identifies a server transfer, including a Relay read. Use
  the service authorization header on a URL with no query. Never expose
  this credential to the browser.
- `browser-v3` requires a second value in exactly one `X-Media-Holder`
  header. Encode 32 random bytes as unpadded base64url. For GET and HEAD
  the browser generates the holder **before** requesting a redirect. For
  recording PUT the Master supplies a separate holder with the upload
  ticket. A copied URL alone cannot authorize a transfer.
- The Master binds the lowercase hex SHA-256 of ASCII
  `METHOD || 0x00 || token || 0x00 || holder` to the authenticated session
  digest, ingress ID and generation in Redis for at most five minutes.
  Here `||` denotes concatenation, the method is uppercase and the token is
  the complete encoded capability. A storage owner authenticates its
  relationship and posts `{"proof":"<digest>"}` to the Master before each
  browser transfer. Require `{"allowed":true}` as well as the local
  signature, object, operation, owner and lifetime checks. Missing proof
  or revoked access returns 401 to the browser. The authenticated control
  endpoint returns HTTP 200 with `{"allowed":false}` for an absent or
  revoked binding. An unavailable verifier returns 503. Master Direct uses
  its own signed ingress descriptor and checks the binding locally. Omit
  cookies on cross-origin Direct transfers.

Media tokens may include signed `request_id` and `trace_id` values.
HTTP responses containing protected bytes use `Cache-Control: no-store`.
Only eligible public playback GETs may supply `X-Media-Read-Ahead` with
a positive number of seconds capped by 300 and the remaining grant life.
The player can reuse already delivered bytes in the same authorized page.
Absence of the header disallows this optimization. The hint does not grant
another request. See [browser policy](../../docs/portal-browser.md).

Storage tokens bind an
`upload` or `delete` operation, object, path and size. Checked upload tokens
also bind `upload_id` and the original file's lowercase hexadecimal `sha256`.
Recording tokens bind an owner and recording to `upload`, `stream` or
`download`, with the size, content type and filename.

### MP3 seek anchors

An authorized public playback client can request a point in an MP3 with
`GET /api/v1/media/stream` using the same media URL and
`Accept: application/vnd.frontiercloud.mp3-seek+json;ms=900000`.
The parameter is a nonnegative integer offset in milliseconds. Do not
send a Range on this request. The public ingress signs and forwards
Accept. Direct and Relay keep their usual admission and owner selection.

The owner returns `200 application/vnd.frontiercloud.mp3-seek+json` with
integer fields `offset` (byte position), `samples` (audio samples preceding
this frame, excluding a leading Xing or Info packet), `rate` (Hz), `delay`
(encoder delay in samples, zero if unknown), `bytes` (whole file size) and
`duration_ms` (declared duration, zero if unknown). The frame's origin in
seconds is `(samples - delay) / rate`. Request the actual audio separately
with `Range: bytes=<offset>-`. The response grants no access to that read.
Both requests must satisfy the normal playback policy.

A `204` indicates no usable point. Read from the beginning in that case.
If the owner returns ordinary audio instead, use that body directly.
Authorization failures remain failures. HEAD and ordinary byte ranges
retain their standard semantics.

## 9. Node routes

Each handler verifies the role, relationship direction and resource ownership
required for the operation. Control requests use relationship authentication.
An authorized transfer can instead present its operation-specific capability.
Braces below denote path parameters.

| Route under `/internal/v1` | Purpose |
| --- | --- |
| `POST /delivery-admission` | Check a holder proof from an authenticated downstream owner. |
| `GET` and `HEAD /media/{object}` | Read an authorized media object by Direct or Relay transport. |
| `PUT /storage/{object}` | Send the original file to its selected owner. |
| `POST /storage/{object}/stat` and `POST /storage/{object}/delete` | Inspect or remove an owned file. |
| `POST /storage-control/directory-rename` | Coordinate a directory rename with the owner. |
| `POST /storage-control/upload-absence` | Check for an absent upload during recovery. |
| `PUT`, `GET` and `HEAD /recordings/{recording}` | Transfer an authorized user's recording. |
| `POST /recordings/{recording}/stat` and `POST /recordings/{recording}/delete` | Inspect or remove a recording. |
| `POST /recordings/users/{user}/delete` | Coordinate removal of a user's recordings. |

## 10. Browser access

Sign in through the [public account flow](../../docs/public-authentication.md)
before accessing business pages, listings or objects. The administrator
session is independent. A storage node selected as the public entry receives
the host-only cookies for its own origin. It forwards only the flow, session
and CSRF values permitted for the route to the authenticated Master. It
does not forward the entire Cookie header or any administrator credentials
on public routes. A change of origin requires a separate sign-in. See the
[access matrix](../../docs/public-auth-portal.md) and the
[method and path inventory](http-routes.json).

Start with `GET /api/v1/karaoke/account/flow`. Pre-session writes use
the returned `csrf` in `X-Karaoke-CSRF`. If `X-Public-Flow-Expired: 1`
is returned, fetch a fresh form and discard the old submission.
Registration never issues a business session. For an account eligible
under the [registration policy](../../docs/public-authentication.md#registration-policy),
a successful password login returns HTTP 200 with `step` equal to
`complete` and an opaque `scope`. Only this completed login response may
forward business session and CSRF cookies from `/api/v1/karaoke/account/login`.
For `bind` and `verify` steps, complete the challenge at
`/api/v1/karaoke/account/verify` first.

For same-origin session writes, including `POST /api/v1/media/playback`,
active playback diagnostics and recording changes, send the matching
Origin and the `__Host-karaoke_csrf` cookie value in `X-Karaoke-CSRF`.
A retired diagnostics endpoint returns 410 before processing the body.

Use `GET /api/v1/karaoke/account/status` for read-only checks. To renew
an active public session, send an empty `POST` to the same path with the
session write proof. The Master resets the [90-day idle timeout](../../docs/public-authentication.md#public-session-lifetime).
The selected ingress forwards the renewed session and CSRF cookies for
its own host. The opaque scope stays unchanged.

Catalog requests use `GET /api/v1/media/catalog/categories?media_type=music`
or `media_type=video`. For `GET /api/v1/media/catalog/media` include the media
type, a returned directory `path` and a `playback_session_id`. Respect returned
resource identities, transport and media URLs. For a public track, `transport`
describes the read route at catalog time. The selected ingress reads its own
media as `Local`. Other owners use their effective `Direct` or `Relay` policy.
An absent transport does not authorize a fallback. Use the supplied URL for
each new read. The server resolves the current route again when serving it.
`GET` and `HEAD` on
`/api/v1/media/stream` accept `file_path` or `resource_id`. The browser can
request byte ranges for playback. With an explicit Master resource origin,
a signed redirect may target `/api/v1/media/master-direct/{resource}`. This
optional route validates the grant, origin, active ingress, applied transport
and object revision. It accepts GET, HEAD and an authorized OPTIONS preflight.
Do not log the redirect query or forward administrative credentials.

Personal recordings require the signed-in user's session under
`/api/v1/karaoke/account/recordings`. Request an upload ticket with
`POST /ticket`, send the original recording to the specified destination
and confirm with `POST /{recording}/finalize`. For a Direct upload, send
`capability` as `X-Recording-Capability` and `holder` as `X-Media-Holder`
on the designated PUT only. Omit cookies and the CSRF header on that PUT.
The owner's recording list, playback, downloads and deletion remain subject
to account checks.

### Portal rendering

`GET /api/v1/media/festival-renderer` returns the Master's public status
without a session or a cookie update. The selected ingress forwards this
read to the Master. Do not cache the response. The [OpenAPI schemas](openapi.json)
define separate public, administrative and write payloads.

| Public status | Portal behavior |
| --- | --- |
| `trusted=false` with null `enabled` and `revision` | Show a non-personal themed status view. Retry verification without starting an engine. |
| `trusted=true`, `enabled=false`, `preparing=false` | A current revision permits the lightweight portal. Keep checking without fetching the optional package. |
| `preparing=true` | Protect open pages with the themed view before enable commits. The previous disabled choice and revision remain visible to readers. |
| `enabled=true`, `assets_ready=false` | Keep the themed controls and pre-rendered scene. Retry while preserving the saved choice. |
| `enabled=true`, `assets_ready=true` | Verify the manifest against `version` and each asset against the manifest before using the animation package. |

Reject stale revisions and responses from earlier requests after a newer
confirmation. A failed or invalid read cannot authorize lightweight mode.
The public `version` is the full lowercase SHA-256 digest of the manifest
bytes only when animation is authorized and available. Otherwise it is
empty. Use the first 16 hex digits of each digest in that file's `v` query.
The portal shell accepts only a version 2 manifest. The earlier version
contained a self-starting script with different lifecycle behavior.
The Master sends `X-Fc-Portal: 2` on portal documents and public status.
A selected ingress checks that header before forwarding success and
keeps the original document CSP. An incompatible upstream cannot supply
an authoritative disabled indication.

### Admin authorization

The following routes are relative to `/api/v1/media/admin`. Use the configured
HTTPS management origin. Authenticate at `POST /elevate` with the form field
`token`. Keep the issued session and CSRF cookies. `GET /status` returns
`csrf_cookie_name` and current limits. For authenticated writes provide the
matching cookie value in `X-CSRF-Token` and send the management `Origin`.
Use same-origin requests. A public ingress cannot perform Admin media transfers.
The business node must be Master or Standalone.

Only the Master can configure enrollment at registration. Read
`GET /site/registration-policy` and send an explicit `require_2fa` Boolean
and the returned integer `revision` to `POST /site/registration-policy`.
The default is `true` at revision zero. Saving returns the updated policy
with the next revision. A stale revision returns 409. Read back after any
conflict or uncertain result. Only subsequent registrations use the change.

Only the Master may change the portal setting. Read `GET /site/festival-renderer`
and submit `enabled` with the current `revision` to `POST /site/festival-renderer`.
Enabling verifies the package and announces preparation for 3.5 seconds
before committing. A stale revision or competing change returns 409.
Read back the setting after a conflict, timeout or uncertain write.
The administrative `assets_ready` reports package health even when off.
`effective` describes whether the Master can serve animation assets.
Neither field establishes that a browser has displayed a frame.

### Uploading files and lyrics

1. Read `GET /storage-pool`. Choose the exact `member_id` from
   `upload_destinations`. Compute SHA-256 over the original file. Represent
   the result as 64 lowercase hexadecimal digits. Use the full relative
   filename under `music/`, `vido/` or `lyrics/`.
2. For a Standalone upload or local lyrics on the Master, use
   `PUT /upload/item` with the URL-encoded query fields `path`,
   `storage_member_id` and `sha256`. Send the original bytes with
   `Content-Type: application/octet-stream`. Verify the returned path, size
   and checksum. Lyrics remain on the business node.
3. For Master media, reserve space with `POST /upload/session`. The JSON
   fields are `path`, `storage_member_id`, `size_bytes` and `sha256`.
   Check that the ticket matches the chosen member and transport. Reject
   unexpected origins, paths and redirects. Send the original bytes with the
   declared length.
4. For **Local** and **Relay**, use `PUT /upload/session/{upload_id}/bytes`
   on the management origin. The Master confirms the upload in that request.
   For **Direct**, use the selected owner's HTTPS
   `PUT /internal/v1/storage/{media_id}` and send `X-Storage-Capability`.
   Omit Admin cookies and CSRF headers on the storage request. Verify the
   receipt's `object_id`, `size_bytes` and `sha256` before calling
   `POST /upload/session/{upload_id}/finalize` on the Master.
5. Verify the returned `media_id` and `path` against the reservation. A lost
   response can follow a successful write. Confirm using the original upload
   ID before cancelling an incomplete reservation with
   `POST /upload/session/{upload_id}/cancel`. A released or absent reservation
   returns `status=ok`, including on retry. If publication already succeeded,
   cancellation preserves the file and returns `status=complete` with the
   committed `media_id` and `path`. Compare both with the original ticket
   before reporting a successful upload.

### Managing paths and downloading

Use `GET /tree?path=music` or the applicable directory to discover current paths.
Use `GET /lyrics/catalog` for the available tracks and lyrics. Mutation bodies
use JSON.

| Admin POST route | Body fields |
| --- | --- |
| `/directory/rename` | `path`, `new_name` |
| `/directory-priority` | `path`, `value` |
| `/media-priority` | `media_path`, `resource_id` when available, `value` |
| `/hide` | `paths`, `hidden` |
| `/delete` | `paths`. On the Master submit lyrics and media in separate batches. |
| `/lyrics/relations` | `origin_kind`, `origin_path`, `linked_paths`, `unlinked_paths` |
| `/lyrics/auto-relate` | `manual` set to true, `track_path`, `lyric_path` |

Submit `POST /download/plan` with a nonempty `paths` array of files or
subdirectories within the batch limit. The returned `plan` is valid for two
minutes on the same web process and Admin session. `HEAD /download/bytes?plan=…`
checks the selection without consuming it. `GET /download/bytes?plan=…` consumes
the plan once and rechecks the selection revision before serving a single
file or a ZIP archive. If the selection changed, retrieve the current tree
and request a new plan.

## 11. Conformance

Keep the shared JSON schemas and vectors with the
[protocol implementation](../../internal/protocol). Test canonical bytes,
signatures, token limits and capability negotiation when changing a wire field.
Verify routing and authorization against the [HTTP handlers](../../internal/httpapi).
The [HTTP examples](../../test_main.http) use a placeholder HTTPS host and
require credentials supplied privately by the operator.
