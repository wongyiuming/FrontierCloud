import fs from 'node:fs';
import assert from 'node:assert/strict';
import {fileURLToPath} from 'node:url';
import http from 'node:http';
import path from 'node:path';
import {createRequire} from 'node:module';
const require = createRequire(import.meta.url);
const option = name => { const i = process.argv.indexOf(name); return i >= 0 ? process.argv[i+1] : null; };
const {chromium} = require(option('--playwright') || 'playwright');
const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const fixtures = path.resolve(option('--fixtures') || '.cache/audio');
const silent = process.argv.includes('--silent');
if (silent) fs.mkdirSync(fixtures, {recursive: true});
else for (const id of ['07','08']) assert(fs.existsSync(path.join(fixtures,id+'.mp3')), 'Supply private fixtures or use --silent');
// MPEG-1 Layer III at 48 kHz, 128 kb/s. Empty side information and zero
// spectral data yield silent 24 ms frames, without private media or codecs.
function silentFrames(count) {
    const result = Buffer.alloc(count * 384);
    for (let i = 0; i < count; i++) result.writeUInt32BE(0xfffb9400, i * 384);
    return result;
}
const silence = silent ? {'07': silentFrames(1600), '08': silentFrames(10089)} : {};
const stall = process.argv.includes('--stall');
const rapid = process.argv.includes('--rapid');
const noPrune = process.argv.includes('--no-prune');
const manual = process.argv.includes('--manual');
const direct = process.argv.includes('--direct');
if (direct) assert(silent, 'Direct uses generated audio only');
const disconnect = direct || process.argv.includes('--disconnect');
let interrupted = false;
let outageUntil = 0;
const expiry = process.argv.includes('--expiry');
const visibility = process.argv.includes('--visibility');
const tracks = (manual ? ['08','07'] : ['07','08']).map(id => ({type:'audio',title:id,media_id:id,resource_id:id,media_path:`music/test/${id}.mp3`,url:`/api/v1/media/stream?file_path=music%2Ftest%2F${id}.mp3&resource_id=${id}`,cover:'',has_lyrics:false}));
const warmSwitch = process.argv.includes('--warm-switch');
const seekEnd = process.argv.includes('--seek-end');
if (seekEnd) {
    assert(silent && !manual && !warmSwitch && !rapid && !disconnect && !stall, 'Use --silent --seek-end');
    silence['07'] = silentFrames(7000);
}
const catalogRefresh = process.argv.includes('--catalog-refresh');
if (catalogRefresh && !warmSwitch) {
    assert(silent && !manual && !rapid && !disconnect && !stall, 'Use --silent --catalog-refresh');
    silence['07'] = silentFrames(250);
    silence['08'] = silentFrames(625);
}
if (warmSwitch) {
    assert(silent && !rapid, 'Use --silent --warm-switch');
    silence['07'] = silentFrames(7000);
}
const soak = process.argv.includes('--soak');
const long = process.argv.includes('--long');
const denied = process.argv.includes('--denied');
let denyFirst = denied;
const nativeFailure = process.argv.includes('--native-failure');
const nativeReconnect = process.argv.includes('--native-reconnect');
const native = nativeReconnect || nativeFailure;
const lookaheadFailure = process.argv.includes('--lookahead-failure');
let denyLookahead = lookaheadFailure;
if (lookaheadFailure) {
    assert(silent && !(native || denied || rapid || manual || disconnect || stall || expiry || noPrune),
        'Use --silent --lookahead-failure alone');
}
let keepOffline = nativeFailure;
let rejectedRanges = 0;
if (native) {
    assert(silent && !(warmSwitch || denied || soak || rapid || manual || disconnect ||
        stall || expiry || noPrune || nativeFailure && nativeReconnect),
        'Use --silent and one native playback scenario');
    silence['07'] = silentFrames(10089);
}
if (warmSwitch || expiry || soak || denied || long || visibility) {
    assert(silent && !(native || rapid || manual || disconnect || stall || lookaheadFailure || noPrune)
        && [warmSwitch, expiry, soak, denied, long, visibility].filter(Boolean).length === 1, 'Use --silent and one playback scenario');
}
if (long) {
    silence['07'] = silentFrames(90000);
    silence['08'] = silentFrames(91000);
}
if (silent) for (const track of tracks) track.size_bytes = silence[track.media_id].length;
let html = fs.readFileSync(root+'/static/media/audio-player.html','utf8');
// This media fixture deliberately blocks service workers. The signed-in
// browser test exercises worker registration through the HTTPS test stack.
const values = {PUBLIC_SESSION_SCOPE:'audio-fixture', PUBLIC_SESSION_JS_URL:'/static/js/public-session.js',
    DIRECT_JS_URL:'/static/js/direct.js', MEDIA_JSON:JSON.stringify(tracks),PLAYBACK_SESSION_ID:'"isolated-audio-probe"',PLAYER_CATALOG_CONFIG_JSON:'null',STUN_URLS_JSON:'[]',WEBRTC_INTERVAL_MS:'60000',PAGE_TITLE:'Isolated audio probe',PLAYER_JS_URL:'/static/js/player.js',PLAYER_CSS_URL:'/static/css/player.css',MEDIA_BROWSER_JS_URL:'/static/js/media-browser.js',NETWORK_OBSERVATION_JS_URL:'/static/js/network-observation.js'};
