# Safe node retirement

Retire an exact downstream Storage NodeID from the Admin GUI. Retirement retains
the node identity, database, audit history, containers and volumes.

1. Resolve active uploads, recordings and any remaining assigned resources.
2. Run the read-only retirement check in the node card and investigate all
   blockers, including unknown files.
3. Select safe retirement and enter the exact NodeID. The Master runs a fresh
   inspection before fencing the relationship. Use the retry action on the same
   relationship if the operation was interrupted.

## Durable protocol

`POST /api/v1/media/admin/nodes/{relationship_id}/retire/apply` accepts exactly
`member_id` and `confirm_member_id`, which must match. Existing HTTPS, Admin
session, CSRF and request bounds apply. The ordinary active-node revoke action
cannot bypass retirement. Pending pairing cancellation and legacy tombstone
notifications retain their separate behavior.

After a fresh clear check, the Master transaction changes the relationship to
`retiring` and sets the storage member non-writable. It holds the existing node
writer lock while repeating the ledger checks. The peer performs its own fenced
transition using authenticated `POST /internal/v1/retirement` with action `begin`
and the same exact `confirm_member_id`. Ordinary relationship authentication and
durable resource admission reject this state. Failed observations leave the
fence in SQL; neither a timeout nor a restart reopens it.

The peer's `complete` action joins all previously admitted internal HTTP work
through a pinned OS request lease. It then
holds the native media and recording mutation barriers while scanning the real
data/media/recording roots and rechecking the database under the writer
transaction. Native readers and writers must finish before completion. Owned
upload admission runs before any temporary upload file is created. A request
that authenticated before fencing cannot create a new stage after completion.

Completion stores a durable `revoked` tombstone with `fenced_at`, `completed_at`,
Master, member and relationship identities. The Master commits its corresponding
tombstone only after verifying the peer's authenticated receipt. The old
credential cannot resume heartbeat, uploads, recordings or other
ordinary work. Its narrowly scoped retirement authentication can retrieve or
replay the existing receipt after a lost acknowledgement. Nonces still prevent
request replay; retries sign fresh requests. Repeated completion does not create
a second completion audit event or change the receipt. Identity reset is blocked
while any retirement is incomplete.

The request lease and native barriers provide live exclusion. The SQL state
provides durability across restart. The retirement route bypasses the ordinary
request lease only so that it can acquire the exclusive lease itself. Final
inspection is local and does not recursively issue inventory RPCs.

## Retained state and blocked observations

The report retains only verified native state, including the selected SQLite
database and existing sidecars, the configured node vault whose identity still
matches the process, known
idle coordination files and the exact built-in default lyric. Files must remain
the selected native inodes; a copied filename is not sufficient. Missing keys,
changed inodes, corrupt bytes, unknown siblings and busy leases block completion.
Inspection does not regenerate missing keys.

Native startup provenance is retained only when its store binding matches the
actual configured database and its sealed startup receipt binds that selection
to the current NodeID. Both files are pinned after successful native admission,
before inventory routes are registered. Startup admission and store-selection
locks must be idle. The long-lived node control lock is recognized only when
this service holds the exact scanned inode; foreign lock owners, changed bytes,
replacement inodes and a missing held filename remain blockers.

The inventory roots are the actual runtime mounts. Old copies left behind
after a mount change remain visible blockers. Filesystem free-space observations
may share one underlying device and must not be added together. Retained bytes
remain counted; a clear report is never permission to erase a volume.

Certificate-controller private, published and runtime volumes are separate from
the business inventory roots. Retirement preserves these volumes and their
controller; it does not claim to inspect or authorize removal of their contents.
Native disk wiping and infrastructure teardown require a separate operator
decision after retirement and retention obligations have been resolved.

Nginx-served media is rejected by final retirement because its readers do not
participate in the native service barriers. Offline peers and older peers that
cannot produce the required inventory or retirement receipt cannot complete.

## Validation

Run the native node retirement tests and the Admin GUI fixture
`node tests/node_retirement_ui_smoke.mjs`. The DOM fixture covers exact NodeID
confirmation, fence retry and the completed history display.
