# Public identity and portal rollout

## Baseline and change plan

Start from Plain pre-release `3d483a7270564f594ba474aaf0f400430a8a7bcb`.
The only workflow runs source and Go checks on pushes, pull requests,
merge groups and manual dispatch. Development uses a review branch off this
commit. A separate preview uses an isolated database and an explicitly
selected build. The stable branch is unchanged.

The baseline exposes catalog and media reads anonymously. Karaoke registration
and login issue a single-factor session. Public ingress filters credentials
to karaoke routes. Resource tickets survive independently for up to five
minutes. SQLite generation 16 has no separate factor lifecycle.

| Surface | Caller and admission | Denial |
| --- | --- | --- |
| GET /, /api/v1/media with either slash form, refresh, brand, standards, essential static assets | Anonymous shell, no business preload | Missing assets 404 |
| GET /auth, /auth/register, /auth/2fa, /auth/recover | Anonymous shell, server challenge controls the step | Invalid flow returns to login |
| GET /account, music, video, category, lyrics and karaoke pages | Full public session before rendering | Safe same-origin login return |
| GET status and human challenge, POST registration, login, factor and recovery | Purpose-bound pre-session, write CSRF and origin, no media access | 400/401/403, 429 with retry delay |
| GET catalog, metadata, covers, lyrics, karaoke context and lists | Full public session and object visibility | 401/403 or private 404 |
| GET and HEAD streams, downloads and ranges | Full public session and owner policy. Browser redirects also require a holder | 401/403, no redirect to HTML |
| POST playback and active diagnostics, POST/PUT/DELETE recording actions and account changes | Full public session and write controls, owner or fresh proof as needed | 401/403, no replay |
| GET renderer status, GET enabled scene assets | Anonymous, no session refresh or personal data | Lightweight mode when uncertain |
| GET and POST admin site settings and users | Existing admin authentication, Master write authority and CSRF | Existing admin denials |
| Health, node, admin recovery and internal paths | Existing independent service and admin policies | No public credential elevation |

Refuse protected requests when verification is unavailable. Reject legacy
session, challenge and resource credentials. Do not expose raw media templates.

1. Preserve the baseline and test fixture data. Add independent factor state
   in the next canonical SQLite snapshot. Convert only a stopped generation
   16 Plain database into a separate offline copy. Compare IDs, password
   verifiers, lifecycle states, ownership, recordings and quota before use.
   Never upgrade a running volume or overwrite the original.
2. Update `internal/karaoke`, `internal/store`, `migrations`, `internal/httpapi`,
   `cmd/frontiercloud`, `internal/publicproxy`, node and media delivery,
   Nginx and the browser together. Keep the public and administrator
   credentials separate. Start with the lightweight portal and session gates.
3. Extend the existing admin account and site views. Keep renderer state
   independent of maintenance and public authorization. Build both optional
   Rust scenes as separate assets. Restrict their use to the new portal.
4. Check the resulting route contract, migration, authorization, cache
   retirement, proxy, browser, scene and build behavior in isolation.
   For rollback, close public business access before restoring the matching
   offline snapshot and binaries. Invalidate sessions and tickets, keep the
   old anonymous routes closed and reopen only behind enforced authentication.

## Implemented access policy

Use the [route inventory](../protocol/v2/http-routes.json) for the complete
method list, including health, internal controls and the existing AdminGUI.
The router tests compare declared and registered routes in both directions.
The following groups use `M` for `/api/v1/media` and `K` for `/api/v1/karaoke`.
See the [request and response contract](public-authentication.md) for every
flow step, write proof, rate limit, error and administrative operation.

