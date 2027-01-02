# Public account authentication

Music, video and karaoke share the existing karaoke account ID, normalized
username, password verifier, quota and recording ownership. AdminGUI, node credentials
and public sessions have independent authority. AdminGUI cannot sign in as a
user, retrieve a password or reveal an enrolled authenticator.

## Registration policy

On the Master, open `公共用户认证管理` in AdminGUI. The checkbox
`新用户注册后强制绑定两步验证（2FA）` is selected by default. Change it,
choose `保存注册策略` and confirm the displayed setting and revision.
`刷新策略` discards an unsaved edit and reads the current policy.

Every registration still requires the human challenge and returns to
login. The account's first sign-in depends on the policy when the
registration transaction commits. Opening a form does not reserve a policy.

| Setting at registration | Account state | Sign-in and recovery |
| --- | --- | --- |
| Required | `unbound` | A correct password starts authenticator enrollment. Confirm the new code before accessing media. |
| Optional | `password` | A correct password completes sign-in. Until enrollment there are no recovery codes, self-service reset or administrator-assisted authenticator replacement. |

An eligible user can choose `个人中心` → `启用两步验证`, enter the current
password, scan the QR code and confirm with a fresh authenticator code.
Save the eight recovery codes offline and sign in again with both factors.
Cancelling before confirmation leaves password access in place. Completing
enrollment permanently removes password-only access for that identity and
invalidates its previous sessions.

Changing the setting affects only later registrations. Accounts enrolled
under either policy always require both factors. Accounts in recovery must
complete that process. Generation 18 accounts keep their original requirements,
including any unfinished first enrollment. Only an explicit record in
`password_accounts` permits password-only login. Missing factor data never
grants that permission.

## HTTP contract

The portal and personal account pages use `/api/v1/karaoke/account` as the
base path. Master and Standalone are identity authorities. A selected public
ingress uses the authenticated Master path. A storage node cannot issue an
independent identity. Authentication responses use `Cache-Control: no-store`.
Send secrets in JSON request bodies over HTTPS. Never place them in URLs,
telemetry or client-side persistent storage.

| Method and suffix | Required context and body | Success |
| --- | --- | --- |
| GET `/status` | Anonymous or full session | `available`, `authenticated`, and an opaque `scope` for an authenticated browser. Leaves expiry unchanged |
| POST `/status` | Full public session, matching origin and CSRF proof, empty body | Renews the existing session and both cookies. Returns `available: true`, `authenticated: true` and the same `scope` |
| GET `/flow` | Anonymous, or the existing flow cookie | New or resumed `step`, flow `csrf` and `expires_at`. Only a live enrollment includes a new `secret` and local PNG `qr` |
| GET `/captcha?purpose=register` | Flow. Other purposes are `login` and `recover` | `challenge`, `image_url`, `audio_url` |
| GET `/captcha/:challenge` | Same flow and current challenge | PNG, or WAV with `?audio=1` |
| POST `/register` | Flow, `username`, `password`, `confirm_password`, `challenge`, `captcha` | Creates the account and returns the login step |
| POST `/login` | Flow, `username` and `password`, plus `challenge` and `captcha` when requested | `password` accounts receive a session, `step: complete` and `scope`. Other eligible accounts receive `bind` or `verify` without a session |
| POST `/verify` | Active bind, verify or rebind flow and `code`. A voluntary rebind also needs the original public session | New login session on bind or verify. A replacement returns to login. New enrollments show `recovery_codes` once |
| POST `/cancel` | Flow | Consumes that flow. GET `/flow` to start again |
| POST `/recover` | Flow, `mode`, `username`, `challenge`, `captcha`, `recovery_code` and the additional proof below | Restricted `rebind` or `reset` step |
| POST `/reset` | Reset flow, `new_password` and `confirm_password` | Returns to login |
| GET `/profile` | Full public session, no query parameter | Session scope, own account and `storage_available` upload hint. An unavailable storage pool leaves the profile accessible |
| GET `/listening-position` | Full public session, no query parameters | Returns the account's latest resumable [music position](music-progress.md), or `null` in `position`, with the session scope, separate prompt timing key, generation and revision |
| POST `/listening-position` | Full public session, no query parameters, matching origin and CSRF proof. Send the [writer, track version and progress](music-progress.md) in JSON | Returns the accepted generation, sequence, revision, session scope and server update time. A stale writer receives 409 |
| POST `/logout` or `/logout-all` | Full public session | Revokes this session or all sessions for this account |
| POST `/password` | Full session, `current_password`, `new_password`, `confirm_password` and, if enrolled, `code` | Changes the password and requires a new login |
| POST `/rebind` | Full session, `current_password` and, if enrolled, `code` | Starts voluntary enrollment or replacement. Current sign-in method remains usable until confirmation |
| POST `/recovery-codes` | Enrolled user's full session, `current_password` and `code` | Replaces all codes and shows the new set once |
| DELETE base path | Full session, `current_password` and, if enrolled, `code` | Starts the existing durable deletion of the account and recordings. Returns `deleting` or `deleted` |

