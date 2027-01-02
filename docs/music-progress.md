# Account music positions

The [account API](public-authentication.md) uses
`/api/v1/karaoke/account/listening-position` for both GET and POST.
Use a full public session on the selected HTTPS origin. Nginx passes the
account subpath unchanged and disables caching. The signed public proxy
allows exactly these methods and forwards the session. A POST also needs
the matching Origin, CSRF cookie and `X-Karaoke-CSRF` header. Neither
operation issues cookies or resets the public session's idle timeout.

Both enrolled and eligible password-only users can resume playback.
Voluntary enrollment revokes the earlier password sessions and their
write authority. The bookmark stays with the same user ID and is
available after the next two-factor login.

## Reading and resuming

GET takes no query. Its `scope` must match the requesting login's status
scope. The separate `prompt_scope` is an opaque, account-specific key for
local prompt timing across logins. It grants no access and cannot replace
`scope` in writes. The response includes the current writer `generation`, the durable
`revision`, and one `position` or null. An absent or completed position
has `unavailable: false`. If a prior position can no longer be resolved,
`unavailable: true` withholds its title, path, identity and timing.
Verification outages can also return an error. Keep the last committed
position until a valid new playback replaces it.

The position describes a visible music category in `path`. Display
`title`, one-based `track_number`, `position_ms` and `duration_ms`.
The authority calculates the current ordinal from catalog preferences
and path order in the same SQLite snapshot. It never materializes the
playlist or issues a transfer grant for this request. Display time is
truncated to seconds. Keep integer milliseconds for the actual seek.

Read again on the resume action. A changed track requires a new choice.
For the same track use the latest position. Fetch the visible category
only after that choice. Require an exact match on `resource_id`
(`media_id` on Standalone) and `content_version`. Never fall back to a
title, ordinal or first item. Normal media requests independently check
account access, placement and Local, Direct or Relay delivery. A node
outage can prevent playback without destroying the position.

## Writing

Send the fields in [ListeningPositionUpdate](../protocol/v2/openapi.json)
as JSON. A writer is a fresh random UUID v4 for an explicit playback
intent. The server binds it to the individual session. The body includes
the observed scope, writer, generation, sequence, resource ID, content
version, position, duration and state. No client-supplied owner, URL,
file path or device clock participates in a write.

1. Read the generation at user intent. Begin with sequence 1 only once
   the target audio advances. An unchanged generation permits takeover
   even if the prior device has posted intervening heartbeats. Successful
   takeover increments the generation. An open dialog or a failed start
   has no effect.
2. Use the acknowledged generation for further samples from that writer.
   Increase sequence on each new submission. Lower positions are valid
   after a seek. Both `playing` and `paused` require a position from zero
   up to but excluding the reported duration. Duration must be positive
   and at most seven days. A terminal `completed` event requires equality.
   Start a fresh writer to play again.
3. A receipt contains the sequence, generation, revision, session scope
   and server update time in Unix milliseconds. A lost receipt can be
   retried with the identical latest packet, including its original
   generation. A stale sequence, writer, generation or scope returns 409.
   Retire that writer. Only explicit new intent can start another one.
   Malformed input returns 400. An unavailable target returns 404.
   Authentication and proof failures return 401 or 403.

## Durability and limits

The Master stores one row per immutable user ID. Standalone stores it
locally. Every accepted change commits synchronously in SQLite without
invalidating shared catalog caches or adding a playback event. There is
no progress cache or background write queue. After a process restart
another device can read the last commit. Audio heard after that commit
can be lost on interruption. The server checks integer bounds against the
reported duration. Only the player can verify the decoded timeline and
actual advancement. An API receipt cannot prove audible playback.

The active placement binds the resource ID, owner object ID, ETag and
length. An authorized directory rename with unchanged identity and
version can follow the current locator. Standalone uses the durable ID
with length and nanosecond modification time. Older Master files adopted
from disk can have a second-resolution modification-time ETag. These
metadata versions cannot detect out-of-band replacements preserving both
size and timestamp. Use supported uploads and catalog operations. A file
externally added or removed on Standalone can also affect the displayed
ordinal until the inventory is reconciled.

Individual logout serializes with the last Redis session check and
SQLite commit in the single Web process. The transaction checks account
status, credential epoch and active factor again. Account deletion removes
the position during staging so delayed callbacks cannot recreate it.
Follow the [offline migration and rollback procedure](../migrations/README.md)
before opening an existing database with this release.

