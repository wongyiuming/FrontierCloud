import assert from 'node:assert/strict';
import fs from 'node:fs';
import vm from 'node:vm';

const source = fs.readFileSync('static/js/player.js', 'utf8');
const flush = () => new Promise(setImmediate);

{
    const p = playerContext(async () => new Response('unused'));
    const lifetime = new AbortController();
    let connect;
    const w = p.context.window;
    w.FrontierPublicSession = {signal:lifetime.signal};
    w.publicMediaReady = new Promise(resolve => {connect = resolve;});
    w.frontierCloudPlayerCatalogConfig = {url:'/test', cacheKey:'a'};
    w.FrontierCatalogCache = {read:() => null, fetch:async () => ({entries:[]})};
    p.run('applyMediaCatalog = showCatalogUnavailable = () => {window.rendered = true;}');
    const pending = p.run('loadPlayerCatalog()');
    await flush();
    lifetime.abort();
    connect(true);
    await pending;
    assert.equal(w.rendered, undefined, 'the retired player must ignore late worker activation');
}
function playerContext(fetchImpl) {
    let clock = 10000;
    const requests = [], revoked = [], objects = [];
    const elements = new Map();
    const elementFor = id => {
        if (!elements.has(id)) elements.set(id, {
            id,
            textContent: '',
            style: {setProperty(name, value) { this[name] = value; }},
            classList: {add() {}, remove() {}, toggle() {}, contains(value) { return value === 'hidden'; }},
            clientHeight: 400,
            clientWidth: 500,
            children: [],
            replaceChildren(...children) { this.children = children; },
            appendChild(child) { this.children.push(child); },
            setAttribute() {},
            removeAttribute() {},
        });
        return elements.get(id);
    };
    const context = vm.createContext({
        window: {addEventListener() {}}, navigator: {},
        document: {
            getElementById: id => elementFor(id),
            createElement: () => ({className: '', textContent: '', style: {}, offsetHeight: 100, children: [], appendChild(child) { this.children.push(child); }}),
            querySelector: () => null,
            querySelectorAll: () => [],
        },
        performance: {now: () => clock}, AbortController, Blob, setTimeout: (fn, ms) => setTimeout(fn, ms).unref(), clearTimeout,
        URL: {
            createObjectURL(blob) { objects.push(blob); return `blob:track-${objects.length}`; },
            revokeObjectURL(url) { revoked.push(url); },
        },
        currentMediaList: ['a', 'b', 'c'].map(id => ({media_id: id, type: 'audio', url: `/${id}`, cover: '', play_score: 0})),
        fetch: async (url, options) => { requests.push({url, options}); return fetchImpl(url, options); },
    });
    vm.runInContext(source, context);
    vm.runInContext("art = {duration: 100, currentTime: 5, playing: false, url: '/a', play: async () => {}, notice: {}}", context);
    return {context, elements, requests, revoked, objects, advance: n => {clock += n;}, run: code => vm.runInContext(code, context)};
}

{
    const p = playerContext(async () => new Response(new Uint8Array([1, 2, 3]), {headers: {'Content-Type': 'audio/wav', 'Cache-Control': 'private, max-age=300'}}));
    p.run('checkAndPreloadNext(5)');
    await flush();
    assert.equal(p.run('nextPreload.status'), 'ready');
    assert.equal(p.objects[0].size, 3);
    assert.equal(p.requests[0].options.headers, undefined);
    p.run('currentMediaList[2].preference = 7; playNext()');
    await flush();
    assert.equal(p.run('art.url'), 'blob:track-1');
    assert.equal(p.run('currentIndex'), 1);
    assert.equal(p.requests.length, 1);
    p.run('playNext()');
    assert.equal(p.run('art.url'), '/c');
    assert.deepEqual(p.revoked, ['blob:track-1']);
}

