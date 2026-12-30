# Festival scene verification before the timing adjustment

[Review build](candidate.md) · [Renderer and reproduction steps](../../festival-renderer.md) · [Browser measurements](results.json) · [Physical GPU tests](hardware.md) · [Public preview](preview.md)

The screenshots, compact recordings and measurements below cover the
initial alpine Christmas and koi lantern bundle with manifest
SHA-256 `ad95d1027efb62ebf98cf252847c2b489f12de14150969ac5494ea90846a4740`.
The largest file is 1,546,576 bytes. Two offline Cargo passes produced
identical WASM, JavaScript and CSS digests before and after the 4K poster
exports. The packaged posters matched the first frames captured again
from the measured build in the same browser.

All results below used software rasterization. The [separate hardware
report](hardware.md) covers physical GPU execution. Neither set of tests
measures a physical television or projector. The loopback fixture uses a
synthetic account. Account security and real ingress checks require the
separate end-to-end suite.

## Portal and display checks

| Requirement | Observed result |
| --- | --- |
| U03 | Both themes showed loading, failed status lookup and working retry, login, registration, verification, recovery and account views. The browser used 1920 by 1080 landscape, 390 by 844 portrait and a 390 by 449 viewport simulating keyboard space. Repeated theme changes kept the input text. |
| U04 | Display mode removed the form. Edge rendered at 390 by 844, 2560 by 1080 and 3840 by 2160. The toolbar faded to zero opacity. Separate high-quality visits at both landscape display sizes recorded two changes in rendered pixels for each theme. |
| U05 | Both themes entered display mode, paused, resumed and switched quality. Exiting fullscreen left the form absent. Only an explicit return restored login. A denied fullscreen request kept the account view hidden. |
| U06 | Edge used WebGL 2, Worker and OffscreenCanvas with separate theme packages and a same-origin content policy. Software captures exercised both the Rust timeline and the final shader passes. |
| U07 | Without workers, the main thread drew the scene. Losing its WebGL context revealed the still and restoring the context returned one live canvas. Missing WASM or GPU used a still. With neither WASM nor a still, the light form remained editable. |
| R01, R05 | Edge and Firefox recorded no festival requests, worker starts or WebGL probes on cold or hot disabled navigations. A simulated persisted-page restore checked authority before resuming. |
| R06 | Disabling during input removed the scene in 3,029 ms with focus and value intact. A second disable cancelled an intentionally stalled WASM request in 15,963 ms. |
| R07 | Repeated status failures with HTTP 503 removed the display in 49,130 ms. The personal panel and input controls stayed absent. |

[Light login](light-login.webp) · [Portal, full display and native-scale material details](../../festival-renderer.md#visual-review)

Headless Firefox 153.0 used the static fallback for both themes. Tests
covered typing, display, return, reduced-motion registration and both
disabled navigations. Firefox GPU animation, physical phones, mobile
keyboards, viewing distance and projector color were outside this run.

## Visual review

In a 16:9 display the star, fir and presents form one silhouette. The
ridge and three layers of evergreens leave space above the horizon for
the two aurora bands. In the spring scene the rim of the moon gate
frames the koi, with blossoms and lanterns in front and bridge towers
behind. Close-ups show the light strands and baubles between the needles,
and the separate gold ribs and scale edges on the koi. In portrait the
form moves below the subject. The smaller keyboard viewport gives
priority to the active field. No scene reacts to the contents of a field.

The isolated canvas harness recorded silent VP8 clips at 1280 by 720
and observed each shader clock cross its 180 second boundary. The
software run used the compact capture settings and allowed up to 24
minutes per clip. Seven frames from each local clip were decoded.
The 350 ms animation step cap slows playback under heavy load.
The clips contain no login controls or other application content.

| Software capture | Christmas | Spring |
| --- | ---: | ---: |
| Recording time in seconds | 283.9 | 328.5 |
| Distinct clock updates | 516 | 516 |
| Bytes | 4295646 | 4517844 |

## U08 partial software duration and resource use

Both software runs stopped manually to free CPU time for the playback
investigation. The durations below end at the last complete sample.
Neither software run completed the planned hour or the final shutdown
check. These figures do not measure the revised presentation timing.

The Windows test machine reported an Intel Core i9-13900H, 12 available
logical processors and 16 GiB RAM. Edge 159.0.4402.78 used ANGLE Vulkan
SwiftShader. Two headless browsers ran simultaneously in a simulated
1920 by 1080 viewport at the same internal resolution. A minimal form
isolated the rendering lifecycle. Other build and browser jobs shared
the machine. The two tests requested separate groups of four logical
processors each and below-normal priority. Edge initially reset these
settings for its rasterizer subprocess. The host reapplied the limits
about six minutes after launch.

| Concurrent runs | Christmas | Spring |
| --- | ---: | ---: |
| Runtime in seconds | 1901.4 | 1883.4 |
| Fullscreen samples | 63 / 63 | 62 / 62 |
| Round trips to the other theme and back | 3 | 3 |
| First ready report in ms | 1291 | 1495 |
| Triangle count | 123731 | 456656 |
| Median sampled frame period in ms | 884.8 | 790.3 |
| 95th percentile sampled frame period in ms | 1911 | 1122.2 |
| Keyboard latency in ms, median / 95th / maximum | 16 / 291 / 375 | 10 / 98 / 875 |
| Document heap in MiB, first / peak / last | 2.3 / 3.1 / 2.9 | 2.3 / 3.0 / 2.8 |
| WASM memory in MiB | 21.5 | 40.2 |
| Browser private MiB, first / peak / last | 352.4 / 365.9 / 350.3 | 391.6 / 391.6 / 383.4 |
| Status | interrupted | interrupted |

The renderer reports the latest mean period every 90 frames. The table
summarizes sampled periods and excludes duplicate observations of the
same window. Keyboard latency includes Playwright transport. WASM bytes
describe reserved linear memory. The main document heap excludes worker
heaps. Private memory sums the Edge processes in each browser tree at
approximately 30 second intervals. These values include the browser
itself. Repeated fullscreen requests and theme restarts add browser work.

Follow-up tests ran a single theme at fixed resolution, followed by
short bursts of repeated switches with forced garbage collection.

| Separate runs | Christmas | Spring |
| --- | ---: | ---: |
| Steady run in seconds | 184.6 | 185.2 |
| Sampled frame windows | 1 | 2 |
| Median sampled period in ms | 885 | 680.3 |
| Frequent-switch duration in seconds | 108.9 | 96.1 |
| Frequent-switch status | passed | interrupted |
| Repeated round trips | 5 | 4 |
| Peak collected document heap in MiB | 1.8 | 1.8 |

The two fixed-resolution runs and the Christmas switching run ended
with a successful disable check. The spring switching run stopped
before that check. Only the completed samples are reported.

Software rendering was visibly choppy. Even the median frame periods
exceeded the 16.7 ms budget for 60 frames per second by a wide margin.
The browser could still accept keyboard input, but occasional delays
were noticeable. No crash or sustained blank screen was observed in the
samples. The document retained more DOM nodes after theme changes.
Collected heap readings and short process memory samples cannot
exclude leaks. The partial runs cannot establish hour-long stability
or predict frame rates on other machines.
