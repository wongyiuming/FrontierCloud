import assert from 'node:assert/strict';
import fs from 'node:fs';
import vm from 'node:vm';

const source = fs.readFileSync(new URL('../static/js/audio-continuous-stream.js', import.meta.url), 'utf8');
new vm.Script(source);
const playerSource = fs.readFileSync(new URL('../static/js/player.js', import.meta.url), 'utf8');
assert.match(playerSource, /Number\(options\.volume\) : 1;/);
assert.doesNotMatch(source + playerSource, /volume:\s*0\.7\b/);
assert.doesNotMatch(source, /HANDOFF_SECONDS|pre-end-200ms|standby\.play|bridge_active/);
assert.doesNotMatch(source, /endOfStream\s*\(/);
assert.doesNotMatch(source, /Math\.max\(this\.activeSegment\.start, this\.bufferedEnd\(\)\)/);
assert.doesNotMatch(source, /await this\.appendBytes\(value\)/);
assert.doesNotMatch(source, /cache:\s*['"]no-store['"]/);
assert.match(source, /const MIME = 'audio\/mpeg'/);
assert.match(source, /sourceBuffer\.mode = 'sequence'/);
assert.match(source, /const LOOKAHEAD_TRACKS = 2/);
assert.match(source, /const FIRST_APPEND_BYTES = 64 \* 1024/);
assert.match(source, /const APPEND_BATCH_BYTES = 512 \* 1024/);
assert.match(source, /const MAX_BUFFER_AHEAD_SECONDS = 30/);
assert.match(source, /const SEEK_RANGE_ALIGNMENT_BYTES = 64 \* 1024/);
assert.match(source, /Range: `bytes=\$\{seek\.rangeStart\}-`/);
assert.match(source, /void startContinuous\(this\.activeSegment\.index, restart\)/);
assert.match(source, /pendingSeekGlobal/);
assert.match(source, /error\?\.name !== 'QuotaExceededError'/);
assert.match(source, /await this\.waitForAppendCapacity\(true\)/);
assert.match(source, /await this\.appendBufferOnce\(chunk\)/);
assert.match(source, /presentationDuration:\s*0/);
assert.match(source, /latchPresentationDuration\(segment, estimate\)/);
assert.match(source, /latchPresentationDuration\(segment, segment\.duration\)/);
assert.match(source, /FrontierAudioPlayer\.prototype\._syncTime = function continuousSyncTime/);
assert.match(source, /session\.syncTimeUi\(this\)/);
assert.match(source, /if \(!hasWarning && !existing\) return/);

class BasePlayer {
    get currentTime() { return 0; }
    set currentTime(_value) {}
    get duration() { return 0; }
    _syncTime() {}
    _syncBuffered() {}
}
class AudioPlayer extends BasePlayer {}

let legacyApplyCalls = 0;
let selectedIndex = null;
let querySelectorCalls = 0;
const activatedTracks = [];
const windowObject = {
    addEventListener(name, listener) { this[name] = listener; },
    setTimeout() { return 1; },
    clearTimeout() {},
};
const context = {
    PLAYER_KIND: 'audio',
    initPlayer() {},
    playNext() {},
    playPrev() {},
    checkAndPreloadNext() {},
    applyMediaCatalog() { legacyApplyCalls += 1; },
    renderPlaylist() {},
    selectMedia(index) { selectedIndex = index; },
    FrontierMediaPlayer: BasePlayer,
    FrontierAudioPlayer: AudioPlayer,
    MediaSource: class {
        static isTypeSupported(value) { return value === 'audio/mpeg'; }
    },
    URL: {
        createObjectURL() { return 'blob:fixture'; },
        revokeObjectURL() {},
    },
    window: windowObject,
    document: {
        querySelectorAll() { return []; },
        querySelector() { querySelectorCalls += 1; return null; },
        createElement() { return {className: '', textContent: ''}; },
        getElementById() { return null; },
    },
    console,
    setTimeout() { return 1; },
    clearTimeout() {},
    Uint8Array,
    ReadableStream,
    Headers,
    AbortController,
};
vm.createContext(context);
// The player supplies the policy and identity helpers to both playback paths.
vm.runInContext(playerSource.slice(playerSource.indexOf('const PRELOAD_MAX_BYTES'), playerSource.indexOf('const PLAYER_ICONS'))
    + playerSource.slice(playerSource.indexOf('function mediaIdentity'), playerSource.indexOf('function showCatalogUnavailable')), context);
const instrumented = source.replace(
    'window.frontierCloudContinuousAudio = {',
    'window.__estimateMp3Duration = estimateMp3Duration;\n'
        + '    window.__activateBusinessTrack = activateBusinessTrack;\n'
        + '    window.__presentationDuration = presentationDuration;\n'
        + '    window.__latchPresentationDuration = latchPresentationDuration;\n'
        + '    window.__seekRangePlan = seekRangePlan;\n'
        + '    window.__preload = {bufferTrack, bufferedResponse, keepPreloads, canPreload};\n'
        + '    window.__ContinuousAudioSession = ContinuousAudioSession;\n'
        + '    window.__setContinuousSessionForTest = value => { session = value; sessionGeneration = value.generation; };\n'
        + '    window.frontierCloudContinuousAudio = {',
);
vm.runInContext(instrumented, context);

const api = windowObject.frontierCloudContinuousAudio;
assert.equal(api.installed, true);
assert.equal(api.mime, 'audio/mpeg');
assert.equal(api.lookahead_tracks, 2);
assert.equal(api.append_batch_bytes, 512 * 1024);
assert.equal(api.append_max_wait_ms, 1000);
assert.equal(api.first_append_bytes, 64 * 1024);
assert.equal(api.max_buffer_ahead_seconds, 30);
assert.equal(api.max_buffer_behind_seconds, 30);
assert.doesNotMatch(source, /MAX_TRACK_BYTES|audio response exceeds byte guard/);
assert.equal(api.supported(), true);
assert.equal(api.compatible({type: 'audio', media_path: 'music/a/track.mp3'}), true);
assert.equal(api.compatible({type: 'audio', media_path: 'music/a/track.flac'}), false);
assert.equal(api.compatible({type: 'video', media_path: 'vido/a/track.mp3'}), false);

const estimated = vm.runInContext(`(() => {
    const cbrHeader = new Uint8Array(64 * 1024);
    cbrHeader.set([0xff, 0xfb, 0x90, 0x00], 0);
    return window.__estimateMp3Duration(cbrHeader, 1_600_000);
})()`, context);
assert.ok(Math.abs(estimated - 100) < 0.01, `expected stable 100 second estimate, got ${estimated}`);

const latchResult = vm.runInContext(`(() => {
    const segment = {presentationDuration: 0};
    const first = window.__latchPresentationDuration(segment, 100);
    const second = window.__latchPresentationDuration(segment, 120);
    return JSON.stringify([first, second, segment.presentationDuration, window.__presentationDuration(segment)]);
})()`, context);
assert.equal(latchResult, '[100,100,100,100]', 'presentation duration must be write-once even if later MSE duration grows');

const seekPlan = JSON.parse(vm.runInContext(
    'JSON.stringify(window.__seekRangePlan(75, 10 * 1024 * 1024, 100))',
    context,
));
assert.equal(seekPlan.seekSeconds, 75);
assert.equal(seekPlan.rangeStart, 7_798_784);
assert.ok(seekPlan.localOffset < 75, 'Range must begin before the requested time so the decoder can resynchronize');
assert.ok(75 - seekPlan.localOffset < 2, 'the prefetched decode lead should remain tightly bounded');

const quotaRetryResult = await vm.runInContext(`(async () => {
    const listeners = new Map();
    let appendCalls = 0;
    const sourceBuffer = {
        updating: false,
        addEventListener(name, callback) { listeners.set(name, callback); },
        removeEventListener(name, callback) {
            if (listeners.get(name) === callback) listeners.delete(name);
        },
        appendBuffer() {
            appendCalls += 1;
            if (appendCalls === 1) {
                const error = new Error('full');
                error.name = 'QuotaExceededError';
                throw error;
            }
            Promise.resolve().then(() => listeners.get('updateend')?.());
        },
    };
    const candidate = Object.create(window.__ContinuousAudioSession.prototype);
    Object.assign(candidate, {closed: false, generation: 7, fetchController: new AbortController(), sourceBuffer, quotaWaitCount: 0});
    const capacityCalls = [];
    candidate.waitUpdateEnd = async () => {};
    candidate.waitForAppendCapacity = async forced => { capacityCalls.push(Boolean(forced)); };
    window.__setContinuousSessionForTest(candidate);
    await candidate.appendBytes(new Uint8Array([1, 2, 3]));
    return JSON.stringify({appendCalls, capacityCalls, quotaWaitCount: candidate.quotaWaitCount});
})()`, context);
assert.equal(
    quotaRetryResult,
    '{"appendCalls":2,"capacityCalls":[false,true,false],"quotaWaitCount":1}',
    'quota pressure must retry the same append after silent capacity backpressure',
);

// Natural transitions invoke pruning from timeupdate while look-ahead appends
// are awaiting capacity. Both callers must share the same operation queue.
const operations = [];
const listeners = new Map();
let low = 0;
const target = {
    updating: false,
    buffered: {length: 1, start: () => low, end: () => 400},
    addEventListener(name, callback) {
        if (!listeners.has(name)) listeners.set(name, new Set());
        listeners.get(name).add(callback);
    },
    removeEventListener(name, callback) { listeners.get(name)?.delete(callback); },
    run(kind) {
        assert.equal(this.updating, false, 'append/remove must never overlap');
        this.updating = true;
        operations.push(kind);
        setImmediate(() => {
            this.updating = false;
            for (const callback of [...(listeners.get('updateend') || [])]) callback();
        });
    },
    appendBuffer() { this.run('append'); },
    remove(_start, end) { low = end; this.run('remove'); },
};
const serial = Object.create(windowObject.__ContinuousAudioSession.prototype);
const active = {index: 1, start: 316, end: null};
Object.assign(serial, {closed: false, generation: 8, fetchController: new AbortController(), sourceBuffer: target, segments: [active], activeSegment: active, lastPrunedBefore: 0});
serial.waitForAppendCapacity = async () => {};
context.art = {video: {currentTime: 320}};
windowObject.__setContinuousSessionForTest(serial);
await Promise.all([
    serial.appendBytes(new Uint8Array([1])),
    serial.pruneBeforeActive(),
    serial.pruneBeforeActive(),
    serial.appendBytes(new Uint8Array([2])),
]);
assert.equal(operations.filter(v => v === 'append').length, 2);
assert.equal(operations.filter(v => v === 'remove').length, 1, 'queued duplicate pruning must recheck ranges');
assert.equal(low, 290, 'keep thirty seconds behind the playback clock');
active.start = 0; // The same track can last hours: it must prune before any boundary.
context.art.video.currentTime = 400;
await serial.pruneBeforeActive();
assert.equal(low, 370, 'played frames within a long active track must be released');
assert.equal(active.start, 0, 'pruning must preserve the business timeline');
context.art.video.currentTime = 402;
await serial.pruneBeforeActive();
assert.equal(low, 370, 'avoid frequent tiny SourceBuffer removals');
target.appendBuffer = () => { throw new DOMException('full', 'QuotaExceededError'); };
await assert.rejects(serial.appendBufferOnce(new ArrayBuffer(1)), {name: 'QuotaExceededError'});
assert([...listeners.values()].every(set => !set.size), 'a synchronous append failure must release all event handlers');
target.appendBuffer = () => {};
const pendingAppend = serial.appendBufferOnce(new ArrayBuffer(1));
await new Promise(setImmediate);
assert.equal(listeners.get('updateend').size, 1);
serial.fetchController.abort();
await assert.rejects(pendingAppend, {name: 'AbortError'});
assert([...listeners.values()].every(set => !set.size), 'a track switch must settle a pending append even without updateend');

// A slow Direct transfer must deliver partial batches while its next read is
// pending, without consuming that read twice or changing byte order.
context.currentMediaList = [{type: 'audio', media_path: 'music/direct/song.mp3', url: '/fixture'}];
context.currentIndex = 0;
const stops = [];
context.art = {_syncTime() {}, _syncBuffered() {}, notice: {}, video: Object.assign(new EventTarget(), {buffered: {length: 0}}),
    showPlaybackStop(...args) { stops.push(args); }};
function transferCandidate(reader, total) {
    const candidate = Object.create(windowObject.__ContinuousAudioSession.prototype);
    let appended = 0;
    const batches = [];
    Object.assign(candidate, {
        closed: false, generation: 9, segments: [], activeSegment: null, sourceBuffer: {},
        fetchController: new AbortController(), initialSeek: null,
        bufferedEnd: () => appended / 32768,
        appendBytes: async bytes => { batches.push(bytes); appended += bytes.byteLength; },
    });
    context.fetch = async () => ({
        ok: true,
        headers: {get(name) { return name === 'Content-Length' ? String(total) : 'audio/mpeg'; }},
        body: {getReader() { return reader; }},
    });
    windowObject.__setContinuousSessionForTest(candidate);
    return {candidate, batches};
}
const slowChunks = [new Uint8Array(65536).fill(1), new Uint8Array(32768).fill(2), new Uint8Array(65536).fill(3)];
let slowReads = 0;
let finishRead;
let readerCancelled = false;
const slowReader = {
    read() {
        slowReads += 1;
        if (slowReads < 3) return Promise.resolve({done: false, value: slowChunks[slowReads - 1]});
        if (slowReads === 3) return new Promise(resolve => { finishRead = resolve; });
        return Promise.resolve({done: true});
    },
    cancel() { readerCancelled = true; return Promise.resolve(); },
};
const timers = new Map();
let timerSequence = 0;
windowObject.setTimeout = (callback, delay) => { timers.set(++timerSequence, {callback, delay}); return timerSequence; };
windowObject.clearTimeout = id => timers.delete(id);
// A buffered correction supersedes a queued distant seek. The decode
// head may need several bounded windows to reach a low-bitrate target.
{
    const session = new windowObject.__ContinuousAudioSession();
    const segment = {index: 0, start: 0, end: null, presentationDuration: 180, totalBytes: 500000};
    session.activeSegment = segment;
    windowObject.__setContinuousSessionForTest(session);
    const original = context.art;
    let resumes = 0, tail = 32;
    const video = {currentTime: 0, buffered: {length: 1, start: () => 0, end: () => tail}};
    context.art = {video, playRequested: true, play() { resumes++; }};
    session.seekLocal(90);
    assert.equal(timers.size, 1);
    session.seekLocal(4);
    assert.equal(video.currentTime, 4);
    assert.equal(timers.size, 0, 'a new buffered seek cancels the delayed restart');
    Object.assign(segment, {pendingSeekLocal: 150, pendingSeekGlobal: 65});
    video.currentTime = 0;
    session.applyPendingSeek(segment);
    assert(video.currentTime > 31 && video.currentTime < 32);
    assert.equal(resumes, 0);
    tail = 64.99;
    session.applyPendingSeek(segment);
    assert.equal(segment.pendingSeekGlobal, 65, 'a partial read is not proof of end');
    segment.end = tail;
    session.applyPendingSeek(segment);
    assert.equal(segment.pendingSeekGlobal, null);
    assert.equal(segment.pendingSeekLocal, null);
    assert.equal(resumes, 1);
    assert(video.currentTime > 64.9 && video.currentTime < tail);
    context.art = original;
}

const slow = transferCandidate(slowReader, slowChunks.reduce((sum, chunk) => sum + chunk.length, 0));
const transferring = slow.candidate.appendTrack(0);
await new Promise(setImmediate);
assert.deepEqual(slow.batches.map(bytes => bytes.length), [65536]);
assert.equal(slowReads, 3);
assert.equal(timers.size, 1, 'one deadline must guard the retained network read');
const deadline = [...timers.values()][0];
assert.ok(deadline.delay <= 1000);
deadline.callback();
await new Promise(setImmediate);
assert.deepEqual(slow.batches.map(bytes => bytes.length), [65536, 32768], 'received audio must flush before another network chunk arrives');
assert.equal(slowReads, 3, 'a deadline must not issue an additional concurrent reader.read');
finishRead({done: false, value: slowChunks[2]});
await transferring;
assert.deepEqual(slow.batches.flatMap(bytes => Array.from(bytes)), slowChunks.flatMap(bytes => Array.from(bytes)));
assert.equal(readerCancelled, true);
assert.equal(timers.size, 0, 'all flush timers must be released');

// Chromium may hand over a multi-MiB chunk after consumer backpressure. Every
// append must still honor the startup/regular caps and preserve exact bytes.
const largeChunk = Uint8Array.from({length: 2 * 1024 * 1024 + 37}, (_, index) => index % 251);
let largeRead = 0;
const large = transferCandidate({
    read: async () => largeRead++ === 0 ? {done: false, value: largeChunk} : {done: true},
    cancel: async () => {},
}, largeChunk.length);
await large.candidate.appendTrack(0);
assert.equal(large.batches[0].length, 65536);
assert.ok(large.batches.every(bytes => bytes.length <= 512 * 1024), 'MSE append size must not depend on native fetch chunk size');
assert.deepEqual(Buffer.concat(large.batches), Buffer.from(largeChunk));

// Cross the former 128 MiB ceiling with both known and unknown response lengths.
// Reuse one bounded network chunk and discard appended bytes in the test sink.
for (const advertisedLength of [200 * 1024 * 1024, 0]) {
    const chunk = new Uint8Array(512 * 1024);
    let reads = 0, delivered = 0, maxAppend = 0;
    const long = transferCandidate({
        read: async () => reads++ < 400 ? {done: false, value: chunk} : {done: true},
        cancel: async () => {},
    }, advertisedLength);
    long.candidate.appendBytes = async bytes => {
        delivered += bytes.byteLength;
        maxAppend = Math.max(maxAppend, bytes.byteLength);
    };
    long.candidate.bufferedEnd = () => delivered / 32768;
    await long.candidate.appendTrack(0);
    assert.equal(delivered, 200 * 1024 * 1024);
    assert.ok(maxAppend <= 512 * 1024);
    assert.ok(long.candidate.segments[0].end > 0);
}

// Removing the total-file cap must not let a malformed body accumulate forever
// in the browser's MPEG parser without producing any decodable audio.
let malformedReads = 0, malformedCancelled = false;
const malformed = transferCandidate({
    read: async () => { malformedReads++; return {done: false, value: new Uint8Array(512 * 1024)}; },
    cancel: async () => { malformedCancelled = true; },
}, 0);
malformed.candidate.bufferedEnd = () => 0;
malformed.candidate.appendBytes = async () => {};
await assert.rejects(malformed.candidate.appendTrack(0), /decoder made no progress/);
assert.ok(malformedReads <= 33, 'stop a non-decoding stream after a bounded number of batches');
assert.equal(malformedCancelled, true);
assert.equal(malformed.candidate.segments[0].end, null);

let errorRead = 0;
const broken = transferCandidate({
    read: async () => errorRead++ === 0 ? {done: false, value: largeChunk} : {done: true},
    cancel: async () => {},
}, largeChunk.length);
let appendCalls = 0;
broken.candidate.sourceBuffer = {};
broken.candidate.appendBytes = async () => {
    if (appendCalls++ > 0) throw Object.assign(new Error('decoder state failure'), {name:'InvalidStateError'});
};
await assert.rejects(broken.candidate.appendTrack(0), /decoder state failure/);
assert.equal(broken.candidate.segments[0].end, null, 'an interrupted track must never become an early completed boundary');
broken.candidate.fail(Object.assign(new Error('decoder state failure'), {name:'InvalidStateError'}));
assert.equal(broken.candidate.closed, false, 'runtime failure must hold the same session');
assert.equal(broken.candidate.blockedError.name, 'InvalidStateError');
assert.equal(context.currentMediaList[0].continuous_stream_runtime_skip, undefined);
assert.doesNotMatch(source, /markRuntimeSkip|连续流读取中断|将提前进入下一首/);

// Authorization can fail before any authenticated audio reaches MSE. Keep that
// failure terminal instead of creating a second native playback attempt.
stops.length = 0;
const unauthorized = transferCandidate({read: async () => ({done: true}), cancel: async () => {}}, 0);
unauthorized.candidate.fail(Object.assign(new Error('temporary authorization expired'), {status: 403}));
assert.equal(unauthorized.candidate.closed, false);
assert.equal(unauthorized.candidate.blockedError.message, 'temporary authorization expired');
assert.deepEqual(stops, [[]], 'request a user action without passing through the raw error');
assert.equal(context.art.notice.show, undefined);
assert.equal(unauthorized.candidate.fetchController.signal.aborted, false);

// A failed lookahead must not interrupt the track that is still playing.
// Once the session is replaced, even a later waiting event belongs to the new track.
for (const switched of [false, true]) {
    stops.length = 0;
    const video = Object.assign(new EventTarget(), {currentTime: 18, readyState: switched ? 0 : 4,
        seeking: false, buffered: {length: 1, start: () => 0, end: () => 42}});
    context.art.video = video;
    const {candidate} = transferCandidate({}, 0);
    context.activeObjectUrl = candidate.objectUrl = 'blob:lookahead';
    const first = {index: 0, start: 0, end: 42};
    Object.assign(candidate, {segments: [first], activeSegment: first});
    context.currentMediaList.push({type: 'audio', media_path: 'music/direct/next.mp3'});
    context.fetch = async () => { throw Object.assign(new Error('private denial'), {status: 403}); };
    await candidate.ensureLookahead().catch(error => candidate.fail(error));
    assert.equal(candidate.blockedError.message, 'private denial');
    assert.equal(context.currentIndex, 0);
    assert.deepEqual(stops, [], 'do not announce a future failure over playable audio');
    Object.assign(video, {currentTime: 5, seeking: true, readyState: 1});
    video.dispatchEvent(new Event('waiting'));
    assert.deepEqual(stops, [], 'a seek within buffered audio temporarily lowers readyState');
    if (switched) candidate.stop();
    // Chromium can exhaust the decoder while the range still contains a tail.
    Object.assign(video, {currentTime: 41.88, seeking: false, readyState: 2});
    video.dispatchEvent(new Event('waiting'));
    assert.deepEqual(stops, switched ? [] : [[]]);
    if (!switched) candidate.stop();
    context.currentMediaList.pop();
}

const stopController = new AbortController();
const stopping = Object.create(windowObject.__ContinuousAudioSession.prototype);
Object.assign(stopping, {closed: false, fetchController: stopController, objectUrl: 'blob:old'});
context.activeObjectUrl = 'blob:old';
windowObject.__setContinuousSessionForTest(stopping);
// A timeupdate can queue pruning just before a rejected play() tears down
// the session. Let the queued operation run only after that teardown.
const retiring = {index: 0, start: 0, end: null};
Object.assign(stopping, {sourceBuffer: target, activeSegment: retiring, segments: [retiring]});
stopping.syncTrackFromVideo();
assert(stopping.sourceBufferOperation, 'timeupdate must have queued a buffer operation');
stopping.stop();
await stopping.sourceBufferOperation;
await new Promise(setImmediate); // Surface any unhandled rejection from the detached prune.
assert(!stopping.blockedError, 'a retired session must not raise a playback error');
assert.equal(stopController.signal.aborted, true, 'switching tracks must abort the old Direct download');
assert.equal(context.activeObjectUrl, null);

const mp3Only = [
    {type: 'audio', media_path: 'music/a/one.mp3'},
    {type: 'audio', media_path: 'music/a/two.mp3'},
];
context.currentMediaList = mp3Only;
context.currentIndex = 0;
context.applyMediaCatalog(mp3Only);
assert.equal(legacyApplyCalls, 1);
assert.equal(querySelectorCalls, 1, 'all-MP3 catalog should only perform the single warning-existence lookup');

const entries = [
    {type: 'audio', media_path: 'music/a/legacy.flac'},
    {type: 'audio', media_path: 'music/a/stream.mp3'},
    {type: 'audio', media_path: 'music/a/legacy.m4a'},
];
context.currentMediaList = entries;
context.currentIndex = 0;
context.applyMediaCatalog(entries);
assert.equal(legacyApplyCalls, 2);
assert.match(entries[0].continuous_stream_skip_reason, /自动续播跳过/);
assert.equal(entries[1].continuous_stream_compatible, true);
assert.match(entries[2].continuous_stream_skip_reason, /自动续播跳过/);

context.playNext();
assert.equal(selectedIndex, 1, 'auto-next must skip incompatible audio and select the next MP3');

const videoWindow = {};
vm.runInNewContext(source, {PLAYER_KIND: 'video', window: videoWindow});
assert.equal(videoWindow.frontierCloudContinuousAudio, undefined, 'video pages must not install audio continuity');

Object.assign(context, {
    accountPlaybackTime() {}, reportValidPlayback() {}, resetPlaybackAccounting(media) { activatedTracks.push(media); },
    showSynchronizedLyrics() {}, loadInlineLyrics() {}, updateMediaSession() {},
    middleEllipsis: text => text,
    currentMediaList: [{title: 'First'}, {title: 'Second'}],
    art: {video: {currentTime: 11}, playing: false},
});
activatedTracks.length = 0;
windowObject.__activateBusinessTrack(0);
assert.equal(context.currentIndex, 0);
assert.equal(context.art.title, 'First');
const boundary = Object.create(windowObject.__ContinuousAudioSession.prototype);
const firstSegment = {index: 0, start: 0, end: 10};
Object.assign(boundary, {closed: false, generation: 12, activeSegment: firstSegment,
    segments: [firstSegment, {index: 1, start: 10, end: 20}],
    ensureLookahead: async () => {}, pruneBeforeActive: async () => {}});
windowObject.__setContinuousSessionForTest(boundary);
const outgoing = [];
context.reportValidPlayback = () => outgoing.push([context.currentIndex, boundary.activeSegment.index]);
boundary.syncTrackFromVideo();
assert.deepEqual(outgoing, [[0, 0]], 'the old track must never be reported using the incoming duration');
assert.deepEqual(activatedTracks, context.currentMediaList,
    'manual activation and automatic MSE boundary crossing must update playback accounting');
assert.equal(context.currentIndex, 1);
assert.equal(context.art.title, 'Second');

{
    const {bufferTrack, bufferedResponse, keepPreloads, canPreload} = windowObject.__preload;
    const media = {url: '/api/v1/media/stream?file_path=test.mp3', media_id: 'first', size_bytes: 4};
    const response = (policy, length = 4, age = 0, bodySize = length) => new Response(new Uint8Array(bodySize), {
        headers: {'Cache-Control': policy, 'Content-Length': String(length), Age: String(age)},
    });
    const policy = 'private, max-age=3600';
    const budget = 32 * 1024 * 1024;
    let ttl;
    windowObject.setTimeout = (_fn, delay) => { ttl = delay; return 1; };
    for (const blocked of ['no-store', 'no-cache, max-age=300', 'private', 'private, max-age=0']) {
        assert.equal(bufferTrack(media, response(blocked)), null);
    }
    assert.equal(bufferTrack(media, response(policy, 3)), null);
    assert.equal(bufferTrack(media, response(policy, 4, 3600)), null);
    assert.equal(canPreload({size_bytes: budget + 1}), false);
    assert.equal(canPreload({}), false);
    const cached = bufferTrack(media, response(policy));
    assert.equal(ttl, 300000);
    assert.equal(canPreload({size_bytes: budget - 4}), true);
    assert.equal(canPreload({size_bytes: budget - 3}), false);
    const body = bufferedResponse(cached).body;
    assert.equal((await new Response(body).arrayBuffer()).byteLength, 4);
    assert.equal(cached.ready, true);
    assert.equal(api.status().preload_bytes, 4);
    const expires = cached.expires;
    cached.bytes.set([1, 2, 3, 4]);
    const partial = bufferedResponse(cached, 2);
    const slice = (await partial.body.getReader().read()).value;
    assert.equal(slice.buffer, cached.bytes.buffer, 'seeking must not allocate another full-track buffer');
    assert.deepEqual([...slice], [3, 4]);
    assert.equal(partial.headers.get('Content-Range'), 'bytes 2-3/4');
    assert.equal(partial.headers.get('Content-Length'), '2');
    assert.equal(cached.headers.get('Content-Length'), '4');
    assert.equal(cached.headers.get('Content-Range'), null);
    assert.equal(cached.expires, expires);
    const clone = JSON.parse(JSON.stringify(media));
    keepPreloads({...clone, play_score: 9}, null);
    assert.equal(api.status().preload_bytes, 4, 'a fresh catalog object must retain its authorized bytes');
    assert.equal(canPreload(clone), false, 'the same source cannot be fetched twice');
    assert.equal(cached.expires, expires, 'a refresh cannot extend cache lifetime');
    media.media_id = 'replacement';
    keepPreloads(media, null);
    assert.equal(api.status().preload_bytes, 0);
    const stale = bufferTrack(media, response(policy, 4, 3599));
    assert.equal(ttl, 1000);
    stale.expires = Date.now() - 1;
    keepPreloads(media, null);
    assert.equal(api.status().preload_bytes, 0);
    for (const mutation of [{url:'/new'}, {object_id:'new'}, {size_bytes:5}, {transport:'Relay'}]) {
        const item = bufferTrack(media, response(policy));
        await new Response(bufferedResponse(item).body).arrayBuffer();
        keepPreloads({...media, ...mutation}, null);
        assert.equal(api.status().preload_bytes, 0, 'changed sources must lose their cached bytes');
    }
    for (const bodySize of [3, 5]) {
        const broken = bufferTrack(media, response(policy, 4, 0, bodySize));
        await assert.rejects(new Response(bufferedResponse(broken).body).arrayBuffer(), /length mismatch/);
        assert.equal(api.status().preload_bytes, 0);
    }
}

// A partial resume is playable before the prefix arrives. Only a complete,
// still-authorized pair of responses can become a reusable track.
for (const outcome of ['complete', 'expired', 'replaced', 'denied', 'interrupted', 'revoked']) {
    const {bufferTrack, bufferedResponse, keepPreloads} = windowObject.__preload;
    const media = {url:'/track.mp3', media_id:'resume', size_bytes:5};
    let start, signal;
    const started = new Promise(resolve => { start = resolve; });
    const headers = {'ETag':'"one"', 'X-Media-Read-Ahead':'300', 'Content-Length':'3', 'Content-Range':'bytes 2-4/5'};
    windowObject.FrontierPublicSession = {
        canReuse:() => true,
        async fetch(url, options) {
            assert.equal(url, media.url);
            assert.equal(options.headers.Range, 'bytes=0-1');
            assert.equal(options.headers['If-Range'], '"one"');
            assert.equal(options.priority, 'low');
            signal = options.signal;
            if (outcome === 'denied') return new Response(null, {status:403});
            if (outcome === 'revoked') {
                windowObject['public-session-buffer-clear']();
                assert(signal.aborted);
            }
            return new Response(new Uint8Array(outcome === 'interrupted' ? [1] : [1,2]), {
                status:206, headers:{...headers, 'Content-Range':'bytes 0-1/5', 'Content-Length':'2',
                    'X-Media-Read-Ahead':'10', ETag:outcome === 'replaced' ? '"two"' : '"one"'},
            });
        },
    };
    const item = bufferTrack(media, new Response(new Uint8Array([3,4,5]), {status:206,headers}), 2, started);
    assert.deepEqual([...new Uint8Array(await new Response(bufferedResponse(item, 2).body).arrayBuffer())], [3,4,5]);
    assert.equal(item.ready, false);
    assert.equal(signal, undefined);
    if (outcome === 'expired') item.expires = Date.now() - 1;
    start();
    await new Promise(resolve => setImmediate(resolve));
    assert.equal(item.ready, outcome === 'complete');
    if (item.ready) {
        assert(item.expires <= Date.now() + 10000);
        assert.equal(item.headers.get('Content-Range'), null);
        assert.equal(item.headers.get('Content-Length'), '5');
        assert.deepEqual([...new Uint8Array(await new Response(bufferedResponse(item).body).arrayBuffer())], [1,2,3,4,5]);
    }
    if (outcome === 'expired') assert.equal(signal, undefined);
    if (outcome === 'revoked') assert(signal.aborted);
    keepPreloads(null, null);
    assert.equal(api.status().preload_bytes, 0);
    delete windowObject.FrontierPublicSession;
}

// A catalog can arrive before the outstanding next-track fetch has even
// received headers. Rebind that read, and cancel only a superseded source.
for (const replace of [false, true]) {
    const [a, b, c] = ['a', 'b', 'c'].map(id => ({
        media_id:id, type:'audio', media_path:id + '.mp3', url:'/' + id, object_id:id,
    }));
    const previous = context.currentMediaList = [a, b];
    context.currentIndex = 0;
    const {candidate, batches} = transferCandidate({}, 0);
    const first = {index:0, start:0, end:10};
    Object.assign(candidate, {segments:[first], activeSegment:first});
    let resolveHeaders, pending;
    context.fetch = (url, {signal}) => new Promise(resolve => {
        assert.equal(url, b.url);
        pending = signal;
        resolveHeaders = resolve;
    });
    const read = candidate.appendTrack(1);
    const updated = replace ? {...b, object_id:'new-version'} : {...b};
    context.currentMediaList = [updated, c, {...a}];
    context.currentIndex = 2;
    candidate.reconcileCatalog(previous);
    assert.equal(pending.aborted, replace);
    assert.equal(first.index, 2);
    resolveHeaders(new Response(new Uint8Array(65536)));
    assert.equal(await read, !replace);
    assert.equal(batches.length, replace ? 0 : 1);
    if (!replace) assert.equal(candidate.segments[1].index, 0);
    assert.equal(candidate.nextAppendIndex(), replace ? 0 : 1);
    candidate.stop();
}

console.log('audio-continuous-stream-smoke-ok');
