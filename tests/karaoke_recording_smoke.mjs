import assert from 'node:assert/strict';
import fs from 'node:fs';
import vm from 'node:vm';

const nodes = new Map();
function node() {
    return {textContent: '', style: {}, value: '', checked: false, disabled: false, hidden: false,
        dataset: {}, classList: {toggle() {}}, addEventListener() {}, pause() {}, removeAttribute() {},
        children: [], add() {}, append(...items) { this.children.push(...items); }, replaceChildren() { this.children = []; },
        click() {}, load() {}, play: async () => {}};
}
const calls = [];
const lyrics = [{time: 0.1, text: '录音时的歌词'}];
const recordingID = 'a'.repeat(32);
const owner = {user_id: 'b'.repeat(32), username: 'owner', used_bytes: 0, quota_bytes: 1024};
const base = '/api/v1/karaoke/account/recordings';
const path = `${base}/${recordingID}`;
const directUrl = `https://recording-owner.example/internal/v1/recordings/${recordingID}`;
let user = null, direct = false, quota = 0, failUpload = false;
const context = {
    console, Blob, TextEncoder, TextDecoder, Uint8Array, DataView, URLSearchParams, setTimeout,
    URL: class extends URL {
        static createObjectURL() { return 'blob:test-preview'; }
        static revokeObjectURL() {}
    },
    location: {search: '?media=track-handle', protocol: 'https:', origin: 'https://karaoke.example'},
    document: {cookie: '__Host-karaoke_csrf=test-csrf',
        getElementById(id) { if (!nodes.has(id)) nodes.set(id, node()); return nodes.get(id); },
        createElement: () => node()},
    navigator: {mediaDevices: {addEventListener() {}, getUserMedia() { throw new Error('unexpected microphone'); }}},
    AudioContext: class {}, MediaRecorder: class {}, requestAnimationFrame() {}, addEventListener() {}, Option: class {},
    async fetch(target, options = {}) {
        calls.push({target, options});
        if (target.endsWith('/profile')) return Response.json({user, storage_available: true});
        if (target.startsWith('/api/v1/karaoke/context?'))
            return Response.json({title: 'Recording', type: 'audio', stream_url: '/stream', has_lyrics: true, lyrics_url: '/lyrics'});
        if (target === '/lyrics') return Response.json({entries: lyrics});
        if (target === base) return Response.json({items: [{recording_id: recordingID, filename: 'voice.webm', lyrics}]});
        if (target.endsWith('/ticket')) {
            if (quota) return Response.json({detail: '录音超出个人配额'}, {status: quota});
            return Response.json({recording_id: recordingID, filename: 'voice.webm', direct: Boolean(direct),
                upload_url: direct || path + '/content', capability: direct ? 'signed.fixture' : null, holder: direct ? 'proof.fixture' : null});
        }
        if (target === directUrl || target === path + '/content') return new Response('', {status: failUpload ? 503 : 200});
        if (target === path + '/finalize' || target === path + '/pending') return Response.json({});
        throw new Error(`unexpected request to ${target}`);
    }, Response,
};
context.window = context;
vm.createContext(context);
vm.runInContext(fs.readFileSync('static/js/karaoke.js', 'utf8'), context);
await new Promise(resolve => setTimeout(resolve, 0));
assert.equal(nodes.get('media').src, '/stream');
vm.runInContext(`state.recordingSnapshot={media:'track-handle',title:' \\u0085 Recording \\u0085 ',lyrics:state.lyrics};
    state.chunks=[new Blob(['audio-only'],{type:'audio/webm'})]; state.lyrics=[];`, context);
