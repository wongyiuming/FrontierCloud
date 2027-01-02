# Public identity and portal rollout

## Historical baseline and change plan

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
| GET account status | Anonymous or full session. Read only | Anonymous state on expiry |
| POST account status | Full public session, matching origin and CSRF proof | 401/403, no renewal |
| GET human challenge, POST registration, login, factor and recovery | Purpose-bound pre-session, write CSRF and origin, no media access | 400/401/403, 429 with retry delay |
| GET catalog, metadata, covers, lyrics, karaoke context and lists | Full public session and object visibility | 401/403 or private 404 |
| GET and HEAD streams, downloads and ranges | Full public session and owner policy. Browser redirects also require a holder | 401/403, no redirect to HTML |
| POST playback and active diagnostics, POST/PUT/DELETE recording actions and account changes | Full public session and write controls, owner or fresh proof as needed | 401/403, no replay |
| GET renderer status, GET enabled scene assets | Anonymous, no session refresh or personal data | Themed recovery page on uncertainty. Optional assets require a trusted current enable and intact package. |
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
   independent of maintenance and public authorization. Build all three optional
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
| POST `K/account/status` | Full public session and write proof. Resets the [90-day idle timeout](public-authentication.md#public-session-lifetime) and renews both cookies. |
| POST `K/account/register`, `login`, `verify`, `cancel`, `recover`, `reset` under that account prefix | Flow proof and allowed transition. Registration never signs in. Only a completed password login for an eligible account or successful required factor verification issues business credentials. |
| GET `/account`, `M/music`, `M/video`, their `/category` pages, `M/lyrics`, `/karaoke` and `/karaoke/` | Full session, otherwise a 303 to login. Canonical karaoke navigation follows authorization. |
| GET `M/catalog/categories`, `M/catalog/media`, `M/catalog/artwork`, `M/cover`, `M/metadata`, `M/lyrics/content`, `K/context`, `K/lyrics` | Full session, object policy and applicable ingress lease. No anonymous ETag, title, path or redirect. |
| GET and HEAD `M/stream`, `K/stream`, recording streams and downloads | Authorize before conditional or Range handling. Keep Local, Direct, Relay and Master Direct routing. |
| POST `M/playback` and active continuity diagnostics | Full session and write proof. Retired diagnostics return 410 without reading a payload. Network observation keeps the separate site policy and gives no media grant. |
| `K/account/profile`, other account operations and recording controls | Full public session. Owner isolation and write proof apply. Sensitive changes require fresh evidence as specified in the account contract. |
| GET and POST `M/admin/site/registration-policy` | Master administrator only. Reads or saves the enrollment requirement for new public accounts. Writes require administrator CSRF proof and the current revision. |
| `M/admin`, `M/admin/*`, `M/admin-handoff/authorize` | Existing administrative authentication, handoff and recovery policy only. Public cookies cannot elevate. |
| `M/master-direct/{resource_id}` and `/internal/v1/` transfer routes | See [delivery admission](../protocol/v2/specification.md#8-capability-tokens). CORS OPTIONS can authorize a preflight only. |
| Health, metrics, pairing, service control, disabled API browsers | Independent operational restrictions remain in force. A public login confers no additional access. |

The [registration policy](public-authentication.md#registration-policy)
is independent of the renderer and maintenance settings. After sign-in,
both authentication methods return to the approved destination and use
the same media authorization, music resume and logout paths.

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
to the owner. For native audio and video elements, the worker streams a
redirected response with its status and visible headers and leaves the
response URL unset. This keeps the element's next range on the entry URL
so it can obtain a fresh holder and ticket. Scripted reads keep their
normal final URL. Recording PUT uses a separate holder from the authorized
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
with the current administrative session. Submit `POST` with the paired
CSRF proof and exactly `{"enabled":true,"revision":0}` for the initial
enable. Use the latest acknowledged revision thereafter. The Master checks
authority, audits the proposed change and verifies the complete package
before enabling. During the 3.5 second preparation interval it still reports
the previous disabled revision with `preparing=true`. Active portals can
therefore switch to the protected layout before publication. The Master
rechecks its identity, administrator session, revision and package before
committing. A competing change, stale revision or missing package returns
409. A repeated choice leaves the revision unchanged. After a timeout,
persistence or audit error read back the authoritative state before retrying.
For emergency shutdown submit `enabled=false` with the current revision.
This works even with a damaged package. Verify the public response and
the screen separately at the Master and each selected public entrance.

The anonymous no-store endpoint `GET M/festival-renderer` issues no cookies
and never extends a login. The [wire contract](../protocol/v2/openapi.json)
distinguishes the following cases.

| Public response | Portal behavior |
| --- | --- |
| `trusted=false`, `enabled=null`, `revision=null` | New visits show an anonymous themed recovery view. A previously confirmed festival view keeps its safe artwork. Retry without starting an unconfirmed engine. |
| Trusted `enabled=false`, `preparing=false` | Light mode is permitted for a short lease. No optional package request or graphics context. |
| Trusted `preparing=true` | Switch to the themed layout and wait for the next authoritative revision before mounting. |
| Trusted `enabled=true`, `assets_ready=false` | Keep the full themed form and core still. Recheck for repairs. |
| Trusted `enabled=true`, `assets_ready=true` | Verify the manifest using the full SHA-256 in `version` and then verify the versioned optional files. |

`version` is empty outside the last row. Public reads skip package inspection
while disabled. The admin view always inspects the package when trusted,
reports `reason`, `updated_at` and `effective` instead of `version`, and can
only describe server eligibility. Real animation and frame exposure require
device measurements. The earlier effective-only public flag and the policy
of reverting to light mode on failures are superseded.

Only the Master initializes the private `.festival-renderer.json` and
`.festival-renderer.sha256` files in the data root. An untouched installation
starts explicitly disabled at revision zero. The previous canonical JSON
is adopted without modifying it. The latest acknowledged administrative
change guards against loss or rollback during adoption. Each file is
replaced atomically. A missing setting, wrong checksum, partial publication,
invalid revision or unavailable identity produces an unknown state. Preserve
both files, matching SQLite audit history and node identity together. Stop
writes and restore a verified pair to recover a broken publication. A
legacy backup containing only the original JSON requires its matching
database. Never edit follower data or discard a damaged file to reset the
choice.

The core template, nonce-protected layout and three verified stills are
independent of the optional animation package. All three stills travel inline
so an existing local theme preference works before first paint, including
on an offline switch. The response stays within the 8 MiB public page cap.
Use matched Web and Nginx builds at every entrance. During a staged
replacement, a new selected entry rejects a Master missing the
`X-Fc-Portal: 2` page or status protocol. It can return its own anonymous
503 recovery page if that upstream is incompatible or unreachable. A
storage node without a selected entry cannot provide account services.
Keep old Web instances outside public traffic until replaced. Previously
delivered documents, browser snapshots and unreachable devices require
independent observation.

Visible disabled pages recheck about once a second and cover light content
before hiding or on expiry of the 2.5 second lease. Enabled, healthy pages
recheck on restore and after 15 seconds with a 6.5 second deadline and a
maximum permit of 55 seconds from request start. An outage pauses drawing
while retaining the themed view and recovery listeners. See the
[renderer guide](festival-renderer.md) for controls and automatic recovery.

## Verification and release boundary

See the [isolated acceptance record](portal-acceptance.md) and the
[offline copy and rollback procedure](../migrations/README.md). No branch
name proves what is deployed. Check the running revision, schema, backup,
matching private volumes and peer capabilities separately before any
authorized rollout. Do not connect an old anonymous build to public traffic.