for (const fresh of [true, false]) {
    const p = playerContext(async () => new Response('track', {headers: {'Cache-Control':'no-store', 'X-Media-Read-Ahead':'30'}}));
    const ttl = (grant, age = '0') => p.run('audioPreloadLifetime(new Map(' + JSON.stringify([
        ['Cache-Control', 'private, no-store'], ['X-Media-Read-Ahead', grant], ['Age', age],
    ]) + '))');
    assert.equal(ttl('300'), 0, 'no session');
    p.context.window.FrontierPublicSession = {fetch:p.context.fetch, canReuse:() => true};
    for (const grant of ['', '0', '-1', '1.5', '301', '1, 3', '005', '1s']) assert.equal(ttl(grant), 0);
    assert.equal(ttl('300', '3'), 297000);
    assert.equal(ttl('1', '3'), 0);
    p.run('checkAndPreloadNext(5)');
    await flush();
    assert.equal(p.run('nextPreload.status'), 'ready');
    p.context.window.FrontierPublicSession.canReuse = () => fresh;
    p.run('playNext()');
    assert.equal(p.run('art.url'), fresh ? 'blob:track-1' : '/b');
    assert.equal(p.revoked.length, fresh ? 0 : 1);
}

for (const reason of ['no-store', 'expired', 'replaced']) {
    const policy = reason === 'no-store' ? 'private, no-store' : 'private, max-age=1200';
    const p = playerContext(async () => new Response('full', {headers: {'Cache-Control': policy}}));
    p.run('checkAndPreloadNext(5)');
    await flush();
    if (reason === 'expired') p.advance(300001);
    if (reason === 'replaced') p.run("currentMediaList[1].media_id = 'changed'");
    p.run('playNext()');
    assert.equal(p.run('art.url'), '/b', reason);
    assert.equal(p.revoked.length, reason === 'no-store' ? 0 : 1);
}

for (const failure of ['network', 'status', 'truncated']) {
    let attempts = 0;
    const p = playerContext(async () => {
        if (attempts++ === 0) {
            if (failure === 'network') throw new Error('offline');
            if (failure === 'status') return new Response('failure', {status: 500});
            return new Response(new ReadableStream({start(controller) {controller.error(new Error('body failed'));}}), {headers: {'Cache-Control': 'private, max-age=300'}});
        }
        return new Response('complete', {headers: {'Cache-Control': 'private, max-age=300'}});
    });
    p.run('checkAndPreloadNext(5)');
    await flush();
    assert.equal(p.run('nextPreload.status'), 'failed');
    p.run('checkAndPreloadNext(6)');
    assert.equal(p.requests.length, 1);
    p.advance(4000);
    p.run('checkAndPreloadNext(10)');
    await flush();
    assert.equal(p.run('nextPreload.status'), 'ready');
    assert.equal(p.requests.length, 2);
}

{
    let release;
    const pending = new Promise(resolve => {release = resolve;});
    const p = playerContext(async () => pending);
    p.run('checkAndPreloadNext(5); playNext()');
    assert.equal(p.run('art.url'), '/b');
    assert.equal(p.requests[0].options.signal.aborted, true);
    release(new Response('late data'));
    await flush();
    assert.equal(p.objects.length, 0);
}

{
    const p = playerContext(async () => new Response('large', {headers: {'Content-Length': String(33 * 1024 * 1024), 'Cache-Control': 'private, max-age=300'}}));
    p.run('checkAndPreloadNext(5)');
    await flush();
    assert.equal(p.run('nextPreload.status'), 'skipped');
    assert.equal(p.requests[0].options.signal.aborted, true);
    p.advance(60000);
    p.run('checkAndPreloadNext(65)');
    assert.equal(p.requests.length, 1);
}

{
    let respond;
    const p = playerContext(() => new Promise(resolve => {respond = resolve;}));
    p.context.playbackSessionId = 'session';
    p.run("resetPlaybackAccounting(currentMediaList[0]); playbackState.accumulated=30; reportValidPlayback()");
    p.run('resetPlaybackAccounting(currentMediaList[1])');
    respond(new Response(JSON.stringify({play_score: 1})));
    await flush();
    assert.equal(p.run('playbackState.reported'), false);
    assert.equal(p.run('currentMediaList[0].play_score'), 1);
}