| Method and path | Authority and effect |
| --- | --- |
| GET `/`, `M`, `M/`, `M/refresh`, `M/brand/logo/{kind}`, `/favicon.ico` | Public shell and artwork. The selected site still controls ingress. No directory or personalized bootstrap. |
| GET `/robots.txt`, `/sitemap.xml`, `/.well-known/security.txt` | Public standards, no private entries. |
| GET `/static/{asset}`, `/media-access.js` | Application assets only. The worker contains no session data. Raw HTML templates under `/static/media/` are unavailable. The separate festival prefix requires an enabled, versioned package. |
| GET `/auth`, `/auth/register`, `/auth/2fa`, `/auth/recover` | Public portal shells with no-store responses. The server chooses the permitted step. |
| GET `K/account/status`, `K/account/flow` and captcha endpoints | Public session check or flow-bound pre-session proof. No user directory. |
| POST `K/account/register`, `login`, `verify`, `cancel`, `recover`, `reset` under that account prefix | Flow proof and allowed transition. Only enrollment or login verification can issue business credentials. |
| GET `/account`, `M/music`, `M/video`, their `/category` pages, `M/lyrics`, `/karaoke` and `/karaoke/` | Full session, otherwise a 303 to login. Canonical karaoke navigation follows authorization. |
| GET `M/catalog/categories`, `M/catalog/media`, `M/catalog/artwork`, `M/cover`, `M/metadata`, `M/lyrics/content`, `K/context`, `K/lyrics` | Full session, object policy and applicable ingress lease. No anonymous ETag, title, path or redirect. |
| GET and HEAD `M/stream`, `K/stream`, recording streams and downloads | Authorize before conditional or Range handling. Keep Local, Direct, Relay and Master Direct routing. |
| POST `M/playback` and active continuity diagnostics | Full session and write proof. Retired diagnostics return 410 without reading a payload. Network observation keeps the separate site policy and gives no media grant. |
| `K/account/profile`, other account operations and recording controls | Full public session. Owner isolation and write proof apply. Sensitive changes require fresh evidence as specified in the account contract. |
| `M/admin`, `M/admin/*`, `M/admin-handoff/authorize` | Existing administrative authentication, handoff and recovery policy only. Public cookies cannot elevate. |
| `M/master-direct/{resource_id}` and `/internal/v1/` transfer routes | See [delivery admission](../protocol/v2/specification.md#8-capability-tokens). CORS OPTIONS can authorize a preflight only. |
| Health, metrics, pairing, service control, disabled API browsers | Independent operational restrictions remain in force. A public login confers no additional access. |

Navigation uses an allowlisted relative `return_to` rather than a database
of redirects. This can expose the business path to browser history. Keep
queries out of request logs and never place a credential in that parameter.
The server parses and rebuilds the URL. It permits `include_hidden` on
directory pages, plus `path`, `direct` and `track` on category pages,
`track` and `resource_id` on lyrics, and `media` on karaoke. Invalid targets
are rejected or dropped. No write is replayed. Protected API failures stay
API failures. Use a new login on a different origin. Never copy cookies
between entry points.

## Delivery and revocation

The public session stays on the business origin. The native browser service
worker at `/media-access.js` adds a random per-request header to media and
recording GET and HEAD requests. It never stores a response or copies cookies
to the owner. Recording PUT uses a separate holder from the authorized
upload ticket. A redirect, a Range request or an upload at the owner still
requires the correct signed capability. The owner calls the Master over the
existing authenticated channel for the live authorization decision. Reuse of
both a ticket and its matching header while still valid is possible. Treat
both as credentials. A URL by itself is insufficient.

A secure context with an active service worker and a browser supporting
cross-origin redirects with CORS is required for browser Direct reads.
Clients without this support cannot use those routes. Do not downgrade
transport. New Direct reads can require a preflight and a storage-to-Master
round trip. Loss of the authority denies new requests even on a reachable
owner. Local and Relay reads still pass through the public identity gate.
No application can recall bytes already sent. A previously admitted transfer
can complete until normal close, timeout or client cancellation. Revoking
access stops new authorizations. On notice the page aborts its own work,
releases object URLs, clears private data and rechecks before redisplay.
See [browser lifecycle and bounded read-ahead](portal-browser.md).

## Operating the festival switch

Use the Master AdminGUI site control. Read `GET M/admin/site/festival-renderer`
with the existing administrative session. Submit `POST` under the same
authority and CSRF with exactly `{"enabled":true,"revision":0}` for an
initial enable. Use the latest returned revision thereafter. Inspect
`enabled`, `effective`, `assets_ready`, `reason`, `updated_at` and `revision`.
A stale revision or missing package returns 409. Refresh before retrying.
A repeated value leaves the revision unchanged. Writes record pending and
completion audit events. After a timeout, persistence or audit error,
read back the authoritative state before retrying.

The Master atomically replaces `.festival-renderer.json` under its private
data root. Keep it with the site backup. Absence means disabled at revision
zero. An unreadable or invalid file suppresses rendering. Repair access or
restore a verified configuration with writes stopped. Never enable by
editing a follower or setting an environment flag. The selected ingress
forwards the public status and asset requests. The only public state at
`GET M/festival-renderer` is the effective `enabled` flag and `revision`.
It issues no cookies and extends no sessions.

The server omits scene references on a disabled page. Previously cached
assets do not authorize mounting. An enabled portal rechecks before
mounting, after foreground or history restoration and every 15 seconds
after the previous foreground request completes. Each check times out in
6.5 seconds. A different revision or a confirmed off state stops rendering.
An outage cannot extend the 55-second lifetime of the last confirmation.
Suspended browsers can delay timers. The scene stays hidden pending
confirmation after resume. For emergency shutdown save `enabled=false`,
verify the public value at both entrances and check a new page. This
requires no sign-out or restart. Existing lightweight pages adopt an enable
on the next natural navigation. The [renderer guide](festival-renderer.md)
describes construction, package verification, controls and device limits.

## Verification and release boundary

See the [isolated acceptance record](portal-acceptance.md) and the
[offline copy and rollback procedure](../migrations/README.md). No branch
name proves what is deployed. Check the running revision, schema, backup,
matching private volumes and peer capabilities separately before any
authorized rollout. Do not connect an old anonymous build to public traffic.
