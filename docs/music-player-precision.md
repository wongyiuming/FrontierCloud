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

### Resuming a long MP3

The player counts MPEG samples in a complete, authorized page buffer.
Without one, a seek beyond the first two seconds requests a single
[frame anchor](../protocol/v2/specification.md#mp3-seek-anchors) from the
file owner over the existing playback path. The next read starts at that
byte boundary, typically one to two seconds before the target. The player
adds the anchor's time to the local MSE clock when displaying progress,
reporting checkpoints and synchronizing lyrics. A jump back outside this
window can request another anchor. No byte-to-duration ratio determines
the restored clock.

The owner indexes the upload stream and keeps the table after publication.
On the first deep seek into existing media, after eviction or after restart,
the owner scans the open file locally. No upload, migration or media rewrite
is needed. A first lookup still depends on disk throughput. Each process
keeps up to 256 tables with a combined offset budget of 4 MiB, matched by
file identity, length and modification time. Scans of existing media run
one at a time. Unsupported streams and owners without seek metadata keep
the sequential playback path.

Read-ahead still uses the same page permission, 32 MiB budget and five-minute
maximum lifetime. A resumed track can fill the missing prefix at low priority
after playback starts and the suffix finishes. The player requires both
authorized ranges before reusing it as a full track. A single-track loop
uses its normal next pass instead. Larger tracks keep the rolling window.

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
FC_AUDIO_LONG=1 node tests/music_position_audio_browser.mjs
```

The loopback fixture serves generated signals and simulates the selection
of a saved checkpoint. The default run covers WAV and variable-bitrate
MP3 at 137420, 188600 and 42300 ms, plus single-track WAV and constant-
bitrate MP3 without a Xing index. The rollover run covers variable-bitrate
MP3 at 137980, 188980, 42980, 137000, 188001 and 42005 ms.

The long run uses 20-minute synthetic MP3s, an independent fixture frame
scan, 120 ms of delay for each anchor and audio response, and a 256 KiB/s
limit per audio response. It bounds click-to-first-output time at three
seconds and target bytes through the first 400 ms of captured audio at
512 KiB. It checks both sides of a second boundary, a five-second backward
seek, a disconnected switch to a prefetched track, automatic advance and
a single-track loop. A 320 kb/s track exceeds 32 MiB and must leave only the
next track in the page cache. The indexed fixture allows 2 ms of onset error. For
the untagged fixture the encoder delay is unknown, so the tolerance is
less than one 24 ms frame. Run the owner and admission tests separately
with `go test ./internal/media ./internal/httpapi ./internal/publicproxy`.

The browser keeps its default autoplay policy. A test-only Web Audio probe
correlates the first output with the signal, checks for an opening pulse
and measures click-to-audio latency separately. A passing start requires
one click, a settled media clock at the requested time, no opening pulse
and first output in the requested whole second with error below one second.
Further checks exercise paused seeks, lyrics, Media Session metadata and
the transition to the next track. This fixture measures browser output.
Verify authenticated cross-device delivery and physical speakers separately.