{
    const p = playerContext(async () => new Response('unused'));
    p.run("showSynchronizedLyrics([{time:1,text:'one'},{time:2,text:'two'},{time:3,text:'three'},{time:4,text:'four'}], 2.5)");
    const track = p.elements.get('inlineLyricsTrack');
    assert.deepEqual(track.children.slice(0, 4).map(row => row.textContent), ['one', 'two', 'three', 'four']);
    assert.equal(track.children[1].className, 'sync-lyric current');
    p.run('updateSynchronizedLyrics(3.1)');
    assert.equal(track.style.transform, 'translateY(-100px)', 'slide uses the actual departing row height so wrapped lines are not cut');
    assert.equal(track.children[2].className, 'sync-lyric current');
}

{
    const p = playerContext(async () => new Response('unused'));
    const list = p.context.document.getElementById('mediaList');
    list.textContent = 'Existing tracks';
    p.run('applyMediaCatalog([{media_path: "music/missing-url.mp3"}])');
    await flush();
    assert.equal(list.textContent, 'Existing tracks', 'a failed refresh must leave the playable catalog intact');
    p.run('currentMediaList = []; applyMediaCatalog([{media_path: "music/missing-url.mp3"}])');
    await flush();
    assert.equal(list.textContent, 'Unable to load tracks. Reload the page to retry.');
}

{
    const p = playerContext(async () => p.requests.length === 1
        ? new Response(null, {status: 503, headers: {'Retry-After': '30'}})
        : Response.json({play_score: 1}));
    p.context.playbackSessionId = 'session';
    p.run("resetPlaybackAccounting(currentMediaList[0]); art.duration = 10; art.video = {paused:false, currentTime:0, readyState:4}; accountPlaybackTime()");
    const tick = async (seconds, expression) => {
        p.advance(seconds * 1000);
        await p.run(expression + '; reportValidPlayback()');
    };
    await tick(1, 'art.video.currentTime = 2');
    for (let i = 0; i < 6; i++) await tick(1, 'art.video.readyState = 2');
    await tick(1, 'art.video.readyState = 4');
    await tick(1, 'art.video.currentTime = 2');
    await tick(1, 'art.video.seeking = true; art.video.currentTime = 5');
    await tick(1, 'art.video.seeking = false');
    assert.equal(p.run('playbackState.accumulated'), 1,
        'buffering, frozen frames and seeking cannot satisfy the listening threshold');
    assert.equal(p.requests.length, 0);
    for (let i = 0; i < 4; i++) await tick(1, 'art.video.currentTime += 1');
    assert.equal(p.requests.length, 1);
    assert.equal(JSON.parse(p.requests[0].options.body).played_seconds, 5);
    for (let i = 0; i < 29; i++) await tick(1, 'art.video.currentTime = 9');
    assert.equal(p.requests.length, 1, 'respect Retry-After during playback');
    await tick(1, 'art.video.currentTime = 9');
    assert.equal(p.requests.length, 2);
    assert.equal(p.run('playbackState.reported'), true);
}

function nativePlayer() {
    const p = playerContext(async () => new Response('unused'));
    const notices = [];
    const video = Object.assign(new EventTarget(), {
        currentTime: 1800, duration: 2400, paused: false, src: '/b', reloads: 0, resumes: 0,
        load() { this.reloads++; this.error = null; this.currentTime = 0; },
        async play() { this.resumes++; },
    });
    // Exercise the native and business listeners in registration order.
    // Record even a notice immediately cleared by another handler.
    p.context.document.addEventListener = () => {};
    p.context.video = video;
    p.context.noticeElement = {set textContent(value) { if (value) notices.push(value); }};
    p.run(`
        art = Object.assign(Object.create(FrontierAudioPlayer.prototype), {
            video, _events: new Map(), _url: '/b', _playRequested: true, playButton: {setAttribute() {}},
            notice: playerNoticeState(noticeElement), loading: {}, mask: {}, controls: {},
        });
        art._bindNativeEvents();
        currentIndex = 1;
        playerSwitchSequence = 7;
        currentMediaList[1].resource_id = 'owner-b-object';
        resetPlaybackAccounting(currentMediaList[1]);
        playbackState.lastTick = performance.now();
        bindPlayerBusinessEvents();
    `);
    const emit = (name, code = 2) => {
        if (name === 'error') video.error = {code, message: 'private diagnostic'};
        video.dispatchEvent(new Event(name));
    };
    return {...p, video, notices, emit};
}

