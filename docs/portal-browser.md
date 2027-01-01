# Portal browser checks

The results below describe historical runs. For new candidates apply the
[current portal policy](public-auth-portal.md#operating-the-festival-switch)
and [renderer checks](festival-renderer.md) as well. Verify an open off page
adopts a new enable during preparation. Include a hidden page beyond the
55 second lease and an offline return. Confirm the first visible image,
private data clearance, interactive forms and resumed animation separately.
A browser screenshot, simulated lifecycle event or final DOM alone cannot
prove that no light frame appeared. Preserve independent screen capture and
compositor timing, including the first frame after restoration, when
reporting exposure counts.

## Reproduction

Use an isolated checkout, a fresh disposable Redis database and a local Chromium browser.
The browser checks use Node and Playwright as test tools. The shipped pages use native
JavaScript. The recorded run used Go 1.26.12, Node 26.15.1, Playwright 1.62.1,
Edge 159.0.4402.78 on Windows and Redis 7.4.11. The test does not require a
public hostname, an existing installation or operator credentials.

The following example uses Bash. Set `FRONTIERCLOUD_TEST_REDIS_URL` to a fresh
test database first. Set `FC_CHROME_EXECUTABLE` to the path of the local browser
or install Playwright's Chromium. Run from the repository root with Git history
including the baseline commit. Test dependencies can be installed separately
from the source tree.

```bash
npm install --prefix .cache/portal-tools --no-save --ignore-scripts \
  playwright@1.62.1 jsqr@1.4.0 pngjs@7.0.0 otpauth@9.4.1
export NODE_PATH="$PWD/.cache/portal-tools/node_modules"
export FC_PORTAL_EVIDENCE="$PWD/.cache/portal-browser"
export FC_PORTAL_BROWSER=1
sh festival/build.sh
node tests/portal_paint_browser.mjs
go test -count=1 -v -run '^TestPortalInChromium$' ./internal/httpapi
node tests/portal_visual_compare.mjs
node tests/portal_privacy_browser.mjs
node tests/public_session_smoke.mjs
node tests/public_admin_handoff_browser.mjs
```

The optional first-paint check uses Playwright, pngjs and the configured
Chromium executable. It splits the authentication HTML response and blocks
external styles, scripts and renderer requests. Its CDP trace and changed
frames support first-paint diagnosis. They do not measure physical refreshes,
compositor gaps or old snapshots outside the browser.

The scene build requires the repository Rust toolchain and its
`wasm32-unknown-unknown` target. A run without a verified scene bundle
exercises the lightweight portal and rejected enable action only. Require the
public ingress checks in the verbose test output when testing the complete build.
Remove the disposable Redis database after use. Rate counters can survive a run.

The [optional scenarios](../tests/portal_scenarios.mjs) use the same TLS
fixture. Run each command with a fresh disposable Redis database, the
verified scene pack and `FC_PORTAL_BROWSER=1` as above. The UHD check also
requires WebGL 2 and a browser supporting the Fullscreen API.

Use the registration policy scenario to exercise the Master AdminGUI
and the selected public ingress. It creates three disposable accounts
and uses a separate administrator context. Confirm password-only access,
voluntary enrollment, rejection of the earlier session on the other
origin, password changes, deletion and the default mandatory flow.
Do not point this fixture at a deployed account service.

Use `session-reopen` to check persistent login through the selected ingress.
The scenario enrolls a disposable account, closes the browser and starts
a new process with the same temporary profile. Check access to music and
the same account without another login, renewed expiry on both cookies,
denial in a separate profile and denial after signing out and restarting.
This covers browser restarts without waiting 90 days or testing vehicle
storage policies.

```bash
FC_PORTAL_SCENARIO=session-reopen go test -count=1 -v -run '^TestPortalInChromium$' ./internal/httpapi
FC_PORTAL_SCENARIO=registration-policy go test -count=1 -v -run '^TestPortalInChromium$' ./internal/httpapi
FC_PORTAL_SCENARIO=deletion go test -count=1 -v -run '^TestPortalInChromium$' ./internal/httpapi
FC_PORTAL_SCENARIO=deletion-inverse go test -count=1 -v -run '^TestPortalInChromium$' ./internal/httpapi
FC_PORTAL_SCENARIO=deletion-pending go test -count=1 -v -run '^TestPortalInChromium$' ./internal/httpapi
FC_PORTAL_SCENARIO=uhd go test -count=1 -v -run '^TestPortalInChromium$' ./internal/httpapi
```

## Isolation and evidence

[The Go fixture](../internal/httpapi/portal_browser_test.go) creates temporary
SQLite, media and secret directories and two loopback HTTPS listeners. The
selected public ingress uses a fixture peer identity, lease and TLS termination
with the actual proxy and verifier. Chromium maps the two reserved test names to
these listeners. Only the ephemeral browser ignores the fixture certificates.
The test process supplies the synthetic administrator key and CAPTCHA answers
over private pipes. The QR decoder reads the actual rendered pixels in memory.
Recovery codes, TOTP seeds and raw QR images are excluded from saved captures.

[The browser driver](../tests/portal_browser.mjs) exercised the following paths.

- Anonymous home focus, touch, hover and two activations caused no idle catalog
  reads and one coalesced decision. Login kept the last requested destination.
- Two initial login tabs in a fresh browser context received the same
  pre-session CSRF value. Web Locks serialize the first same-origin flow
  requests, allowing the browser to send the latest HttpOnly flow cookie.
  Browsers without Web Locks can receive a changed-session error during
  simultaneous sign-in and must retry from a new form.
- Registration refreshed the challenge, rejected mismatched passwords, and
  required a separate login. Refresh during enrollment retained the same seed.
  A protected catalog request before factor confirmation returned 401.
- The first factor binding used a rendered QR and an authenticator code.
  Login on the bound account did not reveal the seed. The player service worker
  controlled the directory. Returning from the profile restored the directory.
- Logout invalidated a second tab. A different user then registered, bound a
  factor and signed in on the same origin. Back and forward navigation in the
  original tab showed the new profile and protected directory scope. The old
  playback snapshot was unavailable. A DOM observer checked for stale content
  through the transition.
- Recovery used a one-time recovery code with the password,
  required enrollment and full sign-in again, then a password change ended the session.
- The administrator used the existing hidden entry, inspected public account
  state and audit events, and revoked public access while remaining signed in.
  The renderer control saved a revision and read back the authoritative state.
  A simultaneous editor with an earlier revision received HTTP 409 and
  refreshed its view without overwriting the newer setting.
- Switching themes through authenticated public ingress preserved registration
  input and the active CAPTCHA. Both scenes painted during login, registration,
  binding and account display. A second tab signed out every device during
  dinner. The display remained anonymous and issued no account requests.
  Returning required the password and a fresh authenticator code. A separate
  remote shutdown during dinner removed the canvas without restoring private
  content until the explicit return action.
- Cold and repeated lightweight page loads, including the reload after shutdown,
  had no scene asset requests. The separate session smoke test orders stale
  responses around history restoration, a changed identity and a service outage.

### Deletion parity

Two independent fixtures exercised all four combinations. The first
checked the lightweight Master and themed public ingress. The second
checked the lightweight ingress and themed Master. Each case registered a separate account, solved the image challenge, bound a
scanned authenticator, signed out, recovered with a single-use code, bound
a new authenticator and completed password and TOTP sign-in. Each profile
showed the recording and quota warning before deletion.

A wrong password returned HTTP 400 and left the profile accessible. A
confirmed request with the correct password and a fresh TOTP cleared the
session cookie. Profile access and subsequent sign-in returned HTTP 401.
The administrator's filtered user list no longer contained the deleted accounts,
including accounts pending deletion. These users had no recordings, so
this run does not demonstrate cleanup of stored media.

The separate `deletion-pending` scenario gives each disposable account a
synthetic charge of 4096 bytes without recording rows. It exercises the
lightweight Master and the themed ingress. Both must display the one-time
pending receipt, clear the session, deny profile access and block sign-in.
The administrator must still see each account in `deleting` with the
original charge. This scenario preserves the discrepancy for inspection.

### UHD portal and fullscreen dinner

The optional UHD scenario used a 3840 × 2160 headless Edge viewport at
device scale factor 1. The active scene used a worker in both themes. The
canvas client size, reported renderer resolution and saved JPEG dimensions
were all 3840 × 2160 on the anonymous sign-in screen and in fullscreen
dinner mode. Keyboard focus moved from username to password. Pause, resume,
idle controls and the return action worked. Quality stays fixed. Dinner had an empty
account panel and issued no account requests.

The first diagnostic attempt received only the initial counter report
during a 40-second wait on a busy development machine. Subsequent reports
arrive at 90-frame intervals. To verify motion independently, the recorded
check samples a 1410 × 1150 scene region away from controls after the
initial fade and checks for pixel changes between captures. All four views passed. This establishes motion
and rendering size. Sustained frame rate, physical 4K output, TV input
latency and color fidelity remain unverified.

### History and simulated restoration

Playwright's default BFCache disable flag was removed. Edge still reported
`pageshow.persisted=false` on profile and directory history navigation. Its
reported reasons included `response-cache-control-no-store` and
`response-cache-control-no-store-with-js-network-request`. The observed history
navigation therefore exercised fresh loads. Production cache headers were unchanged.

To exercise the cached-document branch separately, the browser test also
dispatched persisted page transitions on two real authenticated documents,
froze them through Chromium's lifecycle API and suppressed live account
broadcasts in these tabs only. After switching users it resumed each document
and checked the visible DOM, profile and directory scope using actual server
responses. This simulates a missed notification during suspension. Native
BFCache retention of protected documents remains unverified.

[The privacy fixture](../tests/portal_privacy_browser.mjs) uses synthetic HTTP
responses and visibility events in Chromium with Web Locks unavailable.
Retry after an expired or changed pre-session fetched a new form without
replaying the old submission. Hidden account panels and initial
recovery codes were absent from the document. Returning required a fresh matching
session check. A temporary outage left codes hidden until a successful retry,
and revocation removed them. A delayed operator grant after a tab change could
not appear in another operation's dialog.

| Master lightweight login | AdminGUI renderer |
| --- | --- |
| ![Lightweight login](evidence/portal/light-login.png) | ![Renderer setting](evidence/portal/admin-renderer.png) |

| Public ingress with Christmas enabled | Public ingress with Spring Festival enabled |
| --- | --- |
| ![Christmas login](evidence/portal/christmas-login.jpg) | ![Spring Festival login](evidence/portal/spring-login.jpg) |

The following captures use the public ingress and synthetic identities.
The test masks the name, human challenge, enrollment QR and manual key
before writing screenshots. QR decoding occurs independently in memory.

| Step | Christmas | Spring Festival |
| --- | --- | --- |
| Registration | [Form](evidence/portal/christmas-register.png) | [Form](evidence/portal/spring-register.png) |
| Authenticator binding | [Masked challenge](evidence/portal/christmas-bind.png) | [Masked challenge](evidence/portal/spring-bind.png) |
| Profile | [Personal center](evidence/portal/christmas-account.png) | [Personal center](evidence/portal/spring-account.png) |

## Layout comparison

[The visual fixture](../tests/portal_visual_compare.mjs) loads the templates,
styles and scripts from `3d483a7270564f594ba474aaf0f400430a8a7bcb` and the
working tree against identical synthetic responses at 375 × 812 and 1440 × 900.
The homepage and standalone lyrics matched pixel for pixel at both sizes.
The music and video directories and players and the karaoke screen had one
reachable personal link. The homepage, lyrics and AdminGUI had none.

| Music directory before | Music directory after |
| --- | --- |
| ![Baseline directory](evidence/portal/before-music-375.png) | ![Directory with account access](evidence/portal/after-music-375.png) |

Layout captures use a synthetic account, a directory entry, empty player lists
and disabled service workers. They show control placement. They do not establish
media playback, recording, administrator authorization or full visual equality of
the other pages. The integration run uses TLS test servers and synthetic data.
It does not verify public DNS or certificates, physical touchscreens, microphones,
hardware picture-in-picture, a camera scan, real internet paths or multi-day operation.

## Player read-ahead

Run the deterministic player checks and silent audio fixture separately.

```bash
node tests/player_cache_smoke.mjs
node tests/audio_continuous_stream_smoke.mjs
for scenario in warm-switch expiry rapid direct catalog-refresh visibility; do
  node tests/audio_continuous_browser.mjs --silent --browser "$FC_CHROME_EXECUTABLE" "--$scenario"
done
```

The synthetic HTTP server returned `Cache-Control: private, no-store` and an
explicit `X-Media-Read-Ahead: 300` on eligible full reads. The browser kept
the current and next file in this page only, sharing a 32 MiB budget. A
successful same-scope status check every 20 seconds refreshes the local
authorization proof. A cookie change, uncertain authorization, a proof age
of 25 seconds or more, or expired read-ahead permission prevents reuse.
A new media request is independently authorized. A visibility restore
discards speculative buffers while the session is rechecked. During a
simulated visibility change the player continued for at least 300 milliseconds
behind the covered page while the fixture withheld the status response.
The same media element remained active after the matching proof arrived.

On one Edge run, two initial reads sufficed for next, previous and playlist
selection and a distant seek to 130 seconds. The fixture blocked any further
media requests. Measured time to the `playing` event was 15.4, 12.7 and
10.4 milliseconds respectively. This measures a local browser event with
silent MP3 fixtures. Hardware audio latency and vehicle performance remain
unverified. The shortened three-second grant led to fresh requests on
expiry. Rapid selection, catalog replacement and a simulated cross-origin
disconnect with byte-range recovery also passed. This separate player fixture
uses a synthetic session and disables service workers. It cannot establish
real holder-proof delivery or production behavior.
