import assert from 'node:assert/strict';
import fs from 'node:fs';
import vm from 'node:vm';

const source = fs.readFileSync('static/js/player-voice.js', 'utf8');

function fixture({support = 'SpeechRecognition', secure = true, kind = 'audio', allowed = true,
        openPanel = true, saved = new Map(), permission = 'prompt', locks, setup} = {}) {
    const elements = new Map(), actions = [], sessions = [], timers = new Map();
    let now = 60000;
    function element(name) {
        if (elements.has(name)) return elements.get(name);
        const events = {};
        const node = {
            textContent: '', value: '', children: [],
            append(child) { this.children.push(child); },
            insertAdjacentElement(position, child) { this[position] = child; },
            set id(value) { elements.set('#' + value, this); },
            querySelector: element, focus() {},
            setAttribute(key, value) { this[key] = value; },
            addEventListener(key, callback) { (events[key] ??= []).push(callback); },
            fire(key, event = {}) {
                for (const callback of events[key] || []) callback({...event, preventDefault() {}});
            },
            click() { this.fire('click'); },
            showModal() { this.open = true; },
            close() { this.open = false; this.fire('close'); },
        };
        elements.set(name, node);
        return node;
    }

    const window = Object.assign(element('window'), {
        location: {assign: url => actions.push(url)}, HTMLDialogElement: class {}, isSecureContext: secure,
        localStorage: {
            getItem: key => saved.get(key) ?? null,
            setItem: (key, value) => saved.set(key, String(value)),
            removeItem: key => saved.delete(key),
        },
        navigator: {locks, permissions: {async query({name}) {
            assert.equal(name, 'microphone');
            return {state: permission};
        }}},
        FrontierPlayerLayout: {metrics: () => ({wideLayout: true}), expand: () => actions.push('show'), collapse: () => actions.push('hide')},
    });
    if (support) window[support] = class {
        start() { sessions.push(this); this.onstart(); }
        abort() { this.aborted = true; this.onend(); }
        say(transcript, isFinal = true) {
            this.onresult({resultIndex: 0, results: [{isFinal, 0: {transcript}}]});
        }
        report(resultIndex, ...transcripts) {
            this.onresult({resultIndex, results: transcripts.map(transcript => ({isFinal: true, 0: {transcript}}))});
        }
    };
    const document = Object.assign(element('document'), {
        createElement: tag => element(tag === 'button' ? Symbol() : tag),
        body: element('body'), permissionsPolicy: {allowsFeature: () => allowed},
    });
    element('a.back-btn').addEventListener('click', () => actions.push('parent'));
    const state = {
        window, document, PLAYER_KIND: kind, activeLyricEntries: [{}],
        art: {video: {muted: false, volume: 0.5}, currentTime: 12, duration: 180,
            pause() { actions.push('pause'); }, play() { actions.push('play'); }},
        playNext: () => actions.push('next'), playPrev: () => actions.push('previous'),
        selectMedia: index => actions.push(index), currentIndex: 0, formatTime: String,
        openFullscreenLyrics: () => actions.push('lyrics'), closeFullscreenLyrics: () => actions.push('hideLyrics'),
        currentMediaList: ['测试甲', '测试乙', '测试乙'].map(title => ({title})),
        Date: {now: () => now},
        setTimeout(fn, delay) { timers.set(fn, now + delay); return fn; },
        clearTimeout(fn) { timers.delete(fn); },
    };
    vm.createContext(state);
    setup?.(state);
    vm.runInContext(source, state);
    if (openPanel) element('.player-controls').children[0].click();
    const type = text => { element('#voiceText').value = text; element('form').fire('submit'); };
    const listen = () => { element('#voiceListen').click(); return sessions.at(-1); };
    function tick(ms) {
        const end = now + ms;
        for (let count = 0; timers.size; count++) {
            const [fn, when] = [...timers].sort((a, b) => a[1] - b[1])[0];
            if (when > end) break;
            assert.ok(count < 100, 'busy timer loop');
            now = when;
            timers.delete(fn);
            fn();
        }
        now = end;
    }
    return {state, actions, sessions, timers, element, type, listen, tick};
}

