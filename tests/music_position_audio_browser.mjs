// Run with FC_CHROME_EXECUTABLE and FC_FFMPEG if absent from the default paths.
// This exercises the player with synthetic local data and a simulated resume
// decision. No public identity, node delivery or physical speaker is tested.
// FC_AUDIO_LONG=1 adds independent frame anchors and throttled media responses.
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {createServer} from 'node:http';
import {createRequire} from 'node:module';
import {markerTrack, attachMarkerProbe, readMarkerProbe} from './music_position_audio.mjs';

const {chromium} = createRequire(import.meta.url)('playwright');
const asset = name => readFileSync(new URL('../static/' + name, import.meta.url), 'utf8');
const body = asset('media/audio-player.html').split('<body')[1].split('<script')[0];
const html = '<!doctype html><meta charset="utf-8"><body' + body
    + '<button id="start" style="position:fixed;inset:10px;z-index:999">继续上次位置</button>';
const scripts = new Map(['player.js', 'audio-continuous-stream.js'].map(name => ['/js/' + name, asset('js/' + name)]));
const long = process.env.FC_AUDIO_LONG === '1';
const durationMs = long ? 1200000 : 275000;
// A decoder that loses even a few MPEG frames on seek can cross the
// requested second despite a perfectly positioned HTML media clock.
const rollover = process.env.FC_AUDIO_ROLLOVER === '1';
const positions = rollover ? [137980, 188980, 42980, 137000, 188001, 42005] : [137420, 188600, 42300];
const files = new Map();
let entries, starts, anchors;
const seekType = 'application/vnd.frontiercloud.mp3-seek+json';
const latency = 120;
const bandwidth = 256 * 1024;

// Independent reference for the generated mono MPEG-1, 48 kHz fixtures.
// Each packet covers 24 ms regardless of its individual compressed length.
function markerAnchor(file, ms) {
    const rates = [0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320];
    let offset = file.toString('ascii', 0, 3) === 'ID3'
        ? 10 + file.subarray(6, 10).reduce((n, v) => n * 128 + v, 0) : 0;
    const xing = offset + 21;
    let delay = 0, duration = 0;
    if (file.toString('ascii', xing, xing + 4) === 'Xing') {
        // FFmpeg writes all four optional Xing fields before the encoder tag.
        assert.equal(file.readUInt32BE(xing + 4), 15);
        duration = file.readUInt32BE(xing + 8) * 24;
        delay = file.readUInt16BE(xing + 120 + 21) >>> 4;
    }
    // At 48 kHz the owner records every 41st frame. Leave at least
    // one second for pre-roll, even across variable packet sizes.
    const frames = Math.floor((ms - 1000) / (41 * 24)) * 41;
    // The Xing packet occupies file bytes but no decoded audio time.
    for (let i = duration ? -1 : 0; i < frames; i++) {
        assert.equal(file.readUInt16BE(offset), 0xfffb);
        const header = file[offset + 2];
        offset += 3 * rates[header >>> 4] + ((header >>> 1) & 1);
    }
    return {offset, samples: frames * 1152, rate: 48000, delay, bytes: file.length, duration_ms: duration};
}

function deliver(res, bytes, read) {
    if (!long) return res.end(bytes);
    const begin = performance.now() + latency;
    const timer = setInterval(() => {
        const end = Math.min(bytes.length, Math.floor((performance.now() - begin) * bandwidth / 1000));
        if (end <= read.sent || res.writableNeedDrain) return;
        res.write(bytes.subarray(read.sent, end));
        read.sent = end;
        if (end === bytes.length) res.end();
    }, 10);
    res.on('close', () => clearInterval(timer));
}