function assertActionNotice(p, action) {
    assert.equal(p.notices.length, 1, 'show a single user-facing action');
    assert.match(p.notices[0], /^[A-Za-z][ -~]{1,90}$/);
    assert.match(p.notices[0], action);
    assert.doesNotMatch(p.notices[0], /private diagnostic/);
    assert.equal(p.run('art.notice.show'), p.notices[0]);
}

{
    const p = nativePlayer();
    p.emit('error');
    assert.equal(p.video.reloads, 1);
    assert.equal(p.video.src, '/b');
    p.emit('loadedmetadata');
    assert.equal(p.video.currentTime, 1800);
    assert.equal(p.video.resumes, 1);
    assert.deepEqual(p.notices, [], 'a native reconnect must not flash a failure or retry notice');
    p.emit('play');
    p.emit('error');
    assert.equal(p.video.reloads, 1, 'a play request alone cannot reset the recovery budget');
    assert.equal(p.run('art.loading.show'), false);
    assertActionNotice(p, /retry|try again/i);
    p.emit('playing');
    assert.equal(p.run('art.notice.show'), '');
}

{
    const p = nativePlayer();
    for (let i = 1; i <= 2; ++i) {
        p.emit('error');
        p.emit('loadedmetadata');
        p.emit('play');
        p.emit('playing');
        assert.equal(p.video.reloads, i);
        assert.equal(p.video.resumes, i);
        assert.deepEqual(p.notices, [], 'automatic recovery stays silent even after repeated interruptions');
    }
}

{
    const p = nativePlayer();
    let rejectInitial;
    p.video.play = () => new Promise((_, reject) => { rejectInitial = reject; });
    const initial = p.run('art.play()');
    p.emit('error');
    assert.equal(p.video.reloads, 1);
    rejectInitial(Object.assign(new Error('private diagnostic'), {name: 'NotSupportedError'}));
    await initial;
    assert.deepEqual(p.notices, [], 'a late rejection from before reload cannot override recovery');
    p.video.play = async () => { p.video.resumes++; };
    p.emit('loadedmetadata');
    assert.equal(p.video.resumes, 1);
}

{
    const p = nativePlayer();
    p.emit('error', 1);
    assert.deepEqual(p.notices, [], 'a cancelled media load stays silent');
    p.emit('error', 3);
    assert.equal(p.video.reloads, 0, 'a decoder failure cannot be repaired by network retries');
    assertActionNotice(p, /retry|try again/i);
    p.run('selectMedia(1)');
    assert.equal(p.video.reloads, 1, 'explicitly reselecting the failed track reloads its source');
    assert.equal(p.run('art.notice.show'), '');
}

for (const name of ['AbortError', 'NotAllowedError', 'NotSupportedError']) {
    const p = nativePlayer();
    let rejectResume;
    p.video.play = () => new Promise((_, reject) => { rejectResume = reject; });
    p.emit('error');
    p.emit('loadedmetadata');
    if (name === 'NotSupportedError') {
        p.video.play = async () => {};
        p.run('selectMedia(2)');
    }
    rejectResume(Object.assign(new Error('private diagnostic'), {name}));
    await flush();
    if (name === 'NotAllowedError') assertActionNotice(p, /play|tap|click/i);
    else assert.deepEqual(p.notices, [], 'an aborted or superseded resume must stay silent');
}

for (const name of ['AbortError', 'NotAllowedError', 'NotSupportedError']) {
    const p = nativePlayer();
    p.video.play = async () => { throw Object.assign(new Error('private diagnostic'), {name}); };
    p.run('selectMedia(2)');
    await flush();
    if (name === 'AbortError') assert.deepEqual(p.notices, []);
    else assertActionNotice(p, name === 'NotAllowedError' ? /play|tap|click/i : /retry|try again/i);
}

