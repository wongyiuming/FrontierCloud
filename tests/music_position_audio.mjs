// Synthetic media and a Playwright probe for measuring first decoded audio.
// Install after navigation, immediately before the real click. The page must
// use a same-origin or CORS-readable source for Web Audio to see its samples.
import assert from 'node:assert/strict';
import {spawnSync} from 'node:child_process';
import {mkdtempSync, readFileSync, rmSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join} from 'node:path';

const references = new WeakMap();
const rate = 16000;

export function markerTrack({durationMs, mode = 'wav', seed = 8, indexed = true, bitrate = '128k'}) {
    assert(Number.isSafeInteger(durationMs) && durationMs > 0 && durationMs <= 3600000);
    assert(Number.isInteger(seed) && seed > 0 && seed < 256);
    assert(['wav', 'mp3'].includes(mode));
    const wave = Buffer.alloc(44 + durationMs * 32);
    wave.write('RIFF', 0);
    wave.writeUInt32LE(wave.length - 8, 4);
    wave.write('WAVEfmt ', 8);
    wave.writeUInt32LE(16, 16);
    wave.writeUInt16LE(1, 20);
    wave.writeUInt16LE(1, 22);
    wave.writeUInt32LE(rate, 24);
    wave.writeUInt32LE(rate * 2, 28);
    wave.writeUInt16LE(2, 32);
    wave.writeUInt16LE(16, 34);
    wave.write('data', 36);
    wave.writeUInt32LE(wave.length - 44, 40);

    // A 3 kHz start pulse distinguishes a brief play-before-seek from
    // decoder transients. After it, a 500 Hz carrier changes signed
    // amplitude every 4 ms to mark a unique point on the timeline. Add a band
    // of noise in the second half so byte ratios are unreliable on VBR.
    let state = seed;
    function next() {
        state = (Math.imul(state, 1664525) + 1013904223) >>> 0;
        return state / 0x100000000;
    }
    const pcm = new Int16Array(wave.buffer, wave.byteOffset + 44, durationMs * 16);
    let amplitude;
    for (let i = 0; i < pcm.length; ++i) {
        if (!(i % 64)) amplitude = (next() < .5 ? -1 : 1) * (450 + next() * 1000);
        const noise = i > pcm.length / 2 ? (next() - .5) * 500 : 0;
        const carrier = i < rate / 8 ? 1200 * Math.sin(6 * Math.PI * (i % 32) / 16)
            : amplitude * Math.sin(Math.PI * (i % 32) / 16);
        pcm[i] = Math.round(carrier + noise);
    }
    const result = mode === 'wav' ? wave : encodeMP3(wave, indexed, bitrate);
    references.set(result, pcm);
    return result;
}

function encodeMP3(wave, indexed, bitrate) {
    // Use a seekable output to let FFmpeg write the complete Xing header.
    const dir = mkdtempSync(join(tmpdir(), 'fc-test-audio-'));
    try {
        const file = join(dir, 'marker.mp3');
        const run = spawnSync(process.env.FC_FFMPEG || 'ffmpeg', [
            '-v', 'error', '-i', 'pipe:0', '-ar', '48000', '-c:a', 'libmp3lame',
            ...(indexed ? ['-q:a','4','-write_xing','1'] : ['-b:a',bitrate,'-write_xing','0']), file,
        ], {input: wave, windowsHide: true});
        if (run.error) throw run.error;
        assert.equal(run.status, 0, run.stderr.toString());
        const mp3 = readFileSync(file);
        const header = mp3.subarray(0, 4096);
        if (indexed) assert(header.includes('Xing'), 'missing VBR metadata');
        else assert(!header.includes('Xing') && !header.includes('Info'), 'unexpected seek index');
        return mp3;
    } finally {
        rmSync(dir, {recursive: true, force: true});
    }
}