## Isolated checks

Use the [development prerequisites](../CONTRIBUTING.md). Use only synthetic
accounts and disposable Redis. Without the test Redis URL the full login
through the paired ingress skips. The other tests use a memory session
fixture, real Gin handlers and temporary SQLite databases.

```sh
go test -count=1 -v ./internal/httpapi ./internal/publicproxy \
  -run '^(TestListeningPosition.*|TestKaraokeAccountAndRecordingTransportThroughTerminatedIngress|TestKaraokeAccountThroughAuthenticatedPublicIngress)$'
go test -count=1 ./cmd/frontiercloud -run '^TestProductionHTTPRegistrationCoversEffectiveReferenceInventory$'
```

These checks exercise the API. Independently measure the source pause,
acknowledged offset and first audible sample on the destination browser.
Record the time to first audio separately from seek accuracy.

## Browser visits and privacy

The anonymous home makes no idle account or catalog requests. A readable
paired CSRF cookie is only a hint to check status. A matching, authenticated
scope and a fresh authorized position are required before showing any
listening history. On a protected page the server already admitted that
scope. A second login creates a new scope, including for the same user.
Initial recovery codes hold the offer until the user acknowledges them.
The portal cancels a pending offer on a form change, suspension or dinner
presentation. A hidden dialog loses its private contents and is dismissed
on return. A tab change cannot authorize playback.

Same-origin documents serialize entry with Web Locks and hold a shared
presence lock for the lifetime of the visit. The last tab closing releases
that presence. A session storage marker with the opaque login scope keeps
ordinary navigation, account return, reload and history changes in the
same visit, including when pages omit the referrer. A fresh login or a
new browser visit can offer resume once.

Showing a dialog starts a two-minute cooldown for that account on this
browser origin. Reopening the browser or signing in again during the
cooldown skips the dialog for that visit. A skipped offer never extends
the deadline. Local storage holds only opaque prompt keys and display
timestamps. Expired entries are ignored and removed on the next eligible
check. Neither marker contains track details, media URLs or login credentials.
A separate 15-minute profile-return snapshot remains local to the tab.
Explicit cloud resume takes priority and consumes that snapshot.

The browser cannot reliably distinguish every crash restoration from a
reload. Restoring a recently closed tab with its session storage may
suppress the prompt for that restoration. Frozen pages may retain their
presence locks. Without Web Locks, peer discovery uses BroadcastChannel
with a 100 ms response window. Frozen or heavily delayed peers may miss it.
With storage disabled, the navigation marker and cooldown may be unavailable.
Without both forms of coordination, duplicate offers are possible on different pages.
Each origin coordinates its own visit. The authority for all checkpoints
remains the account service.

## Playback and interruptions

The visible offer checks progress again every four seconds until selection.
Continue reads the authority at click time, then retrieves an admitted
music template. The player, queue and controls run in the same document.
The loader accepts known same-origin player assets only and never executes
inline code from the retrieved response. The actual player verifies the
track ID and content version in the fresh catalog before seeking. Closing or
using Escape leaves the requested page available. Choosing home never writes
the checkpoint. A denied play offers a retry from the selected time and
counts as a failed one-click start.

Natural playback coalesces samples after roughly one second of confirmed
advancement. A seek, pause, track change or background transition requests
an immediate write. Keepalive is best effort. A logout asks active player
tabs to flush, with a 900 ms bound. Unacknowledged data and pending retries
stay in memory, with delays backing off from one to 30 seconds. An online
event can retry earlier using the same writer, sequence and payload. A
lost initial generation read cannot safely acquire ownership on reconnect.
Use a fresh explicit play action in that case. Closing or killing the page
can lose the last unacknowledged sample.

### Reproducing the browser checks

Use the [browser prerequisites](portal-browser.md) with a disposable
profile. The Node smoke test needs no browser.

```sh
node tests/music_progress_smoke.mjs
node tests/music_resume_browser.mjs
```

The Playwright fixture serves synthetic HTTPS responses, a marked WAV,
and the shipped scripts to two independent browser contexts. It checks
decoded audio against the marker, stale choices, two-way paused seeks,
account changes, direct entry, denied playback, restricted storage, navigation
without referrers and the two-minute boundary across repeated logins.
Its narrow viewport is a simulation. It does not use a physical phone or
speaker, real network delivery, or a live account. Check the HTTP,
browser, transport and physical-device evidence separately.
