# Measuring music resume precision

See [account music positions](music-progress.md) for checkpoint ownership
and [browser checks](portal-browser.md) for the Playwright setup. A server
receipt, the seek target and the first audible sample are separate observations.

## Player timeline

On the audio gesture surface, a single tap resumes a paused track or
skips to the next track during playback. A double tap still selects the
previous track. The lower quarter retains direct seeking.

In both players, the left and right arrow keys seek backward and forward
by five seconds within the current item. The progress slider handles its
own key events once. Volume and text inputs keep their native shortcuts.
Dedicated media keys and Media Session track actions still change tracks.

The player resolves the saved identity and content version in the current
catalog. It keeps the saved integer milliseconds through the seek. Native
audio waits for metadata and a completed seek. Continuous MP3 playback
uses the active segment's origin, start and media clock to report time
within the track. A pending seek may move the controls while buffering.
Only the settled clock can produce a checkpoint. The first playing
checkpoint also requires advancement. A stall cannot complete a track.
A lone MP3 retains continuous repeat when Media Source Extensions (MSE)
support MPEG audio. A lone native WAV can reach a terminal end.

Buffer pruning triggered by a playback clock update shares the source
buffer queue with appends and seeks. A rejected play request can retire
the session while that work is queued. The session error handler ignores
that retired work and handles failures of the active session. To reproduce
the race, run `node --unhandled-rejections=strict tests/audio_continuous_stream_smoke.mjs`.
The test stops the session before a queued prune can execute.

Cold MP3 resume reads from the origin through the requested time with
bounded MSE appends. Large offsets can increase startup latency. A complete
in-memory track allows an indexed restart by counting MPEG samples.
The player never estimates seek time from the fraction of bytes read.

MPEG-1 Layer III packets can reference up to 511 bytes of compressed data
from earlier packets. A decoder reset at seek can otherwise drop the first
audible frames even when the displayed time is correct. On a cold resume
the streaming parser retains a partial packet and a short history. Around
the target it copies referenced data into independent packets, preserving
the suffix needed by the next packet. This changes only transient MSE
input. Cached bytes and server files stay intact. A recognized Xing or
Info tag with LAME or Lavc timing supplies the encoder delay in samples.
The player applies that delay to the media timeline before appending.

Missing timing metadata leaves the offset at zero. An unindexed file may
therefore expose encoder delay. Protected packets, free-format streams,
unsupported headers and packets with insufficient bitrate headroom pass
through unchanged. Native decoders and MSE implementations can differ.
Sample-level alignment for every file, device and seek is unverified.

## Reproducing local checks

Use Node and Playwright with Chromium and an FFmpeg build supporting
libmp3lame. Set `FC_CHROME_EXECUTABLE` and `FC_FFMPEG` for alternate paths.

```sh
node --test tests/music_player_smoke.mjs tests/music_position_audio_smoke.mjs
node tests/music_position_audio_browser.mjs
FC_AUDIO_ROLLOVER=1 node tests/music_position_audio_browser.mjs
```

The loopback fixture serves generated signals and simulates the selection
of a saved checkpoint. The default run covers WAV and variable-bitrate
MP3 at 137420, 188600 and 42300 ms, plus single-track WAV and constant-
bitrate MP3 without a Xing index. The rollover run covers variable-bitrate
MP3 at 137980, 188980, 42980, 137000, 188001 and 42005 ms.

The browser keeps its default autoplay policy. A test-only Web Audio probe
correlates the first output with the signal, checks for an opening pulse
and measures click-to-audio latency separately. A passing start requires
one click, a settled media clock at the requested time, no opening pulse
and first output in the requested whole second with error below one second.
Further checks exercise paused seeks, lyrics, Media Session metadata and
the transition to the next track. This fixture measures browser output.
Verify authenticated cross-device delivery and physical speakers separately.
