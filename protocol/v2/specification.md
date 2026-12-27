# FrontierCloud-Gin-Plain protocol v2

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
The Plain runtime also advertises `native-transport-apply-v1`. See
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

Tokens are bearer credentials. Keep them out of logs. A media token can
include signed `request_id` and `trace_id` values. Only a signed
`public_playback: true` permits bounded private reuse of a media response.
Lifetime is capped by both 300 seconds and the remaining grant lifetime.
Missing or false keeps the response non-cacheable, including archive downloads
and karaoke. Storage tokens bind an
`upload` or `delete` operation, object, path and size. Checked upload tokens
also bind `upload_id` and the original file's lowercase hexadecimal `sha256`.
Recording tokens bind an owner and recording to `upload`, `stream` or
`download`, with the size, content type and filename.

## 9. Node routes

Each handler verifies the role, relationship direction and resource ownership
required for the operation. Control requests use relationship authentication.
An authorized transfer can instead present its operation-specific capability.
Braces below denote path parameters.

| Route under `/internal/v1` | Purpose |
| --- | --- |
| `GET` and `HEAD /media/{object}` | Read an authorized media object by Direct or Relay transport. |
| `PUT /storage/{object}` | Send the original file to its selected owner. |
| `POST /storage/{object}/stat` and `POST /storage/{object}/delete` | Inspect or remove an owned file. |
| `POST /storage-control/directory-rename` | Coordinate a directory rename with the owner. |
| `POST /storage-control/upload-absence` | Check for an absent upload during recovery. |
| `PUT`, `GET` and `HEAD /recordings/{recording}` | Transfer an authorized user's recording. |
| `POST /recordings/{recording}/stat` and `POST /recordings/{recording}/delete` | Inspect or remove a recording. |
| `POST /recordings/users/{user}/delete` | Coordinate removal of a user's recordings. |

## 10. Browser access

Catalog requests use `GET /api/v1/media/catalog/categories?media_type=music`
or `media_type=video`. For `GET /api/v1/media/catalog/media` include the media
type, a returned directory `path` and a `playback_session_id`. Respect returned
resource identities, transport and media URLs. `GET` and `HEAD` on
`/api/v1/media/stream` accept `file_path` or `resource_id`. The browser can
request byte ranges for playback. With an explicit Master resource origin,
a signed redirect may target `/api/v1/media/master-direct/{resource}`. This
optional route validates the grant, origin, active ingress, applied transport
and object revision. It accepts GET, HEAD and an authorized OPTIONS preflight.
Do not log the redirect query or forward administrative credentials.

Personal recordings require the signed-in user's session under
`/api/v1/karaoke/account/recordings`. Request an upload ticket with
`POST /ticket`, send the original recording to the specified destination
and confirm with `POST /{recording}/finalize`. The owner's recording list,
playback, downloads and deletion remain subject to account checks.

### Admin authorization

The following routes are relative to `/api/v1/media/admin`. Use the configured
HTTPS management origin. Authenticate at `POST /elevate` with the form field
`token`. Keep the issued session and CSRF cookies. `GET /status` returns
`csrf_cookie_name` and current limits. For authenticated writes provide the
matching cookie value in `X-CSRF-Token` and send the management `Origin`.
Use same-origin requests. A public ingress cannot perform Admin media transfers.
The business node must be Master or Standalone.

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
