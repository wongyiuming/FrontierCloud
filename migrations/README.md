# Plain SQLite schema and offline account migration

Plain uses generation 17. An empty database receives the definitions in
[0017-schema.json](sqlite/0017-schema.json) in one transaction. The application
checks the generation, tables, columns and indexes before opening the media
volume. Incompatible databases are refused. Startup never converts them.
Replace the snapshot and increment its generation on every schema change.

The `owner_control_fence` table coordinates node ownership changes. Upload
reservations bind the selected node, file path, size and SHA-256 checksum.
Node credentials and account authentication retain their own protections.

## Scope

`cmd/plain-auth-copy` accepts a **stopped copy of the same Plain generation 16
database**. Its source layout is the one in pre-release commit
`3d483a7270564f594ba474aaf0f400430a8a7bcb`. It has no path for the encrypted
product, another generation or a live service. The original database, its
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

## Rehearse before switching

1. Identify each node's actual Plain version and database. Close public
   admission and stop every writer and worker, including maintenance and
   migration jobs. Preserve the original binaries, configuration, complete
   database and media snapshots, node identity and private secrets volume.
   Keep secrets in separate protected storage. Verify restorability.
2. Make a consistent, cleanly closed generation 16 copy for each node.
   The converter rejects SQLite WAL, shared memory and journal sidecars.
   If they remain, recover and checkpoint the **copy** with its matching
   SQLite tooling and close it cleanly. Never remove a journal by hand.
3. From this checkout, build the converter with the project Go toolchain.
   Set the following variables to two different private paths. Run with
   access to the source copy and destination directory only.

   ```sh
   go build -o plain-auth-copy ./cmd/plain-auth-copy
   ./plain-auth-copy "$STOPPED_PLAIN_16_DB" "$NEW_PLAIN_17_DB"
   ```

   The tool copies bytes before opening SQLite, adds the table in a
   transaction, checks the full target snapshot, integrity, foreign keys
   and initial factor state, then compares the original and final user,
   recording and registration rows. This includes normalized names, hash
   strings, statuses, upload ownership, sizes, usage and quotas. It verifies
   the input file digest again before exclusively publishing the destination.
   It does not inspect media bytes. Separately compare media inventories,
   ownership, recording checksums and quotas before accepting the copy.
   Verify a known synthetic account's password by logging in on the isolated
   copy. Never include real credentials in test output.
4. On failure leave the old service closed. A retry uses an unused destination
   and the same stopped source. An interrupted run can leave a private
   `.plain-auth-copy-*` temporary file. After confirming the process exited,
   isolate that file with its sidecars. Never start the server on a temporary
   file. A published destination is never overwritten, even by a retry.
5. Assemble an **independent** generation 17 data directory per node. Place
   the verified copy at the configured SQLite path there, with access
   restricted to the application user (Compose UID 10001, mode 0600).
   Use consistent media, identity, configuration and private secrets.
   Do not overwrite or mount the old directories for writing. Start all
   services on the matching revision with fresh session and cache state,
   keeping public traffic closed. Confirm old cookies, old tickets and
   unauthenticated media requests fail, then check authentication, ownership,
   playback, recordings and administrative recovery before reopening.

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
Restore the matching key alongside its generation 17 dataset. See
[Public authentication](../docs/public-authentication.md) for verification
and recovery constraints.
