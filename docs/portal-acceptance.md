# Public portal acceptance record

The matrix below records the earlier deployment. The [current portal
contract](public-auth-portal.md#operating-the-festival-switch) supersedes
the previous R01, R04 and R07 behavior and the U07 fallback policy.
Configuration loss, expiration and package failure must preserve a complete
themed view. Only an acknowledged current shutdown admits the light layout.
The historical measurements do not establish frame continuity or automatic
recovery for the new build.

The mandatory enrollment checks in A04 and P01 describe the default
registration policy. Before accepting generation 19, run the
[`registration-policy` browser scenario](portal-browser.md#reproduction)
with isolated Redis. Check that registration alone grants no access in
either mode. Verify that new password-only users can open a protected
directory, change their password, delete their account or enroll voluntarily.
After enrollment, check revocation across entry points and verify that a
fresh login requires a dynamic code. Record the result separately from
the historical matrix.

For account deletion, run the [three browser scenarios](portal-browser.md#deletion-parity)
with isolated Redis. The original R02 and P03 evidence did not cover a
committed request with no recording rows and outstanding usage. Check the
one-time receipt, denied access, administrative state and remaining charge
together. Run `TestAccountDeletionReceiptAfterCommit` for that discrepancy
and a final transaction failure. The pre-commit revocation case must still
reject the stale request. Verify that the finalization queue passes over the
unreconciled account and picks it up after its charge is reconciled.

Before accepting a replacement, run `TestFestivalAuthorityAndRecovery`,
`TestFestivalAnonymousErrorPages`, `TestFestivalAdminAndFallback`,
`TestFestivalAdminAndFallbackRealRedis` with isolated Redis and
`TestFestivalIngressRejectsLegacyPortal`. Verify every opt-in browser
scenario actually ran. Compare all three themes at the Master and each selected
entry with a cold cache, on return after suspension and under combined
resource failure. Record submission, publication, receipt and visible change
separately. Preserve screen-level traces from before each transition through
three seconds of stability, including all gaps and unresolved frames.
Rendered pixels, interaction and fresh animated frames require separate
checks. A missed frame or unavailable device remains an evidence gap.

This review branch starts at Plain `3d483a7270564f594ba474aaf0f400430a8a7bcb`.
Account, storage, fault and playback cases below use isolated test data.
A separate authorized pre-release deployment used a new database and a
dedicated Compose project. Its public HTTPS checks cover only the portal,
rendering and anonymous access boundaries. The production application and
its data were untouched.
The [preview](evidence/scene/preview.md) used an earlier build. The
[review bundle](evidence/scene/candidate.md) remained on development
equipment. No merge, release tag or production rollout was performed.

The matrix records 22 passes and 10 partial results. The evidence
applies to the tested cases. A result in one topology or UI
mode does not imply that every permutation was tested.

## Reproduction and evidence sources

1. Run [the source and Go jobs](../CONTRIBUTING.md#local-checks) on a clean
   checkout. Use disposable Redis and both Compose configurations. The
   Linux runs used Go 1.26.12, Redis 7.4.11 and Compose 2.40.3. Keep
   `FRONTIERCLOUD_TEST_REDIS_URL` restricted to the temporary database.
   Run `go mod verify`, `go mod tidy -diff` and `go vet ./...`. The full run
   passed 734 top-level tests in 37 packages and skipped 20.
   The source job ran 162 Python tests with three skips and 36 Node tests. Additional
   opt-in fixtures passed the native HTTP suite, Compose log rotation and
   real Nginx access-log checks. The Nginx log capture used a loopback-only
   container with networking disabled because the lab had no default bridge.
   A separate race-enabled run covered selected account, ingress, recording, catalog
   and renderer cases in four packages. Normal tests skip browser drivers
   without opt-in flags. The default skips include certificate fixtures,
   privileged packet and firewall tests, a subprocess helper, and the two
   browser entry points. Running the latter separately does not establish
   public certificate issuance or host firewall coverage.
2. Run the [identity and migration tests](public-authentication.md),
   [browser checks](portal-browser.md) and [renderer tests](festival-renderer.md).
   The identity browser fixture uses loopback TLS, the actual public proxy
   and verifier, an in-process peer signer, SQLite and isolated Redis. Its
   browser reads a rendered QR via a QR decoder and computes TOTP independently.
   The browser on the Linux Compose network uses its own trusted test CA,
   HTTPS, real Nginx, a synthetic CAPTCHA answer supplied by the parent,
   a test-only OTP client, and silent media. Its microphone is simulated.
3. For the direct browser checks use the same Node/Playwright installation
   as the portal tests. The two server processes are represented by separate
   TLS listeners and a paired in-process Go transport. No external DNS is
   involved. The test harness seeds one fully authenticated synthetic user.

```sh
mkdir -p .cache
ffmpeg -loglevel error -f lavfi -i anullsrc=r=44100:cl=stereo -t 90 \
  -c:a libmp3lame -b:a 128k -y .cache/test.mp3
export FC_TEST_SILENCE_MP3="$PWD/.cache/test.mp3" FC_TEST_PUBLIC_ENTRY=1
go test -v -count=1 -run 'TestDirectInChromium|TestCandidateControlHTTPRequiresPairAndDoesNotSelect|TestRecordingClusterPrimaryDirectRelayRangeFinalizeOfflineDeleteAndTokenReplay' ./internal/httpapi
```

4. On a disposable Linux Docker host run these from a clean checkout with
   Bash, FFmpeg, NSS tools, OpenSSL, Chromium and Python Playwright. Use the
   repository's certificate and OTP test binaries or let the script build
   them. Each invocation creates a fresh project. The browser CA and hosts
   file exist only within the fixture. Test services have no public listener
   or host firewall privileges. On the development host the default Docker
   address pool was exhausted. The lab copies used distinct unused private
   subnets for their internal bridges. Acquisition used host networking for
   build dependencies only. Offline kit compilation ran with build network
   `none`. The test labels used snapshot IDs, never release tags.

```sh
bash scripts/test-browser-security.sh
FRONTIERCLOUD_TEST_STORAGE_FLEET=1 bash scripts/test-browser-security.sh
FRONTIERCLOUD_TEST_AUDIO_QUEUE=1 bash scripts/test-browser-security.sh
```

5. Review [schema conversion and rollback](../migrations/README.md),
   [access and revocation](public-auth-portal.md),
   [the playback and role checks](portal-browser.md) and
   [current scene checks](evidence/scene/candidate.md) together. The screenshot
   comparison uses isolated templates and synthetic account data. The
   generated media, recordings and private fixture credentials do not ship.

## Image builds

The [digest and test record](evidence/portal/compose.json) contains the
matched file hashes, browser checks and default Go test skips.
The development host built `b1fd60c` with `scripts/build-fixture-images.sh`
and independently with the [offline kit](../README.md#offline-build).
Only documentation, tests and evidence changed after that application
snapshot. Both Go builds ran the package tests. The offline job first
prepared the inputs online, then used a disabled build network. SHA-256
comparisons across build paths covered Web, its host security executable,
Nginx, the TLS helper, the manifest and all eight scene assets. Each matched.
The Web and Nginx images also contained the same scene bytes as the
Chromium fixture.

The offline launch used the generated Compose model and its local Web,
Nginx, Redis and STUN images with `--pull never --no-build`. A disposable
copy of the HTTPS test driver used the kit's 64-digit source digest and
image names in place of the Git-based fixture labels. Its internal bridges
had explicit unused subnets. The isolation checks, fixture CA, simulated
port monitor and browser assertions were retained. This run checked
account access, anonymous denials, static asset digests, video seeking,
audio ranges and transitions, recording, downloads, maintenance, headers
and disabled cold and hot visits. The normal build also ran the separate
four-owner and queue tests above. No service used the host firewall or
published a public test port in these runs.

## Acceptance matrix

**Pass** means the listed assertions ran. **Partial** identifies a missing
part of the requested scenario even when the tested assertions passed.
Test names below are Go functions unless a script is named. The detailed
appendices distinguish backend, browser and simulated fault checks.

| ID | Result | Action, observation and boundary |
| --- | --- | --- |
| A01 | Pass | `TestPortalInChromium` focused, hovered and touched the anonymous home. No protected preload occurred. Two activations shared one status decision and retained the requested target. |
| A02 | Pass | `TestPortalRejectsAnonymousAndPartialRequestsBeforeLookup` checked direct category, lyrics, karaoke and account URLs, raw templates, repeated parameters, external and admin targets. Protected navigation returned 303. The Compose browser checked aliases at Nginx. |
| A03 | Pass | The same fixture checked private APIs before lookup with no cookie, a flow and an admin cookie, including conditional requests. A real password-only login could not read the catalog. HTTPS GET and HEAD with Range returned 401 without entity headers. Recording and playback denials are separate HTTP tests. |
| A04 | Pass | `TestPlain16ExistingUserEnrollmentAndOfflineRollbackRealRedis` exercised an existing account. The portal browser registered without a session, reloaded a binding, confirmed its QR and logged in again without displaying a seed. |
| A05 | Pass | `TestPublicFlowConcurrentBindingVerificationAndRevocation` and `TestPublicFlowResetRacesOldPassword` exercised competing proofs and an old login across reset. The store admitted one winner. Expired or invalidated challenges could not issue sessions. |
| A06 | Partial | `TestPublicHumanChallengeScopeRefreshAndSingleConsumption` and the real Redis account tests covered scoped challenges, refresh, consumption, throttles and outages. Simultaneous first visits shared a flow on Edge. `TestKaraokeRegistrationQuotaConcurrencyPasswordAndDurableDeletion` exercised 16 simultaneous registrations from one test IP on a fixed day. It observed exactly three successes and a failure counter capped at 20. In `TestPublicIndependentAccountsAtOneAddress` the fourth registration received 429, created no account and left two users able to sign in. No carrier gateway or day-long observation. |
| A07 | Pass | The three `TestRecordingPlainLyricsHTTP` variants swapped request headers and cookies across users, including a matching foreign pair. They saw 403, no reservation or quota change and the valid owner's data remained available. |
| A08 | Partial | Chromium played Local, Direct and Relay media. Two owners of each remote mode covered cold and offline recovery with exact ranges. An independent unauthenticated browser received 401 on a copied Direct URL before the owner logged out. The selected peer served Master Relay and Master Direct GET 206, HEAD 200 and denied the copied final URL in a second browser context. Two additional remote owners passed [selected entry playback checks](#browser-delivery-through-a-selected-entry). Through both the Master and the selected entry, a paired Direct recording owner accepted a synthetic PUT, finalized it, served a HEAD, exact 206 bytes and an attachment download, and accepted deletion. Both copied final links returned 401 before deletion. This transfer check used opaque bytes without a microphone or audio decoding. The full four-owner fleet was not repeated through a live secondary public entry. |
| A09 | Partial | `TestDirectInChromium` replayed GET and HEAD after logout and saw 401. Entry reselection killed the previous binding. A real two-account history test checked both directions. Revocation while waiting for worker activation was reproduced with deferred JavaScript promises. Native BFCache retention was unavailable. Already delivered bytes cannot be recalled. |
| A10 | Pass | `TestPublicRecoveryRequiresTwoProofsRotatesAndNeverSignsIn` and `TestPublicAssistedRecoveryBanLockAndLostKey` exercised lost factor, password recovery, proof reuse and insufficient evidence. The browser had to rebind and log in again. Operator identity verification remains a human responsibility. |
| A11 | Pass | `TestHandoffHTTPDirectManagementAndAuthenticatedIngress`, `TestIngressRecoveryUsesActualAdminAuthentication` and the portal browser tested role boundaries. Admin remained signed in after public revocation. Admin-only profile and public-only management calls failed. |
| A12 | Partial | The expiry/cache-outage and recording-offline tests separated identity from storage. Three offline rehearsals used the baseline's 81 matching DDL statements, converted a synthetic stopped copy, logged in on generation 17, closed it and reopened 16 read-only. Integrity and original bytes matched. No real pre-release snapshot, full cluster rollback or host restart. |
| U01 | Partial | See the before/after template captures and HTTPS UI regression. Covers navigation, media, lyrics, karaoke, administration and queue behavior. Existing screens use no renderer bootstrap. No physical gesture or pixel test across all devices. |
| U02 | Pass | Two independent users switched on one origin. Back and forward exposed only the current profile and directory scope. A suspended document missing a notification was also simulated. |
| U03 | Partial | Both themes were exercised with login, registration, binding and profile. QR decoding and a spaced six-digit code passed. The Linux headless fixture pasted an OTP using Ctrl+V. Error, recovery, loading and narrow keyboard states also have renderer fixtures. No physical authenticator camera or phone keyboard. |
| U04 | Pass | Both full scenes and detail views were reviewed alongside standalone canvas captures of the 180-second animation loops. See the unoccluded views and material crops. The full resolution and compact recordings use the same shader timeline. Playback capture time can exceed shader time on a slow device. |
| U05 | Pass | Anonymous and authenticated display paths exercised switching, pause, Esc, denied fullscreen, cross-tab logout-all and return. No account form was exposed during presentation. A returning signed-out user had to authenticate again. |
| U06 | Pass | Edge loaded both real WASM modules through the portal and signed ingress. The private Nginx fixture verified manifest and every asset digest, WASM MIME, disabled aliases, version rejection and CSP. Both Docker build targets use the same frozen assets. |
| U07 | Pass | `scripts/festival-acceptance.cjs` exercised missing Worker or GPU, context loss and restoration, stalled requests, broken WASM and stills, reduced motion and fallback. With Worker unavailable, one failed script load followed by a manual retry restored animation and retained the input. Firefox selected stills without usable WebGL. No WebGPU dependency. |
| U08 | Partial | See [software rendering](evidence/scene/README.md), [native 4K rendering](evidence/scene/hardware.md) and [review build](evidence/scene/candidate.md) for separate timing and input measurements. No physical television or target display frame-rate certification. |
| R01 | Pass | `TestFestivalAdminAndFallback` started without configuration or a valid package. Corrupt state and disabled navigation stayed lightweight. Cold and repeated loads made zero festival requests. |
| R02 | Pass | The disabled portal completed registration, challenge, password, binding, recovery, profile and sign-out. Both entry points in both modes exercised recovery, wrong-password refusal, successful deletion, profile and login denial and administrative list checks. |
| R03 | Pass | A repeated write preserved the version. Concurrent saves returned 200 and 409. A new configuration reader reopened the committed revision and audit calls were checked. The fleet separately recreated Web while preserving node identities. |
| R04 | Pass | Admin tests denied anonymous, public-only, logged-out admin, non-authority and missing-CSRF writes. Public reads contained exactly two fields and set no cookie. The browser verified public and admin role separation. |
| R05 | Partial | Cold, warm, restored and disabled pages contained no scene requests or canvas after shutdown. Previous-version URLs failed. Persisted lifecycle events were simulated separately. OS GPU resource reclamation was not measured. |
| R06 | Pass | On the optimized bundle, disable retained focused input in 5,916 ms. An outstanding WASM request was retired in 15,726 ms. A real registration kept its current human challenge across theme changes. |
| R07 | Pass | Shutdown during authenticated presentation left a private return path. Simulated authority failure retired a fullscreen-denied display in 44,529 ms. Enter and Space each revealed the hidden controls without exposing the profile. No automatic return to the profile or session renewal. |
| R08 | Partial | Missing assets, bad versions, rejected writes, a simulated status outage and low-capability browser fallback were exercised. Ingress reselection and stale requests were checked separately from the browser failure cases. No multi-host network partition during a settings write. |
| P01 | Pass | Valid legacy verifiers, invalid credentials and malformed hashes were exercised. Only the second factor can finish login. The old verifier survives the stopped-copy procedure. |
| P02 | Pass | Concurrent normalized registration, enrollment and reset/login races ran three times each against disposable Redis. A stale password proof could not become a successful login. |
| P03 | Pass | Credential change, rebind, ban, unban, logout and retryable deletion were exercised in the [account tests](public-authentication.md). `TestStandaloneAccountDeletion` also closed and reopened the database mid-deletion and verified that the startup sweep cleared the account and its authentication row. `TestPublicFlowRevocationBetweenDeletionProofAndStage` covers a concurrent logout-all invalidating a deletion proof without revoking the replacement session. Reopening with the wrong factor key failed and restoring the matching key allowed login. |
| P04 | Partial | Public and admin responses, fixture output, stored verifier fields, renderer inputs and sanitized captures were reviewed. `TestPublicSyntheticBackupAndSerialization` found the expected verifier and sealed factor in a synthetic SQLite copy. Neither the database copy nor the account JSON contained the raw test password, factor seed, recovery codes, session token or CSRF value. No live backup, diagnostic archive or external log sink was used. The exclusion below is independent of these checks. |

## Explicitly excluded requirement

**Administrator access to a user's original registration password was not
implemented.** No plaintext password copy, reversible password store, lookup
or export was added. Reset, recovery and account administration cannot
satisfy that request. Treat it as excluded, never as a passing test.

## Playback cost

The measurements use a silent 90-second MP3, Windows Edge on loopback TLS,
a fresh browser per run and the same paired storage fixture. The baseline
was extracted from the stated commit. The baseline test harness omitted
V3-only session, worker, read-ahead and revocation assertions. No baseline
runtime code was patched. The clock starts immediately before setting the
native source and awaiting `play()`, after navigation and worker readiness.
Seek measures the `seeked` event at 66 seconds, which can already be buffered.
Restart assigns the same source again. This is distinct from selecting a
preloaded next track.

| Five runs per version, medians in ms | First play | Seek | Same source restart |
| --- | ---: | ---: | ---: |
| Interleaved baseline | 128.2 | 3.0 | 41.9 |
| Interleaved V3 | 156.8 | 3.3 | 18.1 |
| Earlier isolated baseline | 120.7 | 2.1 | 35.7 |
| Earlier isolated V3 | 110.4 | 2.0 | 14.7 |
| Concurrent rendering load, baseline batch | 155.1 | 2.4 | 40.7 |
| Concurrent rendering load, V3 batch | 264.0 | 4.1 | 32.8 |

The loaded V3 batch included one 1,073.8 ms first play. Scheduling and CPU
competition varied across runs. The interleaved V3 first-play range was
139.8–170.0 ms against 116.2–178.1 ms. These small samples cannot isolate
the cost of authentication, predict public WAN latency or establish a
speedup. The measured sequence included an explicit HEAD and a separate
101-byte Range. Owner GETs changed from three to two and CORS OPTIONS from
zero to three. Each newly admitted Direct transfer also requires one signed
owner-to-Master check. The 20-second page status poll and initial worker
registration are outside these timings. A warm same-page switch can
use already authorized bytes as shown in [the blocked-network player
fixture](portal-browser.md). Direct requires service workers and correct
CORS. These playback checks did not use public DNS, real CA issuance, NAT,
a vehicle browser or a multi-day run. The [public preview](evidence/scene/preview.md)
covers anonymous portal navigation and rendering only.

## Browser delivery through a selected entry

Another three Edge runs per path used the Direct browser command above
with `-count=3`. The [individual measurements](evidence/portal/delivery.json)
use generated silent MP3 files and disposable HTTPS origins.

| Path | First play (ms) | Seek (ms) | Same source restart (ms) |
| --- | ---: | ---: | ---: |
| Master to remote Direct | 78.5 | 2.2 | 9.5 |
| Selected entry to remote Direct | 74.1 | 1.2 | 7.9 |
| Selected entry to remote Relay | 73.4 | 1.3 | 8.5 |

Each run played the audio, reached 66 seconds, restarted, read HEAD 200
and compared bytes 4000 through 4100 from the 206 response to the source.
In a second context the copied URL returned 401 while the first was still
signed in. The selected entry used distinct paired Direct and Relay owners.
The Relay fixture emulated the Nginx internal redirect and invoked the
actual owner handler. The separate four-owner Compose run used real Nginx
with a Master entry. The browser checked the recording ID and byte count
in the upload receipt and required the matching ready state before reading.

The media fixture does not register the optional network observation route.
Several background POSTs to that route received 404 or were aborted during
ICE completion. The tested media transfers and recording operations completed.
`TestRealObservationThroughSignedTLSPublicIngress` exercises observation in
its own fixture. The medians here apply only to the listed paths. They cannot
be compared to the earlier baseline across different machine loads.