for (const [key,value] of Object.entries(values)) html = html.replaceAll('{{'+key+'}}',value);
html = html.replace('</body>','<script src="/static/js/player-directory-label.js"></script></body>');
const requests = [];
function serveTrack(req, res, id) {
    const file = fixtures+'/'+id+'.mp3';
    const size = silent ? silence[id].length : fs.statSync(file).size;
    const start = Number(/^bytes=(\d+)-$/.exec(req.headers.range || '')?.[1] || 0);
    requests.push({id,start});
    if ((denyLookahead && id === '08') || (denyFirst && id === '07')) {
        res.writeHead(403).end();
        return;
    }
    // Keep the initial request open with enough real MP3 frames to start
    // playing. Seeking outside this prefix forces a native range request.
    if (native && id === '07' && requests.length === 1) {
        res.writeHead(206, {'Content-Type':'audio/mpeg','Content-Length':size,'Cache-Control':'no-store',
            'Accept-Ranges':'bytes','Content-Range':`bytes 0-${size-1}/${size}`});
        res.write(silence[id].subarray(0, 1048576));
        return;
    }
    if (native && id === '07' && start && (!rejectedRanges || keepOffline)) {
        rejectedRanges++;
        // Count any unexpected third attempt without feeding a retry loop.
        if (rejectedRanges > 2) return;
        res.writeHead(503).end('temporary outage');
        return;
    }
    if (disconnect && id === '08' && interrupted && Date.now() < outageUntil) {
        res.writeHead(503); res.end('temporary outage'); return;
    }
    const grant = (warmSwitch || soak || long || expiry) && !start ? {'X-Media-Read-Ahead': expiry ? '3' : '300'} : {};
    res.writeHead(start ? 206 : 200,{...grant, 'Cache-Control':'private, no-store','Content-Type':'audio/mpeg','ETag':`"fixture-${id}"`,'Content-Length':size-start,...(start ? {'Content-Range':`bytes ${start}-${size-1}/${size}`} : {})});
    if ((disconnect || stall) && id === '08' && !interrupted) {
        interrupted = true;
        outageUntil = Date.now() + (stall ? 30000 : 8000);
        if (silent) {
            res.write(silence[id].subarray(start, 131072));
            if (!stall) setTimeout(() => res.destroy(), 50);
            return;
        }
        const broken = fs.createReadStream(file,{start,end:131071,highWaterMark:32768});
        broken.pipe(res,{end:false});
        if (!stall) broken.on('end',()=>setTimeout(()=>res.destroy(),50));
        return;
    }
    if (silent) {res.end(silence[id].subarray(start));return;}
    fs.createReadStream(file,{start,highWaterMark:32768}).pipe(res);return;
}

