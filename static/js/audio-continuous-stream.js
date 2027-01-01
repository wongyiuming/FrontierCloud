'use strict';

(() => {
    if (typeof PLAYER_KIND === 'undefined' || PLAYER_KIND !== 'audio') return;

    const MIME = 'audio/mpeg';
    const LOOKAHEAD_TRACKS = 2;
    const FIRST_APPEND_BYTES = 64 * 1024;
    const APPEND_BATCH_BYTES = 512 * 1024;
    const APPEND_MAX_WAIT_MS = 1000;
    const DURATION_PROBE_BYTES = 128 * 1024;
    const MAX_BUFFER_AHEAD_SECONDS = 30;
    const MAX_BUFFER_BEHIND_SECONDS = 30;
    const PRUNE_MIN_STEP_SECONDS = 5;
    // Bound decoder/parser retention for malformed streams, independently of
    // total track length. Valid audio continually advances the buffered end.
    const MAX_UNDECODED_BYTES = 16 * 1024 * 1024;
    const SEEK_RANGE_ALIGNMENT_BYTES = 64 * 1024;
    const SEEK_RESTART_DELAY_MS = 120;
    const BOUNDARY_EPSILON = 0.08;
    const PRUNE_AFTER_SECONDS = 2;
    const NOTICE_MS = 3500;

    const legacy = {
        initPlayer,
        playNext,
        playPrev,
        checkAndPreloadNext,
        applyMediaCatalog,
        renderPlaylist,
    };

    let session = null;
    let sessionGeneration = 0;
    let mseSupport = null;

    function mediaPath(media) {
        return String(media?.media_path || '').split('?', 1)[0].toLowerCase();
    }

    function browserSupportsContinuousAudio() {
        if (mseSupport !== null) return mseSupport;
        mseSupport = typeof MediaSource === 'function'
            && typeof MediaSource.isTypeSupported === 'function'
            && MediaSource.isTypeSupported(MIME);
        return mseSupport;
    }

    function streamCompatible(media) {
        return browserSupportsContinuousAudio()
            && media?.type === 'audio'
            && mediaPath(media).endsWith('.mp3');
    }

    function annotateCatalog(entries) {
        if (!Array.isArray(entries)) return entries;
        const supported = browserSupportsContinuousAudio();
        for (const media of entries) {
            const compatible = Boolean(supported && media?.type === 'audio' && mediaPath(media).endsWith('.mp3'));
            media.continuous_stream_compatible = compatible;
            media.continuous_stream_skip_reason = supported && media?.type === 'audio' && !compatible
                ? '连续流不兼容 · 自动续播跳过'
                : '';
        }
        return entries;
    }

    function nextCompatibleIndex(fromIndex, direction, entries = currentMediaList) {
        const length = entries?.length || 0;
        if (!length) return null;
        for (let offset = 1; offset <= length; offset += 1) {
            const index = (fromIndex + direction * offset + length * 2) % length;
            if (streamCompatible(entries[index])) return index;
        }
        return null;
    }

    // Keep the current and next MP3 in this page only. The server must
    // explicitly permit reuse, and the catalog must supply an exact size.
    // Larger or unknown-length files keep the normal rolling MSE reader.
    const preloads = new Map();

    function forgetPreload(key) {
        const item = preloads.get(key);
        if (!item) return;
        window.clearTimeout(item.timer);
        preloads.delete(key);
        item.prefix?.abort();
        if (item.pending && !item.pending.locked) void item.pending.cancel().catch(() => {});
    }

    function keepPreloads(current, next) {
        const active = mediaSourceKey(current), upcoming = mediaSourceKey(next);
        for (const [key, item] of preloads) {
            if ((key !== active && key !== upcoming) || item.expires <= Date.now()) forgetPreload(key);
        }
    }

    function discardReadAhead() {
        session?.prefetch?.controller.abort();
        keepPreloads(null, null);
        for (const segment of session?.segments || []) segment.reuseUntil = 0;
    }
    window.addEventListener?.('pagehide', discardReadAhead);
    window.addEventListener?.('public-session-buffer-clear', discardReadAhead);

    function canPreload(media) {
        const size = media?.size_bytes;
        if (!Number.isSafeInteger(size) || size <= 0 || preloads.has(mediaSourceKey(media))) return false;
        let available = PRELOAD_MAX_BYTES;
        for (const item of preloads.values()) available -= item.bytes.length;
        return size <= available;
    }

    // A resumed suffix can fill its regular page cache slot. Fetch the missing
    // prefix only after playback has started AND the suffix has finished.
    // A partial slot is never a playable cache hit.
    async function completeTrack(media, item, start) {
        const key = mediaSourceKey(media);
        if (preloads.get(key) !== item || item.expires <= Date.now()) return;
        item.prefix = new AbortController();
        const headers = {Range: `bytes=0-${start - 1}`};
        const etag = item.headers.get('ETag');
        if (etag && !etag.startsWith('W/')) headers['If-Range'] = etag;
        try {
            const response = await (window.FrontierPublicSession || globalThis).fetch(media.url, {
                credentials: 'same-origin', priority: 'low', headers, signal: item.prefix.signal,
            });
            const range = responseContentRange(response.headers);
            const lifetime = audioPreloadLifetime(response.headers);
            if (!lifetime || response.status !== 206 || range?.start !== 0 || range.end !== start - 1 ||
                range.total !== item.bytes.length || (etag && response.headers.get('ETag') !== etag)) {
                void response.body?.cancel().catch(() => {});
                return;
            }
            const expires = Date.now() + lifetime;
            if (expires < item.expires) {
                item.expires = expires;
                window.clearTimeout(item.timer);
                item.timer = window.setTimeout(() => forgetPreload(key), lifetime);
            }
            const reader = response.body.getReader();
            let filled = 0;
            while (filled < start) {
                const {value, done} = await reader.read();
                if (done || filled + value.length > start) return;
                item.bytes.set(value, filled);
                filled += value.length;
            }
            if ((await reader.read()).done && item.expires > Date.now() && !item.prefix.signal.aborted) item.ready = true;
        } catch {
            // A speculative read must not interrupt the current stream.
        } finally {
            if (!item.ready && preloads.get(key) === item) forgetPreload(key);
        }
    }

    function bufferTrack(media, response, start = 0, started) {
        if (!canPreload(media) || response.status !== (start ? 206 : 200) || !response.body
            || Number(response.headers.get('Content-Length')) !== media.size_bytes - start) return null;
        const lifetime = audioPreloadLifetime(response.headers);
        if (!lifetime) return null;
        const bytes = new Uint8Array(media.size_bytes);
        const key = mediaSourceKey(media);
        const item = {bytes, headers: response.headers, expires: Date.now() + lifetime, ready: false};
        preloads.set(key, item);
        const discard = () => { if (preloads.get(key) === item) forgetPreload(key); };
        item.timer = window.setTimeout(discard, lifetime);
        const reader = response.body.getReader();
        let offset = start;
        // The decoder can start immediately. Read-ahead and pending MSE
        // chunks share the same allocated bytes, without a second download.
        item.pending = new ReadableStream({
            async pull(controller) {
                try {
                    const {value, done} = await reader.read();
                    if (done) {
                        if (offset !== bytes.length) throw new Error('audio response length mismatch');
                        item.pending = null;
                        controller.close();
                        if (!start) item.ready = true;
                        else {
                            const headers = new Headers(item.headers);
                            headers.delete('Content-Range');
                            headers.set('Content-Length', String(bytes.length));
                            item.headers = headers;
                            void started.then(() => completeTrack(media, item, start), discard);
                        }
                        return;
                    }
                    if (offset + value.byteLength > bytes.length) throw new Error('audio response length mismatch');
                    bytes.set(value, offset);
                    controller.enqueue(bytes.subarray(offset, offset + value.byteLength));
                    offset += value.byteLength;
                } catch (error) {
                    controller.error(error);
                    discard();
                    void reader.cancel().catch(() => {});
                }
            },
            cancel(reason) {
                // Manual selection cancels the old decoder's unread queue.
                // A completed byte buffer can still be used on a return trip.
                item.pending = null;
                if (!item.ready) discard();
                return reader.cancel(reason);
            },
        }, {highWaterMark: bytes.length + 1, size: chunk => chunk.byteLength});
        return item;
    }

    function bufferedResponse(item, offset = 0) {
        const body = item.pending || new ReadableStream({
            start(controller) { controller.enqueue(item.bytes.subarray(offset)); controller.close(); },
        });
        if (!offset) return {ok: true, headers: item.headers, body, reuseUntil:item.expires};
        // An open Range over a complete page buffer is a view of the same
        // bytes. Leave the full response headers and expiry untouched.
        const headers = new Headers(item.headers);
        headers.set('Content-Length', String(item.bytes.length - offset));
        headers.set('Content-Range', `bytes ${offset}-${item.bytes.length - 1}/${item.bytes.length}`);
        return {ok: true, headers, body, reuseUntil:item.expires};
    }

    function skippedBetween(fromIndex, toIndex) {
        const length = currentMediaList?.length || 0;
        if (!length || fromIndex === toIndex) return 0;
        let count = 0;
        let index = fromIndex;
        for (let guard = 0; guard < length; guard += 1) {
            index = (index + 1) % length;
            if (index === toIndex) break;
            if (!streamCompatible(currentMediaList[index])) count += 1;
        }
        return count;
    }

    function setPlaylistActive(index) {
        document.querySelectorAll('.media-item').forEach(item => item.classList.remove('active'));
        const target = document.querySelector(`.media-item[data-index="${index}"]`);
        if (!target) return;
        target.classList.add('active');
        target.scrollIntoView({block: 'nearest', behavior: 'auto'});
    }

    function showNotice(message) {
        if (!art?.notice || !message) return;
        art.notice.show = message;
        window.setTimeout(() => {
            if (art?.notice?.show === message) art.notice.show = '';
        }, NOTICE_MS);
    }

    function decoratePlaylist() {
        const entries = currentMediaList || [];
        const hasWarning = entries.some(media => Boolean(media.continuous_stream_skip_reason));
        const existing = document.querySelector('.continuous-stream-warning');
        if (!hasWarning && !existing) return;
        for (const [index, media] of entries.entries()) {
            const row = document.querySelector(`.media-item[data-index="${index}"]`);
            if (!row) continue;
            row.querySelector('.continuous-stream-warning')?.remove();
            row.classList.toggle('continuous-stream-incompatible', Boolean(media.continuous_stream_skip_reason));
            if (!media.continuous_stream_skip_reason) continue;
            const info = row.querySelector('.media-info');
            if (!info) continue;
            const warning = document.createElement('div');
            warning.className = 'media-artist continuous-stream-warning';
            warning.textContent = media.continuous_stream_skip_reason;
            info.append(warning);
        }
    }

    function activateBusinessTrack(index, skipped = 0) {
        const media = currentMediaList?.[index];
        if (!media || !art) return;

        currentIndex = index;
        resetPlaybackAccounting(media);
        setPlaylistActive(index);

        showSynchronizedLyrics([]);
        void loadInlineLyrics(media);
        const lyricsLink = document.getElementById('lyricsLink');
        if (lyricsLink) {
            lyricsLink.classList.toggle('unavailable', !media.has_lyrics);
            lyricsLink.disabled = !media.has_lyrics;
            lyricsLink.setAttribute(
                'aria-label',
                media.has_lyrics ? `全屏显示 ${media.title} 的歌词` : `${media.title} 暂无歌词`,
            );
        }

        art.title = middleEllipsis(media.title, 54);
        updateMediaSession(media);
        art._syncTime?.();
        art._syncBuffered?.();
        if (art.playing) startLyricClock();
        if (skipped > 0) showNotice(`Skipped ${skipped} incompatible ${skipped === 1 ? 'track' : 'tracks'}.`);
    }

    function waitForEvent(target, success, failure, signal, start) {
        return new Promise((resolve, reject) => {
            if (signal?.aborted) { reject(signal.reason); return; }
            const cleanup = () => {
                target.removeEventListener(success, onSuccess);
                for (const name of failure) target.removeEventListener(name, onFailure);
                signal?.removeEventListener('abort', onStop);
            };
            const onStop = () => { cleanup(); reject(signal.reason); };
            const onSuccess = () => { cleanup(); resolve(); };
            const onFailure = event => { cleanup(); reject(event?.error || new Error(`${success} failed`)); };
            target.addEventListener(success, onSuccess, {once: true});
            for (const name of failure) target.addEventListener(name, onFailure, {once: true});
            signal?.addEventListener('abort', onStop, {once: true});
            try { start?.(); } catch (error) { cleanup(); reject(error); }
        });
    }

    function concatChunks(chunks, totalBytes) {
        if (chunks.length === 1 && chunks[0].byteOffset === 0 && chunks[0].byteLength === chunks[0].buffer.byteLength) {
            return chunks[0];
        }
        const merged = new Uint8Array(totalBytes);
        let offset = 0;
        for (const chunk of chunks) {
            merged.set(chunk, offset);
            offset += chunk.byteLength;
        }
        return merged;
    }

    async function readBeforeFlushDeadline(read, delay) {
        let timer;
        try {
            return await Promise.race([
                read,
                new Promise(resolve => {
                    timer = window.setTimeout(() => resolve(null), Math.max(0, delay));
                }),
            ]);
        } finally {
            window.clearTimeout(timer);
        }
    }

    function readUint32(bytes, offset) {
        if (offset < 0 || offset + 4 > bytes.length) return 0;
        return ((bytes[offset] << 24) >>> 0)
            + (bytes[offset + 1] << 16)
            + (bytes[offset + 2] << 8)
            + bytes[offset + 3];
    }

    function id3v2Size(bytes) {
        if (bytes.length < 10 || bytes[0] !== 0x49 || bytes[1] !== 0x44 || bytes[2] !== 0x33) return 0;
        const size = ((bytes[6] & 0x7f) << 21)
            | ((bytes[7] & 0x7f) << 14)
            | ((bytes[8] & 0x7f) << 7)
            | (bytes[9] & 0x7f);
        return 10 + size + ((bytes[5] & 0x10) ? 10 : 0);
    }

    function asciiAt(bytes, offset, text) {
        if (offset < 0 || offset + text.length > bytes.length) return false;
        for (let index = 0; index < text.length; index += 1) {
            if (bytes[offset + index] !== text.charCodeAt(index)) return false;
        }
        return true;
    }

    const MPEG1_RATES = [44100, 48000, 32000];
    const MPEG1_KBPS = [0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 0];

    function estimateMp3Duration(bytes, contentLength, requireIndex = false) {
        if (!(bytes instanceof Uint8Array) || bytes.length < 4) return 0;
        const start = Math.min(id3v2Size(bytes), bytes.length - 4);
        const limit = Math.min(bytes.length - 4, start + DURATION_PROBE_BYTES);
        let frame = -1;
        for (let offset = start; offset <= limit; offset += 1) {
            if (bytes[offset] === 0xff && (bytes[offset + 1] & 0xe0) === 0xe0) {
                const version = (bytes[offset + 1] >> 3) & 0x03;
                const layer = (bytes[offset + 1] >> 1) & 0x03;
                const bitrateIndex = (bytes[offset + 2] >> 4) & 0x0f;
                const sampleIndex = (bytes[offset + 2] >> 2) & 0x03;
                if (version !== 1 && layer === 1 && bitrateIndex > 0 && bitrateIndex < 15 && sampleIndex < 3) {
                    frame = offset;
                    break;
                }
            }
        }
        if (frame < 0) return 0;

        const byte1 = bytes[frame + 1];
        const byte2 = bytes[frame + 2];
        const byte3 = bytes[frame + 3];
        const version = (byte1 >> 3) & 0x03;
        const bitrateIndex = (byte2 >> 4) & 0x0f;
        const sampleIndex = (byte2 >> 2) & 0x03;
        const mono = ((byte3 >> 6) & 0x03) === 3;
        const hasCrc = (byte1 & 0x01) === 0;
        const mpeg1 = version === 3;
        const bitrateTable = mpeg1
            ? MPEG1_KBPS
            : [0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160, 0];
        const baseRates = MPEG1_RATES;
        const sampleRate = version === 3 ? baseRates[sampleIndex]
            : version === 2 ? baseRates[sampleIndex] / 2
                : baseRates[sampleIndex] / 4;
        const samplesPerFrame = mpeg1 ? 1152 : 576;
        const sideInfo = mpeg1 ? (mono ? 17 : 32) : (mono ? 9 : 17);
        const xing = frame + 4 + (hasCrc ? 2 : 0) + sideInfo;
        if ((asciiAt(bytes, xing, 'Xing') || asciiAt(bytes, xing, 'Info')) && xing + 12 <= bytes.length) {
            const flags = readUint32(bytes, xing + 4);
            if (flags & 0x01) {
                const frames = readUint32(bytes, xing + 8);
                const duration = frames * samplesPerFrame / sampleRate;
                if (Number.isFinite(duration) && duration > 0) return duration;
            }
        }

        const vbri = frame + 4 + 32;
        if (asciiAt(bytes, vbri, 'VBRI') && vbri + 18 <= bytes.length) {
            const frames = readUint32(bytes, vbri + 14);
            const duration = frames * samplesPerFrame / sampleRate;
            if (Number.isFinite(duration) && duration > 0) return duration;
        }

        // The first frame's bitrate cannot disprove a saved duration on
        // an unindexed VBR stream. Only indexed frame counts can do so.
        if (requireIndex) return 0;
        const bitrate = bitrateTable[bitrateIndex] * 1000;
        if (bitrate > 0 && Number(contentLength) > 0) {
            const duration = Math.max(0, (Number(contentLength) - start) * 8 / bitrate);
            if (Number.isFinite(duration) && duration > 0) return duration;
        }
        return 0;
    }

    function presentationDuration(segment) {
        const value = Number(segment?.presentationDuration || 0);
        return Number.isFinite(value) && value > 0 ? value : 0;
    }

    function latchPresentationDuration(segment, value) {
        if (!segment) return 0;
        const current = presentationDuration(segment);
        if (current > 0) return current;
        const next = Number(value);
        if (!Number.isFinite(next) || next <= 0) return 0;
        segment.presentationDuration = next;
        return next;
    }

    function responseContentRange(headers) {
        const raw = String(headers?.get?.('Content-Range') || '');
        const match = /^bytes\s+(\d+)-(\d+)\/(\d+|\*)$/i.exec(raw);
        if (!match) return null;
        return {
            start: Number(match[1]),
            end: Number(match[2]),
            total: match[3] === '*' ? 0 : Number(match[3]),
        };
    }

    function seekRangePlan(seekSeconds, totalBytes, duration) {
        const target = Math.min(Math.max(0, Number(seekSeconds) || 0), duration);
        const rawOffset = Math.floor(totalBytes * target / duration);
        const rangeStart = Math.min(
            totalBytes - 1,
            Math.max(0, Math.floor(rawOffset / SEEK_RANGE_ALIGNMENT_BYTES) * SEEK_RANGE_ALIGNMENT_BYTES
                - SEEK_RANGE_ALIGNMENT_BYTES),
        );
        return {
            seekSeconds: target,
            totalBytes,
            duration,
            rangeStart,
            localOffset: duration * rangeStart / totalBytes,
        };
    }

    // The bitrate estimate is only a read-ahead hint. Locate a real MPEG
    // frame and sum its predecessors' samples before using an offset.
    function indexedSeek(seek, bytes) {
        const start = {...seek, localOffset:0, rangeStart:0};
        if (!bytes || !(seek.duration > 0) || !(seek.totalBytes > 0)) return start;
        const hint = seekRangePlan(seek.seekSeconds, seek.totalBytes, seek.duration);
        const rates = MPEG1_RATES;
        const high = MPEG1_KBPS;
        const low = [0,8,16,24,32,40,48,56,64,80,96,112,128,144,160];
        const first = id3v2Size(bytes);
        let offset = first, time = 0, elapsedSamples = 0, frequency;
        while (offset < hint.rangeStart && time < hint.localOffset && time < seek.seekSeconds - 0.5) {
            const version = (bytes[offset + 1] >> 3) & 3;
            if (bytes[offset] !== 0xff || (bytes[offset + 1] & 0xe6) !== 0xe2 || version === 1) return start;
            const rate = rates[(bytes[offset + 2] >> 2) & 3] / (version === 3 ? 1 : version === 2 ? 2 : 4);
            const bitrate = (version === 3 ? high : low)[bytes[offset + 2] >> 4] * 1000;
            if (!rate || !bitrate || (frequency && frequency !== rate)) return start;
            frequency = rate;
            const samples = version === 3 ? 1152 : 576;
            const length = Math.floor(samples * bitrate / (8 * rate)) + ((bytes[offset + 2] >> 1) & 1);
            elapsedSamples += samples;
            if (offset === first) {
                const mono = bytes[offset + 3] >>> 6 === 3;
                const side = 4 + (bytes[offset + 1] & 1 ? 0 : 2)
                    + (version === 3 ? (mono ? 17 : 32) : (mono ? 9 : 17));
                const frame = bytes.subarray(offset, offset + length);
                if (asciiAt(frame, side, 'Xing') || asciiAt(frame, side, 'Info')) {
                    elapsedSamples = -encoderDelay(frame, side);
                }
            }
            offset += length;
            time = elapsedSamples / rate;
        }
        if (!(time > 0) || offset >= bytes.length) return start;
        return {...seek, rangeStart:offset, localOffset:time};
    }

    // Ask the authorized file owner for one frame boundary. An older owner
    // may serve audio directly; consume that body without a second download.
    async function resumeAnchor(media, seek, signal) {
        const type = 'application/vnd.frontiercloud.mp3-seek+json';
        const response = await (window.FrontierPublicSession || globalThis).fetch(media.url, {
            credentials:'same-origin', signal,
            headers:{Accept: type + ';ms=' + Math.round(seek.seekSeconds * 1000)},
        });
        if (response.status === 204) return;
        if (!response.ok || response.headers.get('Content-Type')?.split(';')[0] !== type) return response;
        const {offset, samples, rate, delay, bytes, duration_ms} = await response.json();
        const origin = (samples - delay) / rate;
        if (bytes !== seek.totalBytes || !Number.isSafeInteger(offset) || offset <= 0 || offset >= bytes ||
            !(origin > 0 && origin < seek.seekSeconds) ||
            (duration_ms && Math.abs(duration_ms / 1000 - seek.duration) > 1)) {
            throw new Error('Audio seek metadata changed');
        }
        seek.rangeStart = offset;
        seek.localOffset = origin;
    }

    // The LAME extension follows the optional Xing fields. Its first
    // 12-bit gapless value is the encoder delay in PCM samples.
    function encoderDelay(frame, side) {
        if (!asciiAt(frame, side, 'Xing') && !asciiAt(frame, side, 'Info')) return 0;
        const flags = readUint32(frame, side + 4);
        if (flags & ~15) return 0;
        const tag = side + 8 + (flags & 1 ? 4 : 0) + (flags & 2 ? 4 : 0)
            + (flags & 4 ? 100 : 0) + (flags & 8 ? 4 : 0);
        if (tag + 24 > frame.length || !(asciiAt(frame, tag, 'LAME') || asciiAt(frame, tag, 'Lavc'))) return 0;
        const delay = frame[tag + 21] * 16 + (frame[tag + 22] >>> 4);
        return delay === 4095 ? 0 : delay;
    }

    // An MSE seek resets the MP3 decoder. MPEG-1 Layer III frames can
    // point back into 511 bytes of earlier main data. Make the packet at
    // the seek (and its neighbors for timestamp rounding) independent.
    // Preserve every coded sample and the suffix referenced by the next
    // packet. Only the temporary decoder input changes, never cached bytes.
    class ResumeFrames {
        constructor(seconds) {
            this.seconds = seconds;
            this.index = 0;
            this.tail = new Uint8Array(0);
            this.history = new Uint8Array(511);
            this.filled = 0;
        }

        independent(frame, side, next) {
            const back = frame[4] * 2 + (frame[5] >>> 7);
            if (!back || back > this.filled || next > back + frame.length - side) return frame;
            const padding = (frame[2] >>> 1) & 1;
            const size = kbps => Math.floor(144000 * kbps / this.rate) + padding;
            const code = MPEG1_KBPS.findIndex(kbps => size(kbps) >= back + frame.length);
            if (code < 0) return frame;
            const main = concatChunks([this.history.subarray(511 - back), frame.subarray(side)], back + frame.length - side);
            const out = new Uint8Array(size(MPEG1_KBPS[code]));
            out.set(frame.subarray(0, side));
            out[2] = (code << 4) | (frame[2] & 15);
            out[4] = 0;
            out[5] &= 127;
            out.set(main.subarray(0, main.length - next), side);
            out.set(main.subarray(main.length - next), out.length - next);
            return out;
        }

        prepare(chunk, final) {
            if (this.done) return chunk;
            const data = this.tail.length ? concatChunks([this.tail, chunk], this.tail.length + chunk.length) : chunk;
            this.tail = new Uint8Array(0);
            let offset = this.index ? 0 : id3v2Size(data);
            let from = 0;
            const pieces = [];
            while (offset + 4 <= data.length) {
                const header = data[offset + 2];
                const rate = MPEG1_RATES[(header >>> 2) & 3];
                const kbps = MPEG1_KBPS[header >>> 4];
                // Leave protected, free-format and unsupported packets intact.
                if (data[offset] !== 255 || data[offset + 1] !== 251 || !rate || !kbps ||
                    (this.rate && this.rate !== rate)) { this.done = true; break; }
                const side = (data[offset + 3] >>> 6) === 3 ? 21 : 36;
                const end = offset + Math.floor(144000 * kbps / rate) + ((header >>> 1) & 1);
                if (end + 6 > data.length) break;
                const frame = data.subarray(offset, end);
                if (!this.index) {
                    this.rate = rate;
                    this.delay = encoderDelay(frame, side);
                    this.target = Math.floor((this.seconds * rate + this.delay) / 1152);
                }
                if (this.index >= this.target - 1 && data[end] === 255 && data[end + 1] === 251) {
                    const next = data[end + 4] * 2 + (data[end + 5] >>> 7);
                    pieces.push(data.subarray(from, offset), this.independent(frame, side, next));
                    from = end;
                }
                // Even at 32 kb/s and 48 kHz a frame holds at least 60
                // payload bytes. Nine preceding frames fill the reservoir.
                if (this.index >= this.target - 10) {
                    const n = Math.min(511, frame.length - side);
                    this.history.copyWithin(0, n);
                    this.history.set(frame.subarray(frame.length - n), 511 - n);
                    this.filled = Math.min(511, this.filled + n);
                }
                offset = end;
                // A Xing header may occupy a separate non-audio frame.
                // Keep the successor independent in either numbering.
                if (++this.index > this.target + 2) { this.done = true; break; }
            }
            if (final || offset > data.length) this.done = true;
            if (!this.done) this.tail = data.slice(offset);
            pieces.push(data.subarray(from, this.done ? data.length : offset));
            return concatChunks(pieces, pieces.reduce((sum, part) => sum + part.length, 0));
        }
    }

    class ContinuousAudioSession {
        constructor(options = {}) {
            this.generation = ++sessionGeneration;
            this.mediaSource = new MediaSource();
            this.objectUrl = URL.createObjectURL(this.mediaSource);
            this.sourceBuffer = null;
            this.sourceBufferOperation = Promise.resolve();
            this.segments = [];
            this.activeSegment = null;
            this.appendPromise = null;
            this.closed = false;
            this.fetchController = new AbortController();
            this.lastPrunedBefore = 0;
            this.quotaWaitCount = 0;
            this.seekTimer = null;
            const seekSeconds = Number(options.seekSeconds);
            const totalBytes = Number(options.totalBytes);
            const duration = Number(options.duration);
            this.resume = options.resume;
            this.initialSeek = Number.isFinite(seekSeconds) && seekSeconds >= 0
                ? {seekSeconds, totalBytes, duration}
                : null;
            this.initialSeekConsumed = false;
        }

        owns(player) {
            return !this.closed && player === art && activeObjectUrl === this.objectUrl;
        }

        bufferedEnd() {
            const ranges = this.sourceBuffer?.buffered;
            if (!ranges?.length) return 0;
            return Number(ranges.end(ranges.length - 1)) || 0;
        }

        localTime() {
            if (!this.activeSegment || !art?.video) return Number(art?.video?.currentTime) || 0;
            if (Number.isFinite(this.activeSegment.pendingSeekLocal)) return this.activeSegment.pendingSeekLocal;
            const origin = Number(this.activeSegment.localOffset) || 0;
            return Math.max(0, origin + (Number(art.video.currentTime) || 0) - this.activeSegment.start);
        }

        localDuration() {
            return presentationDuration(this.activeSegment);
        }

        syncTimeUi(player) {
            const duration = this.localDuration();
            const local = Math.max(0, this.localTime());
            const current = duration > 0 ? Math.min(local, duration) : local;
            player.currentElement.textContent = formatTime(current);
            player.durationElement.textContent = formatTime(duration);
            const ratio = duration > 0 ? Math.min(1, Math.max(0, current / duration)) : 0;
            const percent = `${ratio * 100}%`;
            player.progressPlayed.style.width = percent;
            player.progressIndicator.style.left = percent;
            player.progressControl.setAttribute('aria-valuemin', '0');
            player.progressControl.setAttribute('aria-valuemax', String(duration || 0));
            player.progressControl.setAttribute('aria-valuenow', String(current || 0));
        }

        seekLocal(value) {
            if (!art?.video || !this.activeSegment) return;
            if (this.resume && this.resume === musicResume) return;
            const next = Number(value);
            if (!Number.isFinite(next)) return;
            window.clearTimeout(this.seekTimer);
            this.seekTimer = null;
            const segment = this.activeSegment;
            const duration = this.localDuration();
            const local = duration > 0 ? Math.min(duration, Math.max(0, next)) : Math.max(0, next);
            const origin = Number(this.activeSegment.localOffset) || 0;
            const target = this.activeSegment.start + local - origin;
            const ranges = art.video.buffered;
            if (ranges?.length) {
                for (let index = 0; index < ranges.length; index += 1) {
                    const low = ranges.start(index);
                    const high = ranges.end(index);
                    if (target >= low && target < high) {
                        const pending = Number.isFinite(segment.pendingSeekGlobal);
                        segment.pendingSeekLocal = segment.pendingSeekGlobal = null;
                        art._positioning = false;
                        art.video.currentTime = Math.max(low, Math.min(high - 0.01, target));
                        if (pending && art.playRequested) void art.play();
                        return;
                    }
                }
            }
            const totalBytes = Number(this.activeSegment.totalBytes) || 0;
            if (!duration || !totalBytes) {
                art.video.currentTime = target;
                return;
            }
            const restart = {
                seekSeconds: local,
                totalBytes,
                duration,
                preserveBusinessState: true,
            };
            this.seekTimer = window.setTimeout(() => {
                if (this.closed || session !== this || this.activeSegment !== segment) return;
                void startContinuous(this.activeSegment.index, restart);
            }, SEEK_RESTART_DELAY_MS);
        }

        preloadNext() {
            if (this.closed || session !== this || !this.activeSegment) return;
            const index = this.activeSegment.index;
            const media = currentMediaList[index], next = currentMediaList[nextCompatibleIndex(index, 1)];
            keepPreloads(media, next);
            const key = mediaSourceKey(next);
            if (this.prefetch?.key === key) return;
            this.prefetch?.controller.abort();
            const rangeGranted = this.activeSegment.rangeStart && this.activeSegment.reuseUntil > Date.now();
            if ((!preloads.has(mediaSourceKey(media)) && !rangeGranted) || !next || next === media || !canPreload(next)) return;
            // Speculation has lower network priority and never reports an
            // error over the currently playing song.
            const task = {key, controller: new AbortController()};
            this.prefetch = task;
            task.done = (window.FrontierPublicSession || globalThis).fetch(next.url, {credentials: 'same-origin', priority: 'low', signal: task.controller.signal})
                .then(response => {
                    if (this.closed || session !== this || task.controller.signal.aborted || !bufferTrack(next, response)) {
                        return response.body?.cancel();
                    }
                }).catch(() => {}).finally(() => {
                    if (this.prefetch === task) this.prefetch = null;
                });
        }

        playBuffered(index) {
            if (window.FrontierPublicSession && !window.FrontierPublicSession.canReuse()) return false;
            const video = art?.video;
            if (!this.owns(art) || !video || video.error || this.blockedError || this.sourceBuffer?.updating) return false;
            const media = currentMediaList[index];
            // Reuse only a retained beginning of this exact catalog item.
            // A pruned or partial track must restart through its authorized URL.
            for (const segment of this.segments) {
                if (segment.index !== index || segment.rangeStart || segment.sourceKey !== mediaSourceKey(media)
                    || segment.reuseUntil <= Date.now() || Number.isFinite(segment.pendingSeekGlobal)) continue;
                for (let i = 0; i < video.buffered.length; i++) {
                    if (segment.start < video.buffered.start(i) || segment.start >= video.buffered.end(i)) continue;
                    window.clearTimeout(this.seekTimer);
                    this.seekTimer = null;
                    video.currentTime = segment.start;
                    this.activeSegment = segment;
                    activateBusinessTrack(index);
                    this.preloadNext();
                    void art.play();
                    void this.ensureLookahead().catch(error => this.fail(error));
                    return true;
                }
            }
            return false;
        }

        applyPendingSeek(segment) {
            if (!Number.isFinite(segment.pendingSeekGlobal) || segment !== this.activeSegment
                || this.closed || session !== this) return;
            const video = art?.video;
            const ranges = video?.buffered;
            if (!ranges?.length) return;
            if (this.resume && segment.end !== null && segment.pendingSeekGlobal >= segment.end) {
                finishMusicResume(new Error('Resume position beyond decoded stream'));
                return;
            }
            // The byte-to-time estimate can exceed the final decoded frame.
            // Only a complete response proves that no later frames can arrive.
            const target = segment.end === null || this.resume ? segment.pendingSeekGlobal
                : Math.min(segment.pendingSeekGlobal, segment.end - 0.01);
            for (let i = 0; i < ranges.length; i++) {
                const low = ranges.start(i), high = ranges.end(i);
                if (target < low || target >= high) continue;
                segment.pendingSeekLocal = segment.pendingSeekGlobal = null;
                const ready = () => {
                    if (this.closed || session !== this || this.activeSegment !== segment) return;
                    if (video.seeking) {
                        video.addEventListener('seeked', ready, {once:true, signal:this.fetchController.signal});
                        return;
                    }
                    if (this.resume && Math.abs(video.currentTime - target) > 0.1) {
                        finishMusicResume(new Error('Decoder did not reach the resume position'));
                        return;
                    }
                    art._positioning = false;
                    art._syncTime?.();
                    art._syncBuffered?.();
                    if (typeof sampleMusic === 'function') sampleMusic('seeked');
                    if (art.playRequested) void art.play();
                };
                video.currentTime = target;
                if (video.seeking) video.addEventListener('seeked', ready, {once:true, signal:this.fetchController.signal});
                else ready();
                return;
            }
            // A low bitrate can place the aligned decode start more than one
            // MSE window before the target. Advance silently to free capacity.
            const tail = ranges.end(ranges.length - 1);
            if (target >= tail && tail - video.currentTime >= MAX_BUFFER_AHEAD_SECONDS) {
                video.currentTime = tail - 0.01;
            }
        }

        syncBufferedUi(player) {
            const duration = this.localDuration();
            if (!duration || !this.activeSegment || !player.video.buffered?.length) {
                player.progressLoaded.style.width = '0%';
                return;
            }
            const end = player.video.buffered.end(player.video.buffered.length - 1);
            const origin = Number(this.activeSegment.localOffset) || 0;
            const localEnd = Math.max(0, Math.min(duration, origin + end - this.activeSegment.start));
            player.progressLoaded.style.width = `${Math.min(100, localEnd / duration * 100)}%`;
        }

        async waitSourceOpen() {
            if (this.mediaSource.readyState === 'open') return;
            await waitForEvent(this.mediaSource, 'sourceopen', ['sourceclose'], this.fetchController.signal);
        }

        async waitUpdateEnd() {
            if (!this.sourceBuffer?.updating) return;
            await waitForEvent(this.sourceBuffer, 'updateend', ['error', 'abort'], this.fetchController.signal);
        }

        bufferedAhead() {
            if (!art?.video) return 0;
            return Math.max(0, this.bufferedEnd() - (Number(art.video.currentTime) || 0));
        }

        async waitForPlaybackProgress() {
            if (this.closed || session !== this || this.generation !== sessionGeneration) throw new Error('stale session');
            const video = art?.video;
            if (!video) return;
            const signal = this.reading?.controller.signal || this.fetchController.signal;
            await new Promise(resolve => {
                let settled = false;
                const finish = () => {
                    if (settled) return;
                    settled = true;
                    window.clearTimeout(timer);
                    video.removeEventListener('timeupdate', finish);
                    signal.removeEventListener('abort', finish);
                    resolve();
                };
                const timer = window.setTimeout(finish, 500);
                video.addEventListener('timeupdate', finish, {once: true});
                signal.addEventListener('abort', finish, {once: true});
            });
        }

        async waitForAppendCapacity(quotaExceeded = false) {
            const initialTime = Number(art?.video?.currentTime) || 0;
            let waitForAdvance = quotaExceeded;
            while (!this.closed && session === this && this.generation === sessionGeneration) {
                this.reading?.controller.signal.throwIfAborted();
                await this.pruneBeforeActive();
                const currentTime = Number(art?.video?.currentTime) || 0;
                if (waitForAdvance && currentTime > initialTime + BOUNDARY_EPSILON) waitForAdvance = false;
                if (!waitForAdvance && this.bufferedAhead() < MAX_BUFFER_AHEAD_SECONDS) return;
                await this.waitForPlaybackProgress();
            }
            throw new Error('stale session');
        }

        serializeSourceBuffer(operation) {
            // Appends and removals share one queue. Waiting for updateend before
            // awaiting capacity is not a lock: timeupdate can begin a removal.
            const previous = this.sourceBufferOperation || Promise.resolve();
            const next = previous.catch(() => {}).then(async () => {
                if (this.closed || session !== this) throw new Error('stale session');
                await this.waitUpdateEnd();
                return operation();
            });
            this.sourceBufferOperation = next.catch(() => {});
            return next;
        }

        appendBufferOnce(chunk) {
            return this.serializeSourceBuffer(() => waitForEvent(this.sourceBuffer, 'updateend',
                ['error', 'abort'], this.reading?.controller.signal || this.fetchController.signal,
                () => this.sourceBuffer.appendBuffer(chunk)));
        }

        async appendBytes(value) {
            if (this.closed || session !== this || this.generation !== sessionGeneration) throw new Error('stale session');
            const chunk = value.byteOffset === 0 && value.byteLength === value.buffer.byteLength
                ? value.buffer
                : value.buffer.slice(value.byteOffset, value.byteOffset + value.byteLength);
            while (!this.closed && session === this && this.generation === sessionGeneration) {
                await this.waitUpdateEnd();
                await this.waitForAppendCapacity();
                try {
                    await this.appendBufferOnce(chunk);
                    return;
                } catch (error) {
                    if (error?.name !== 'QuotaExceededError') throw error;
                    this.quotaWaitCount += 1;
                    await this.waitForAppendCapacity(true);
                }
            }
            throw new Error('stale session');
        }

        reconcileCatalog(previous) {
            // Segment offsets belong to MSE. Only their catalog positions
            // change when the fresh listing replaces the session snapshot.
            const positions = new Map();
            currentMediaList.forEach((media, i) => positions.set(mediaIdentity(media), i));
            const rebind = track => {
                const media = previous[track.index];
                const index = positions.get(mediaIdentity(media));
                track.index = mediaSourceKey(media) === mediaSourceKey(currentMediaList[index]) ? index : -1;
            };
            const upcoming = this.activeSegment && previous[nextCompatibleIndex(this.activeSegment.index, 1, previous)];
            this.segments.forEach(rebind);
            if (this.reading) rebind(this.reading);
            if (!this.activeSegment) return;

            // Only a contiguous run around the active track can be reused
            // for both forward playback and a manual jump to a previous track.
            let tail = this.segments.indexOf(this.activeSegment);
            let head = tail;
            while (head > 0 && this.segments[head - 1].index === nextCompatibleIndex(this.segments[head].index, -1)) head--;
            while (tail + 1 < this.segments.length
                && this.segments[tail + 1].index === nextCompatibleIndex(this.segments[tail].index, 1)) tail++;
            const stale = this.segments[tail + 1];
            this.segments = this.segments.slice(head, tail + 1);
            if (stale || (this.reading && !this.reading.segment
                && this.reading.index !== this.nextAppendIndex())) this.cancelRead();
            if (stale) this.trimLookahead(stale.start);
            const next = currentMediaList[nextCompatibleIndex(this.activeSegment.index, 1)];
            if (mediaSourceKey(upcoming) !== mediaSourceKey(next)) this.preloadNext();
        }

        trimLookahead(start) {
            // Replace only the obsolete suffix. In sequence mode the next
            // append must start at the retained tail, not the old group end.
            this.trimming = this.serializeSourceBuffer(async () => {
                const buffer = this.sourceBuffer;
                buffer.abort();
                const end = this.bufferedEnd();
                if (end > start) {
                    await waitForEvent(buffer, 'updateend', ['error', 'abort'],
                        this.fetchController.signal, () => buffer.remove(start, end));
                }
                buffer.timestampOffset = start;
            });
            void this.trimming.then(() => {
                this.trimming = null;
                return this.ensureLookahead();
            }).catch(error => this.fail(error));
        }

        nextAppendIndex() {
            const tail = this.segments[this.segments.length - 1];
            return tail ? nextCompatibleIndex(tail.index, 1) : currentIndex;
        }

        cancelRead() {
            this.reading?.controller.abort();
            void this.reading?.reader?.cancel().catch(() => {});
        }

        async appendTrack(index) {
            const request = {index, controller: new AbortController()};
            this.reading = request;
            try {
                return await this.readTrack(request);
            } catch (error) {
                if (!request.controller.signal.aborted) throw error;
                return false;
            } finally {
                this.reading = null;
            }
        }

        async readTrack(request) {
            const media = currentMediaList[request.index];
            const key = mediaSourceKey(media);
            if (window.FrontierPublicSession && !window.FrontierPublicSession.canReuse()) keepPreloads(null, null);
            const resident = preloads.get(key);
            let seek = null, response;
            if (this.initialSeek && !this.initialSeekConsumed) {
                this.initialSeekConsumed = true;
                const bytes = resident?.ready && resident.expires > Date.now() ? resident.bytes : null;
                seek = indexedSeek(this.initialSeek, bytes);
                // The owner retains one to two seconds of decoder pre-roll.
                // Near the start or with a resident stream no network lookup is needed.
                if (!bytes && seek.totalBytes > 0 && seek.seekSeconds > 2) {
                    response = await resumeAnchor(media, seek, request.controller.signal);
                }
            }

            const headers = seek && (seek.rangeStart || !this.resume) ? {Range: `bytes=${seek.rangeStart}-`} : undefined;
            if (this.prefetch?.key === key && !headers) await this.prefetch.done;
            if (request.controller.signal.aborted) return false;
            keepPreloads(currentMediaList[currentIndex], currentMediaList[nextCompatibleIndex(currentIndex, 1)]);
            if (window.FrontierPublicSession && !window.FrontierPublicSession.canReuse()) keepPreloads(null, null);
            const cached = preloads.get(key);
            if (cached && (cached.ready || (!headers && cached.pending && !cached.pending.locked))) {
                response = bufferedResponse(cached, seek?.rangeStart);
            } else {
                response ??= await (window.FrontierPublicSession || globalThis).fetch(media.url, {
                    credentials: 'same-origin', headers, signal: request.controller.signal,
                });
                if (!headers && !request.controller.signal.aborted) {
                    const item = bufferTrack(media, response);
                    if (item) response = bufferedResponse(item);
                }
            }
            if (request.controller.signal.aborted) {
                void response.body?.cancel().catch(() => {});
                return false;
            }
            if (!response.ok || !response.body) {
                throw new Error('audio response unavailable');
            }

            const responseLength = Number(response.headers.get('Content-Length') || 0);
            const range = responseContentRange(response.headers);
            if ((range?.start || 0) !== (seek?.rangeStart || 0) ||
                (seek?.rangeStart && range.total !== seek.totalBytes)) {
                void response.body.cancel().catch(() => {});
                throw new Error('Unexpected audio range');
            }
            const totalBytes = range?.total || seek?.totalBytes || responseLength;
            const contentType = String(response.headers.get('Content-Type') || '').split(';', 1)[0].trim().toLowerCase();
            if (contentType && !['audio/mpeg', 'audio/mp3', 'application/octet-stream'].includes(contentType)) {
                response.body.cancel?.().catch?.(() => {});
                throw new Error('audio response format is incompatible');
            }
            // For a single-track loop, normal MSE lookahead already reads
            // from byte zero after the suffix. Never race it with a prefix fill.
            if (this.resume && seek?.rangeStart && !cached && nextCompatibleIndex(request.index, 1) !== request.index) {
                const item = bufferTrack(media, response, seek.rangeStart, this.resume.result);
                if (item) response = bufferedResponse(item, seek.rangeStart);
            }

            const start = this.bufferedEnd();
            const segment = {
                index: request.index,
                source: media.url,
                identity: mediaIdentity(media),
                start,
                end: null,
                duration: null,
                durationHint: 0,
                presentationDuration: 0,
                totalBytes,
                rangeStart: range?.start || seek?.rangeStart || 0,
                localOffset: seek?.localOffset || 0,
                pendingSeekLocal: seek?.seekSeconds,
                pendingSeekGlobal: seek ? start + seek.seekSeconds - seek.localOffset : null,
                partial: false,
            };
            if (seek?.duration) {
                segment.durationHint = seek.duration;
                latchPresentationDuration(segment, seek.duration);
            }
            if (window.FrontierPublicSession) {
                segment.reuseUntil = response.reuseUntil ?? Date.now() + audioPreloadLifetime(response.headers);
            }
            Object.defineProperty(segment, 'sourceKey', {value:key});
            request.segment = segment;
            this.segments.push(segment);
            if (!this.activeSegment) this.activeSegment = segment;
            const reader = response.body.getReader();
            request.reader = reader;
            let bytes = 0;
            let pending = [];
            let pendingBytes = 0;
            let pendingSince = 0;
            let nextRead = null;
            let firstAppend = true;
            let undecodedBytes = 0;
            let decodedEnd = start;

            const frames = seek && (this.resume || seek.rangeStart) ? new ResumeFrames(seek.seekSeconds - seek.localOffset) : null;
            const flush = async (final = false) => {
                if (!pendingBytes && !(final && frames?.tail.length)) return;
                let merged = concatChunks(pending, pendingBytes);
                pending = [];
                pendingBytes = 0;
                pendingSince = 0;
                if (!presentationDuration(segment) || (firstAppend && seek && !seek.rangeStart && this.resume)) {
                    const estimate = estimateMp3Duration(merged, totalBytes, Boolean(this.resume && seek));
                    if (estimate > 0) {
                        if (this.resume && seek?.duration && Math.abs(estimate - seek.duration) > 1) {
                            throw new Error('Audio duration changed');
                        }
                        segment.durationHint = estimate;
                        latchPresentationDuration(segment, estimate);
                        if (segment === this.activeSegment || (!this.activeSegment && this.segments[0] === segment)) {
                            art?._syncTime?.();
                        }
                    }
                }
                if (frames) {
                    merged = frames.prepare(merged, final);
                    if (!merged.length) return;
                    if (firstAppend && frames.delay) this.sourceBuffer.timestampOffset = -frames.delay / frames.rate;
                }
                for (let offset = 0; offset < merged.length; offset += APPEND_BATCH_BYTES) {
                    await this.appendBytes(merged.subarray(offset, offset + APPEND_BATCH_BYTES));
                    // A packet split can add one short append. Advance the
                    // paused decode window before waiting for more space.
                    if (offset + APPEND_BATCH_BYTES < merged.length) this.applyPendingSeek(segment);
                }
                if (firstAppend && segment === this.activeSegment) this.preloadNext();
                const nextEnd = this.bufferedEnd();
                undecodedBytes = nextEnd > decodedEnd ? 0 : undecodedBytes + merged.byteLength;
                decodedEnd = nextEnd;
                if (undecodedBytes >= MAX_UNDECODED_BYTES) {
                    throw new Error('audio decoder made no progress within bounded input window');
                }
                this.applyPendingSeek(segment);
                firstAppend = false;
            };

            try {
                while (!this.closed && session === this) {
                    if (!nextRead) nextRead = reader.read();
                    // Retain the same read when a flush deadline wins. Issuing a
                    // second read here would lose or reorder the next bytes.
                    const result = pendingBytes
                        ? await readBeforeFlushDeadline(nextRead, APPEND_MAX_WAIT_MS - (Date.now() - pendingSince))
                        : await nextRead;
                    if (result === null) {
                        await flush();
                        continue;
                    }
                    nextRead = null;
                    const {done, value} = result;
                    if (done) break;
                    bytes += value.byteLength;
                    if (!Number.isSafeInteger(bytes)) throw new Error('audio response byte count invalid');
                    // Fetch chunk sizes are browser-controlled and may be several
                    // MiB after backpressure. Bound each individual MSE append.
                    let offset = 0;
                    while (offset < value.byteLength) {
                        // High-bitrate pre-roll can span two startup batches.
                        // Do not wait for the steady-state buffer before first sound.
                        const threshold = firstAppend || (seek && this.resume) ? FIRST_APPEND_BYTES : APPEND_BATCH_BYTES;
                        const length = Math.min(threshold - pendingBytes, value.byteLength - offset);
                        if (!pendingBytes) pendingSince = Date.now();
                        pending.push(value.subarray(offset, offset + length));
                        pendingBytes += length;
                        offset += length;
                        if (pendingBytes >= threshold) await flush();
                    }
                    if (pendingBytes && Date.now() - pendingSince >= APPEND_MAX_WAIT_MS) await flush();
                }
                if (request.controller.signal.aborted) return false;
                await flush(true);
                if (responseLength && bytes !== responseLength) throw new Error('audio response length mismatch');
            } finally {
                // Cancel partially consumed responses on switch or decoder failure.
                void reader.cancel().catch(() => {});
            }

            const end = this.bufferedEnd();
            if (end <= start + 0.01) {
                this.segments = this.segments.filter(item => item !== segment);
                throw new Error('audio response produced no decodable frames');
            }
            segment.end = end;
            this.applyPendingSeek(segment);
            segment.duration = Math.max(0, end - start);
            latchPresentationDuration(segment, segment.duration);
            art?._syncTime?.();
            art?._syncBuffered?.();
            return true;
        }

        futureSegmentCount() {
            const now = Number(art?.video?.currentTime) || 0;
            return this.segments.filter(segment => segment.end === null || segment.end > now + BOUNDARY_EPSILON).length;
        }

        async ensureLookahead() {
            if (this.appendPromise || this.closed || this.blockedError || session !== this) return this.appendPromise;
            this.appendPromise = (async () => {
                while (!this.closed && session === this && !this.trimming && this.futureSegmentCount() < LOOKAHEAD_TRACKS) {
                    const index = this.nextAppendIndex();
                    if (index === null) break;
                    await this.appendTrack(index);
                }
                if (!this.closed && !this.segments.length) throw new Error('no continuous audio track could be appended');
            })();
            try {
                await this.appendPromise;
            } finally {
                this.appendPromise = null;
            }
        }

        async pruneBeforeActive() {
            if (!this.activeSegment || !this.sourceBuffer || this.sourceBuffer.updating || !art?.video) return;
            return this.serializeSourceBuffer(async () => {
                if (!this.activeSegment || !art?.video) return;
                const globalTime = Number(art.video.currentTime) || 0;
                if (globalTime < this.activeSegment.start + PRUNE_AFTER_SECONDS) return;
                // A long active song must release its own played frames too.
                // Segment offsets/durations remain independent of retained MSE
                // ranges; seeking into released audio uses the existing Range path.
                const removeEnd = Math.max(0, globalTime - MAX_BUFFER_BEHIND_SECONDS);
                if (removeEnd < this.lastPrunedBefore + PRUNE_MIN_STEP_SECONDS) return;
                const ranges = this.sourceBuffer.buffered;
                if (!ranges?.length || ranges.start(0) >= removeEnd) return;
                try {
                    await waitForEvent(this.sourceBuffer, 'updateend', ['error', 'abort'],
                        this.fetchController.signal, () => this.sourceBuffer.remove(0, removeEnd));
                    this.lastPrunedBefore = removeEnd;
                    this.segments = this.segments.filter(segment => segment === this.activeSegment
                        || segment.end === null || segment.end > removeEnd + BOUNDARY_EPSILON);
                } catch (_error) {
                    // Pruning is an optimization; playback must not depend on it.
                }
            });
        }

        syncTrackFromVideo() {
            if (this.closed || session !== this || !art?.video) return;
            const globalTime = Number(art.video.currentTime) || 0;
            let candidate = this.activeSegment;
            for (const segment of this.segments) {
                if (globalTime < segment.start) break;
                candidate = segment;
            }
            if (candidate && candidate !== this.activeSegment) {
                const previousIndex = this.activeSegment?.index ?? currentIndex;
                // The player's duration refers to the active segment. Settle
                // the outgoing track before handing that clock to its successor.
                void reportValidPlayback();
                if (typeof sampleMusic === 'function') sampleMusic('switch');
                this.activeSegment = candidate;
                activateBusinessTrack(candidate.index, skippedBetween(previousIndex, candidate.index));
                if (art.playing && typeof sampleMusic === 'function') sampleMusic('playing');
                this.preloadNext();
                void this.ensureLookahead().catch(error => this.fail(error));
            }
            void this.pruneBeforeActive().catch(error => this.fail(error));
        }

        async start() {
            await this.waitSourceOpen();
            if (this.closed || session !== this) return;
            this.mediaSource.duration = Number.POSITIVE_INFINITY;
            this.sourceBuffer = this.mediaSource.addSourceBuffer(MIME);
            this.sourceBuffer.mode = 'sequence';
            void this.ensureLookahead().catch(error => this.fail(error));
        }

        fail(error) {
            if (this.closed || session !== this || this.blockedError) return;
            if (this.resume && this.resume === musicResume &&
                (!this.activeSegment || Number.isFinite(this.activeSegment.pendingSeekGlobal))) {
                finishMusicResume(error);
                return;
            }
            const media = currentMediaList?.[currentIndex];
            // Once MSE is open, a rejected stream (even before its first byte)
            // must never trigger a second, native playback attempt.
            if (this.sourceBuffer) {
                keepPreloads(null, null);
                // Keep the current media session and unfinished business track.
                // Decoder/state errors are not transport retries or auto-next.
                this.blockedError = {name: error?.name || 'Error', message: String(error?.message || error)};
                // Lookahead can fail while the current track still plays.
                // Keep the diagnostic private and wait for actual starvation.
                const video = art.video;
                const notifyIfStopped = () => {
                    if (session !== this || this.closed) return;
                    if (!video.error) {
                        if (video.readyState >= 3) return;
                        // Initial append and buffered seeks can temporarily drop
                        // below HAVE_CURRENT_DATA. A stalled decoder with only
                        // the current frame may still report a buffered tail.
                        if (video.seeking || video.readyState < 2) {
                            const ranges = video.buffered;
                            for (let i = 0; i < ranges?.length; i++) {
                                if (ranges.start(i) <= video.currentTime && video.currentTime < ranges.end(i)) return;
                            }
                        }
                    }
                    art.showPlaybackStop();
                };
                video.addEventListener('waiting', notifyIfStopped, {signal: this.fetchController.signal});
                notifyIfStopped();
                console.warn('FrontierCloud audio pipeline held', this.blockedError);
                return;
            }
            const index = currentIndex;
            this.stop();
            if (!media) return;
            legacy.initPlayer(media, index);
            console.warn('FrontierCloud continuous audio fallback', error);
        }

        stop() {
            if (this.closed) return;
            this.closed = true;
            this.cancelRead();
            this.fetchController.abort();
            this.prefetch?.controller.abort();
            for (const [key, item] of preloads) {
                if (!item.ready) forgetPreload(key);
            }
            window.clearTimeout(this.seekTimer);
            if (session === this) {
                session = null;
            }
            if (activeObjectUrl === this.objectUrl) activeObjectUrl = null;
            try { URL.revokeObjectURL(this.objectUrl); } catch (_error) { /* already released */ }
        }
    }

    const baseCurrentTime = Object.getOwnPropertyDescriptor(FrontierMediaPlayer.prototype, 'currentTime');
    const baseDuration = Object.getOwnPropertyDescriptor(FrontierMediaPlayer.prototype, 'duration');
    const baseSyncTime = FrontierMediaPlayer.prototype._syncTime;
    const baseSyncBuffered = FrontierMediaPlayer.prototype._syncBuffered;

    Object.defineProperty(FrontierAudioPlayer.prototype, 'currentTime', {
        configurable: true,
        get() {
            return session?.owns(this) ? session.localTime() : baseCurrentTime.get.call(this);
        },
        set(value) {
            if (session?.owns(this)) session.seekLocal(value);
            else baseCurrentTime.set.call(this, value);
        },
    });
    Object.defineProperty(FrontierAudioPlayer.prototype, 'duration', {
        configurable: true,
        get() {
            return session?.owns(this) ? session.localDuration() : baseDuration.get.call(this);
        },
    });
    Object.defineProperty(FrontierAudioPlayer.prototype, 'confirmedTime', {
        get() {
            if (this._positioning) return null;
            if (session?.owns(this) && (!session.activeSegment || session.seekTimer != null ||
                Number.isFinite(session.activeSegment.pendingSeekGlobal))) return null;
            return this.currentTime;
        },
    });
    FrontierAudioPlayer.prototype._syncTime = function continuousSyncTime() {
        if (session?.owns(this)) session.syncTimeUi(this);
        else baseSyncTime.call(this);
    };
    FrontierAudioPlayer.prototype._syncBuffered = function continuousSyncBuffered() {
        if (session?.owns(this)) session.syncBufferedUi(this);
        else baseSyncBuffered.call(this);
    };

    async function startContinuous(index, options = {}) {
        session?.stop();
        discardNextPreload();
        if (activeObjectUrl) {
            try { URL.revokeObjectURL(activeObjectUrl); } catch (_error) { /* stale object URL */ }
            activeObjectUrl = null;
            activeObjectBytes = 0;
        }

        const next = new ContinuousAudioSession(options);
        session = next;
        const media = currentMediaList[index];
        ++playerSwitchSequence;
        currentIndex = index;

        if (art) {
            art.url = next.objectUrl;
            art.title = middleEllipsis(media.title, 54);
        } else {
            art = new FrontierAudioPlayer({
                container: '#artplayer',
                video: options.video,
                url: next.objectUrl,
                title: middleEllipsis(media.title, 54),
            });
            bindPlayerBusinessEvents();
        }
        activeObjectUrl = next.objectUrl;
        next.player = art;
        if (options.resume) {
            options.resume.stop = () => next.stop();
            options.resume.complete = () => { next.resume = null; };
        }
        art._positioning = Boolean(next.initialSeek);
        if (next.initialSeek && !options.preserveBusinessState) art._playRequested = true;
        if (!options.preserveBusinessState) activateBusinessTrack(index);

        if (!next.initialSeek) void art.play();
        try {
            await next.start();
        } catch (error) {
            next.fail(error);
        }
    }

    applyMediaCatalog = function applyContinuousAudioCatalog(entries, request) {
        const previous = currentMediaList;
        const active = session;
        annotateCatalog(entries);
        if (Array.isArray(entries) && !entries.length) {
            keepPreloads(null, null);
        }
        legacy.applyMediaCatalog(entries, request);
        if (active && active === session && !art?.url) active.stop();
        if (active && active === session && entries === currentMediaList && previous !== entries) {
            active.reconcileCatalog(previous);
        }
        decoratePlaylist();
    };

    initPlayer = function initContinuousAwarePlayer(media, index, options = {}) {
        if (!streamCompatible(media)) {
            session?.stop();
            keepPreloads(null, null);
            legacy.initPlayer(media, index, options);
            if (browserSupportsContinuousAudio() && media?.type === 'audio' && !options.resume) {
                showNotice('Single-track playback only. This track will be skipped in continuous playback.');
            }
            return;
        }
        if (Number.isFinite(options.seekSeconds) || !session?.playBuffered(index)) {
            void startContinuous(index, options).catch(error => {
                if (options.resume && options.resume === musicResume) finishMusicResume(error);
                else art?.showPlaybackStop();
            });
        }
    };

    checkAndPreloadNext = function continuousTimeupdate(currentTime) {
        if (session?.owns(art)) {
            session.syncTrackFromVideo();
            return;
        }
        legacy.checkAndPreloadNext(currentTime);
    };

    playNext = function playNextContinuousAware() {
        if (browserSupportsContinuousAudio()) {
            const index = nextCompatibleIndex(currentIndex, 1);
            if (index !== null) {
                selectMedia(index);
                return;
            }
        }
        legacy.playNext();
    };

    playPrev = function playPrevContinuousAware() {
        if (browserSupportsContinuousAudio()) {
            const index = nextCompatibleIndex(currentIndex, -1);
            if (index !== null) {
                selectMedia(index);
                return;
            }
        }
        legacy.playPrev();
    };

    window.addEventListener('public-session-ended', () => {
        session?.stop();
        keepPreloads(null, null);
    });

    window.frontierCloudContinuousAudio = {
        installed: true,
        mime: MIME,
        lookahead_tracks: LOOKAHEAD_TRACKS,
        append_batch_bytes: APPEND_BATCH_BYTES,
        append_max_wait_ms: APPEND_MAX_WAIT_MS,
        first_append_bytes: FIRST_APPEND_BYTES,
        max_buffer_ahead_seconds: MAX_BUFFER_AHEAD_SECONDS,
        max_buffer_behind_seconds: MAX_BUFFER_BEHIND_SECONDS,
        supported: browserSupportsContinuousAudio,
        compatible: streamCompatible,
        status: () => ({
            active: Boolean(session?.owns(art)),
            current_index: currentIndex,
            presentation_duration: session?.localDuration() || 0,
            active_segment: session?.activeSegment ? {...session.activeSegment} : null,
            buffered_tracks: session?.segments?.length || 0,
            buffered_ahead_seconds: session?.bufferedAhead() || 0,
            retained_buffer_seconds: session?.sourceBuffer?.buffered?.length
                ? session.bufferedEnd() - session.sourceBuffer.buffered.start(0) : 0,
            quota_wait_count: session?.quotaWaitCount || 0,
            pipeline_error: session?.blockedError || null,
            prefetched_tracks: Array.from(preloads.values()).filter(item => item.ready).length,
            preload_bytes: Array.from(preloads.values()).reduce((sum, item) => sum + item.bytes.length, 0),
        }),
    };
})();