The canonical DELETE path has no trailing slash. Its exact Nginx location
shares the account proxy settings with the other account operations and
does not redirect or retry a request. A cancelled form sends no mutation.
Both public and administrative views distinguish a pending cleanup from a
completed deletion. The public page carries only the non-identifying result
to the home page for one display. If a response is lost, the portal checks
the session without replaying the DELETE. A missing session alone cannot
prove that recordings or quota have been reclaimed.

Owner deletion carries the authenticated session generation into the
storage transaction. Staging consumes that generation atomically with
the change to the account and its recordings. If another device first
signs out everywhere or replaces the factor, the older deletion request
fails without revoking a subsequent login.

Deletion blocks sign-in as soon as the staging transaction commits. From
that point a cleanup error returns HTTP 200 with `deleting` and the public
endpoint expires both cookies. Only successful finalization returns
`deleted`. A stale proof rejected before staging still returns HTTP 409.

Master reclaims recordings before finalizing the account. Standalone can
finalize an empty account without recording privileges. The startup sweep
retries recording cleanup every 30 seconds. Accounts enter the finalization
batch once usage reaches zero. The final transaction checks both the
recording inventory and the charge before removing the account.

If an account remains in `deleting`, compare its recorded usage with the
remaining recording rows, including pending uploads and deletions. Check
storage availability for outstanding objects. If the request encounters an
empty inventory with nonzero usage, it logs `account deletion deferred`
with error type `recording_usage_mismatch`. The sweep skips charged accounts,
so check existing pending accounts at upgrade even without a new warning.
This read-only query counts discrepancies without disclosing identities.

```sql
SELECT COUNT(*) FROM karaoke_users AS u
WHERE u.status = 'deleting' AND u.used_bytes <> 0
  AND NOT EXISTS (SELECT 1 FROM karaoke_recordings AS r WHERE r.user_id = u.user_id);
```

Preserve the account and reconcile ownership, files and charges against a
verified backup. Never clear a quota to force deletion.

### Reconcile recordings from retired members

Use this offline operation only for an accepted deletion with no live
recordings and a fully documented balance on retired storage members.
It does not apply to an unavailable member still in the pool. For each
archived file, verify the owner, recording ID, member ID, byte count and
SHA-256 against the preserved storage database. Recompute the size and
digest from the original bytes. Match the reservation and finalization
on the Master to the same charge. Stop if any evidence is missing.

Prepare a private JSON manifest for one account outside the application
data tree. Use the exact current Master and user IDs. Include one entry
per recording in `recordings`, each containing the fields shown below.
The command checks these verified receipts against the live ledger.
The archived files stay outside the deployment.

```json
{
  "master_id": "<current Master ID>",
  "user_id": "<pending account ID>",
  "recordings": [{
    "recording_id": "<recording ID>",
    "storage_member_id": "<retired member ID>",
    "size_bytes": 4096,
    "sha256": "<lowercase SHA-256 of the preserved file>"
  }]
}
```

1. Take a consistent database backup, drain traffic and stop the Master
   Web process. Preserve an offline rollback copy. Keep other writers
   stopped. Run the following commands as the Web user with the original
   data directory, secrets and settings. Mount the manifest read-only.
2. Run `frontiercloud maintenance enter`. Review the pending operations
   in the report. The account being reconciled should be pending.