// Exercise browser redirect and CORS behavior on two isolated loopback ports.
// The private Docker fixture covers trusted HTTPS and actual node authorization.
const server = http.createServer();
const preflights = [];
let ownerOrigin;
const owner = direct && http.createServer((req, res) => {
    const url = new URL(req.url, ownerOrigin);
    const id = url.searchParams.get('token')?.slice('fixture-'.length);
    assert(['07','08'].includes(id) && url.search === '?token=fixture-' + id);
    assert.equal(url.pathname, '/internal/v1/media/' + id.repeat(32));
    assert.equal(req.headers.origin, 'http://127.0.0.1:' + server.address().port);
    assert.equal(req.headers.cookie, undefined, 'master cookies cannot follow the redirect');
    assert.equal(req.headers.authorization, undefined);
    assert.equal(req.headers.referer, undefined);
    res.setHeader('Access-Control-Allow-Origin', req.headers.origin);
    res.setHeader('Access-Control-Expose-Headers', 'Content-Length, Content-Range, Accept-Ranges, ETag, Last-Modified');
    res.setHeader('Vary', 'Origin');
    if (req.method === 'OPTIONS') {
        assert.equal(req.headers['access-control-request-method'], 'GET');
        preflights.push(req.headers['access-control-request-headers']);
        res.writeHead(200, {'Access-Control-Allow-Methods': 'GET, HEAD, OPTIONS',
            'Access-Control-Allow-Headers': 'Range, If-Range, If-None-Match, If-Modified-Since'}).end();
        return;
    }
    assert.equal(req.method, 'GET');
    if (req.headers.range) assert.equal(req.headers['if-range'], '"fixture-' + id + '"');
    return serveTrack(req, res, id);
});
if (owner) {
    await new Promise(resolve => owner.listen(0, '127.0.0.1', resolve));
    ownerOrigin = 'http://127.0.0.1:' + owner.address().port;
}
server.on('request', (req,res) => {
    const url = new URL(req.url,'http://localhost');
    if (url.pathname === '/api/v1/media/stream') {
        const id = url.searchParams.get('resource_id');
        if (!['07','08'].includes(id) || url.searchParams.get('file_path') !== 'music/test/' + id + '.mp3') {res.writeHead(404);res.end();return;}
        if (direct) {
            assert.equal(req.headers.cookie, 'fixture=master');
            const location = ownerOrigin + '/internal/v1/media/' + id.repeat(32) + '?token=fixture-' + id;
            res.writeHead(307, {Location: location, 'Cache-Control':'no-store', 'Referrer-Policy':'no-referrer'}).end();
            return;
        }
        return serveTrack(req, res, id);
    }
    if (url.pathname.startsWith('/static/')) {
        const file = path.resolve(root,'.'+url.pathname);
        if (!file.startsWith(path.resolve(root)+path.sep) || !fs.existsSync(file)) {res.writeHead(404);res.end();return;}
        res.setHeader('Content-Type',file.endsWith('.js') ? 'application/javascript' : file.endsWith('.css') ? 'text/css' : 'application/octet-stream');
        let content = fs.readFileSync(file);
        if (url.pathname.endsWith('audio-continuous-stream.js')) {
            if (noPrune) content = Buffer.from(content.toString().replace('async pruneBeforeActive() {', 'async pruneBeforeActive() { return;'));
            content = Buffer.from(content.toString().replace('if (this.closed || session !== this) throw error;',"console.error('APPEND_FAILURE', error.name, error.message, art.video.error?.code, art.video.error?.message); if (this.closed || session !== this) throw error;"));
        }
        res.end(content);return;
    }
    if (url.pathname === '/api/v1/karaoke/account/status') {
        res.writeHead(200, {'Content-Type':'application/json', 'Cache-Control':'no-store'});
        res.end(JSON.stringify({available:true, authenticated:true, scope:'audio-fixture'}));
        return;
    }
    if (url.pathname.startsWith('/api/')) {res.writeHead(200,{'Content-Type':'application/json'});res.end('{"entries":[]}');return;}
    if (direct) res.setHeader('Set-Cookie', 'fixture=master; Path=/; HttpOnly; SameSite=Strict');
    else res.setHeader('Set-Cookie', 'karaoke_csrf=fixture; Path=/; SameSite=Strict');
    res.setHeader('Content-Type','text/html');res.end(html);
});
await new Promise(resolve => server.listen(0,'127.0.0.1',resolve));
const browser = await chromium.launch({executablePath:option('--browser') || undefined,headless:true,
    args:['--autoplay-policy=no-user-gesture-required', '--disable-background-networking']});
