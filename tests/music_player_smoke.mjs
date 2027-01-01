import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import vm from 'node:vm';

const player = readFileSync(new URL('../static/js/player.js', import.meta.url), 'utf8');
const continuous = readFileSync(new URL('../static/js/audio-continuous-stream.js', import.meta.url), 'utf8');
const rows = ['a', 'b'].map(id => ({
    resource_id: id, media_id: id, title: id, type: 'audio', url: '/' + id,
    media_path: 'music/live/' + id + '.mp3', content_version: id.repeat(64),
}));

function fixture(kind = 'audio') {
    const samples = [];
    const window = Object.assign(new EventTarget(), {
        FrontierPublicSession: {scope:'guest', signal:new AbortController().signal, takeResume() {}},
        FrontierMusicProgress: {begin() {}, sample(value, urgent) { samples.push({...value, urgent}); }},
    });
    const video = Object.assign(new EventTarget(), {
        currentTime:0, duration:275, paused:true, readyState:4, seeking:false,
    });
    const document = Object.assign(new EventTarget(), {
        querySelectorAll() { return []; }, querySelector() { return null; }, getElementById() { return null; },
    });
    const context = vm.createContext({
        currentMediaList:rows, window, document, video, navigator:{}, PLAYER_KIND:kind,
        setInterval, clearInterval, setTimeout, clearTimeout, performance, AbortController, DOMException,
    });
    const run = source => vm.runInContext(source, context);
    run(player);
    run(`
        art = Object.assign(Object.create(FrontierMediaPlayer.prototype), {video, _events:new Map()});
        resetPlaybackAccounting(currentMediaList[0]);
        checkAndPreloadNext = updateSynchronizedLyrics = startLyricClock = stopLyricClock = () => {};
        reportValidPlayback = () => {};
        bindPlayerBusinessEvents();
    `);
    return {video, window, run, samples, emit: name => run("art._emit('" + name + "')")};
}

{
    const {video, window, run} = fixture();
    const surface = Object.assign(new EventTarget(), {
        closest: () => null, getBoundingClientRect: () => ({top:0, height:100}),
    });
    window.surface = surface;
    window.track = 1;
    run(`
        document.getElementById = () => window.surface;
        playPrev = () => window.track--;
        playNext = () => window.track++;
        art.play = () => { video.paused = false; };
        setTimeout = fn => window.pending = fn;
        clearTimeout = () => { window.pending = null; };
        initAudioGestureControl();
    `);
    const tap = () => surface.dispatchEvent(Object.assign(new Event('click'), {clientY:20}));
    video.currentTime = 67;
    tap();
    window.pending();
    assert.equal(video.paused, false);
    assert.equal(video.currentTime, 67);
    assert.equal(window.track, 1);
    tap();
    window.pending();
    assert.equal(window.track, 2);
    video.paused = true;
    tap();
    tap();
    assert.equal(window.pending, null);
    assert.equal(video.paused, true);
    assert.equal(window.track, 1);
}

for (const kind of ['audio', 'video']) {
    const {video, window, run} = fixture(kind);
    run('playerPageBound = true; playPrev = () => window.track--; playNext = () => window.track++');
    window.track = 1;
    const press = (key, code = key) => window.dispatchEvent(Object.assign(
        new Event('keydown', {cancelable:true}), {key, code}));
    video.currentTime = 3;
    press('ArrowLeft');
    assert.equal(video.currentTime, 0);
    press('ArrowRight');
    assert.equal(video.currentTime, 5);
    assert(video.paused);
    video.paused = false;
    video.currentTime = video.duration - 2;
    press('ArrowRight');
    assert.equal(video.currentTime, video.duration);
    press('ArrowLeft');
    assert.equal(video.currentTime, video.duration - 5);
    assert.equal(video.paused, false);
    window.isContentEditable = true;
    assert.equal(press('ArrowRight'), true);
    assert.equal(video.currentTime, video.duration - 5);
    assert.equal(window.track, 1);
    press('MediaTrackNext');
    assert.equal(window.track, 2);
    press('Unidentified', 'MediaTrackPrevious');
    assert.equal(window.track, 1);
}