const {type, actions, state, element} = fixture();
for (const [text, expected] of [
    ['请帮我播放 上一首！', 'previous'], ['下一首。', 'next'], ['切歌', 'next'], ['暂停一下', 'pause'],
    ['换一曲', 'next'], ['跳过这首歌', 'next'], ['继续放', 'play'], ['切换到上一首音乐', 'previous'],
    ['返回到主页', '/api/v1/media'], ['回到主页面', '/api/v1/media'],
    ['继续播放', 'play'], ['播放第２首', 1], ['第三个视频', 2], ['我想听《测试甲》', 0],
    ['返回分类', 'parent'], ['回到主页', '/api/v1/media'], ['回退到主页', '/api/v1/media'],
    ['返回首页', '/api/v1/media'], ['打开音乐', '/api/v1/media/music'], ['打开视频', '/api/v1/media/video'],
    ['展开队列', 'show'], ['收起队列', 'hide'], ['全屏歌词', 'lyrics'], ['退出全屏歌词', 'hideLyrics'],
]) {
    if (!element('dialog').open) element('.player-controls').children[0].click();
    type(text);
    assert.deepEqual(actions.splice(0), [expected], text);
}
for (const text of ['不要下一首', '下一首再回主页', '播放测试乙', '播放返回主页', '播放第零首',
    '播放第十一首', 'https://example.test', '回主页'.repeat(50), '上一首还是下一首', '删除全部', '快进-5秒']) type(text);
assert.deepEqual(actions, []);
for (const [text, seconds] of [['快进', 22], ['后退两秒', 20], ['跳到一分三十秒', 90], ['快进2分钟', 180],
    ['倒退三百秒', 0], ['跳到十秒', 10], ['跳到一百零五秒', 105], ['重播', 0]]) {
    type(text);
    assert.equal(state.art.currentTime, seconds, text);
}
assert.deepEqual(actions.splice(0), ['play']);
for (const [text, volume, muted] of [['静音', 0.5, true], ['取消静音', 0.5, false],
    ['把音量调到百分之六十五', 0.65, false], ['大声点', 0.75, false], ['小声一点', 0.65, false],
    ['音量调为百分之二十', 0.2, false],
    ['音量１００％', 1, false], ['调高音量', 1, false], ['音量101', 1, false], ['音量0', 0, false]]) {
    type(text);
    assert.equal(state.art.video.volume, volume, text);
    assert.equal(state.art.video.muted, muted, text);
}
state.currentMediaList = [];
type('下一首');
type('播放第一首');
type('返回主页');
assert.deepEqual(actions, ['/api/v1/media']);

for (const support of ['SpeechRecognition', 'webkitSpeechRecognition']) {
    const f = fixture({support, kind: 'video'});
    assert.equal(f.sessions.length, 0);
    const first = f.listen();
    assert.deepEqual([...f.timers.values()], [f.state.Date.now() + 12000]);
    assert.equal(first.lang, 'zh-CN');
    assert.equal(first.continuous, false);
    assert.equal(first.interimResults, false);
    assert.equal(f.state.art.video.muted, true);
    first.say('下一首', false);
    assert.deepEqual(f.actions, []);
    first.say('下一个视频');
    first.say('下一首');
    assert.deepEqual(f.actions.splice(0), ['next']);
    assert.equal(first.aborted, true);
    assert.equal(f.timers.size, 0);
    assert.equal(f.state.art.video.muted, false);
    f.state.art.video.muted = true;
    f.listen().say('上一集');
    assert.equal(f.state.art.video.muted, true);
    assert.deepEqual(f.actions.splice(0), ['previous']);
    f.listen().say('取消静音');
    assert.equal(f.state.art.video.muted, false);
    const stale = f.listen();
    f.listen();
    const current = f.listen();
    stale.say('返回首页');
    current.onerror({error: 'not-allowed'});
    assert.match(f.element('#voiceStatus').textContent, /权限/);
    for (const cancel of [
        () => f.element('#voiceClose').click(), () => f.tick(12000),
        () => { f.state.document.hidden = true; f.state.document.fire('visibilitychange'); },
        () => f.state.window.fire('pagehide'),
    ]) {
        f.state.document.hidden = false;
        f.element('.player-controls').children[0].click();
        const attempt = f.listen();
        cancel();
        assert.equal(attempt.aborted, true);
        assert.equal(f.timers.size, 0);
        assert.equal(f.state.art.video.muted, false);
        attempt.say('回到主页');
    }
    assert.deepEqual(f.actions, []);
}
for (const options of [{support: null}, {secure: false}, {allowed: false}]) {
    const f = fixture(options);
    assert.equal(f.element('#voiceListen').disabled, true);
    assert.equal(f.element('#voiceDrive').disabled, true);
    f.listen();
    f.element('#voiceDrive').click();
    assert.equal(f.sessions.length, 0);
    f.type('上一首');
    assert.deepEqual(f.actions, ['previous']);
}

// Opening the keyboard fallback must neither start the mic nor steal a text field's shortcut.
{
    const f = fixture({openPanel: false});
    const key = extra => f.state.window.fire('keydown', {key: 'V', target: {}, ...extra});
    for (const event of [{target: {closest: () => true}}, {repeat: true}, {ctrlKey: true}, {isComposing: true}]) {
        key(event);
        assert.ok(!f.element('dialog').open);
    }
    key();
    assert.equal(f.element('dialog').open, true);
    assert.equal(f.sessions.length, 0);
    const session = f.listen();
    f.element('#voiceText').fire('input');
    assert.ok(session.aborted);
    session.say('下一首');
    f.type('上一首');
    assert.deepEqual(f.actions, ['previous']);
}