try {
    const page = await browser.newPage({serviceWorkers:'block'});
    const errors = [];
    page.on('crash', () => errors.push('renderer crashed'));
    page.on('console',message => {if (message.type() === 'error' || message.type() === 'warning') errors.push(message.text());});
    page.on('pageerror',error => errors.push(error.message));
    // Capture text writes before startup. A later 'playing' event can clear a
    // notice in the same turn, before polling the visible DOM would see it.
    await page.addInitScript(() => {
        Object.defineProperty(navigator, 'serviceWorker', {value:undefined});
        window.playbackNotices = [];
        new MutationObserver(records => {
            for (const record of records) {
                if (!record.target.matches?.('.art-notice')) continue;
                for (const node of record.addedNodes) {
                    if (node.textContent) window.playbackNotices.push(node.textContent);
                }
            }
        }).observe(document, {childList: true, subtree: true});
    });
    const retryNotice = 'Playback stopped. Select the track to retry.';
    async function checkNotices() {
        const notices = await page.evaluate(() => window.playbackNotices);
        assert.deepEqual(notices, denied || nativeFailure || lookaheadFailure ? [retryNotice] : [],
            'playback must recover without transient notices');
        assert(await page.locator('.art-notice').evaluate(node => node.hidden && !node.textContent),
            'successful playback must clear any previous notice');

        return notices;
    }
    if (native) await page.addInitScript(() => { delete window.MediaSource; });
    await page.goto(`http://127.0.0.1:${server.address().port}/`,{waitUntil:'domcontentloaded'});
    if (denied) {
        await page.waitForFunction(() => window.frontierCloudContinuousAudio?.status().pipeline_error);
        assert.equal(requests.length, 1, 'an authorization denial must not start native fallback');
        assert(await page.evaluate(() => currentIndex === 0 && !art.video.buffered.length));
        assert(errors.some(value => value.includes('audio pipeline held')));
        const notice = page.locator('.art-notice');
        assert(await notice.isVisible(), 'a terminal fault requires an actionable notice');
        assert.equal(await notice.textContent(), retryNotice, 'do not expose raw errors to the listener');
        denyFirst = false;
        await page.evaluate(() => selectMedia(0));
    }
    try {
        await page.waitForFunction(() => typeof art !== 'undefined' && art?.video?.currentTime > 0.05, null, {timeout:30000});
    } catch (error) {
        console.error(errors, await page.locator('#mediaList').innerText());
        throw error;
    }
    if (rapid) {
        await page.evaluate(() => {
            for (let i = 1; i <= 30; i++) selectMedia(i % 2);
        });
        await page.waitForFunction(() => currentIndex === 0 && art.video.currentTime > 0.05 && !art.video.paused);
    }
    await page.evaluate(() => { window.initialVideo = art.video; window.initialSource = art.video.currentSrc; });
    async function refresh(entries) {
        await page.evaluate(list => {
            window.previousList = currentMediaList;
            applyMediaCatalog(list);
        }, entries);
        await page.waitForFunction(() => previousList !== currentMediaList);
    }
    if (visibility) {
        let capture;
        const hold = new Promise(resolve => { capture = resolve; });
        await page.route('**/api/v1/karaoke/account/status', capture, {times:1});
        const before = await page.evaluate(() => {
            for (const value of [true, false]) {
                Object.defineProperty(document, 'hidden', {value, configurable:true});
                document.dispatchEvent(new Event('visibilitychange'));
            }
            return art.video.currentTime;
        });
        const check = await hold;
        await page.waitForFunction(time => art.video.currentTime > time + 0.3, before, {timeout:3000});
        assert(await page.evaluate(() => document.documentElement.hidden && !art.video.paused
            && art.video.currentSrc === initialSource && !window.FrontierPublicSession.canReuse()));
        await check.continue();
        await page.waitForFunction(() => !document.documentElement.hidden && window.FrontierPublicSession.canReuse());
        assert(await page.evaluate(() => !art.video.paused && art.video === initialVideo));
        assert.deepEqual(errors, []);
        console.log(JSON.stringify({visibility, requests, notices:await checkNotices()}));
    } else if (seekEnd) {
        await page.evaluate(() => {
            art.pause();
            art.currentTime = 130;
            art.currentTime = 2;
        });
        await page.waitForTimeout(350);
        assert(await page.evaluate(() => art.video.paused && art.video.currentSrc === initialSource
            && Math.abs(art.currentTime - 2) < 0.05), 'the last pointer position must win');
        await page.evaluate(() => { art.currentTime = 97; });
        await page.waitForFunction(() => art.video.currentSrc !== initialSource && !art.video.seeking
            && frontierCloudContinuousAudio.status().active_segment?.pendingSeekGlobal === null
            && Math.abs(art.currentTime - 97) < 0.05, null, {timeout: 5000});
        assert(await page.evaluate(() => art.video.paused), 'a paused seek must stay paused');
        await page.evaluate(async () => { await art.play(); art.currentTime = art.duration; });
        await page.waitForFunction(() => currentIndex === 1 && art.currentTime > 0.1
            && !art.video.paused && !art.video.error, null, {timeout: 5000});
        assert.deepEqual(errors, []);
        console.log(JSON.stringify({seekEnd, requests, notices: await checkNotices()}));
    } else if (catalogRefresh && !warmSwitch) {
        const waitEnd = end => page.waitForFunction(expected => {
            const state = frontierCloudContinuousAudio.status();
            return state.buffered_tracks === 2 && Math.abs(art.video.buffered.end(0) - expected) < 0.01;
        }, end, {timeout:5000});
        await page.evaluate(() => art.pause());
        await waitEnd(21);
        const [a, b] = tracks;
        await refresh([b, a]);
        assert.equal(await page.evaluate(() => currentIndex), 1);
        // Remove the future segment, then insert it again ahead of the loop.
        // A correct sequence-mode trim preserves the current track and clock.
        await refresh([a]);
        await waitEnd(12);
        await refresh([b, a]);
        await waitEnd(21);
        await page.evaluate(() => { art.video.currentTime = 5.85; return art.play(); });
        await page.waitForFunction(() => art.video.currentTime > 6.2
            && frontierCloudContinuousAudio.status().active_segment.start > 5.8);
        const result = await page.evaluate(() => ({
            bytes:frontierCloudContinuousAudio.status().active_segment.totalBytes,
            selected:currentMediaList[currentIndex].media_id, displayed:art.title,
            counted:playbackState.mediaId, sameSource:art.video === initialVideo && art.video.currentSrc === initialSource,
        }));
        assert.deepEqual(result, {bytes:silence['08'].length, selected:'08', displayed:'08', counted:'08', sameSource:true});
        await refresh([]);
        assert(await page.evaluate(() => art.video.paused && !art.video.hasAttribute('src')
            && !frontierCloudContinuousAudio.status().active && !playbackState));
        assert.deepEqual(errors, []);
        console.log(JSON.stringify({catalogRefresh, result, notices:await checkNotices()}));
    } else if (lookaheadFailure) {
        await page.waitForFunction(() => art.video.buffered.length && art.video.buffered.end(0) > 20);
        await page.evaluate(() => { art.currentTime = 18; });
        await page.waitForFunction(() => window.frontierCloudContinuousAudio.status().pipeline_error);
        for (const target of [5, 30, 2, 34, 37.5]) {
            await page.evaluate(time => { art.currentTime = time; }, target);
            await page.waitForFunction(time => !art.video.seeking && art.video.readyState >= 3 &&
                art.video.currentTime >= time && art.video.currentTime < time + 1, target);
        }
        assert.deepEqual(await page.evaluate(() => window.playbackNotices), [], 'buffered seeks must stay silent');
        await page.waitForFunction(() => window.playbackNotices.length > 0);
        const stopped = await page.evaluate(() => ({time: art.video.currentTime, ready: art.video.readyState,
            index: currentIndex, notice: art.notice.show}));
        assert(stopped.time > 38 && stopped.ready < 3 && stopped.index === 0);
        assert.equal(stopped.notice, retryNotice);
        denyLookahead = false;
        await page.evaluate(() => selectMedia(1));
        await page.waitForFunction(() => currentIndex === 1 && art.video.currentTime > 0.05 && !art.video.paused);
        assert.deepEqual(errors.filter(value => !value.includes('audio pipeline held') &&
            !/^Failed to load resource:.*403/.test(value)), []);
        console.log(JSON.stringify({lookaheadFailure, stopped, notices:await checkNotices()}));
    } else if (native) {
        await page.waitForFunction(() => art.video.currentTime > 1 && !art.video.paused);
        await page.evaluate(() => {
            window.nativeEvents = [];
            for (const name of ['error', 'loadedmetadata', 'playing']) {
                art.video.addEventListener(name, () => {
                    nativeEvents.push({name, time:art.video.currentTime, code:art.video.error?.code});
                }, true);
            }
        });
        await page.evaluate(() => { art.video.currentTime = 120; });
        if (nativeFailure) {
            await page.waitForFunction(() => nativeEvents.filter(event => event.name === 'error').length >= 2);
            // Give an unintended retry a chance to reach the endpoint.
            await page.waitForTimeout(300);
            const notice = page.locator('.art-notice');
            assert(await notice.isVisible());
            assert.equal(await notice.textContent(), retryNotice);
            assert.equal(rejectedRanges, 2, 'stop after one unsuccessful reconnect');
            keepOffline = false;
            await page.evaluate(() => selectMedia(0));
            await page.waitForFunction(() => nativeEvents.some(event => event.name === 'playing')
                && art.video.currentTime > 0.1 && !art.video.paused && !art.video.error);
        } else {
            await page.waitForFunction(() => nativeEvents.some(event => event.name === 'playing')
                && art.video.currentTime > nativeEvents[0].time + 0.1 && !art.video.paused, null, {timeout:15000});
        }
        const events = await page.evaluate(() => nativeEvents);
        assert.equal(events[0].name, 'error');
        assert.deepEqual(events.filter(event => event.name === 'error').map(event => event.code),
            nativeFailure ? [2, 2] : [2], 'expect native network errors only');
        assert(Math.abs(events[0].time - 120) < 0.1);
        assert(events.some(event => event.name === 'loadedmetadata'));
        if (!nativeFailure) assert(events.find(event => event.name === 'playing').time >= events[0].time - 0.05,
            'resume at the saved position');
        assert(await page.evaluate(() => art.video === initialVideo && currentIndex === 0 && !art.video.error
            && !frontierCloudContinuousAudio.status().active));
        assert.equal(rejectedRanges, nativeFailure ? 2 : 1);
        assert(requests.filter(request => request.id === '07').length >= 3);
        assert.deepEqual(errors.filter(message => !/^Failed to load resource:.*(?:503|net::ERR_)/.test(message)), []);
        console.log(JSON.stringify({nativeReconnect, nativeFailure, events, requests, notices:await checkNotices()}));
    } else if (warmSwitch) {
        await page.waitForFunction(() => frontierCloudContinuousAudio.status().prefetched_tracks === 2);
        assert.deepEqual(requests, [{id:'07', start:0}, {id:'08', start:0}]);
        if (catalogRefresh) await refresh(tracks);
        const unexpectedStreams = [];
        // Block all further media reads while allowing unrelated page requests
        // such as observation and static assets to complete normally.
        await page.route('**/api/v1/media/stream?*', route => {
            unexpectedStreams.push(route.request().url());
            return route.abort('internetdisconnected');
        });
        const switchTrack = action => page.evaluate(async action => {
            const audio = art.video;
            const original = SourceBuffer.prototype.appendBuffer;
            let firstAppend;
            const start = performance.now();
            SourceBuffer.prototype.appendBuffer = function (data) {
                if (firstAppend === undefined) {
                    firstAppend = performance.now() - start;
                }
                return original.call(this, data);
            };
            try {
                const playing = new Promise((resolve, reject) => {
                    const timer = setTimeout(() => reject(new Error('warm switch stalled')), 5000);
                    audio.addEventListener('playing', () => {
                        clearTimeout(timer);
                        resolve(performance.now() - start);
                    }, {once:true});
                });
                if (action === 'next') playNext();
                else if (action === 'previous') playPrev();
                else document.querySelector('#mediaList .media-item[data-index="1"]').click();
                const playingMs = await playing;
                return {firstAppend, playingMs, index:currentIndex};
            } finally {
                SourceBuffer.prototype.appendBuffer = original;
            }
        }, action);
        const switches = [];
        for (const [action, expected] of [['next', 1], ['previous', 0], ['playlist', 1]]) {
            const timing = await switchTrack(action).catch(async error => {
                console.error({action, unexpectedStreams, errors, requests, state: await page.evaluate(() => ({
                    diagnostic: frontierCloudContinuousAudio.status(), time: art.video.currentTime, paused: art.video.paused,
                    reason: art.video.error?.code, notice: art.notice.show, ready: art.video.readyState,
                }))});
                throw error;
            });
            assert.equal(timing.index, expected);
            assert(timing.firstAppend >= 0 && timing.firstAppend <= timing.playingMs);
            await page.waitForFunction(index => currentIndex === index && art.video.currentTime > 0.1
                && !art.video.paused && !art.video.error, expected);
            switches.push({action, ...timing});
        }
        // The new track is entirely resident but its decoder window is
        // intentionally short. A distant seek must work without a network.
        await page.evaluate(() => { art.currentTime = 130; });
        await page.waitForFunction(() => {
            const state = frontierCloudContinuousAudio.status();
            return currentIndex === 1 && state.active_segment?.rangeStart > 0
                && state.active_segment.pendingSeekGlobal === null
                && art.currentTime > 130.1 && !art.video.paused && !art.video.error;
        }, null, {timeout: 5000});
        assert.equal(await page.evaluate(() => frontierCloudContinuousAudio.status().prefetched_tracks), 2);
        console.log(JSON.stringify({switches, requests, notices:await checkNotices()}));
        assert.deepEqual(unexpectedStreams, [], 'a hot switch must not contact the media endpoint');
        assert.equal(requests.length, 2, 'switching between two warm tracks must not fetch them again');
        assert.deepEqual(errors, []);
    } else if (long) {
        // Seek only within appended frames, so neither an HTTP seek nor a
        // skipped track can account for the observed automatic transitions.
        const visited = [0], removed = [0, 0], deadline = Date.now() + 150000;
        let maximum = 0;
        while (Date.now() < deadline && visited.length < 3) {
            const sample = await page.evaluate(() => {
                const s = frontierCloudContinuousAudio.status(), v = art.video, track = s.active_segment;
                const time = v.currentTime, ranges = v.buffered;
                const start = ranges.length ? ranges.start(0) : 0;
                for (let i = 0; i < ranges.length; i++) {
                    if (ranges.start(i) > time || ranges.end(i) <= time) continue;
                    const end = Math.min(ranges.end(i), track.end ?? Infinity);
                    if (end > time + 3) v.currentTime = end - 2;
                    break;
                }
                return {index: currentIndex, bytes: track.totalBytes, preload: s.preload_bytes,
                    retained: s.retained_buffer_seconds, pruned: Math.max(0, start - track.start),
                    stable: s.active && v === initialVideo && v.currentSrc === initialSource
                        && !v.error && !s.pipeline_error && !track.partial};
            });
            assert(sample.stable && sample.bytes === tracks[sample.index].size_bytes);
            assert.equal(sample.preload, 0, 'oversized files must stay on the rolling decoder');
            maximum = Math.max(maximum, sample.retained);
            assert(maximum < 120, 'MSE retention must stay bounded');
            removed[sample.index] = Math.max(removed[sample.index], sample.pruned);
            if (sample.index !== visited.at(-1)) visited.push(sample.index);
            await page.waitForTimeout(100);
        }
        assert.deepEqual(visited, [0, 1, 0]);
        assert(removed.every(seconds => seconds > 1800), 'the decoder must prune both long tracks');
        assert(requests.every(request => request.start === 0));
        assert.deepEqual(errors, []);
        console.log(JSON.stringify({visited, removed, maximum, sizes: tracks.map(t => t.size_bytes),
            requests, notices: await checkNotices()}));
    } else if (expiry) {
        await page.waitForFunction(() => frontierCloudContinuousAudio.status().prefetched_tracks === 2);
        const retained = await page.evaluate(() => frontierCloudContinuousAudio.status().preload_bytes);
        assert.equal(retained, silence['07'].length + silence['08'].length);
        await page.waitForFunction(() => frontierCloudContinuousAudio.status().preload_bytes === 0, null, {timeout: 10000});
        assert(await page.evaluate(() => art.video === initialVideo && art.video.currentSrc === initialSource
            && !art.video.error && art.video.currentTime > 0.1));
        await page.evaluate(() => selectMedia(1));
        await page.waitForFunction(() => currentIndex === 1 && art.video.currentTime > 0.05 && !art.video.paused);
        assert.equal(requests.filter(r => r.id === '08').length, 2, 'expired read-ahead must be reauthorized');
        assert.deepEqual(errors, []);
        console.log(JSON.stringify({expiry, retained, requests, notices:await checkNotices()}));
    } else if (soak) {
        // Let the decoder drive real track transitions across the cache TTL.
        await page.evaluate(() => { art.video.playbackRate = 4; });
        const started = Date.now();
        let previous = 0, transitions = 0, last = 0, progress = started;
        while (Date.now() - started < 315000) {
            await page.waitForTimeout(1000);
            const sample = await page.evaluate(() => ({
                time: art.video.currentTime, index: currentIndex, stable: art.video === window.initialVideo
                    && art.video.currentSrc === window.initialSource && !art.video.error
                    && !window.frontierCloudContinuousAudio.status().pipeline_error,
            }));
            assert(sample.stable);
            if (sample.index !== previous) transitions++;
            if (sample.time > last) progress = Date.now();
            assert(Date.now() - progress < 10000, 'decoder stopped advancing');
            previous = sample.index;
            last = sample.time;
        }
        assert(transitions >= 6 && last > 950);
        const retained = await page.evaluate(() => frontierCloudContinuousAudio.status().preload_bytes);
        assert(requests.length > 2 || retained === 0, 'initial buffers must expire after five minutes');
        assert.deepEqual(errors, []);
        console.log(JSON.stringify({elapsed:Date.now()-started, transitions, last, requests, notices:await checkNotices()}));
    } else await verifyPlayback();

    async function verifyPlayback() {
        let state;
        const hold = [];
        for (let i=0;i<(stall ? 220 : 100);i++) {
            await page.waitForTimeout(250);
            state = await page.evaluate(() => {
                const video = art.video;
                const status = window.frontierCloudContinuousAudio.status();
                if (video.buffered.length && video.buffered.end(video.buffered.length-1) > video.currentTime+4) video.currentTime = video.buffered.end(video.buffered.length-1)-2;
                return {index:currentIndex,time:video.currentTime,state:status,ready:video.readyState,played:playbackState.accumulated,
                    sameSource: video === window.initialVideo && video.currentSrc === window.initialSource,
                    error:video.error?.message,warnings:currentMediaList.map(v=>v.continuous_stream_skip_reason),retry:window.frontierCloudContinuousFetchRetry?.status()};
            });
            if ((disconnect || stall) && interrupted && Date.now() < outageUntil && state.index === 1) {
                hold.push({index:state.index,end:state.state.active_segment?.end,warnings:state.warnings,ready:state.ready,played:state.played,time:state.time});
            }
            if (state.index === (manual ? 0 : 1) && (state.warnings.some(Boolean) || state.state.active_segment?.end !== null)) break;
        }
        const result = {mode:{direct,noPrune,manual,disconnect,stall,rapid,silent,denied},
            state,hold,errors,requests,notices:await checkNotices()};
        assert.equal(state.state.active_segment.partial,false);
        assert.equal(state.sameSource, true, 'automatic continuation must retain the same MSE session');
        assert.equal(state.index, manual ? 0 : 1);
        assert(!state.state.pipeline_error && !state.error);
        assert(Math.abs(state.state.active_segment.duration-242.136)<1, 'Second fixture must contain the complete track');
        assert(state.warnings.every(v=>!v), 'No runtime warning or skip is allowed');
        const unexpected = errors.filter(v =>
            !(denied && (v.includes('audio pipeline held') || /^Failed to load resource:.*403/.test(v))) &&
            !((disconnect || stall) && /^Failed to load resource:.*(?:503|net::ERR_)/.test(v)));
        assert.deepEqual(unexpected,[], 'No unexpected browser/pipeline errors allowed');
        if (disconnect || stall) {
            if (direct) {
                assert(preflights.some(headers => headers.includes('if-range')), 'missing CORS preflight for a resumed read');
                result.preflights = preflights;
            }
            assert(hold.length>0, 'Observe the active track during the outage');
            if (stall) {
                const stopped = hold.filter(v => v.ready <= 2);
                assert(stopped.length > 0, 'the browser must run out of buffered audio');
                const frozen = stopped.filter(v => v.time === stopped.at(-1).time);
                assert(frozen.length > 4, 'observe the same stalled position for more than one reporting interval');
                assert.equal(frozen[0].played, frozen.at(-1).played, 'stalling cannot earn playback credit');
            }
            assert(hold.every(v=>v.index===1 && v.end===null && v.warnings.every(x=>!x)), 'Outage must hold the unfinished track');
            assert(requests.some(v=>v.id==='08' && v.start===131072), 'Resume at the exact delivered offset');
            assert(state.retry.resume_count>0, 'The network failure must actually be recovered');
        }
        const suffix = Object.keys(result.mode).filter(k => result.mode[k] && k !== 'silent')
            .map(k => '-' + (k === 'noPrune' ? 'no-prune' : k)).join('');
        fs.writeFileSync(path.join(fixtures, `browser-plain${suffix}.json`),JSON.stringify(result,null,2));
        console.log(JSON.stringify(result));
    }
} finally {
    await browser.close();
    if (owner) { owner.closeAllConnections(); owner.close(); }
    server.closeAllConnections();
    server.close();
}