for (const kind of ['audio', 'video']) {
    const {video, emit, samples, window} = fixture(kind);
    emit('video:timeupdate');
    emit('video:seeking');
    video.currentTime = 137.42;
    emit('video:seeked');
    emit('pause');
    assert.equal(samples.length, 0, 'preselection must not overwrite the checkpoint');
    video.paused = false;
    emit('play');
    emit('video:playing');
    emit('video:timeupdate');
    assert.equal(samples.length, 0, 'playing alone does not prove advancement');
    video.currentTime += 0.1;
    emit('video:timeupdate');
    if (kind === 'video') {
        window.dispatchEvent(new Event('frontier-music-flush'));
        assert.equal(samples.length, 0);
        continue;
    }
    assert.equal(samples.length, 1);
    assert.equal(samples[0].position_ms, 137520);
    assert.equal(samples[0].duration_ms, 275000);
    assert.equal(samples[0].media, rows[0]);
    for (let i = 0; i < 20; i++) {
        video.currentTime += 0.1;
        emit('video:timeupdate');
    }
    assert.equal(samples.length, 3, 'publish once per second of actual listening');
    video.paused = true;
    emit('pause');
    assert.equal(samples.at(-1).state, 'paused');
    assert.equal(samples.at(-1).urgent, true);
    video.seeking = true;
    emit('video:seeking');
    video.currentTime = 42.3;
    emit('video:timeupdate');
    window.dispatchEvent(new Event('frontier-music-flush'));
    assert.equal(samples.at(-1).position_ms, 139520);
    video.seeking = false;
    emit('video:seeked');
    assert.equal(samples.at(-1).position_ms, 42300, 'a confirmed paused seek replaces the larger value');
    assert.equal(samples.at(-1).state, 'paused');
    assert.equal(samples.at(-1).urgent, true);
}

{
    const {run, samples, video, emit} = fixture();
    run('currentMediaList = currentMediaList.slice(0, 1)');
    video.paused = false;
    emit('video:playing');
    video.currentTime = 273.8;
    emit('video:timeupdate');
    video.readyState = 2;
    emit('video:waiting');
    assert.equal(samples.at(-1).position_ms, 273800);
    assert.equal(samples.at(-1).state, 'playing');
    video.ended = video.paused = true;
    video.currentTime = 275;
    emit('video:ended');
    assert.equal(samples.at(-1).state, 'completed');
    assert.equal(samples.at(-1).position_ms, 275000);
}

