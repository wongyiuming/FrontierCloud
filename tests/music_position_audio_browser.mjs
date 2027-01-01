// Run with FC_CHROME_EXECUTABLE and FC_FFMPEG if absent from the default paths.
// This exercises the player with synthetic local data and a simulated resume
// decision. No public identity, node delivery or physical speaker is tested.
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
const durationMs = 275000;
// A decoder that loses even a few MPEG frames on seek can cross the
// requested second despite a perfectly positioned HTML media clock.
const rollover = process.env.FC_AUDIO_ROLLOVER === '1';
const positions = rollover ? [137980, 188980, 42980, 137000, 188001, 42005] : [137420, 188600, 42300];
const files = new Map();
let entries, starts;
const server = createServer((req, res) => {
    const {pathname} = new URL(req.url, 'http://127.0.0.1');
    const json = value => res.writeHead(200, {'Content-Type': 'application/json'}).end(JSON.stringify(value));
    if (pathname === '/') return res.writeHead(200, {'Content-Type': 'text/html'}).end(html);
    if (scripts.has(pathname)) return res.writeHead(200, {'Content-Type': 'text/javascript'}).end(scripts.get(pathname));
    if (pathname === '/api/v1/media/catalog/media') return json({entries});
    if (pathname === '/api/v1/media/lyrics/content') {
        return json({entries: [0, 42, 137, 188].map(time => ({time, text: '提示 ' + time}))});
    }
    if (pathname === '/api/v1/media/playback') return json({});
    if (!files.has(pathname)) return res.writeHead(404).end();
    const file = files.get(pathname);
    const range = /^bytes=(\d+)-(\d*)$/.exec(req.headers.range || '');
    const start = Number(range?.[1] || 0), end = Math.min(Number(range?.[2] || file.length - 1), file.length - 1);
    if (start > end) return res.writeHead(416, {'Content-Range': 'bytes */' + file.length}).end();
    starts.push({track: pathname, offset: start, status: range ? 206 : 200});
    res.writeHead(range ? 206 : 200, {
        'Content-Type': pathname.endsWith('.wav') ? 'audio/wav' : 'audio/mpeg',
        'Cache-Control': 'private, no-store',
        'Accept-Ranges': 'bytes',
        'Content-Length': end - start + 1,
        ...(range && {'Content-Range': 'bytes ' + start + '-' + end + '/' + file.length}),
    }).end(file.subarray(start, end + 1));
});

function setup(record) {
    window.currentMediaList = [];
    window.PAGE_TITLE = '测试';
    window.PLAYER_KIND = 'audio';
    window.playbackSessionId = 'local';
    window.frontierCloudPlayerCatalogConfig = {url: '/api/v1/media/catalog/media', cacheKey: 'fixture'};
    window.FrontierCatalogCache = {fetch: async url => (await fetch(url)).json()};
    window.FrontierPublicSession = {
        signal: new AbortController().signal, fetch: fetch.bind(window), verify: async () => true, canReuse: () => true,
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
        await page.waitForFunction(() => window.result, null, {timeout: 50000});
        assert.equal(await page.evaluate(() => result), 'ok');
        const first = await readMarkerProbe(page, target);
        console.log(JSON.stringify({browser: browser.version(), mode, single, requestedMs: position, first, starts}));
        assert.equal(first.clicks, 1);
        assert.equal(first.seeking, false);
        assert.equal(first.playClockMs, position);
        assert.equal(first.startPulse, false, 'heard the opening tone');
        assert.equal(Math.floor(first.positionMs / 1000), Math.floor(position / 1000));
        assert(Math.abs(first.positionMs - position) < 1000);
        assert.equal(starts[0].track, entries[selected].url);
        assert(await page.evaluate(index => art.video === clickVideo && art.playing && currentIndex === index, selected));
        assert.equal(await page.evaluate(() => frontierCloudContinuousAudio.status().active), mode === 'mp3');
        assert.equal(await page.locator('.media-item.active').getAttribute('data-index'), String(selected));
        assert.equal(await page.locator('#inlineLyrics').getAttribute('data-active-time'), String(Math.floor(position / 1000)));
        assert.equal(await page.evaluate(() => navigator.mediaSession.metadata.title), entries[selected].title);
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

const browser = await chromium.launch({
    executablePath: process.env.FC_CHROME_EXECUTABLE || undefined,
    headless: true, ignoreDefaultArgs: ['--mute-audio'], args: ['--disable-background-networking'],
});
try {
    await new Promise(resolve => server.listen(0, '127.0.0.1', resolve));
    for (const mode of rollover ? ['mp3'] : ['wav', 'mp3']) {
        const target = markerTrack({mode, durationMs});
        const other = markerTrack({mode, durationMs: 2016, seed: 1});
        for (const ms of positions) await run(browser, mode, ms, target, other);
        if (!rollover) {
            const solo = mode === 'mp3' ? markerTrack({mode, durationMs, indexed:false}) : target;
            await run(browser, mode, 137420, solo, other, true);
        }
    }
} finally {
    await browser.close();
    server.close();
}