{
    const p = playerContext(async () => new Response(new Uint8Array([1, 2, 3]), {headers: {'Content-Type': 'audio/mpeg', 'Cache-Control': 'private, max-age=300'}}));
    p.context.nativeEntries = ['a', 'b'].map(id => ({media_id: id, resource_id: id, media_path: `music/${id}.mp3`, type: 'audio', title: id, artist: '', url: `/api/v1/media/stream?resource_id=${id}`}));
    p.run('currentMediaList = nativeEntries; applyMediaCatalog(nativeEntries)');
    assert.equal(p.run('currentMediaList[0].url'), '/api/v1/media/stream?resource_id=a');
    assert.equal(p.requests.length, 0, 'catalog rendering needs no additional setup request');
    p.run('checkAndPreloadNext(5)');
    await flush();
    assert.deepEqual(p.requests.map(item => item.url), ['/api/v1/media/stream?resource_id=b']);
    p.run('selectMedia(1)');
    assert.equal(p.run('art.url'), 'blob:track-1');
    assert.equal(p.requests.length, 1, 'a ready single-track preload does not download twice');
}

{
    const p = playerContext(async () => Response.json({entries: [
        {time: 5, text: 'second'}, {time: 0, text: 'first'}, {time: -1, text: 'invalid'},
    ]}));
    p.run("loadInlineLyrics({media_path: 'music/artist/A & B.mp3', resource_id: 'song', has_lyrics: true})");
    await flush();
    assert.deepEqual(p.requests.map(item => item.url), ['/api/v1/media/lyrics/content?track=music%2Fartist%2FA%20%26%20B.mp3&resource_id=song']);
    assert.equal(p.run("activeLyricEntries.map(row => row.text).join(',')"), 'first,second');
}