for (const support of ['SpeechRecognition', 'webkitSpeechRecognition']) {
    const f = fixture({support, openPanel: false});
    const drive = f.element('#voiceDrive');
    assert.equal(f.sessions.length, 0);
    drive.click();
    assert.equal(drive['aria-pressed'], 'true');
    assert.ok(!f.element('dialog').open);
    assert.equal(f.state.art.video.muted, false);
    const [first] = f.sessions;
    assert.equal(first.lang, 'zh-CN');
    assert.equal(first.continuous, true);
    first.say('下一首', false);
    assert.deepEqual(f.actions, []);
    first.report(0, '下一首');
    f.tick(2000);
    first.report(0, '下一首'); // The same final result after the debounce interval.
    first.report(1, '下一首', '小云，上一首。');
    assert.deepEqual(f.actions.splice(0), ['next', 'previous']);

    f.element('.player-controls').children[0].click();
    assert.equal(f.element('#voiceListen').disabled, true);
    f.element('#voiceClose').click();
    f.state.document.hidden = true;
    f.state.document.fire('visibilitychange');
    f.tick(13000); // A single-command timeout must not end driving mode.
    assert.ok(!first.aborted);
    first.report(2, '下一首', '小云，上一首。', '暂停', '继续播放');
    assert.deepEqual(f.actions.splice(0), ['pause', 'play']);
    f.state.document.hidden = false;
    f.state.document.fire('visibilitychange');
    assert.equal(f.sessions.length, 1);
    first.onend();
    f.tick(100);
    assert.equal(f.sessions.length, 1, 'must not spin on speech service disconnect');
    f.tick(8000);
    assert.equal(f.sessions.length, 2);
    first.report(4, '下一首', '小云，上一首。', '暂停', '继续播放', '回到主页');
    const second = f.sessions[1];
    second.say('下一首');
    second.report(1, '下一首', '关闭语音');
    assert.equal(second.aborted, true);
    assert.equal(drive['aria-pressed'], 'false');
    second.report(2, '下一首', '关闭语音', '上一首');
    f.tick(30000);
    assert.equal(f.sessions.length, 2);
    assert.deepEqual(f.actions, ['next']);
}

{
    const f = fixture({openPanel: false});
    f.element('#voiceDrive').click();
    const [first] = f.sessions;
    first.onerror({error: 'network'});
    first.onend();
    f.tick(250);
    assert.equal(f.sessions.length, 1);
    f.state.window.fire('online');
    f.tick(5000);
    assert.equal(f.sessions.length, 2, 'online and retry must not start overlapping sessions');
    f.sessions[1].say('下一首');
    assert.deepEqual(f.actions, ['next']);
}

for (const stop of [
    f => f.element('#voiceDriveStop').click(),
    f => f.state.window.fire('pagehide'),
    (f, session) => session.onerror({error: 'not-allowed'}),
    (f, session) => session.onerror({error: 'service-not-allowed'}),
    (f, session) => { session.onend(); f.element('#voiceDrive').click(); },
]) {
    const f = fixture({openPanel: false});
    f.element('#voiceDrive').click();
    const [session] = f.sessions;
    stop(f, session);
    session.onend();
    session.say('下一首');
    f.tick(30000);
    assert.equal(f.sessions.length, 1, 'must not reacquire the microphone after stopping');
    assert.deepEqual(f.actions, []);
}

// Permission alone is not opt-in. Automatic resumption must never prompt.
async function reopen(saved, permission) {
    const f = fixture({saved, permission, openPanel: false});
    await new Promise(resolve => setImmediate(resolve));
    f.tick(2000);
    return f;
}
const saved = new Map([['fc.drivingVoice.enabled.v1', '1']]);
const initial = await reopen(saved, 'granted');
assert.equal(initial.sessions.length, 0);
initial.element('#voiceDrive').click();
initial.state.window.fire('pagehide');
for (const permission of ['prompt', 'denied']) {
    assert.equal((await reopen(new Map(saved), permission)).sessions.length, 0);
}
const resumed = await reopen(saved, 'granted');
assert.equal(resumed.sessions.length, 1);
const revoked = await reopen(new Map(saved), 'granted');
revoked.state.window.fire('storage', {key: null, newValue: null});
assert.ok(revoked.sessions[0].aborted);
revoked.sessions[0].say('暂停');
revoked.tick(60000);
assert.equal(revoked.sessions.length, 1);
assert.deepEqual(revoked.actions, []);
resumed.state.document.hidden = true;
resumed.sessions[0].onerror({error: 'not-allowed'});
resumed.tick(60000);
assert.equal(resumed.sessions.length, 1, 'no permission prompts in the background');
resumed.state.document.hidden = false;
resumed.state.document.fire('visibilitychange');
await new Promise(resolve => setImmediate(resolve));
assert.equal(resumed.sessions.length, 2, 'recover from a background-only restriction');
resumed.state.document.fire('freeze');
assert.ok(resumed.sessions[1].aborted);
resumed.state.document.fire('resume');
await new Promise(resolve => setImmediate(resolve));
assert.equal(resumed.sessions.length, 3);
resumed.sessions[2].say('关闭语音控制');
assert.equal((await reopen(saved, 'granted')).sessions.length, 0);

