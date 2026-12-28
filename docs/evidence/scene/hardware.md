# Native 4K rendering on an integrated GPU

The development host ran headless Linux Chromium 151.0.7922.34. WebGL 2
reported ANGLE on an AMD Radeon 680M with radeonsi, ACO and OpenGL ES 3.2.
Both the viewport and render target measured 3840 by 2160 with a device
pixel ratio of one. The two stills were exported directly at this size.
The portal follows the user's viewport and device scale. It does not send
a fixed-size 4K canvas to every phone.

The [machine-readable measurements](hardware.json) refer to the first
eight-file bundle (manifest prefix `ad95d1027efb62eb`), before removal of
the adaptive frame interval and changes to resource loading. All tests used generated meshes,
the shipped shader programs and synthetic or anonymous browser state.
There was no physical panel, vehicle or remote public service in the test.

## Reproduction

Build the renderer and install the test dependencies as described in
[the renderer guide](../../festival-renderer.md). Run on a Linux machine
with accelerated EGL. Set `EDGE` to the installed Chromium executable
when it is outside Playwright's usual location.

```sh
node scripts/festival-browser.cjs .cache/uhd christmas 3670 --egl --uhd &
christmas_pid=$!
node scripts/festival-browser.cjs .cache/uhd spring 3670 --egl --uhd &
spring_pid=$!
wait "$christmas_pid"
wait "$spring_pid"
node scripts/festival-capture.cjs .cache/uhd-movies --egl --record
```

The long runs use two concurrent browser processes on one GPU. They enter
fullscreen, sample the worker, probe keyboard dispatch, switch to the other
theme and back every 20 samples, return to fullscreen and finally disable
the renderer. The loopback fixture checks that no input survives display
entry and that no scene survives shutdown. A separate
[portal test](../../portal-browser.md) verifies the HTTPS login and display
paths with the actual account interface.

## Frame timing and memory

A separate one-minute canvas run per theme used the same high-quality
render path without recording. A test harness timestamped entry to the
WASM `frame` export and read `drawingBufferWidth` and `drawingBufferHeight`.
It counted 3,562 Christmas and 3,437 Spring submissions. Median intervals
were 16.7 ms for both. The 95th percentiles were 17.0 and 17.6 ms.
These timings measure render submissions. Compositor pacing, panel
refresh and physical input lag remain unmeasured.

The endurance fixture records the worker's most recent 90-frame average
every 30 seconds. The two columns of paired values show median and 95th
percentile. Startup samples without a timing estimate are excluded from
the frame timing distribution. Keyboard dispatch includes automation
overhead. Main heap is the document's JavaScript heap. Worker memory is
the WASM reservation and excludes native and GPU allocations.

<!-- table -->
| Scene | Seconds | Samples | Round trips | Frame report (ms) | Keyboard (ms) | Main heap (MiB) | WASM (MiB) | Off (ms) |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| Christmas | 3,696.1 | 121 | 6 | 17.0 / 20.6 | 5.0 / 113.0 | 1.89–3.30 | 21.50 | 8,354 |
| Spring | 3,696.3 | 121 | 6 | 17.2 / 19.6 | 5.0 / 125.0 | 1.89–3.32 | 40.19 | 8,348 |
<!-- end -->

Each theme completed six round trips. Both were still running when
the test harness disabled the renderer. The higher keyboard latencies
were measured while builds, other browser checks and video export
shared the device. The main heap fluctuated. The lowest measurements rose
over some sample blocks and fell again later. These readings exclude GPU
memory and cannot establish a bound on long-term resource use.
The [public preview](preview.md) uses the revised frame scheduler and
a separate single-tab measurement. Its results cannot establish a minimum
frame rate for other hardware.
The separate [software compositor run](README.md) shows the cost on a
device without GPU acceleration. No claim is made about multi-day uptime.

## Capture boundaries

The first 15-second MP4 checks used 450 samples each. Separate 60 Hz
exports contain 900 samples for a short clip and 10,800 samples for a full
180-second cycle per scene. The export renders meshes at 3840 by 2160
using an explicit frame clock. It does not measure interactive throughput.
There is no interpolation, upscaling or animated still. The longer WebM recordings capture browser output
through the shader clock's full three-minute cycle. Encoding may omit
frames. Neither recording mode captures audio, forms or real accounts.