for (const mode of ['Local', 'Direct', 'Relay']) {
    const p = playerContext(async () => { throw new Error('unexpected metadata or artwork request'); });
    let reads = 0;
    p.context.window.FrontierMusicMetadata = {metadata() { reads++; throw new Error('player must not read tags'); }, thumbnail() { reads++; }};
    p.context.mode = mode;
    p.run(`currentMediaList = ['晴天', '漂流睡房', '罅隙'].map((title, i) => ({media_id:String(i), media_path:'music/artist/'+title+'.mp3', type:'audio', url:'/track-'+i, title, artist:'前沿娱乐', cover:'/api/v1/media/cover?unwanted', native_metadata:true, transport:mode}));
        art.events = {}; art.on = (name, listener) => { art.events[name] = listener; };
        bindPlayerBusinessEvents(); applyMediaCatalog(currentMediaList);`);
    await flush();
    const assertNoArtwork = phase => {
        assert.equal(reads, 0, `${mode} player must not parse metadata or artwork ${phase}`);
        assert.equal(p.requests.length, 0, `${mode} player must not fetch metadata or artwork ${phase}`);
        assert.match(p.elements.get('mediaList').innerHTML, /晴天/);
        assert.doesNotMatch(p.elements.get('mediaList').innerHTML, /<img|cover\?/);
    };
    assertNoArtwork('at startup');
    p.run('selectMedia(1)');
    await flush();
    assert.equal(p.run('currentIndex'), 1);
    assert.equal(p.run('art.title'), '漂流睡房');
    assertNoArtwork('after manual selection');
    p.run("art.events['video:ended']()");
    await flush();
    assert.equal(p.run('currentIndex'), 2);
    assert.equal(p.run('art.title'), '罅隙');
    assertNoArtwork('after automatic next');
}
{
    const styles = {};
    const panel = {clientHeight: 210, clientWidth: 360, style: {setProperty(name, value) { styles[name] = value; }}};
    const track = {children: [], offsetWidth: 300, style: {}, classList: {add() {}, remove() {}},
        replaceChildren(...rows) { this.children = []; rows.forEach(row => this.append(row)); },
        append(row) { this.insertBefore(row, null); },
        insertBefore(row, reference) {
            if (row === reference) return row;
            if (row.parentElement) row.parentElement.removeChild(row);
            const index = reference === null ? this.children.length : this.children.indexOf(reference);
            assert.ok(index >= 0);
            this.children.splice(index, 0, row); row.parentElement = this; return row;
        },
        removeChild(row) {
            const index = this.children.indexOf(row); assert.ok(index >= 0);
            this.children.splice(index, 1); row.parentElement = null; return row;
        }};
    const viewport = {clientHeight: 210, clientTop: 0, scrollTop: 0,
        get scrollHeight() { return track.children.reduce((height, row) => height + row.offsetHeight, 0); },
        getBoundingClientRect: () => ({top: 0, bottom: 210})};
    track.parentElement = viewport;
    function lyricRow() {
        const row = {textContent: '', className: '', dataset: {}};
        row.classList = {contains: name => row.className.split(/\s+/).includes(name)};
        Object.defineProperty(row, 'offsetHeight', {get: () => row.textContent.length > 100 ? 126 : 63});
        row.getBoundingClientRect = () => {
            const top = track.children.slice(0, track.children.indexOf(row))
                .reduce((height, item) => height + item.offsetHeight, 0) - viewport.scrollTop;
            return {top, bottom: top + row.offsetHeight};
        };
        return row;
    }
    const line = 'This long lyric must wrap without clipping or reducing its font size '.repeat(5);
    let timer;
    const lyrics = {console, activeLyricEntries: Array.from({length: 12}, (_, i) => ({time: i, text: i === 0 ? line : 'line ' + i})),
        activeLyricIndex: -1, lyricSlideTimer: null, LYRIC_SLIDE_MS: 480,
        clearLyricSlide() {}, setActiveLyricTime() {}, requestAnimationFrame() {},
        getComputedStyle: () => ({lineHeight: '63px', paddingTop: '0px', paddingBottom: '0px'}),
        setTimeout(fn, delay) { timer = {fn, delay}; return 1; },
        document: {getElementById: id => id === 'inlineLyrics' ? panel : id === 'inlineLyricsTrack' ? track : null,
            createElement: lyricRow},
        renderLyricWindow() {}, updateSynchronizedLyrics() {},
    };
    lyrics.window = lyrics;
    vm.createContext(lyrics);
    vm.runInContext(fs.readFileSync('static/js/lyrics-window.js', 'utf8'), lyrics);
    lyrics.renderLyricWindow(3);
    assert.equal(track.children.length, 7);
    assert.equal(track.children[0].textContent, line, 'a long row retains all text');
    assert.equal(styles['--sync-lyric-row-height'], '30px', 'seven rows have a minimum rather than fixed height');
    const priorFont = styles['--sync-lyric-font-size'];
    lyrics.animateLyricForward(4);
    assert.equal(track.children.length, 7);
    assert.equal(track.style.transform, 'translateY(0)', 'wrapped rows render directly without a conflicting animation');
    assert.equal(timer, undefined);
    assert.equal(styles['--sync-lyric-font-size'], priorFont, 'wrapping must retain the height-derived font');
    lyrics.activeLyricEntries.forEach(entry => { entry.text = 'short line'; });
    lyrics.renderLyricWindow(3);
    lyrics.animateLyricForward(4);
    assert.equal(track.children.length, 8);
    assert.equal(track.style.transform, 'translateY(-63px)', 'ordinary animation follows the measured row height');
    assert.equal(styles['--sync-lyric-font-size'], priorFont, 'wrapping never changes font size during a slide');
    assert.equal(timer.delay, 510); timer.fn();
    assert.equal(track.children.length, 7); assert.equal(track.style.transform, 'translateY(0)');
    const css = fs.readFileSync('static/css/lyrics-window.css', 'utf8');
    assert.match(css, /\.inline-lyrics \.sync-lyric \{ height: auto; min-height:/);
    const fullscreen = css.split('.fullscreen-lyric-line {')[1].split('}')[0];
    assert.match(fullscreen, /white-space: normal/); assert.match(fullscreen, /overflow-wrap: anywhere/);
    assert.match(fullscreen, /overflow: visible/); assert.match(fullscreen, /flex-shrink: 0/);
}
console.log('player-cache-smoke-ok: no player artwork reads, playback and wrapped lyrics');