// A late Web Lock must not start a microphone request in a newly hidden tab.
{
    let grant;
    const locks = {request(name, options, callback) {
        grant = () => callback({name});
        return Promise.resolve();
    }};
    const f = fixture({openPanel: false, locks});
    f.element('#voiceDrive').click();
    f.state.document.hidden = true;
    grant();
    assert.equal(f.sessions.length, 0);
    assert.equal(f.element('#voiceDrive')['aria-pressed'], 'false');
}

// A competing tab must not listen or accidentally clear the first tab's preference.
{
    const occupied = new Set();
    const locks = {async request(name, options, callback) {
        assert.equal(options.ifAvailable, true);
        if (occupied.has(name)) return callback(null);
        occupied.add(name);
        try { return await callback({name}); } finally { occupied.delete(name); }
    }};
    const prefs = new Map();
    const makeTab = () => fixture({openPanel: false, saved: prefs, permission: 'granted', locks});
    const one = makeTab();
    one.element('#voiceDrive').click();
    assert.equal(one.sessions.length, 1);
    const two = makeTab();
    await new Promise(resolve => setImmediate(resolve));
    assert.equal(two.sessions.length, 0);
    assert.equal(two.element('#voiceDrive')['aria-pressed'], 'false');
    one.state.window.fire('pagehide');
    two.state.window.fire('pageshow');
    await new Promise(resolve => setImmediate(resolve));
    assert.equal(two.sessions.length, 1);
    two.element('#voiceDrive').click();
}

// Exercise the shipped Plain catalog, track selection, preload and playback accounting together.
const player = fs.readFileSync('static/js/player.js', 'utf8');
for (const transport of ['Local', 'Direct', 'Relay']) {
    const requests = [], released = [];
    const f = fixture({openPanel: false, setup(context) {
        Object.assign(context, {
            Blob, AbortController, navigator: context.window.navigator,
            performance: {now: context.Date.now}, requestAnimationFrame: () => 1, cancelAnimationFrame() {},
            currentMediaList: ['甲', '乙', '丙'].map((title, i) => ({
                title, type: 'audio', transport, media_id: String(i), resource_id: 'track-' + i,
                url: '/api/v1/media/stream?resource_id=track-' + i,
            })),
            async fetch(url) {
                requests.push(url);
                return new Response('test audio bytes', {headers: {'Cache-Control': 'private, max-age=300'}});
            },
            URL: {createObjectURL: () => 'blob:preloaded', revokeObjectURL: url => released.push(url)},
        });
        const querySelector = context.document.querySelector;
        Object.assign(context.document, {
            getElementById: () => null, querySelectorAll: () => [],
            querySelector: selector => selector.startsWith('.media-item') ? null : querySelector(selector),
        });
        vm.runInContext(player, context);
        vm.runInContext('art = globalThis.art; art.notice = {}; initPlayer(currentMediaList[0], 0)', context);
    }});
    const run = code => vm.runInContext(code, f.state);
    run('checkAndPreloadNext(5)');
    await new Promise(resolve => setImmediate(resolve));
    assert.equal(run('nextPreload.status'), 'ready');
    f.element('#voiceDrive').click();
    const [mic] = f.sessions;
    mic.report(0, '小云，下一首');
    assert.equal(run('currentIndex'), 1, transport);
    assert.equal(run('playbackState.mediaId'), '1');
    assert.equal(run('art.url'), 'blob:preloaded', 'voice selection must consume the existing preload');
    mic.report(1, '小云，下一首', '上一首', '播放第三首');
    assert.equal(run('currentIndex'), 2);
    assert.equal(run('art.title'), '丙');
    assert.equal(run('playbackState.mediaId'), '2');
    assert.deepEqual(released, ['blob:preloaded']);
    assert.deepEqual(requests, [f.state.currentMediaList[1].url], 'voice must not create supplemental requests');
    assert.equal(f.sessions.length, 1, 'switching via the Plain player must not stop driving voice');
    mic.report(3, '小云，下一首', '上一首', '播放第三首', '回退到主页');
    assert.equal(f.actions.at(-1), '/api/v1/media');
}
console.log('PASS: Plain playback, voice commands, one-shot and hands-free recognition, restart, permissions and opt-out');
