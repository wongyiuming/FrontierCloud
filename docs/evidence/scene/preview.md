# Public preview measurements

These observations cover two earlier preview builds. The final public
sample used manifest prefix `8c02096fd1b427f3`. Subsequent review changes
were tested separately on the development host.

The preview ran the Plain application on an isolated database and Redis
volume with automatic TLS. The previous preview remains available for
rollback. It uses a different database generation. Neither preview used
production application data. The test project publishes no application
logs to a third-party collector and does not control the host firewall.

## Startup

One Linux Chromium 151.0.7922.34 client reached the preview over public
HTTPS and HTTP/2. The browser used a Radeon 680M through EGL. Both the
viewport and the WebGL drawing buffer were 3840 × 2160 at device scale 1.
Each pair used a fresh browser process and profile, then opened a second
page in the same profile. There were three pairs per version. No user
credentials were submitted. The [individual measurements](preview.json)
use milliseconds since navigation. The first input is the appearance of
an enabled form field. The 3D marker is the first worker report that made
the canvas visible. The monitor's actual presentation time is unknown.

| Cold or warm | Build by manifest prefix | First byte | First content | Input | Scene controls | 3D marker |
| --- | --- | ---: | ---: | ---: | ---: | ---: |
| Cold | `fd5d1397fe67fbde` | 507 | 900 | 1,266 | 1,855 | 2,945 |
| Cold | `8c02096fd1b427f3` | 482 | 848 | 1,212 | 1,904 | 2,881 |
| Warm | `fd5d1397fe67fbde` | 212 | 300 | 721 | 758 | 1,170 |
| Warm | `8c02096fd1b427f3` | 207 | 288 | 675 | 485 | 722 |

All values are medians for Christmas. The new warm visits reused the
manifest without transferring bytes. All visits fetched the live renderer
setting. The worker no longer imports the bridge over a separate connection
step. The selected poster starts alongside CSS. The cold controls appeared
49 ms later in this sample and the cold 3D marker improved only slightly.
The warm 3D median improved by 448 ms. The sample is too small for a
general latency guarantee. Concurrent device work and path conditions
varied. A separate browser attempt interrupted by a network change was
discarded before its first navigation completed.

## Fullscreen over public HTTPS

Each theme ran in a foreground full-screen tab for 60 seconds after the
concurrent endurance and export jobs had finished. The tab used a
3840 × 2160 drawing buffer and an accelerated WebGL 2 worker. A page-side
observer timed the first and last complete frame reports in that window.
The worker reports progress every 90 successful submissions. The main
thread was sampled separately using `requestAnimationFrame`.

| Theme | Worker submissions per second | Main callbacks per second | Main interval p95 (ms) |
| --- | ---: | ---: | ---: |
| Christmas | 60.00 | 60.00 | 16.8 |
| Spring | 60.00 | 60.00 | 16.7 |

These are headless browser measurements. They do not count scanouts or
prove that a monitor presented every submitted frame. The page loaded
the interactive scenes from the public site. No video was involved in
the test.

## Functional observations

* Both portal entry pages returned the expected manifest version over
  HTTPS with no-store and the enabled WebAssembly CSP. The versioned
  manifest and all eight assets matched local SHA-256 digests. Both WASM
  responses had the correct media type. The old version and an unversioned
  worker returned 404. Anonymous catalog and administrator settings reads
  returned 401.
* On a simulated touch viewport at device scale 3, reduced motion loaded
  the still and fetched no WASM. After opt-in both themes used the worker
  at 1170 × 2532 in portrait and 2532 × 1170 in landscape fullscreen. The
  form was absent in display mode. On return the login input was usable.
  No page exceptions occurred. This exercise did not use a physical phone.
* The corresponding loopback fault suite used synthetic accounts. It
  preserved focus during shutdown, recovered from WebGL context loss and
  checked worker, WASM, poster and configuration failures. No service
  outage or fault was induced on the public preview.
* The Web binary, TLS helper and Nginx executable on the preview matched
  the isolated build by SHA-256. The isolated HTTPS, four-storage-node
  and local queue fixtures then passed with the final renderer assets.
  The fleet checked cold playback and offline recovery on separate Direct
  and Relay storage nodes. These faults stayed inside the development lab.
* The original application and offline image builds predate the final
  loading adjustment. Both final Dockerfile renderer stages were built
  separately with the network disabled using cached prerequisites.
  Each output matched the deployed bundle byte for byte. The preview
  used locally assembled images. No release image was published.

## Repeated theme changes on loopback

A 4K Chromium fixture with the preview manifest returned from fullscreen,
switched to the other theme and back and entered fullscreen again every
four samples. Both runs used the accelerated Worker path with the earlier
endurance jobs still running on the same device. No input remained in
display mode. The fixture verified teardown after the setting was disabled.

| Starting theme | Seconds | Round trips | Keyboard median / max (ms) | Shutdown (ms) |
| --- | ---: | ---: | ---: | ---: |
| Christmas | 120.8 | 5 | 3.0 / 10 | 13,399 |
| Spring | 130.5 | 6 | 3 / 9 | 2,833 |

The JSON includes document heap and node samples after forced collection.
They exclude GPU allocations and cannot rule out leaks. Keyboard dispatch
includes automation overhead. The hour-long parallel measurements for the
earlier build are documented [separately](hardware.md).

## Limits

One network path and an accelerated browser do not characterize other
devices or carriers. No public media fleet, account migration, multi-day
run or physical vehicle test is implied. A separate operator confirmed
smooth PC playback without recording device counters.