3. Run `frontiercloud reconcile-archived-recordings -manifest /evidence/manifest.json`.
   Check the count and released bytes. Each receipt is audited as
   `recording-archive-reconcile`. The transaction releases the exact
   combined charge only if every receipt matches. It preserves storage
   pool accounting, archived files and the pending deletion.
4. Run `frontiercloud maintenance resume` and restart the original Web
   service. The startup sweep finishes deletion. Verify a successful
   deletion audit and the absence of the account and its credentials.
   The maintenance receipt alone does not prove that deletion completed.

If interrupted, inspect the account usage and receipts before proceeding.
An uncommitted transaction rolls back. A committed reconciliation cannot
be applied twice. If the balance is already settled, resume the service
and verify the sweep. Preserve the backup for recovery under the normal
data retention policy. Restoring an earlier database after new writes
can discard subsequent changes.

After physical cleanup the follower keeps a `deleted` ownership row to
reject replay of an old upload ticket. For new deletions the same transaction
that releases charged or reserved bytes replaces the original filename with
the recording ID plus `.bin`, sets a generic content type and clears the
length, digest, title and lyrics. This applies to both Direct and Relay
storage. Earlier tombstones are unchanged. Check the owner inventory,
accounting and deletion audit separately when verifying an upgrade.

Writes require the matching origin and a single `X-Karaoke-CSRF` header.
Use the value from the flow for pre-session writes. For full-session writes
use the paired `__Host-karaoke_csrf` cookie. HTTPS session and flow cookies
are `__Host-karaoke_session` and `__Host-karaoke_flow`. They are host-only,
Secure, HttpOnly and SameSite=Lax at `/`. Explicit local HTTP mode omits
the host prefix and Secure flag. It is unsuitable for real credentials.

Invalid input or proofs can return 400 or a validation error. Missing,
expired or revoked authentication returns 401 on protected APIs. A bad
origin, duplicate credential or CSRF mismatch returns 403. A stale human
challenge image returns 404. A concurrent change or incompatible flow can
return 409. HTTPS enforcement returns 426. Limits return 429 with
`Retry-After` in seconds. Unavailable verification fails closed with a
server error. On `X-Captcha-Required: 1` fetch a fresh challenge before
retrying. On `X-Public-Flow-Expired: 1` discard the stale flow and fetch a
fresh form without replaying the old submission.
An unauthenticated status check returns `authenticated: false`.
A network failure is insufficient evidence to infer logout.

## Credential policy and limits