const server = createServer((req, res) => {
    const {pathname} = new URL(req.url, 'http://127.0.0.1');
    const json = value => res.writeHead(200, {'Content-Type': 'application/json'}).end(JSON.stringify(value));
    if (pathname === '/') return res.writeHead(200, {'Content-Type': 'text/html'}).end(html);
    if (scripts.has(pathname)) return res.writeHead(200, {'Content-Type': 'text/javascript'}).end(scripts.get(pathname));
    if (pathname === '/api/v1/media/catalog/media') return json({entries});
    if (pathname === '/api/v1/media/lyrics/content') {
        return json({entries: [0, 42, 137, 188, 900, 1194].map(time => ({time, text: '提示 ' + time}))});
    }
    if (pathname === '/api/v1/media/playback') return json({});
    if (!files.has(pathname)) return res.writeHead(404).end();
    const file = files.get(pathname);
    if (long && req.headers.accept?.startsWith(seekType + ';ms=')) {
        assert.equal(req.headers.range, undefined);
        const ms = Number(req.headers.accept.split('=')[1]);
        const anchor = markerAnchor(file, ms);
        anchors.push({track: pathname, ms, ...anchor});
        return setTimeout(() => res.writeHead(200, {
            'Content-Type': seekType, 'Cache-Control': 'private, no-store',
        }).end(JSON.stringify(anchor)), latency);
    }
    const range = /^bytes=(\d+)-(\d*)$/.exec(req.headers.range || '');
    const start = Number(range?.[1] || 0), end = Math.min(Number(range?.[2] || file.length - 1), file.length - 1);
    if (start > end) return res.writeHead(416, {'Content-Range': 'bytes */' + file.length}).end();
    const read = {track: pathname, offset: start, status: range ? 206 : 200, ...(long && {end, sent: 0})};
    starts.push(read);
    res.writeHead(range ? 206 : 200, {
        'Content-Type': pathname.endsWith('.wav') ? 'audio/wav' : 'audio/mpeg',
        'Cache-Control': 'private, no-store',
        'Accept-Ranges': 'bytes',
        ...(long && {'X-Media-Read-Ahead': '300'}),
        'Content-Length': end - start + 1,
        ...(range && {'Content-Range': 'bytes ' + start + '-' + end + '/' + file.length}),
    });
    deliver(res, file.subarray(start, end + 1), read);
});

function setup(record) {
    window.currentMediaList = [];
    window.PAGE_TITLE = '测试';
    window.PLAYER_KIND = 'audio';
    window.playbackSessionId = 'local';
    window.frontierCloudPlayerCatalogConfig = {url: '/api/v1/media/catalog/media', cacheKey: 'fixture'};
    window.FrontierCatalogCache = {fetch: async url => (await fetch(url)).json()};
    window.fills = [];
    window.FrontierPublicSession = {
        signal: new AbortController().signal, verify: async () => true, canReuse: () => true,
        fetch(url, options) {
            const range = new Headers(options?.headers).get('Range');
            if (range?.startsWith('bytes=0-')) fills.push({range, playing: window.hasPlayed, priority: options.priority});
            return fetch(url, options);
        },
        scope: record.scope, csrf: () => 'local', takeResume: () => ({track: '1', time: 0}),
    };
    window.samples = [];
    window.FrontierMusicProgress = {
        begin() {},
        sample({media, position_ms, duration_ms, state}, urgent) {
            samples.push({track: media.resource_id, position_ms, duration_ms, state, urgent});
        },
    };
    document.querySelector('#start').onclick = async event => {
        event.target.remove();
        window.clickVideo = document.createElement('video');
        clickVideo.addEventListener('playing', () => { window.hasPlayed = true; }, {once: true});
        try {
            for (const name of ['player.js', 'audio-continuous-stream.js']) {
                await new Promise((resolve, reject) => {
                    const script = document.createElement('script');
                    script.src = '/js/' + name;
                    script.onload = resolve;
                    script.onerror = reject;
                    document.head.append(script);
                });
            }
            await window.FrontierStartMusic({record, signal: new AbortController().signal, video: clickVideo});
            window.result = 'ok';
        } catch (error) {
            window.result = String(error);
        }
    };
}