export async function attachMarkerProbe(page) {
    await page.evaluate(() => {
        const probe = window.markerProbe = {clicks: 0, attempts: 0, elements: 0};
        let context, click;
        const seen = new WeakSet();
        window.addEventListener('click', event => {
            if (!event.isTrusted) return;
            if (probe.clicks++) return;
            click = performance.now();
            context = new AudioContext({sampleRate: 48000});
            void context.resume();
        }, true);

        const original = HTMLMediaElement.prototype.play;
        HTMLMediaElement.prototype.play = function (...args) {
            if (!probe.attempts++) {
                probe.playClockMs = Math.round(this.currentTime * 1000);
                if (typeof art !== 'undefined' && art?.video === this) {
                    probe.trackClockMs = Math.round(art.currentTime * 1000);
                }
                probe.seeking = this.seeking;
            }
            if (!context) probe.premature = true;
            if (context && !seen.has(this)) {
                seen.add(this);
                probe.elements++;
                const source = context.createMediaElementSource(this);
                source.connect(context.destination);
                // The analyser retains a contiguous PCM window even if the
                // document is busy. A wrapped window is not onset evidence.
                const tap = context.createAnalyser();
                tap.fftSize = 32768;
                source.connect(tap);
                const windowPCM = new Float32Array(tap.fftSize);
                const poll = setInterval(() => {
                    tap.getFloatTimeDomainData(windowPCM);
                    const start = windowPCM.findIndex(x => Math.abs(x) > .001);
                    if (start < 0 || windowPCM.length - start < 48000 * .4) return;
                    clearInterval(poll);
                    probe.wrapped = start < 128;
                    probe.latencyMs = Math.round(performance.now() - click - (windowPCM.length - start) / 48);
                    probe.muted = this.muted;
                    probe.volume = this.volume;
                    probe.samples = Array.from(windowPCM.subarray(start, start + 19200).filter((_, i) => !(i % 3)));
                    source.disconnect(tap);
                }, 20);
            }
            return original.apply(this, args);
        };
    });
}

// Find the first sample by matching the recording against the whole
// candidate track, without consulting the player clock or requested seek.
// A sparse scan locates the marker, then a full-rate pass checks its onset.
function matchPosition(output, source) {
    function correlation(start, length, stride) {
        let xy = 0, xx = 0, yy = 0;
        for (let i = 0; i < length; i += stride) {
            const x = output[i], y = source[start + i];
            xy += x * y;
            xx += x * x;
            yy += y * y;
        }
        return xy / Math.sqrt(xx * yy);
    }
    let peak = -1, offset = 0;
    for (let start = 0; start + output.length <= source.length; start += 4) {
        const score = correlation(start, output.length, 61);
        if (score > peak) { peak = score; offset = start; }
    }
    const low = Math.max(0, offset - 4), high = Math.min(source.length - output.length, offset + 4);
    peak = -1;
    for (let start = low; start <= high; ++start) {
        const score = correlation(start, output.length, 1);
        if (score > peak) { peak = score; offset = start; }
    }
    assert(peak > .90, 'output did not match target marker, correlation ' + peak);
    // Include the decoder transient in a two-frame (48 ms) MP3 onset.
    const onset = correlation(offset, rate * .048, 1);
    assert(onset > .80, 'first 48 ms did not match target marker, correlation ' + onset);
    // Check overlapping 2 ms windows for the start pulse independently of
    // sample alignment. Do not discard an incorrect prefix to improve fit.
    let startPulse = false;
    for (let i = 0; i < rate * .048; i += 16) {
        let real = 0, imag = 0, power = 0;
        for (let j = 0; j < 32; ++j) {
            const sample = output[i + j], phase = 6 * Math.PI * j / 16;
            real += Math.cos(phase) * sample;
            imag += Math.sin(phase) * sample;
            power += sample * sample;
        }
        if (real * real + imag * imag > 16 * power * .70) startPulse = true;
    }
    return {positionMs: Math.round(offset * 1000 / rate), startPulse,
        correlation: +peak.toFixed(4), onset: +onset.toFixed(4)};
}

export async function readMarkerProbe(page, target) {
    const reference = references.get(target);
    assert(reference, 'supply the Buffer returned by markerTrack');
    await page.waitForFunction(() => Boolean(window.markerProbe?.samples), null, {timeout: 20000});
    const {samples, ...metrics} = await page.evaluate(() => window.markerProbe);
    assert(!metrics.premature, 'play request before the click');
    assert(!metrics.wrapped, 'missed the onset of the audio window');
    assert(!metrics.muted && metrics.volume > 0, 'inaudible playback');
    assert.equal(metrics.elements, 1, 'multiple media elements started');
    return {...metrics, ...matchPosition(Float32Array.from(samples), reference)};
}
