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
