# Plain SQLite schema and offline migration

Plain uses generation 19. An empty database receives the definitions in
[0019-schema.json](sqlite/0019-schema.json) in one transaction. The application
checks the generation, tables, columns and indexes before opening the media
volume. Incompatible databases are refused. Startup never converts them.
Replace the snapshot and increment its generation on every schema change.

The `owner_control_fence` table coordinates node ownership changes. Upload
reservations bind the selected node, file path, size and SHA-256 checksum.
Node credentials and account authentication retain their own protections.

## Scope

`cmd/plain-auth-copy` accepts a **stopped copy of the same Plain installation**.
Each invocation advances one generation. The converter pins the three
historical layouts against the corresponding statement prefixes of the
current snapshot. Generation 16 matches pre-release commit
`3d483a7270564f594ba474aaf0f400430a8a7bcb`.
The converter has no path for the encrypted product, another generation,
cross-installation imports or a live service. The original database, its
volumes and its media remain intact. The destination must not already exist.
Use a private directory on a filesystem supporting hard links and allow room
for a complete copy plus its SQLite journal.

Generation 17 adds one `public_auth` row per existing account. Old password
verifiers and user IDs stay unchanged. The first login after conversion
requires the existing password followed by authenticator enrollment.
Historical password change and completed two-factor login times are unknown.
An unbound factor is independent of the account lifecycle. It does not make
an active account a pending maintenance operation. Bans and unfinished
deletions retain their prior meaning.

Generation 18 adds the empty `music_progress` table. Existing accounts,
password verifiers, factor bindings, quotas, media and ownership records
are carried forward. Playback statistics and paths alone cannot supply a
position. A bookmark first appears after actual playback. Only the identity
authority stores this row, keyed to `karaoke_users.user_id`. Its catalog
path is relative. The bookmark stores no signed URL, cookie, session token
or device timestamp. The active resource ID and version must match
the visible catalog entry. A verified rename can change the directory.
The authority commits each accepted update directly to SQLite. There is
no deferred progress queue or Redis bookmark to replay after deletion.

Generation 19 adds `registration_policy` and `password_accounts`. Both
start empty. The default policy requires authenticator enrollment and
has revision zero. Conversion preserves existing factors, recoveries and
music bookmarks. It grants no existing account password-only access,
including accounts that have never enrolled.

When the administrator makes enrollment optional, new registrations
receive a `password_accounts` row in the same transaction as the account.
A policy change does not rewrite earlier registrations. Completing
enrollment removes that permission. Keep both tables in every backup
of the identity database.

## Rehearse before switching

1. Identify each node's actual Plain version and database. Close public
   admission and stop every writer and worker, including maintenance and
   migration jobs. Preserve the original binaries, configuration, complete
   database and media snapshots, node identity and private secrets volume.
   Keep secrets in separate protected storage. Verify restorability.
2. Check `SELECT generation FROM frontiercloud_schema WHERE singleton=1`
   on a consistent, cleanly closed copy for each node. Record the source
   generation separately from the image label and the Git revision.
   The converter rejects SQLite WAL, shared memory and journal sidecars.
   If they remain, recover and checkpoint the **copy** with its matching
   SQLite tooling and close it cleanly. Never remove a journal by hand.
3. From this checkout, build the converter with the project Go toolchain.
   Set the path variables to different private paths. Run with access to
   the source copy and destination directory only. Choose the command
   matching the verified source generation. Keep intermediate copies
   offline.

   **Generation 18**

   ```sh
   go build -o plain-auth-copy ./cmd/plain-auth-copy &&
     ./plain-auth-copy -registration-policy "$STOPPED_PLAIN_18_DB" "$NEW_PLAIN_19_DB"
   ```

   **Generation 17**

   ```sh
   go build -o plain-auth-copy ./cmd/plain-auth-copy &&
     ./plain-auth-copy -progress "$STOPPED_PLAIN_17_DB" "$NEW_PLAIN_18_DB" &&
     ./plain-auth-copy -registration-policy "$NEW_PLAIN_18_DB" "$NEW_PLAIN_19_DB"
   ```

   **Generation 16**

   ```sh
   go build -o plain-auth-copy ./cmd/plain-auth-copy &&
     ./plain-auth-copy "$STOPPED_PLAIN_16_DB" "$NEW_PLAIN_17_DB" &&
     ./plain-auth-copy -progress "$NEW_PLAIN_17_DB" "$NEW_PLAIN_18_DB" &&
     ./plain-auth-copy -registration-policy "$NEW_PLAIN_18_DB" "$NEW_PLAIN_19_DB"
   ```

   The tool copies bytes before opening SQLite, checks the input layout,
   adds the new tables in a transaction, checks the target snapshot,
   integrity and foreign keys, and compares every original business table.
   It verifies the initial unbound factor state at generation 17, empty
   progress at generation 18 and empty policy and permission tables at
   generation 19. It verifies the input file digest again before
   exclusively publishing the destination.
   It does not inspect media bytes. Separately compare media inventories,
   ownership, recording checksums and quotas before accepting the copy.
   Verify a known synthetic account's password by logging in on the isolated
   copy. Never include real credentials in test output.
4. On failure leave the old service closed. A retry uses an unused destination
   and the same stopped source. An interrupted run can leave a private
   `.plain-auth-copy-*` temporary file. After confirming the process exited,
   isolate that file with its sidecars. Never start the server on a temporary
   file. A published destination is never overwritten, even by a retry.
5. Assemble an **independent** generation 19 data directory per node. Place
   the verified copy at the configured SQLite path there, with access
   restricted to the application user (Compose UID 10001, mode 0600).
   Use consistent media, identity, configuration and private secrets.
   Do not overwrite or mount the old directories for writing. Start all
   services on the matching revision with fresh session and cache state,
   keeping public traffic closed. Confirm old cookies, old tickets and
   unauthenticated media requests fail, then check authentication, ownership,
   playback, recordings and administrative recovery before reopening.
   Verify the restored factor key using a controlled test account. Confirm
   that a bookmark survives a restart and that deleting its disposable
   account removes the row without changing another account. Check that
   enrollment is required by default. With disposable accounts in isolation,
   test both registration policies and verify existing accounts retain
   their original requirements after a policy change.

## Rollback

Close public traffic and drain active streams first. Stop the entire changed
cluster and preserve its volumes and logs. A rollback to the pre-switch
snapshot discards later writes, so reconcile any intervening changes before
switching. Restore the consistent original binaries, databases, media,
configuration, node identities and private secrets for **all** nodes in
isolation. Use fresh Redis state, terminate existing sessions and retire
delivery credentials and cached responses. Do not restore an anonymous
public media service. Keep public ingress blocked until server-side
authentication is enforced again and anonymous, legacy and revoked
credential tests deny access on every path.

After the first binding, `auth.key` in the runtime secrets volume is necessary
for future authenticator operations. Never replace it to repair a key error.
Restore the matching key alongside its generation 17, 18 or 19 dataset. See
[Public authentication](../docs/public-authentication.md) for verification
and recovery constraints.