- The existing NFKC, trimming and case-folding rules use a canonical
  uniqueness key. Names have 3 to 32 characters and permit letters,
  numbers, Chinese characters and underscore. New passwords require
  10 to 128 characters, uppercase and lowercase ASCII, a number and a
  special character under the existing validator. A malformed verifier
  cannot authenticate. The server stores only the existing salted scrypt
  format with N=16384, r=8 and p=1. This preserves old hashes and resource
  use. The parameters are below the current
  [OWASP scrypt profiles](https://cheatsheetseries.owasp.org/cheatsheets/Password_Storage_Cheat_Sheet.html).
  There is no reversible password field or administrative password export.
  See [CWE-256](https://cwe.mitre.org/data/definitions/256.html).
- [dchest/captcha](https://pkg.go.dev/github.com/dchest/captcha) renders
  six-digit image and audio challenges on the server. Each lasts five
  minutes at most and belongs to one purpose and browser pre-session.
  Refresh supersedes the prior challenge. Consumption is atomic even for
  an incorrect answer. Redis holds temporary rendering data. Keep it
  private and exclude it from diagnostic dumps.
- Registration and recovery always require the human challenge. For a
  source IP and normalized login name, the fourth and subsequent attempts
  require one until successful login or 24 hours of inactivity.
  Per IP, at most three successful registrations and twenty failures are
  counted per Beijing calendar day. Shared gateways share these limits.
- One-minute request windows enforce 20 per source IP per action, 10
  per account for credential operations and six per account for each
  factor, recovery and reset operation. Credential operations share a
  global budget of 60. Each factor or recovery action has a global budget
  of 60. The flow and human challenge endpoints share 200 globally.
  Password work is bounded to one concurrent scrypt operation per process.
  Five failed account proofs start a 15-second cooldown. Further failures
  after a cooldown double the delay to at most 240 seconds. The recent
  count ages out after 15 minutes. A fresh flow cannot remove these limits.
- A 30-minute pre-session has no business authority. A password challenge
  lasts five minutes with at most five guesses. The
  [pquerna TOTP implementation](https://pkg.go.dev/github.com/pquerna/otp/totp)
  uses RFC 6238, six digits, SHA-1 and 30-second periods. Only the current
  and adjacent periods are eligible. A stored monotonic counter and
  conditional SQL update reject replay across flows and simultaneous
  first enrollments. Keep the authority clock synchronized. TOTP is
  susceptible to phishing. See the
  [NIST authenticator guidance](https://pages.nist.gov/800-63-4/sp800-63b.html).

## Public session lifetime

Completing login issues a random session and a paired CSRF value. Both
cookies and the Redis session expire after 90 days (7,776,000 seconds).
Each successful `POST /status` restarts that interval without changing
the session token, CSRF value or scope. The browser can resume after a
full restart if it retains both cookies for the same host and the server
still accepts the session. Administrator sessions follow their own policy.

The browser requests renewal on opening or returning to an active page,
and during interaction or playback. Idle `GET /status` polls, background
display mode, media requests and bookmark writes alone never renew a
session. Expired or revoked sessions require a new login.

Every check requires an active account, a matching password fingerprint
and credential epoch, and the correct session marker (`password` for
eligible accounts or `totp` for enrolled accounts). Password changes,
completed factor replacement, recovery, bans, deletion and forced
sign-out invalidate earlier sessions and pending challenges. Unbanning
never restores an old session. Session scope is a non-authorizing value
for browser isolation. Legacy cookies without a proof marker grant nothing.

## Recovery and key custody

Initial enrollment creates eight independent, one-use, 160-bit recovery
codes. Keep them offline. Only account-specific digests persist. New sets
invalidate old codes. No recovery route creates a logged-in session.

| Mode | Evidence beyond the human challenge | Permitted next step |
| --- | --- | --- |
| `lost` | Password and one unused recovery code | Confirm a new authenticator and sign in again |
| `forgot` | Fresh authenticator code and one unused recovery code | Set a new password, then sign in with both factors |
| `assisted` | Password and an administrator's one-use grant in `recovery_code` | Confirm a new authenticator and sign in again |

A consumed proof stays consumed if the client disconnects. Resume the
same unexpired flow or use another eligible proof. An account in forced
recovery stays blocked from normal login after expiry. An authorized
administrator can issue a new grant only after verifying ownership and a
safe delivery channel. Anonymous accounts can lack sufficient evidence.
Without independent proof and safe delivery, decline recovery. There is
no password-only fallback or bypass for a lost authenticator.

The service seals each TOTP seed with AES-GCM, a random nonce and the
account ID as associated data. The 32-byte `auth.key` is created exclusively
on first enrollment in the private runtime secrets volume, mode 0600.
Back up that volume separately from SQLite and media, including the matching
node identity and `auth.key`. Never copy keys into source, logs, support
bundles or browser configuration. If the key is missing for existing bound
accounts, inaccessible or mismatched, factor operations fail closed.
Restore the original key with the matching data. Deleting factor rows or
generating a replacement key cannot repair the binding.

## AdminGUI

The existing authenticated administrator session, transport and CSRF
middleware apply. These operations require Master authority. Public
sessions do not authorize them.

| Method and route | Contract |
| --- | --- |
| GET `/api/v1/media/admin/site/registration-policy` | Reads `require_2fa` and the current `revision`. Initial values are `true` and `0` |
| POST `/api/v1/media/admin/site/registration-policy` | Sends the explicit Boolean `require_2fa` and the last read integer `revision`. Returns the saved pair with the revision advanced by one |
| GET `/api/v1/media/admin/users` | Optional `q` of at least two characters, `page`, `page_size` up to 100, and `status` of active, banned, deleting or locked. Each account includes ID, name, status, quota and usage, factor status, password presence, recent failures and relevant timestamps |
| GET `/api/v1/media/admin/users/:user/audit` | Latest 50 events with action, result, UTC time, request ID and available reason and pseudonymous operator identifier |
| POST `/api/v1/media/admin/users/:user` | `action` of ban, unban, delete, unlock, revoke, rebind or quota. Quota uses `quota_mib` and cannot drop below current usage. Other actions require `confirmed: true` and a nonempty `reason` of at most 200 characters |

Each policy change commits together with its audit event. On a stale
revision (409), timeout or lost response, read the setting again and
review it before attempting another change. Do not replay a write blindly.

Timestamps use UTC RFC 3339. Empty historical times mean unknown. Factor
state is `unbound`, `password`, `bound` or `recovering` independent of the account status.
Unlock removes temporary cooldown only. Revoke invalidates all devices.
Rebind also requires `verified: true`, records the operator decision and
displays a single five-minute grant for personal delivery. The server
cannot verify the operator's offline identification process. Keep reasons
free of credentials. Invalid targets, stale state and unauthenticated
requests are refused. The mutation API never accepts a new user password.

## Verification appendix

### Reproduce the account checks

From a clean checkout with the [development prerequisites](../CONTRIBUTING.md),
use an isolated Redis. The Redis-dependent cases skip without the test URL.
The following command uses synthetic SQLite databases and disposable Redis.
Inspect each named result for a pass, failure or skip.

```bash
(
  set -euo pipefail
  cid=$(docker run -d --rm -p 127.0.0.1::6379 redis:7.4.11-alpine)
  trap 'docker stop "$cid" >/dev/null' EXIT
  port=$(docker port "$cid" 6379/tcp | cut -d: -f2)
  export FRONTIERCLOUD_TEST_REDIS_URL="redis://127.0.0.1:$port/14"
  go test -p 1 -count=1 -v ./cmd/plain-auth-copy ./internal/karaoke ./internal/store/business ./internal/httpapi ./internal/publicproxy \
    -run '^Test(AdminRegistrationPolicy|RegistrationPolicy|PasswordAccount|PasswordSession|LoginSessionCookies|Plain16ExistingUser|StoppedCopy|Public(Optional|Flow|Recovery|Assisted|Human|Expiry|IndependentAccounts|SyntheticBackup)|AuthenticatorStep|RedisAdmission|PythonScrypt|Karaoke|RecordingAccountHTTP|RecordingPlainLyricsHTTP)'
)
```

### Scoped results

The named tests used the default mandatory enrollment policy. Each row identifies
the portions exercised and the limits of **this run**. The HTTP account
test below is `TestKaraokeAccountHTTPRealRedisCaptchaSessionCSRFRevocationAndAdmin`.
The store concurrency test is `TestKaraokeRegistrationQuotaConcurrencyPasswordAndDurableDeletion`.

| Case | Tests and observed behavior | Outside this run |
| --- | --- | --- |
| A04 | HTTP account test and `TestKaraokeAccountThroughAuthenticatedPublicIngress` denied access after registration and password alone. First enrollment issued a session. Subsequent login omitted the seed. | Real user data. The separate `TestPlain16ExistingUserEnrollmentAndOfflineRollbackRealRedis` and browser fixtures exercise a synthetic migration and enrollment reload |
| A05 | `TestPublicFlowConcurrentBindingVerificationAndRevocation` admitted one winner for each competing enrollment and same-step verification. `TestPublicExpiryMissingProofAndCacheOutage` rejected expired challenges. The HTTP account test invalidated a pending challenge on ban. `TestPublicFlowResetRacesOldPassword` rejected an in-flight login without adding a success audit. | A live browser race with a password change and exhaustive negative audit counts |
| A06 | `TestPublicHumanChallengeScopeRefreshAndSingleConsumption` rejected stale, foreign and replayed answers. `TestRedisAdmissionAtomicHardLimitsAndBoundedKeys` and the store concurrency test enforced request and daily IP limits. The HTTP account test required a challenge on attempt four. `TestPublicIndependentAccountsAtOneAddress` confirmed that exhausting registration capacity did not block two existing users from signing in. | Real shared gateways, usability and calendar rollover |
| A07 | `TestRecordingPlainLyricsHTTPAuthorizationAndPersistence`, `TestRecordingPlainLyricsHTTPAuthenticatedPeer` and `TestRecordingPlainLyricsHTTPRealRedis` tested two owners, mismatched CSRF pairs, unauthorized writes and reads, and unchanged recording bytes. `TestKaraokeOpaqueContextLyricsStreamAndInvalidHandles` denied invalid handles and hidden songs. | Exhaustive path and visibility combinations on every storage transport |
| A10 | `TestPublicRecoveryRequiresTwoProofsRotatesAndNeverSignsIn` covered lost device, stale codes, password reset and forced re-login. `TestPublicAssistedRecoveryBanLockAndLostKey` covered grant replay, cooldown and missing key. The HTTP account test denied an unverified grant. | Real identification, delivery and expiry of an unused grant |
| A12 | `TestPublicExpiryMissingProofAndCacheOutage` distinguished cache errors from logout. `TestStoppedCopyPreservesAccountsAndRecordings` checked a cancelled copy, retry, unchanged source, owner and quota preservation, and invalid inputs. `TestPublicFlowRestartAndMismatchedKey` reopened SQLite, reconstructed the service, rejected a different key and verified the restored binding. | Live storage-pool outage, a real pre-release dataset, full maintenance and rollback rehearsal |
| P01 | `TestPythonScryptCompatibilityAndUnicodePolicies` accepted a legacy verifier and rejected a wrong password and malformed hashes. The HTTP account test required the second factor and enforced change policy. | The distribution of hashes in any deployed database |
| P02 | `TestPublicFlowConcurrentNormalizedRegistration` committed one account and quota for two equivalent names. `TestPublicFlowConcurrentBindingVerificationAndRevocation` allowed one winning factor. `TestPublicFlowResetRacesOldPassword` invalidated the old and mid-reset challenges. | Uncontrolled network timing and multi-process contention |
| P03 | The HTTP account test invalidated sessions on password change and ban. `TestRecordingAccountHTTPRealRedisPrivateCSRFSizeFinalizeAndUserDeletion` and the store concurrency test checked deletion authorization, retry and quota release. | Process termination at every transaction boundary |
| P04 | The HTTP account test checked user and admin responses. The assisted recovery test checked selected secrets against serialized audit events. `TestAuthenticatorStepWindowAndSingleUseCodes` checked account-bound one-use digests. `TestPublicSyntheticBackupAndSerialization` compared a fresh SQLite snapshot and public JSON against synthetic credentials. Password status is exposed. Original-password viewing is deliberately unavailable. | Exhaustive log, deployed backup, browser storage and diagnostic bundle inspection |

### Offline switch and rollback checklist

Follow the [generation 19 copy procedure](../migrations/README.md). The following
steps require a separate rehearsal before any deployment.

- [ ] Block public traffic at every ingress and owner, drain streams and
      stop writers. Retain matching binaries, configuration, keys, original
      generation 16, 17 or 18 databases and media separately. Verify restore access.
- [ ] Convert only cleanly stopped copies with `plain-auth-copy` into
      unused paths. The final step from generation 18 uses `-registration-policy`.
      Check schema, account counts, ownership, usage, music bookmarks,
      media inventories and recording checksums before accepting a copy.
- [ ] Start matching generation 19 nodes in isolation with fresh caches.
      Test a known synthetic account across enrollment, restart and fresh
      login. Confirm anonymous requests, legacy cookies and tickets fail.
      Check that enrollment is required by default. With a separate new
      account exercise the optional policy, voluntary enrollment and
      revocation of the password session. Restore the intended setting.
- [ ] Preserve the private `runtime_secrets` volume and its original
      `auth.key` across restarts. Preserve mode 0600 and the application
      owner (Compose UID 10001). The initializer does not rotate it.
      There is no in-place rotation or seed rewrapping command. If a key
      is replaced, stop enrollment and restore the matching database and
      key together. The fixture verified missing and mismatched key
      rejection for an existing binding. It retained Redis during service
      reconstruction. It did not rehearse a host reboot or key rotation.
- [ ] For rollback, keep all public routes closed, stop changed nodes,
      preserve and reconcile later writes, then restore the matching
      snapshot across the cluster with fresh caches. Keep the older
      anonymous application isolated. Reopen only after authentication
      and owner-side denial tests pass.