await context.finishRecording();
const audio = vm.runInContext('state.recordedBlob', context);
assert.equal(nodes.get('upload').disabled, true);
await assert.rejects(context.uploadBlob(audio, 'Recording', 'track-handle'), /请先登录/);
const bytes = new Uint8Array(await audio.arrayBuffer());
const marker = new TextEncoder().encode('FRONTIERCLOUD-KARAOKE-V1');
const lengthOffset = bytes.length - marker.length - 8;
assert.deepEqual(bytes.subarray(lengthOffset + 8), marker);
const length = Number(new DataView(bytes.buffer, lengthOffset, 8).getBigUint64(0));
const footer = JSON.parse(new TextDecoder().decode(bytes.subarray(lengthOffset - length, lengthOffset)));
assert.equal(new TextDecoder().decode(bytes.subarray(0, lengthOffset - length)), 'audio-only');
assert.deepEqual(footer, {version: 1, title: 'Recording', lyrics});
user = owner;
await context.refreshAccount();
for (direct of [false, directUrl]) {
    calls.length = 0;
    await context.uploadBlob(audio, ' Recording ', 'track-handle');
    const [ticket, upload, finalize] = calls;
    assert.equal(ticket.target, base + '/ticket');
    assert.deepEqual(JSON.parse(ticket.options.body), {size_bytes: audio.size, content_type: 'audio/webm', media: 'track-handle', title: 'Recording'});
    assert.equal(ticket.options.headers['X-Karaoke-CSRF'], 'test-csrf');
    assert.equal(upload.target, direct || path + '/content');
    assert.equal(upload.options.method, 'PUT');
    assert.equal(upload.options.body, audio, 'upload sends the original recording with its captured lyrics');
    assert.equal(upload.options.headers['X-Recording-Capability'], direct ? 'signed.fixture' : undefined);
    assert.equal(upload.options.headers['X-Media-Holder'], direct ? 'proof.fixture' : undefined);
    assert.equal(upload.options.headers['X-Karaoke-CSRF'], direct ? undefined : 'test-csrf');
    assert.equal(upload.options.credentials, direct ? 'omit' : 'same-origin');
    assert.equal(upload.options.redirect, 'error');
    assert.equal(finalize.target, path + '/finalize');
    assert.equal(finalize.options.headers['X-Karaoke-CSRF'], 'test-csrf');
}
for (direct of ['http://recording-owner.example/internal/v1/recordings/' + recordingID, directUrl + '?unsafe']) {
    calls.length = 0;
    await assert.rejects(context.uploadBlob(audio, 'Recording'), /授权无效/);
    assert.equal(calls.some(call => call.options.method === 'PUT'), false);
    assert.equal(calls.at(-1).target, path + '/pending');
}
direct = false;
failUpload = true;
await assert.rejects(context.uploadBlob(audio, 'Recording'), /上传失败/);
assert.equal(calls.at(-1).target, path + '/pending');
assert.equal(calls.at(-1).options.method, 'DELETE');
failUpload = false;
for (quota of [413, 507]) {
    await assert.rejects(context.uploadBlob(audio, 'Recording'), /超出个人配额/);
    assert.equal(nodes.get('upload').disabled, false, 'quota refusal releases the upload button');
}
quota = 0;
const [row] = nodes.get('recordingList').children;
const [preview] = row.children[1].children;
await preview.onclick();
assert.equal(nodes.get('preview').src, path + '/stream');
assert.equal(vm.runInContext('state.lyrics[0].text', context), lyrics[0].text);
user = null;
await context.refreshAccount();
assert.equal(nodes.get('recordingList').children.length, 0);
assert.equal(nodes.get('previewCard').hidden, true);
assert.equal(vm.runInContext('state.recordingPreviewID', context), null);
// Execute the real startup with independently deferred media and account replies.
const karaokeSource = fs.readFileSync('static/js/karaoke.js', 'utf8');
const karaokeTemplate = fs.readFileSync('static/media/karaoke.html', 'utf8');
assert.match(karaokeTemplate, /<button id="record"[^>]* disabled>/);
for (const first of ['media', 'account', 'media-failure', 'account-failure', 'account-late-failure', 'revoked']) {
    const controls = new Map();
    const control = id => {
        if (!controls.has(id)) controls.set(id, {...node(), disabled: id === 'record'});
        return controls.get(id);
    };
    let releaseMedia, releaseAccount, microphoneCalls = 0;
    const mediaReply = new Promise(resolve => { releaseMedia = resolve; });
    const accountReply = new Promise(resolve => { releaseAccount = resolve; });
    const fixture = {console, Blob, TextEncoder, TextDecoder, Uint8Array, DataView, URLSearchParams, setTimeout, Response,
        URL: {createObjectURL() {}, revokeObjectURL() {}}, location: {search: '?media=opaque-id', protocol: 'https:'},
        document: {cookie: '', getElementById: control, createElement: () => node()},
        navigator: {mediaDevices: {addEventListener() {}, getUserMedia() { microphoneCalls++; throw new Error('unexpected microphone'); }}},
        AudioContext: class {}, MediaRecorder: class {}, requestAnimationFrame() {}, addEventListener() {}, Option: class {},
        fetch: path => path.startsWith('/api/v1/karaoke/context?') ? mediaReply : accountReply,
    };
    fixture.window = fixture;
    const lifetime = new AbortController();
    let connect;
    if (first === 'revoked') {
        fixture.publicMediaReady = new Promise(resolve => {connect = resolve;});
        fixture.FrontierPublicSession = {fetch:fixture.fetch, signal:lifetime.signal, takeResume() {}};
    }
    vm.createContext(fixture);
    vm.runInContext(karaokeSource, fixture);
    const flush = async () => { for (let i = 0; i < 8; i++) await new Promise(setImmediate); };
    assert.equal(vm.runInContext('state.ready', fixture), false);
    await vm.runInContext('startRecording()', fixture);
    assert.equal(microphoneCalls, 0, 'pre-ready calls cannot open the microphone');
    const media = () => releaseMedia(Response.json({title: 'Ready track', type: 'audio', stream_url: '/stream', has_lyrics: false}));
    const account = () => releaseAccount(Response.json({user: null}));
    if (first === 'revoked') {
        media();
        account();
        await flush();
        assert.equal(control('title').textContent, 'Ready track');
        lifetime.abort();
        connect(true);
        await flush();
        assert.equal(control('media').src, undefined, 'late worker activation cannot restart a retired player');
        assert.equal(control('record').disabled, true);
        assert.equal(vm.runInContext('state.ready', fixture), false);
        continue;
    }
    if (first === 'media' || first === 'account-late-failure') {
        media(); await flush();
        assert.equal(vm.runInContext('state.ready', fixture), true, 'media readiness does not wait for an optional account response');
        assert.equal(control('record').disabled, false);
        if (first === 'media') account();
        else releaseAccount(new Response('', {status: 502}));
    }
    if (first === 'account') { account(); await flush(); assert.equal(control('record').disabled, true); media(); }
    if (first === 'media-failure') {
        releaseMedia(new Response('', {status: 403})); await flush();
        assert.equal(vm.runInContext('state.ready', fixture), false);
        account();
    }
    if (first === 'account-failure') {
        releaseAccount(new Response('', {status: 502})); await flush();
        assert.equal(control('record').disabled, true, 'account failure cannot grant media readiness');
        media();
    }
    await flush();
    const succeeded = first !== 'media-failure';
    assert.equal(vm.runInContext('state.ready', fixture), succeeded);
    assert.equal(control('record').disabled, !succeeded, 'only mandatory media initialization grants recording readiness');
    if (first.includes('account') && first.includes('failure')) {
        assert.equal(vm.runInContext('state.account', fixture), null);
        assert.equal(vm.runInContext('state.accountStatus', fixture), null);
        assert.equal(control('accountName').textContent, '游客');
        assert.equal(control('upload').disabled, true, 'failed account lookup cannot grant an upload capability');
        assert.match(control('authMessage').textContent, /HTTP 502/);
        assert(!control('status').textContent.includes('初始化失败'), 'optional account error cannot replace media readiness');
    }
    if (!succeeded) {
        await vm.runInContext('startRecording()', fixture);
        assert.equal(microphoneCalls, 0, 'a failed startup remains fenced');
    }
}
for (const scenario of ['plain', 'http-error', 'late']) {
    const controls = new Map();
    let lyricNotice, recordClick, rejectMicrophone, releaseLyrics;
    const lyricReply = new Promise(resolve => { releaseLyrics = resolve; });
    const control = id => {
        if (!controls.has(id)) controls.set(id, {...node(), disabled: id === 'record'});
        return controls.get(id);
    };
    control('lyrics').append = line => { lyricNotice = line.textContent; };
    const columns = [0, 1, 2].map(i => control('overlayLyricsColumn' + i));
    control('overlayLines').append(...columns);
    control('record').addEventListener = (name, listener) => { if (name === 'click') recordClick = listener; };
    const fixture = {console, Blob, TextEncoder, TextDecoder, Uint8Array, DataView, URLSearchParams, setTimeout, Response,
        URL: {createObjectURL() {}, revokeObjectURL() {}}, location: {search: '?media=opaque-id', protocol: 'https:'},
        document: {cookie: '', getElementById: control, createElement: () => node()},
        navigator: {mediaDevices: {addEventListener() {}, getSupportedConstraints() { return {}; },
            getUserMedia() { return new Promise((_, reject) => { rejectMicrophone = reject; }); }}},
        AudioContext: class {}, MediaRecorder: class {}, requestAnimationFrame() {}, addEventListener() {}, Option: class {},
        fetch: async path => path.startsWith('/api/v1/karaoke/context?')
            ? Response.json({title: 'Native track', type: 'audio', file_path: 'music/test.mp3', stream_url: '/native/stream', has_lyrics: true, lyrics_url: '/api/v1/karaoke/lyrics?media=opaque-id'})
            : path.startsWith('/api/v1/karaoke/lyrics?')
                ? lyricReply
                : Response.json({user: null}),
    };
    fixture.window = fixture;
    vm.createContext(fixture);
    vm.runInContext(karaokeSource, fixture);
    const flush = async () => { for (let i = 0; i < 8; i++) await new Promise(setImmediate); };
    await flush();
    assert.equal(control('media').src, '/native/stream');
    assert.equal(vm.runInContext('state.ready', fixture), true);
    assert.equal(control('record').disabled, false, 'an unresolved lyric request cannot disable Start');
    assert.match(lyricNotice, /正在载入歌词/);

    let starting;
    if (scenario === 'late') {
        vm.runInContext('prepareAudioGraph = () => {}', fixture);
        starting = recordClick();
        assert.equal(typeof rejectMicrophone, 'function', 'Start reached the real microphone request');
        assert.match(lyricNotice, /本次录音暂无歌词/);
    }
    releaseLyrics(scenario === 'http-error' ? new Response('', {status: 503})
        : Response.json({entries: [{time: 1, text: 'lyric'}]}));
    await flush();

    if (scenario.endsWith('error')) {
        assert.equal(control('record').disabled, false);
        assert.match(lyricNotice, /歌词暂不可用/);
        assert.doesNotMatch(control('status').textContent, /初始化失败/);

    } else {

        if (scenario === 'late') {
            assert.equal(vm.runInContext('state.sourceLyrics.length', fixture), 1);
            assert.equal(vm.runInContext('state.lyrics.length', fixture), 0);
            assert.equal(vm.runInContext('state.recordingSnapshot.lyrics.length', fixture), 0);

            rejectMicrophone(new Error('test microphone refusal'));
            await starting;
        }
        assert.equal(lyricNotice, 'lyric');
    }
    assert.deepEqual(control('overlayLines').children, columns, 'the core preserves the fullscreen template');
    if (scenario === 'plain') {
        // Both media and lyrics arrived before the optional UI script.
        let rendered;
        fixture.FrontierLyricsUI = {renderWindow(container, entries) {
            assert.equal(container, control('lyrics'));
            rendered = entries[0].text;
        }};
        fixture.MutationObserver = class { observe() {} };
        control('lyrics').classList.add = () => {};
        control('lyricsOverlay').classList.add = () => {};
        control('lyricsOverlay').setAttribute = () => {};
        vm.runInContext(fs.readFileSync('static/js/karaoke-ui.js', 'utf8'), fixture);
        assert.equal(rendered, 'lyric', 'late UI installation immediately renders the loaded track');
    }
}