async function run(browser, mode, position, target, other, single = false) {
    const page = await browser.newPage();
    const errors = [];
    page.on('pageerror', error => errors.push(error.message));
    files.clear();
    starts = [];
    anchors = [];
    entries = Array.from({length: 9}, (_, index) => {
        const id = String(index + 1);
        const url = '/' + id + '.' + mode;
        const bytes = id === '8' ? target : other;
        files.set(url, bytes);
        return {
            resource_id: id, media_id: id, media_path: 'music/local' + url, type: 'audio',
            content_version: id.repeat(64), size_bytes: bytes.length, title: '样本 ' + id,
            has_lyrics: true, url,
        };
    });
    const selected = single ? 0 : 7;
    if (single) entries = [entries[7]];
    const record = {
        scope: 'fixture', generation: 1, revision: 2, unavailable: false,
        position: {
            resource_id: '8', content_version: entries[selected].content_version, path: 'music/local',
            title: entries[selected].title, track_number: selected + 1, position_ms: position, duration_ms: durationMs, state: 'paused',
        },
    };
    try {
        await page.goto('http://127.0.0.1:' + server.address().port + '/');
        await page.evaluate(setup, record);
        await attachMarkerProbe(page);
        assert.equal(starts.length, 0);
        await page.click('#start');
        await page.waitForFunction(() => window.result, null, {timeout: long ? 8000 : 50000});
        assert.equal(await page.evaluate(() => result), 'ok');
        if (long) await page.waitForFunction(() => Boolean(window.markerProbe?.samples), null, {timeout: 5000});
        const bytesAtProbe = starts[0]?.sent;
        const first = await readMarkerProbe(page, target);
        console.log(JSON.stringify({browser: browser.version(), mode, single, requestedMs: position, first, starts,
            ...(long && {anchors, bytesAtProbe})}));
        assert.equal(first.clicks, 1);
        assert.equal(first.seeking, false);
        assert.equal(long ? first.trackClockMs : first.playClockMs, position);
        assert.equal(first.startPulse, false, 'heard the opening tone');
        assert.equal(Math.floor(first.positionMs / 1000), Math.floor(position / 1000));
        assert(Math.abs(first.positionMs - position) < 1000);
        assert.equal(starts[0].track, entries[selected].url);
        assert(await page.evaluate(index => art.video === clickVideo && art.playing && currentIndex === index, selected));
        assert.equal(await page.evaluate(() => frontierCloudContinuousAudio.status().active), mode === 'mp3');
        assert.equal(await page.locator('.media-item.active').getAttribute('data-index'), String(selected));
        assert.equal(await page.locator('#inlineLyrics').getAttribute('data-active-time'), String(Math.floor(position / 1000)));
        assert.equal(await page.evaluate(() => navigator.mediaSession.metadata.title), entries[selected].title);
        if (long) {
            await checkLong(page, first, position, bytesAtProbe, single);
            assert.deepEqual(errors, []);
            return;
        }
        await page.waitForFunction(() => samples.filter(s => !s.urgent).length >= 2);
        const ticks = await page.evaluate(() => samples.slice());
        assert(ticks.every(s => s.track === '8' && s.state === 'playing' && s.position_ms > position));
        await page.evaluate(() => art.pause());
        await page.waitForFunction(() => samples.at(-1)?.state === 'paused');
        const paused = await page.evaluate(() => samples.at(-1));
        assert(paused.urgent);
        for (const [key, offset] of [['ArrowRight', 5000], ['ArrowLeft', 0]]) {
            await page.keyboard.press(key);
            await page.waitForFunction(expected => {
                const saved = samples.at(-1);
                return art.video.paused && !art.video.seeking && saved.track === '8'
                    && saved.state === 'paused' && Math.abs(saved.position_ms - expected) <= 1;
            }, paused.position_ms + offset);
        }
        const seeks = [];
        for (const ms of positions.filter(ms => ms !== position)) {
            await page.evaluate(ms => { art.currentTime = ms / 1000; }, ms);
            await page.waitForFunction(ms => {
                const saved = samples.at(-1);
                return !art.video.seeking && art.video.paused && saved.urgent && saved.state === 'paused'
                    && Math.abs(saved.position_ms - ms) <= 1 && saved.track === '8';
            }, ms);
            seeks.push(await page.evaluate(() => ({
                reported: samples.at(-1).position_ms, media: Math.round(art.currentTime * 1000), paused: art.video.paused,
            })));
        }
        assert.equal(await page.locator('#inlineLyrics').getAttribute('data-active-time'), String(Math.floor(seeks.at(-1).media / 1000)));
        if (single) {
            if (mode === 'wav') {
                await page.evaluate(() => { art.currentTime = art.duration - 1; });
                await page.waitForFunction(() => !art.video.seeking && samples.at(-1)?.position_ms >= 273999);
                assert.equal(await page.evaluate(() => samples.at(-1).state), 'paused');
                await page.evaluate(() => art.play());
                await page.waitForFunction(() => art.video.ended && samples.at(-1)?.state === 'completed');
            }
            assert.deepEqual(errors, []);
            return;
        }
        // Play track 7 to completion. Track 8 should become the new owner
        // only when its own media clock advances, including in one MSE stream.
        await page.evaluate(() => playPrev());
        await page.waitForFunction(() => samples.at(-1)?.track === '7');
        await page.waitForFunction(() => samples.at(-1)?.track === '8');
        const switched = await page.evaluate(() => ({
            sample: samples.at(-1), position: art.currentTime, absolute: art.video.currentTime,
            index: currentIndex, firstTime: Number(document.querySelector('#inlineLyrics').dataset.activeTime),
        }));
        assert.equal(switched.index, 7);
        assert.equal(switched.firstTime, 0);
        assert(switched.sample.position_ms > 0 && switched.sample.position_ms < 2000);
        assert(Math.abs(switched.position * 1000 - switched.sample.position_ms) < 1000);
        if (mode === 'mp3') assert(switched.absolute > switched.position + 1.9);
        assert.deepEqual(errors, []);
        console.log(JSON.stringify({mode, paused, seeks, switched}));
    } catch (error) {
        console.error(JSON.stringify({mode, errors, starts, state: await page.evaluate(() => ({
            result: window.result, samples: window.samples?.slice(-6), stream: window.frontierCloudContinuousAudio?.status(),
        }))}));
        throw error;
    } finally {
        await page.close();
    }
}

