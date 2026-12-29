// Known PCM windows check the test probe itself, without a browser or FFmpeg.
import assert from 'node:assert/strict';
import {test} from 'node:test';
import {markerTrack, readMarkerProbe} from './music_position_audio.mjs';

const fixture = markerTrack({durationMs: 8000});
function samples(track, ms) {
    return Array.from({length: 6400}, (_, i) => track.readInt16LE(44 + 2 * (ms * 16 + i)) / 32768);
}
function read(output, properties = {}) {
    return readMarkerProbe({
        waitForFunction: async () => {},
        evaluate: async () => ({samples: output, elements: 1, volume: 1, playClockMs: 999, ...properties}),
    }, fixture);
}

test('audio probe locates known windows without trusting the element clock', async () => {
    for (const ms of [0, 1374, 4230, 7600]) {
        const result = await read(samples(fixture, ms));
        assert.equal(result.positionMs, ms);
        assert.equal(result.startPulse, ms === 0);
    }
});

test('audio probe catches a 2 ms opening burst and rejects mismatched or missed output', async () => {
    const window = samples(fixture, 4230);
    window.splice(0, 32, ...samples(fixture, 0).slice(0, 32));
    assert((await read(window)).startPulse);
    await assert.rejects(read(samples(markerTrack({durationMs: 8000, seed: 5}), 4230)), /did not match/);
    await assert.rejects(read(window, {wrapped: true}), /missed the onset/);
    await assert.rejects(read(window, {muted: true}), /inaudible/);
    await assert.rejects(read(window, {elements: 2}), /multiple media/);
});