// A pending media.play() may reject after the user has already stopped recording.
for (const outcome of ['stopped', 'aborted', 'failed']) {
    let rejectPlay;
    const play = new Promise((_, reject) => { rejectPlay = reject; });
    context.MediaRecorder = class {
        static isTypeSupported() { return true; }
        addEventListener() {}
        start() { this.state = 'recording'; }
        stop() { this.state = 'inactive'; }
    };
    nodes.get('media').play = () => play;
    vm.runInContext(`state.ready=true; state.phase='idle'; state.sourceLyrics=[];
        prepareAudioGraph=()=>{state.graph={recordDestination:{stream:{}}};state.audioContext={resume:async()=>{}}};
        openMicrophone=async()=>({});stopMicrophone=()=>{};replaceMicrophone=()=>{};
        applyOutputDevice=async()=>{};showLyrics=()=>{};`, context);
    await vm.runInContext('startRecording()', context);
    assert.equal(vm.runInContext('state.recorder.state', context), 'recording');
    if (outcome === 'stopped') vm.runInContext("stopRecording();setStatus('stopped')", context);
    const before = nodes.get('status').textContent;
    const failure = new Error('private playback diagnostic');
    if (outcome === 'aborted') failure.name = 'AbortError';
    rejectPlay(failure);
    await new Promise(resolve => setTimeout(resolve, 0));
    assert.equal(nodes.get('status').textContent, outcome === 'failed'
        ? 'Recording continues. Pause and resume to retry playback.' : before);
}

console.log('karaoke-recording-smoke-ok');
