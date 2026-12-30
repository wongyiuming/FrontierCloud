# Optional festival renderer

## Operating the portal

The Master initializes a new installation with an explicit disabled choice
at revision zero. Only a current, trusted disabled choice outside preparation
permits the lightweight interface. This rule applies on `/auth`,
`/auth/register`, `/auth/2fa`, `/auth/recover` and `/account`. It includes
loading, errors, retries and all account steps. Other pages keep their own
design. Authentication and access checks remain independent of animation.
See the [access policy](public-auth-portal.md) and
[status contract](../protocol/v2/specification.md#portal-rendering).

All four scenes are available year-round when the administrator enables
the renderer. The server selects `christmas` in December and `spring`
otherwise. Before parsing the body, an inline script checks the local
preference `portal.festival.theme`. If storage is unavailable or the value
is missing or unrecognized, the server choice stands.

| Button | Preference | Full-size first frame |
| --- | --- | --- |
| `极光圣诞` | `christmas` | [Spruce under the aurora](../festival/assets/christmas.webp) |
| `冰晶圣诞` | `ice` | [Crystal fir](../festival/assets/ice.webp) |
| `锦鲤新春` | `spring` | [Koi lantern](../festival/assets/spring.webp) |
| `新春庄园` | `courtyard` | [New Year courtyard](../festival/assets/courtyard.webp) |

Selecting another theme decodes its matching still before updating the
scene and controls. The renderer releases the previous scene. It requests
the optional full-size poster and WebAssembly module only for the selected
theme. The preference cannot enable or disable the site setting.

On login, registration or account pages, the display button removes the
private panel immediately. The browser can retain the previous form in
its compositor across animation callbacks. Request fullscreen only after
the Element Timing API reports a paint of the new return label. Leaving
display mode, hiding the controls or page, or losing the enabled state
cancels the pending request. If paint confirmation is unavailable or the
browser refuses fullscreen, the scene fills the
viewport. A pending security step can suppress this button. There is no
sound, media request or user-identifying scene state. Move the pointer, tap
or use a key to reveal controls after three seconds of inactivity. Pause,
resume or select another theme there. Hidden controls relinquish focus so
waking them with Enter or Space cannot activate the return button. Escape leaves
browser fullscreen. The private form stays removed until the operator
chooses to return and the portal checks the session again. On a display
connected to a projector, disconnect it before returning to the portal.

In display mode the document background owns the embedded theme poster.
This keeps the poster visible when leaving fullscreen resizes the viewport
and invalidates the scene layers. The regular form layout uses its own
cropped poster instead. Turning the renderer off clears both backgrounds.

### First frame and authority

At startup, Web loads `static/media/portal.html`, `static/css/portal.css`,
`static/js/portal-shell.js` and four pinned 1920 × 1080 scene exports.
It rejects an incompatible template or a missing or mismatched core poster.
The HTML carries the mode, revision, theme, critical CSS, all four WebP data
URLs and a small configuration client. This includes disabled documents
so a previously open tab can cover the old controls before enable commits.
Only `data-mode="off"` selects the lightweight palette. No separate
stylesheet, manifest, external poster, script download or GPU startup
is required to select the themed layout. The native form and its error
messages share the theme. The posters contain no forms or private data.

Portal responses use `no-store`, a fresh CSP nonce for scripts and styles,
and integrity digests for deferred scripts. The portal permits WASM
compilation so a disabled page can later start an engine in place. While
disabled it requests no optional package, starts no Worker and creates no
graphics context. A selected public ingress checks `X-Fc-Portal: 2` on
successful page and status responses and preserves the page's CSP.
On a failed upstream connection or incompatible successful page response,
the configured ingress serves a local anonymous themed 503 view. This
handler has no account services or authority to change the choice.
An incompatible status response fails verification.

| Master state | What the page does |
| --- | --- |
| Trusted and enabled | Show the themed scene and controls immediately. Start animation only after confirming the current revision and verifying the optional package. |
| Enabled with damaged or unavailable assets | Keep the themed form usable over the matching core still. Recheck package availability automatically. |
| Initially untrusted | Show a themed, anonymous status page with retry. Defer account startup and animation pending confirmation. |
| Already enabled, then verification fails | Stop active rendering, retain the non-sensitive scene and themed controls, and retry. Session checks continue under their own policy. |
| Preparing to enable | Show the themed page under the previous revision. Wait for the committed choice before starting the engine. |
| Confirmed disabled | Release the optional renderer and its retry tasks. In display mode retain only a safe return action, with the account view still removed. |

Keep `.festival-renderer.json` and `.festival-renderer.sha256` with the
matching Master backup and audit history. On first read the Master checks
the latest recorded change before adopting an existing unmarked choice
or persisting revision zero. A missing settings file with a surviving
checkpoint, a mismatched pair, an older revision than the recorded change
or an unreadable configuration leaves the choice unknown. Stop writes and
restore a verified matching snapshot. Never delete the records to force
the initial default.

### Live changes and restoration

The configuration client reads `GET /api/v1/media/festival-renderer` without
credentials or cache reuse. The administrator's saved choice, its trust,
the revision and package health are separate signals. The administrative
`effective` flag reports eligibility to serve the package. Only the device
can establish whether it has drawn a new frame.

* While disabled, visible pages check again after one second. A disabled
  confirmation expires 2.5 seconds after request start. The initial HTML
  uses navigation time. On expiry the page moves to the themed status
  view. The Master announces preparation for 3.5 seconds before committing
  an enable. It then rechecks identity, administrator access, the prior
  choice and the package digest. Concurrent or stale saves return 409.
* With a healthy enabled package, the next check follows after 15 seconds.
  Status requests time out after 6.5 seconds when enabled and 1.5 seconds
  otherwise.
  An enabled confirmation allows at most 55 seconds from request start.
  Verification failures suspend drawing and schedule retries with delays
  from one to 15 seconds. A confirmed enabled choice with unavailable
  assets uses a one-second check interval.
* Hiding or freezing cancels pending checks, invalidates timers and
  suspends the drawing instance. A hidden lightweight page switches to
  the themed status view. An enabled page keeps its still, selected theme,
  pause and display choices. Visibility restoration, persisted history
  return, resume, focus and restored connectivity trigger checks with at
  most one request in flight. A superseded timer or request cannot revoke a
  newer confirmation. Changed revisions and manifest digests retire the
  optional package while the core scene remains available.
* The authentication client manages its own session checks and sensitive
  DOM. Changing the scene does not submit a form. In display mode the form
  stays removed through a lost connection, session change or fullscreen
  exit. Explicit return starts a new portal check.

Preparation allows reachable pages to transition before commit. It cannot
acknowledge every screen. A frozen process or an operating system restoring
an old snapshot can display pixels before script runs. Count any observed
lightweight exposure after enable as a failure, including such snapshots.

## Art direction and sources

The following work was studied for composition and materials before
implementation. The links are references only. No page, photograph, model,
pattern, logo or other external file from them is used by the renderer.

| Study | Original interpretation |
| --- | --- |
| [WrapPlay, Aurora Noël](https://wrapplay.com/) | The current default green spruce, faceted gold star, warm spiral and snowy alpine skyline set the final Christmas direction. The portal has its own geometry, lighting and controls. |
| [Sam's Club seasonal gifts, Walmart China](https://www.walmart.cn/newsroom/1884.html) | A pair of gourd lamps, fine gilt edges and traditional knots turn the koi into a tabletop festival ornament. |
| [Galeries Lafayette Haussmann, Christmas under the dome](https://haussmann.galerieslafayette.com/en/fairy-christmas-in-paris/) | A single bright star above smaller decorations establishes the scale of the tree. |
| [Longwood Gardens, Stories Among the Stars](https://longwoodgardens.org/blog/2026-12-16/stories-among-stars) | Light sits at different depths in the branches. |
| [Palace Museum, restored lanterns](https://www.dpm.org.cn/show/248565.html) | Tiered supports and low pendants surround the silk lantern. |
| [Yuyuan lantern festival, Fosun](https://www.fosun.com/content/details46_4076.html) | A single large fish crosses the central gap. A smaller school follows a curved path behind the ornament. |
| [Zigong lantern festival, Ministry of Culture and Tourism](https://www.mct.gov.cn/wlbphone/wlbydd/xxfb/qglb/sc/202501/t20250122_958018.html) | Fretwork, blossoms and lantern outlines frame the edges. |
| [Mole Manor seasonal festivities, Xiaomi Games](https://game.xiaomi.com/viewpoint/1325603414_1643455083009_13) | Animal guests in festive jackets greet visitors at a snowy courtyard gate. |

### Christmas under the aurora

The star and the ring of wrapped presents frame a deep green crown against
three moving aurora ribbons, a crescent moon, layered blue ridges and
distant firs. Twenty-one staggered tiers carry curved boughs, needle
sprays, snow, glass baubles and a seven-turn strand of lights. A tilted
view separates the front and rear of the gift ring. Soft contact shadows
and the central pool of reflected light anchor the parcels in the snow.

The tree turns four times over three minutes while snow falls in separate
depth layers. Lights breathe in groups, with a rising crest every 45 seconds.
The two wider accents peak at 36 and 125 seconds. The photo cards, camera,
gesture controls and soundtrack of the reference site are outside this
portal. This composition supersedes the earlier greenhouse and train study.

### Crystal fir

Nine tiers of cut crystal branches turn above a frozen fjord. Separate
faces catch the aurora at different angles. Icicles, colored ornaments
and pairs of hanging chains follow the branch tips. Two intersecting
snowflakes keep the crown visible as the tree rotates.

### New Year koi lantern

The moon gate on a lacquered plinth holds a leaping silk koi above jade
waves, flanked by two gourd lamps, blossoms and red knots. A bridge and
distant towers sit behind the main display. Water catches a broken
reflection below it. Twenty-five samples along the spine shape the body
and overlapping scales each frame. Fins pick up a separate wave. Gold
edges distinguish vermilion folds from blue-green silk. Lanterns, tassels
and blossom respond to related wind phases with a lag at the tassels.

The school follows four broad orbits over three minutes. Short local
firework sequences include ascent, expansion, falling embers and quiet
intervals. The wider light accents peak at 54 and 138 seconds.

### New Year courtyard

A red panda and a white rabbit in Tang-style jackets greet visitors under
a tiled gate. Curved sleeves, embroidered edges and knotted fastenings
follow the figures as they move. Hand-drawn gold strokes form the pair
of vertical Spring Festival couplets and the horizontal greeting above
the gate. Lanterns light the snow and plum blossoms. Fireworks begin
after the opening frame and fade before the next cycle.

### Authorship and licensing

The mesh generators, seeded layout, animation, material programs, graphics
bridge, controls and CSS in `festival/` were created for this repository.
This change grants no new rights to third-party works. The four full-size
WebP images are exports from these same scenes at animation time zero.
The core stills are smaller copies of those exports. The test page
captures the canvas alone. No font, mesh library, texture atlas, audio or
video is distributed with the scene. The portal keeps its existing brand
and uses platform fonts. The only Rust package in the lockfile is the
project's own crate. The toolchain supplies [Rust's standard
library](https://github.com/rust-lang/rust/blob/1.85.1/COPYRIGHT),
distributed under its applicable upstream terms. Browser test tools are
build-time dependencies only.

## Rendering and limits

Rust compiles each theme separately. `init` constructs an indexed mesh,
partitions fixed geometry, moving geometry and highlights, and exports
the embedded shader sources. `frame` chooses the perspective framing for
the aspect ratio, form layout and display mode and evaluates a 180-second
timeline. Only the koi scene computes a spine pose. Each scene then
schedules the sky, depth-tested solids, translucent
shadows, lights and final composite. The transparent pass uses
premultiplied alpha so lights can add radiance while soft shadows
attenuate the background. The scene imports have no DOM, cookies,
URL, storage, authentication, microphone or camera access. The native JS
bridge binds WebGL 2 resources and uploads anonymous camera, time and
pose values. It uses a dedicated Worker and OffscreenCanvas where
available. A main-thread fallback yields between program builds and checks
the previous GPU fence without waiting before submitting further work.
The optional 4K poster can load during authentication startup. It joins
the scene only after successful decoding and a size check. Animation waits
for a ready portal panel, an error view or display mode. The embedded still
remains underneath the optional poster and canvas.

For a new or resized surface, the controller waits for two completed
samples with distinct shader times and increasing frame counts for the
current view. The WebGL bridge reads a scanline through the animated
subject into a `PIXEL_PACK_BUFFER` after the final pass. It polls a GPU fence
before checking for nonzero color and changed pixels. These samples contain
only scene data. After the first two samples it checks every 90 frames or
one second, whichever comes first. A stalled counter, empty buffer or late
message from an old view cannot certify a fresh frame. The samples measure
GPU output. They cannot establish what reached a physical display.

A cached color and depth target preserves occlusion when moving geometry
crosses the static background. The composite uses mip levels for halo detail
and a screen-space reflection for the water in the koi scene. Glass, silk and
reflection are stylized shading approximations. The projection is fixed
during playback. Portrait repositions the subject above the form, landscape
shifts it to the side and display mode recenters it. The render target
uses the display pixel ratio subject to the device texture, renderbuffer
and viewport limits in both orientations. The device still needs enough GPU memory for multiple color and
depth surfaces. One 4K RGBA8 surface alone occupies about 32 MiB.

Quality stays fixed at the native target within the stated limits.
A missed refresh never enables a lower quality or a permanent frame cap.
The GPU may miss refreshes, particularly with a software compositor.
The bloom pyramid ends at its last sampled level.
Time comes from animation timestamps with a 350 ms cap per frame to avoid
large jumps after stalls. A very slow device can therefore extend the
wall-clock duration of a cycle. Background suspension resets the clock
sample. No geometry is dropped to meet a frame-rate goal.

Reduced motion selects the corresponding static frame unless the operator
explicitly requests motion. Manual pause suspends motion checks. A zero-size
surface retires the canvas until layout provides space. When suspended,
the same package can resume from its last reported scene time.
The controller watches for progress within 12 seconds of startup or a
resize and within seven seconds during playback. If the Worker fails,
loses its context or stalls, the controller retires it and attempts a
fresh main-thread surface. A failed main-thread attempt retries after
1.5 seconds, doubling up to 30 seconds while permitted. A manual retry
can request an earlier attempt. If both the 4K poster and animation fail,
the core still and controls remain in place. Static frames stay static.

Implementation references include the [Rust browser target](https://doc.rust-lang.org/rustc/platform-support/wasm32-unknown-unknown.html),
[Rust WebGL example](https://wasm-bindgen.github.io/wasm-bindgen/examples/webgl.html),
[OffscreenCanvas](https://developer.mozilla.org/en-US/docs/Web/API/OffscreenCanvas),
[script policy](https://developer.mozilla.org/en-US/docs/Web/HTTP/Reference/Headers/Content-Security-Policy/script-src) and
[streaming compilation](https://developer.mozilla.org/en-US/docs/WebAssembly/Reference/JavaScript_interface/instantiateStreaming_static).
The small project-specific imports avoid a generated runtime.

## Reproduce the bundles

### Core stills

When the reviewed 3840 × 2160 scene exports change, regenerate their
core copies from the repository root using Playwright and a local
Chromium executable. With no scene arguments the script overwrites all
four core WebP files. Append one or more preference names to regenerate
only those scenes. Use a clean development checkout and review the
output before changing the pins.

```sh
FC_CHROME_EXECUTABLE=/path/to/chromium node scripts/portal-posters.cjs
sha256sum static/media/portal-*.webp
```

The script runs offline, checks the source dimensions and re-encodes
each 1920 × 1080 copy at WebP quality 0.90 with a limit below 340 KiB.
Browser encoders can produce different bytes. Verify each theme visually
and pin the reviewed SHA-256 digests in `internal/httpapi/portal.go`.
Check the resulting HTML against the public proxy's 8 MiB response limit.
These files ship in the core Web and Nginx builds separately from the
optional package. A normal build uses the committed copies unchanged.

### Optional animation package

Use Rust 1.85.1 with the wasm32 target installed, a POSIX shell and
GNU-compatible SHA-256 tools. The build script changes into its own
directory. An optional output argument must be absolute or relative to
`festival/`. Run the following from the checkout root.

```sh
rustup target add --toolchain 1.85.1 wasm32-unknown-unknown
for scene in christmas ice spring courtyard; do
  (cd festival && cargo test --locked --offline --features "$scene") || exit 1
done
sh festival/build.sh
sha256sum static/festival/manifest.json
docker build --target festival-builder -t portal-scene-check .
docker run --network none --rm portal-scene-check sha256sum /out/manifest.json
```

Cargo builds each of the four modules with the lockfile and network access disabled.
The initial Rust toolchain, target and Docker base images must be available
before an isolated build. The Web and Nginx build stages both run this script.
It checks each response against 8 MiB, then writes a version 2 manifest
of SHA-256 digests. The shell and server both reject the older self-starting
controller's version 1 manifest. The first 16 hex digits of a file digest identify its
URL version. The manifest itself has a digest, independent of the operator
revision. The live revision check always bypasses HTTP caches. After
confirmation, the browser can reuse the immutable, hash-addressed manifest.
It checks the full digest from public status before attaching the optional
stylesheet and controller with subresource integrity. The server verifies
the package and checks the digest of each response. Main-thread script
loading and WASM fetches also use integrity metadata.
The build includes the shared WebGL bridge in the worker script
to avoid a second blocking import. The main thread only needs the separate
bridge if the worker is unavailable. No generated WASM in a developer
checkout is an image build input.
A stale, missing or mismatched optional manifest leaves the themed form
available while the configuration client retries loading. Package startup
has an 18-second deadline and retries after delays of one to 15 seconds.

## Reproduce browser evidence

Use Node 22 with Playwright available in the test environment. Install its
Chromium and Firefox binaries using the Playwright CLI. The test commands accept an optional `EDGE` environment variable
with an executable path. They use isolated loopback pages, synthetic data
and local builds. They do not accept a remote target, access production,
save real credentials or upload their output. The optional video command
requires WebM/VP8 and MediaRecorder support.

```sh
node --test tests/festival_smoke.mjs
node scripts/festival-acceptance.cjs .cache/scene/evidence
node scripts/festival-acceptance.cjs .cache/scene/evidence --display
node scripts/festival-acceptance.cjs .cache/scene/firefox --firefox
node scripts/festival-acceptance.cjs .cache/scene/freeze --freeze
node scripts/festival-acceptance.cjs .cache/scene/background --background
node scripts/festival-acceptance.cjs .cache/scene/extended --freeze --extended
for scene in christmas ice spring courtyard; do
  node scripts/festival-browser.cjs .cache/scene/soak "$scene" 3670 || exit 1
  node scripts/festival-browser.cjs .cache/scene/short-run/steady "$scene" 160 || exit 1
  node scripts/festival-browser.cjs .cache/scene/short-run "$scene" 100 --churn || exit 1
done
node scripts/festival-capture.cjs .cache/scene/capture --record --compact
```

The acceptance script uses the shipped portal HTML, styles, JavaScript
and scene code against a deterministic account fixture. It saves loading,
failure and retry, login, registration, verification, recovery, account,
portrait, simulated keyboard and full display views. The separate display command reopens the scene
at 2560 by 1080 and 3840 by 2160 and waits for two changes in the rendered
output before saving the final images. This prevents a capture of a pending
resize on a slow software compositor. Real registration,
binding and authorization checks must run independently against an isolated
Master and selected ingress. The longevity script uses the same synthetic
portal fixture. It records a 30 second series of main document heap,
DOM node count, worker WASM memory reservation, draw timings, keyboard
dispatch and viewport size. It leaves and re-enters fullscreen around
each pair of theme changes every 20 samples. It finally disables the
renderer and verifies a scrubbed return state. The main-thread input
measurement includes Playwright transport time. The shorter churn runs
switch every four samples with a three second interval and request garbage
collection between switches to distinguish unreachable DOM objects from
retained state. The Firefox command checks the native fallback, controls,
typing, reduced motion and both disabled cache states.

The `--background` command exercises all four themes with delayed assets,
fullscreen, a real tab switch and an explicit site shutdown of the renderer.
It checks the first sampled compositor image on return and looks for new
animated frames. Capture gaps and physical screens need independent review.

The `--freeze` command switches tabs and forces Chromium's lifecycle state
through its debugging protocol. It checks for hidden, freeze and resume
events and waits 56 real seconds per login and account view in each theme.
With `--extended` the durations are 10, 54, 56, 90, 300 and 1,800 seconds
per view. This exercises browser suspension in a headless fixture.
Test OS sleep, lock screens, native history snapshots and discarded tabs
independently. Verify motion with advancing scene time and changed scene
pixels away from controls. Verify interaction separately.

To assess first-frame continuity, use anonymous or synthetic screens
and start continuous display capture before navigation or restoration.
Continue through at least three seconds of stable output. Compare against
the lightweight reference and each scene's reference for the same view.
Correlate screen timestamps with browser composition traces. Record
refresh and capture rates, gaps, frame counts, unexpected light controls,
missing scenes and blank or unstyled frames. For live changes record
submission, Master commit, client receipt and first visible change
separately. Treat missing samples as a coverage gap. A DOM trace, screenshot
or advancing GPU clock alone cannot prove zero exposed frames.

The capture script exports a 3840 by 2160 first frame per theme. Append
one or more preference names to capture a subset. Compare the output
with `festival/assets/*.webp` before replacing any of the four
reviewed fallbacks. Exact WebP bytes can vary by GPU and browser encoder.
With `--record`, it also records an uninterrupted silent 3840 by 2160 clip
per scene and observes the shader clock wrapping through zero. The
`--compact` option shown above uses 1280 by 720 for software recording
while preserving the original 4K first frames. The independent
[GPU measurements](evidence/scene/hardware.md) use the full-size profile. This
isolated canvas has no controls, account state or application content.
Recordings and the full raw images are local evidence, never runtime assets.

## Historical visual review

The linked measurements and screenshots describe earlier builds. The
previous client could hide its only scene, let the 55-second timer expire
while hidden and remove its own restoration listeners. Its initial markup
also showed the lightweight layout until the optional package arrived.
Earlier tests accepted a lightweight page after a verification failure or
loss of both optional rendering paths. Those expectations are superseded.
Repeat the recovery and first-frame checks for the candidate under review.

These previews use synthetic account fixtures. The material close-ups
come from the 3840 by 2160 WebGL frames at native scale before WebP
compression.
See the [earlier candidate checks](evidence/scene/candidate.md), the
[initial measurements](evidence/scene/README.md), the
[public preview comparison](evidence/scene/preview.md) and
[form captures](portal-browser.md#history-and-simulated-restoration).

| View | Christmas | Spring |
| --- | --- | --- |
| Login | ![Christmas portal](evidence/scene/christmas-login.webp) | ![Spring portal](evidence/scene/spring-login.webp) |
| Full display | ![Spruce under the aurora](evidence/scene/christmas-screen.webp) | ![Koi lantern](evidence/scene/spring-screen.webp) |
| Material crop | ![Lights, baubles and fir needles](evidence/scene/christmas-detail.webp) | ![Layered scales and silk fins](evidence/scene/spring-detail.webp) |
| Portrait | ![Christmas mobile](evidence/scene/christmas-mobile.webp) | ![Spring mobile](evidence/scene/spring-mobile.webp) |
