# Review build verification

This page covers the application source at `b1fd60c`. The asset manifest
SHA-256 is `ad887e55962df6207ffd8341c3ba7ebc2eb6b224577d37f7e6f14b4338a64ae2`.
The [earlier public preview](preview.md) used a different build.
All checks below ran on development equipment with isolated identities.

## Browser checks

Reproduce with the [acceptance driver](../../festival-renderer.md#reproduce-browser-evidence)
and the [HTTPS account tests](../../portal-browser.md). The renderer driver
serves the real scripts and scenes with synthetic HTTP responses. The
separate HTTPS fixture uses the Go application and the public proxy.

* [Chromium 151 on Linux](chromium.json) and [Firefox 153 on Windows](firefox.json)
  recorded zero festival requests, Worker starts or WebGL probes on cold and
  repeated disabled visits. The Firefox environment used the stills. The
  form, reduced-motion preference and display controls remained usable.
* Both scenes used real WebGL workers in Chromium. The drawing buffers
  matched 390 × 844, 2560 × 1080, 2160 × 3840 and 3840 × 2160 viewports.
  The 4K display captures had no visible controls. The HTTPS Edge test
  checked motion outside the controls and the actual account form.
* The form and camera use the same CSS layout decision. At 700 × 700
  the subject moved above the panel, visible in the [Christmas](christmas-square.png)
  and [Spring Festival](spring-square.png) captures. The browser waited for
  another frame report after resizing before taking these pictures.
* With Workers unavailable, the first WebGL bridge request returned 503.
  One manual retry kept the typed value, loaded the script again and
  produced one canvas. Losing and restoring the context also produced just
  one canvas. With WASM unavailable the poster remained usable. Losing
  both the poster and WASM left the lightweight form.
* A confirmed shutdown preserved the focused input in 5,916 ms.
  Another cancelled the pending WASM transfer in 15,726 ms. When
  fullscreen was rejected, Enter and Space each woke the hidden toolbar
  without revealing the profile. An authority outage removed the scene
  in 44,529 ms and left only the return action.

These are browser timings. They exclude physical keyboard and panel
latency. A headless 4K viewport cannot certify a television, phone or
vehicle browser. See [earlier endurance data](hardware.md) for the
separate first build and the [scenario matrix](../../portal-acceptance.md)
for the limits of the application checks.

## Still and motion comparison

The [capture measurements](comparison.json) compare the shipped posters
to fresh 3840 × 2160 first frames on the accelerated Linux browser. The
WebP files differ at byte level. Across all RGB channels, mean absolute
errors on the 0–255 scale were 0.424 for Christmas and 0.635 for Spring.
The 95th percentiles were 2 and 3 channel levels respectively. Compare
decoded channels at identical coordinates without cropping or scaling.

The separate `--record --compact --egl` run captured one continuous
silent 1280 × 720 loop of each shader timeline, including its wrap. The
files accompany the local evidence. Neither the compact capture nor
the separate offline 4K60 export measures real-time 4K presentation.

## Concurrent 4K endurance

Run the [GPU fixture](hardware.md#reproduction) for 3,605 seconds per
theme on the same Radeon 680M. Both Chromium 151 processes ran concurrently
at device scale one with accelerated WebGL 2. The test checked fullscreen,
one canvas, no account inputs and matching viewport and drawing buffer
sizes at every sample. It briefly left fullscreen, switched to the other
scene and back, and returned to fullscreen every 20 samples. Other builds,
browser tests and video capture shared this development host during part
of the run.

| Scene | Seconds | Samples | Round trips | Frame report (ms) | Keyboard (ms) | Main heap (MiB) | WASM (MiB) | Off (ms) |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| Christmas | 3,613.0 | 119 | 5 | 16.7 / 17.4 | 3.0 / 8.0 | 1.89–3.32 | 21.50 | 2,806 |
| Spring | 3,611.8 | 119 | 5 | 16.7 / 17.4 | 3.0 / 7.0 | 1.90–3.30 | 40.19 | 3,813 |

[Timing and memory distributions](endurance.json) give the median and
95th percentile in the paired columns. Frame reports sample the latest
90-frame average every 30 seconds. Startup reports without a full interval
are excluded. Keyboard time includes the automation driver. Main heap
covers document JavaScript, and WASM is the worker's linear memory.
The minimum document heap in each 20-sample block rose for four blocks
then fell for both themes. The worker reservations stayed constant.
Neither figure measures browser or GPU memory in full. Both themes
finished without a page error and unloaded after the site switch was
turned off. These data cannot rule out slower leaks or measure panel
scanout or real touch latency.
