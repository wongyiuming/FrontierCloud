# Optional festival renderer

## Operating the portal

The light HTML portal is the default. An authorized operator can enable the
decoration for the site. A fresh portal navigation then mounts the selected
theme next to the normal forms. The theme buttons work all year. The first
visit prefers the aurora in December and the koi lantern otherwise.
A local preference stores only the name of the last manually selected theme.
See [the public portal contract](public-auth-portal.md) for the effective
setting, authority and authentication policy.

On login, registration or account pages, the display button requests
fullscreen in the click handler. If the browser refuses, the scene fills the
viewport. A pending security step can suppress this button. There is no
sound, media request or user-identifying scene state. Move the pointer, tap
or use a key to reveal controls after three seconds of inactivity. Pause,
resume or select another theme there. Hidden controls relinquish focus so
waking them with Enter or Space cannot activate the return button. Escape leaves
browser fullscreen. The private form stays removed until the operator
chooses to return and the portal checks the session again. On a display
connected to a projector, disconnect it before returning to the portal.

The enabled-only script checks the same-origin public revision without
credentials before startup and on visible restoration. It repeats after
15 seconds with a 6.5 second request deadline. A different or disabled
revision tears down the scene immediately on receipt. A failed check
never extends the 55 second lifetime of the last confirmation. Browser
suspension can defer callbacks. A hidden page hides and suspends its surface
and must reconfirm before resuming. An expired instance stays disarmed until
a new navigation. Disabled pages never poll or wake themselves. Disabling
while in display mode leaves a plain return button and no account view.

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

### Authorship and licensing

The mesh generators, seeded layout, animation, material programs, graphics
bridge, controls and CSS in `festival/` were created for this repository.
This change grants no new rights to third-party works. The two committed WebP images are
exports from these same scenes at animation time zero. The test page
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
the aspect ratio, form layout and display mode, evaluates a 180 second timeline and
the koi spine, then schedules the sky, depth-tested solids, translucent
shadows, lights and final composite. The transparent pass uses
premultiplied alpha so lights can add radiance while soft shadows
attenuate the background. The scene imports have no DOM, cookies,
URL, storage, authentication, microphone or camera access. The native JS
bridge binds WebGL 2 resources and uploads anonymous camera, time and
pose values. It uses a dedicated Worker and OffscreenCanvas where
available. A main-thread fallback yields between program builds and checks
the previous GPU fence without waiting before submitting further work.
The poster can load during authentication startup. Animated rendering waits
for the first usable portal panel or retry action. The worker waits for the initial or resized surface to finish drawing before
it tells the portal to transition away from the static frame.

A cached color and depth target preserves occlusion when moving geometry
crosses the static background. The composite uses mip levels for halo detail
and a screen-space reflection for the water in the spring scene. Glass, silk and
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
explicitly requests motion. A lost context reveals the same still. A
browser restoration event remounts only a current instance. A failed
renderer offers a manual retry. If neither the scene nor its fallback is
available the controls and decoration unload. Switching themes or leaving
the portal aborts downloads and retires the old canvas. Static frames are
fallbacks and are never animated.