async function checkLong(page, first, position, bytesAtProbe, single) {
    assert.equal(anchors.length, 1);
    assert.equal(anchors[0].track, '/8.mp3');
    assert.equal(anchors[0].ms, position);
    assert.equal(starts[0].status, 206);
    assert.equal(starts[0].offset, anchors[0].offset);
    const reads = starts.filter(read => read.track === '/8.mp3');
    assert(reads.length <= 2);
    if (!single && reads.length === 2) {
        // A complete tail may allow a background fill after playback starts.
        const prefix = reads[1];
        assert.equal(prefix.status, 206);
        assert.equal(prefix.offset, 0);
        assert.equal(prefix.end, reads[0].offset - 1);
        assert.deepEqual(await page.evaluate(() => fills), [
            {range: 'bytes=0-' + prefix.end, playing:true, priority:'low'},
        ]);
    }
    assert(first.latencyMs > 0 && first.latencyMs < 3000, 'slow first audio on a weak connection');
    // Xing supplies the encoder delay. Without it, allow less than one 24 ms frame.
    assert(Math.abs(first.positionMs - position) <= (anchors[0].duration_ms ? 2 : 23),
        'lost frames at the range boundary');
    // This upper bound includes the extra 400 ms collected by the PCM probe.
    assert(bytesAtProbe > 0 && bytesAtProbe < 512 * 1024, 'excessive initial download');
    await page.waitForFunction(() => samples.some(sample => sample.track === '8' && sample.state === 'playing'));
    const tick = await page.evaluate(() => samples.find(sample => sample.track === '8' && sample.state === 'playing'));
    assert(tick.position_ms > position && tick.position_ms < position + 2000);
    assert.equal(tick.duration_ms, durationMs);
    const automatic = position > durationMs - 10000;
    const url = await page.evaluate(() => art.url);
    if (single) {
        // The second pass starts with the existing loop reader. It must not
        // compete with another request filling the same track's prefix.
        await page.waitForFunction(() => art.playing && art.currentTime < 2 && art.video.currentTime > 5,
            null, {timeout:10000});
        assert.deepEqual(starts.map(read => read.status), [206, 200]);
        assert.deepEqual(await page.evaluate(() => fills), []);
        assert.equal(await page.evaluate(() => art.url), url);
        return;
    }
    if (!automatic) {
        await page.waitForFunction(() => frontierCloudContinuousAudio.status().prefetched_tracks > 0,
            null, {timeout: 4000});
        if (anchors[0].bytes > 32 * 1024 * 1024) {
            const retained = await page.evaluate(() => frontierCloudContinuousAudio.status().preload_bytes);
            assert.equal(retained, files.get('/9.mp3').length, 'only the next track fits');
        }
        if (position === 900001) {
            // Waveform correlation may outlast the pre-roll. Put the paused
            // clock back on the bookmark so five seconds always crosses it.
            await page.evaluate(ms => { art.pause(); art.currentTime = ms / 1000; }, position);
            await page.waitForFunction(ms => art.video.paused && !art.video.seeking &&
                Math.round(art.confirmedTime * 1000) === ms, position);
            await page.keyboard.press('ArrowLeft');
            await page.waitForFunction(expected => art.video.paused && !art.video.seeking &&
                Math.abs(art.confirmedTime - expected) < .002, position / 1000 - 5, {timeout:4000});
            assert.equal(anchors.length, 2);
            assert.equal(starts.filter(r => r.track === '/8.mp3').at(-1).offset, anchors[1].offset);
        }
        // The next track must play from its existing read, even if disconnected.
        await page.context().setOffline(true);
        await page.evaluate(() => playNext());
    }
    await page.waitForFunction(() => samples.at(-1)?.track === '9' && art.playing && art.currentTime > .05,
        null, {timeout: automatic ? 10000 : 3000});
    assert.equal(starts.filter(read => read.track === '/9.mp3').length, 1);
    const switched = await page.evaluate(() => ({
        clock: art.currentTime, media: art.video.currentTime, url: art.url, first: samples.find(s => s.track === '9'),
    }));
    assert(switched.first.position_ms > 0 && switched.first.position_ms < 2000);
    if (automatic) {
        assert.equal(switched.url, url);
        assert(switched.media > switched.clock + 5);
    }
    console.log(JSON.stringify({automatic, firstOnNextTrack: switched.first}));
}