{
    const {run, video, emit, samples} = fixture();
    run(continuous.replace('window.frontierCloudContinuousAudio = {', `
        window.indexedSeek = indexedSeek;
        window.ResumeFrames = ResumeFrames;
        window.installSession = (segments) => {
            activeObjectUrl = 'blob:fixture';
            session = Object.assign(Object.create(ContinuousAudioSession.prototype), {
                objectUrl:activeObjectUrl, activeSegment:segments[0], segments,
                preloadNext() {}, ensureLookahead:async () => {}, async pruneBeforeActive() {},
            });
        };
        window.frontierCloudContinuousAudio = {`));
    run(`
        Object.setPrototypeOf(art, FrontierAudioPlayer.prototype);
        art._syncTime = art._syncBuffered = () => {};
        loadInlineLyrics = showSynchronizedLyrics = () => {};
        window.installSession([{start:0,end:100,index:0,presentationDuration:100},
            {start:100,end:375,index:1,presentationDuration:275}]);
    `);
    // 500 x 64 kb/s frames followed by 500 x 192 kb/s frames. Half the
    // duration occupies only a quarter of the bytes. Unindexed seeks must
    // never inherit a guessed offset from the download ratio.
    const bytes = new Uint8Array(384000);
    for (let frame = 0, offset = 0; frame < 1000; frame++) {
        const low = frame < 500;
        bytes.set([0xff,0xfb,low ? 0x54 : 0xb4,0], offset);
        offset += low ? 192 : 576;
    }
    const seek = {seekSeconds:18, duration:24, totalBytes:bytes.length};
    const plan = run('window.indexedSeek');
    const indexed = plan(seek, bytes);
    assert(indexed.rangeStart > 0);
    const frames = indexed.rangeStart <= 96000 ? indexed.rangeStart / 192 :
        500 + (indexed.rangeStart - 96000) / 576;
    assert(Math.abs(indexed.localOffset - frames * .024) < 1e-6);
    assert.equal(plan(seek).localOffset, 0);
    // The initial Info packet and 576 samples of encoder delay are not
    // playable time. A hot seek and an owner anchor share the same origin.
    bytes.set(Buffer.from('Info'), 36);
    bytes.set(Buffer.from('LAME'), 44);
    bytes[44 + 21] = 36;
    const warm = plan(seek, bytes);
    const warmFrames = warm.rangeStart <= 96000 ? warm.rangeStart / 192 :
        500 + (warm.rangeStart - 96000) / 576;
    assert.equal(warm.localOffset, ((warmFrames - 1) * 1152 - 576) / 48000);
    bytes[0] = 0;
    assert.equal(plan(seek, bytes).rangeStart, 0);
    // Unindexed MPEG-1, 48 kHz, 64 kb/s. Every frame after the first
    // two depends on two previous payloads. Split across arbitrary reads.
    const source = Buffer.alloc(192 * 35);
    for (let offset = 0; offset < source.length; offset += 192) {
        source.set([0xff,0xfb,0x54,0,offset >= 384 ? 100 : 0],offset);
        for (let i = 36; i < 192; i++) source[offset + i] = (offset + i) % 251;
    }
    const raw = source.slice().toString('hex');
    const packets = new (run('window.ResumeFrames'))(.49);
    const pieces = [];
    for (let i = 0; i < source.length; i += 133) {
        pieces.push(packets.prepare(source.subarray(i, i + 133), i + 133 >= source.length));
        assert(packets.tail.length < 2000);
    }
    assert.equal(packets.delay, 0, 'no guessed encoder delay for a missing Xing index');
    assert.equal(raw, source.toString('hex'), 'cached frames are immutable');
    const output = Buffer.concat(pieces);
    const payloads = data => {
        let offset = 0, history = Buffer.alloc(0);
        const result = [];
        while (offset < data.length) {
            assert.equal(data.readUInt16BE(offset), 0xfffb);
            const length = [0,32,40,48,56,64,80,96,112,128,160,192,224,256,320][data[offset+2] >> 4] * 3;
            const back = data[offset+4] * 2 + (data[offset+5] >> 7);
            if (data === output && result.length === 20) assert.equal(back, 0);
            const packet = data.subarray(offset + 36, offset + length);
            const main = Buffer.concat([history.subarray(history.length - back),packet]);
            result.push(main.subarray(0,156));
            history = Buffer.concat([history,packet]).subarray(-511);
            offset += length;
        }
        return result;
    };
    assert.deepEqual(payloads(output), payloads(source), 'preserve coded bits before, at and after the seek');
    const protectedInput = Buffer.from(source);
    protectedInput[1] = 0xfa;
    assert.deepEqual(Buffer.from(new (run('window.ResumeFrames'))(.49).prepare(protectedInput, true)), protectedInput);
    video.paused = false;
    emit('video:playing');
    video.currentTime = 99.94;
    emit('video:timeupdate');
    assert.equal(samples.at(-1).media, rows[0], 'a near boundary is not a track change');
    video.currentTime = 100.1;
    emit('video:timeupdate');
    assert.equal(samples.at(-1).urgent, true);
    assert.equal(samples.at(-1).position_ms, 99940, 'flush the outgoing track before handing off');
    video.currentTime = 100.42;
    emit('video:timeupdate');
    video.paused = true;
    emit('pause');
    assert.equal(samples.at(-1).media, rows[1]);
    assert.equal(samples.at(-1).position_ms, 420, 'subtract the actual segment start');
    assert.equal(samples.at(-1).duration_ms, 275000);
    run('window.installSession([{index:1,start:0,end:null,presentationDuration:275,pendingSeekLocal:210,pendingSeekGlobal:210}])');
    emit('video:seeked');
    emit('pause');
    assert.equal(samples.at(-1).position_ms, 420, 'a pending MSE seek is not an audible time');
}

{
    const {run, window, samples} = fixture();
    run('bindPlayerPage = () => {}; initPlayer = () => { window.started = true; }');
    window.frontierCloudPlayerCatalogConfig = {url:'/catalog'};
    let finish;
    window.FrontierCatalogCache = {fetch:() => new Promise(resolve => { finish = resolve; })};
    const controller = new AbortController();
    const record = {scope:'guest', position:{...rows[1], position_ms:42300, duration_ms:275000}};
    const start = () => window.FrontierStartMusic({record, signal:controller.signal});
    const pending = start();
    assert.equal(start(), pending, 'a second click cannot create another player');
    controller.abort();
    finish({entries:rows});
    await assert.rejects(pending, {name:'AbortError'});
    assert(!window.started, 'a late directory response cannot start after cancellation');
    for (const entries of [[rows[0]], [...rows, rows[1]], [rows[0], {...rows[1],content_version:'c'.repeat(64)}]]) {
        window.FrontierCatalogCache.fetch = async () => ({entries});
        await assert.rejects(window.FrontierStartMusic({record, signal:new AbortController().signal}),
            /Resume track unavailable/);
        assert(!window.started, 'never fall back to the first song or a new version');
    }
    assert.equal(samples.length, 0);
}

console.log('music-player-smoke-ok');