Implementation references include the [Rust browser target](https://doc.rust-lang.org/rustc/platform-support/wasm32-unknown-unknown.html),
[Rust WebGL example](https://wasm-bindgen.github.io/wasm-bindgen/examples/webgl.html),
[OffscreenCanvas](https://developer.mozilla.org/en-US/docs/Web/API/OffscreenCanvas),
[script policy](https://developer.mozilla.org/en-US/docs/Web/HTTP/Reference/Headers/Content-Security-Policy/script-src) and
[streaming compilation](https://developer.mozilla.org/en-US/docs/WebAssembly/Reference/JavaScript_interface/instantiateStreaming_static).
The small project-specific imports avoid a generated runtime.

## Reproduce the bundles

Use Rust 1.85.1 with the wasm32 target installed, a POSIX shell and
GNU-compatible SHA-256 tools. The build script changes into its own
directory. An optional output argument must be absolute or relative to
`festival/`. Run the following from the checkout root.

```sh
rustup target add --toolchain 1.85.1 wasm32-unknown-unknown
(cd festival && cargo test --locked --offline --features christmas)
(cd festival && cargo test --locked --offline --features spring)
sh festival/build.sh
sha256sum static/festival/manifest.json
docker build --target festival-builder -t portal-scene-check .
docker run --network none --rm portal-scene-check sha256sum /out/manifest.json
```

Cargo builds both packages with the lockfile and network access disabled.
The initial Rust toolchain, target and Docker base images must be available
before an isolated build. The Web and Nginx build stages both run this script.
It checks each response against 8 MiB, then writes a versioned manifest
of SHA-256 digests. The first 16 hex digits of a file digest identify its
URL version. The manifest itself has a digest, independent of the operator
revision. The live revision check always bypasses HTTP caches. After
confirmation, the browser can reuse the immutable, hash-addressed manifest.
It verifies the digest before loading the selected poster alongside the
stylesheet. The build includes the shared WebGL bridge in the worker script
to avoid a second blocking import. The main thread only needs the separate
bridge if the worker is unavailable. No generated WASM in a developer
checkout is an image build input.
A stale, missing or mismatched optional manifest must leave authentication
available in light mode.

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
node scripts/festival-browser.cjs .cache/scene/soak christmas 3670
node scripts/festival-browser.cjs .cache/scene/soak spring 3670
node scripts/festival-browser.cjs .cache/scene/short-run/steady christmas 160
node scripts/festival-browser.cjs .cache/scene/short-run/steady spring 160
node scripts/festival-browser.cjs .cache/scene/short-run christmas 100 --churn
node scripts/festival-browser.cjs .cache/scene/short-run spring 100 --churn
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
Master and selected ingress. The longevity script isolates the renderer
with a minimal form. It records a 30 second series of main document heap,
DOM node count, worker WASM memory reservation, draw timings, keyboard
dispatch and viewport size. It leaves and re-enters fullscreen around
each pair of theme changes every 20 samples. It finally disables the
renderer and verifies a scrubbed return state. The main-thread input
measurement includes Playwright transport time. The shorter churn runs
switch every four samples with a three second interval and request garbage
collection between switches to distinguish unreachable DOM objects from
retained state. The Firefox command checks the native fallback, controls,
typing, reduced motion and both disabled cache states.

The capture script exports a 3840 by 2160 first frame per theme. Compare
the output with `festival/assets/*.webp` before replacing those two
reviewed fallbacks. Exact WebP bytes can vary by GPU and browser encoder.
With `--record`, it also records an uninterrupted silent 3840 by 2160 clip
per scene and observes the shader clock wrapping through zero. The
`--compact` option shown above uses 1280 by 720 for software recording
while preserving the original 4K first frames. The independent
[GPU measurements](evidence/scene/hardware.md) use the full-size profile. This
isolated canvas has no controls, account state or application content.
Recordings and the full raw images are local evidence, never runtime assets.

## Visual review

These previews use synthetic account fixtures. The material close-ups
come from the 3840 by 2160 WebGL frames at native scale before WebP
compression.
See the [latest browser checks](evidence/scene/candidate.md), the
[initial measurements](evidence/scene/README.md), the
[public preview comparison](evidence/scene/preview.md) and
[form captures](portal-browser.md#history-and-simulated-restoration).

| View | Christmas | Spring |
| --- | --- | --- |
| Login | ![Christmas portal](evidence/scene/christmas-login.webp) | ![Spring portal](evidence/scene/spring-login.webp) |
| Full display | ![Spruce under the aurora](evidence/scene/christmas-screen.webp) | ![Koi lantern](evidence/scene/spring-screen.webp) |
| Material crop | ![Lights, baubles and fir needles](evidence/scene/christmas-detail.webp) | ![Layered scales and silk fins](evidence/scene/spring-detail.webp) |
| Portrait | ![Christmas mobile](evidence/scene/christmas-mobile.webp) | ![Spring mobile](evidence/scene/spring-mobile.webp) |