const browser = await chromium.launch({
    executablePath: process.env.FC_CHROME_EXECUTABLE || undefined,
    headless: true, ignoreDefaultArgs: ['--mute-audio'], args: ['--disable-background-networking'],
});
try {
    await new Promise(resolve => server.listen(0, '127.0.0.1', resolve));
    if (long) {
        const other = markerTrack({mode:'mp3', durationMs: 8000, seed: 1});
        for (const indexed of [true, false]) {
            const target = markerTrack({mode:'mp3', durationMs, indexed});
            await run(browser, 'mp3', 900980, target, other);
            if (indexed) {
                await run(browser, 'mp3', 900001, target, other);
                await run(browser, 'mp3', 1194980, target, other);
                await run(browser, 'mp3', 1194980, target, other, true);
            }
        }
        const oversized = markerTrack({mode:'mp3', durationMs, indexed:false, bitrate:'320k'});
        assert(oversized.length > 32 * 1024 * 1024);
        await run(browser, 'mp3', 900250, oversized, other);
    } else {
        for (const mode of rollover ? ['mp3'] : ['wav', 'mp3']) {
            const target = markerTrack({mode, durationMs});
            const other = markerTrack({mode, durationMs: 2016, seed: 1});
            for (const ms of positions) await run(browser, mode, ms, target, other);
            if (!rollover) {
                const solo = mode === 'mp3' ? markerTrack({mode, durationMs, indexed:false}) : target;
                await run(browser, mode, 137420, solo, other, true);
            }
        }
    }
} finally {
    await browser.close();
    server.close();
}
