// Deterministic lease and renderer races. The browser fixture checks real pixels.
import { strict as assert } from 'node:assert';
import { createHash } from 'node:crypto';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import { runInNewContext, Script } from 'node:vm';

const source = name => readFileSync(new URL('../festival/assets/' + name, import.meta.url), 'utf8');
const portal = new Script(source('portal.js'), {filename:'festival/assets/portal.js'});
const shell = new Script(readFileSync(new URL('../static/js/portal-shell.js', import.meta.url), 'utf8'),
    {filename:'static/js/portal-shell.js'});
const settle = () => new Promise(resolve => setImmediate(resolve));
const status = '/api/v1/media/festival-renderer';
const themes = ['christmas', 'ice', 'spring', 'courtyard'];
const files = Object.fromEntries(['portal.js','render.js','worker.js','festival.css',
    ...themes.flatMap(theme => [theme + '.wasm', theme + '.webp'])].map(name => [name, 'b'.repeat(64)]));
const manifest = Buffer.from(JSON.stringify({version:2,files}));
const digest = bytes => createHash('sha256').update(bytes).digest();
const version = digest(manifest).toString('hex');
const setting = (revision = 4, enabled = true) => ({
    revision, enabled, trusted:true, preparing:false, assets_ready:enabled, version:enabled ? version : '',
});

class Element extends EventTarget {
    dataset = {};
    style = {};
    classList = {add: name => this.classes.add(name), remove: name => this.classes.delete(name),
        contains: name => this.classes.has(name)};
    classes = new Set();
    children = [];
    clientWidth = 800;
    clientHeight = 600;
    setAttribute(name, value) { this[name] = value; }
    removeAttribute(name) { delete this[name]; }
    append(item) { this.children.push(item); item.parent = this; item.isConnected = true; }
    prepend(item) { this.append(item); }
    remove() {
        if (this.parent) this.parent.children = this.parent.children.filter(el => el !== this);
        this.isConnected = false;
    }
    transferControlToOffscreen() { return {}; }
    click() { this.dispatchEvent(new Event('click')); }
}

function page(mode = 'on') {
    const requests = [], workers = [], timers = new Map(), storage = new Map();
    const root = new Element(), scene = new Element(), controls = {};
    const elements = {'#portal-scene':scene, '#portal-tools':new Element()};
    root.style = {setProperty(name, value) { this[name] = value; }, removeProperty(name) { delete this[name]; }};
    for (const theme of themes) {
        elements['#still-' + theme] = {src:'data:image/webp;base64,AAA=', naturalWidth:1920, naturalHeight:1080, async decode() {}};
    }
    for (const name of [...themes,'pause','dinner','retry']) {
        controls[name] = elements['[data-action="' + name + '"]'] = new Element();
    }
    root.dataset = {mode, revision:mode === 'unknown' ? '' : '4', preferred:'spring'};
    if (mode !== 'off') root.dataset.theme = 'spring';
    const reduced = Object.assign(new EventTarget(), {matches:false});
    const document = Object.assign(new EventTarget(), {
        currentScript:{nonce:'fixture'}, hidden:false, documentElement:root,
        querySelector: selector => elements[selector], createElement: () => new Element(),
        head:{ append(item) {
            if (item.src?.includes('/render.js')) {
                item.onerror();
                return;
            }
            if (item.src?.includes('/portal.js')) {
                document.currentScript = item;
                portal.runInNewContext(context);
            }
            item.onload();
        }},
    });
    const window = Object.assign(new EventTarget(), {
        frontierPortal:{canDisplay:() => true, panelReady:() => true},
    });
    let now = 100000;
    const context = {
        window, document, Event, AbortController, matchMedia:() => reduced,
        localStorage:{setItem:(key, value) => storage.set(key, value)},
        Date:{now:() => now}, performance:{now:() => 0}, TextDecoder, btoa,
        crypto:{subtle:{digest:async (_, bytes) => digest(bytes)}},
        Image:class extends Element {
            naturalWidth = 800;
            naturalHeight = 600;
            async decode() {}
        },
        Worker:class {
            constructor() { workers.push(this); }
            postMessage(msg) {
                if (msg.type === 'start') this.wasm = msg.wasm;
                this.view = msg.view;
            }
            terminate() { this.stopped = true; }
            frame(frames, time, generation = this.view.generation) {
                this.onmessage({data:{type:'frame', width:800, height:600, frames, time, generation,
                    triangles:100, memory:2048, average:16}});
            }
        },
        getComputedStyle:() => ({getPropertyValue: () => '0'}),
        fetch(url, options) {
            // Deliberately allow a response after abort to test generation checks.
            let answer;
            const pending = new Promise(resolve => { answer = resolve; });
            requests.push({url, options, answer:body => answer({
                ok:!!body, json:async () => body, arrayBuffer:async () => body,
            })});
            return pending;
        },
        setTimeout(fn, delay) { const token = {fn}; timers.set(token, delay); return token; },
        clearTimeout(token) { timers.delete(token); },
    };
    function timer(delay) {
        const token = [...timers.keys()].find(key => timers.get(key) === delay);
        assert.ok(token, 'missing ' + delay + 'ms timer in ' + [...timers.values()]);
        return () => { timers.delete(token); token.fn(); };
    }
    function hidden(value) {
        document.hidden = value;
        document.dispatchEvent(new Event('visibilitychange'));
    }
    async function reply(data) { requests.at(-1).answer(data); await settle(); }
    async function start() {
        shell.runInNewContext(context);
        await reply(setting());
        await reply(manifest);
    }
    return {requests, workers, timers, scene, root, window, document, controls, reduced, storage,
        hidden, timer, reply, start, advance:ms => { now += ms; }, open:() => shell.runInNewContext(context)};
}

test('unknown revision and untrusted responses cannot start downloads from a local preference', async () => {
    const tab = page('unknown');
    tab.open();
    await tab.reply({...setting(), trusted:false});
    assert.deepEqual(tab.requests.map(req => req.url), [status]);
    assert.equal(tab.workers.length, 0);
    assert.equal(tab.root.dataset.mode, 'unknown');
    assert.equal(tab.root.dataset.theme, 'spring');
    tab.timer(1000)();
    await tab.reply(setting());
    assert.match(tab.requests.at(-1).url, /manifest/);
});

test('late status across suspension and older disable cannot replace a newer revision', async () => {
    const tab = page();
    tab.open();
    const stale = tab.requests[0];
    assert.equal(stale.url, status);
    assert.equal(stale.options.credentials, 'omit');
    assert.equal(stale.options.cache, 'no-store');
    tab.hidden(true);
    assert.equal(stale.options.signal.aborted, true);
    tab.hidden(false);
    stale.answer(setting(4));
    await tab.reply(setting(6));
    assert.equal(tab.requests.length, 3);
    assert.equal(tab.root.dataset.revision, '6');
    assert.match(tab.requests.at(-1).url, /manifest/);
    tab.timer(15000)();
    await tab.reply(setting(5, false));
    assert.equal(tab.root.dataset.revision, '6');
    assert.equal(tab.root.dataset.mode, 'on');
    assert.equal(tab.root.dataset.theme, 'spring');
});

test('contradictory disabled responses cannot uncover a lightweight panel', async () => {
    for (const extra of [{assets_ready:true, version}, {version}]) {
        const tab = page();
        tab.open();
        await tab.reply({...setting(5, false), ...extra});
        assert.equal(tab.root.dataset.mode, 'on');
        assert.equal(tab.root.dataset.theme, 'spring');
        assert.equal(tab.root.dataset.revision, '4');
        assert.equal(tab.requests.length, 1);
        tab.timer(1000)();
        await tab.reply(setting(6, false));
        assert.equal(tab.root.dataset.mode, 'off');
    }
});

test('returning during startup keeps the scene covered and retires the old manifest', async () => {
    const tab = page();
    tab.open();
    await tab.reply(setting());
    const stale = tab.requests.at(-1);
    assert.match(stale.url, /manifest/);
    tab.hidden(true);
    tab.hidden(false);
    assert.equal(stale.options.signal.aborted, true);
    assert.notEqual(tab.scene.hidden, true);
    stale.answer(manifest);
    await settle();
    assert.equal(tab.workers.length, 0);
    await tab.reply(setting());
    assert.equal(tab.requests.length, 4);
    await tab.reply(manifest);
    assert.equal(tab.workers.length, 1);
});

test('disable cancels the package and rendering timers, retaining only core propagation', async () => {
    const tab = page();
    tab.open();
    await tab.reply(setting());
    const request = tab.requests.at(-1);
    assert.equal(request.url, '/static/festival/manifest.json?v=' + version.slice(0, 16));
    assert.equal(request.options.cache, 'default');
    assert.equal(request.options.credentials, 'omit');
    assert.deepEqual([...tab.timers.values()].sort(), [15000,18000,55000]);
    tab.timer(15000)();
    await tab.reply(setting(5, false));
    assert.equal(request.options.signal.aborted, true);
    request.answer(manifest);
    await settle();
    assert.deepEqual([...tab.timers.values()].sort(), [1000,2500]);
    assert.equal(tab.workers.length, 0);
    assert.equal(tab.root.dataset.theme, undefined);
    assert.equal(tab.document.querySelector('#portal-tools').children.length, 0);
    tab.timer(1000)();
    await tab.reply({...setting(5, false), preparing:true});
    assert.equal(tab.root.dataset.mode, 'preparing');
    assert.equal(tab.root.dataset.theme, 'spring');
    assert.ok(themes.every(theme => tab.controls[theme].isConnected));
    assert.equal(tab.requests.at(-1).url, status);
    tab.timer(1000)();
    await tab.reply(setting(6));
    await tab.reply(manifest);
    assert.equal(tab.workers.length, 1);
});

test('a hidden lightweight tab covers its snapshot and checks again before animating', async () => {
    const tab = page('off');
    tab.open();
    await tab.reply(setting(4, false));
    assert.equal(tab.requests.length, 1);
    assert.equal(tab.root.dataset.theme, undefined);
    const expiry = tab.timer(2500);
    tab.document.dispatchEvent(new Event('freeze'));
    assert.equal(tab.root.dataset.mode, 'unknown');
    assert.equal(tab.root.dataset.theme, 'spring');
    tab.advance(60000);
    tab.document.dispatchEvent(new Event('resume'));
    expiry();
    assert.equal(tab.workers.length, 0);
    await tab.reply(setting(5));
    await tab.reply(manifest);
    assert.equal(tab.root.dataset.mode, 'on');
    assert.equal(tab.workers.length, 1);
});

test('mismatched manifest and missing packages leave a themed core with bounded retries', async () => {
    const tab = page();
    tab.open();
    await tab.reply({...setting(), assets_ready:false, version:''});
    assert.equal(tab.root.dataset.mode, 'on');
    assert.equal(tab.requests.length, 1);
    tab.timer(1000)();
    await tab.reply(setting());
    await tab.reply(Buffer.concat([manifest, Buffer.from(' ')]));
    assert.equal(tab.workers.length, 0);
    assert.equal(tab.root.dataset.theme, 'spring');
    tab.timer(1000)();
    assert.equal(tab.requests.at(-1).options.cache, 'reload');
    await tab.reply(manifest);
    assert.equal(tab.workers.length, 1);
});

test('an incomplete version 2 package cannot start even with a matching digest', async () => {
    for (const name of ['ice.wasm', 'ice.webp', 'courtyard.wasm', 'courtyard.webp']) {
        const tab = page();
        const partial = Buffer.from(JSON.stringify({version:2, files:{...files, [name]:undefined}}));
        tab.open();
        await tab.reply({...setting(), version:digest(partial).toString('hex')});
        await tab.reply(partial);
        assert.equal(tab.workers.length, 0, name);
        assert.equal(tab.scene.children.length, 0);
        assert.equal(tab.root.dataset.theme, 'spring');
    }
});

test('a correctly hashed legacy controller cannot load during a rolling upgrade', async () => {
    const tab = page();
    const legacy = Buffer.from(JSON.stringify({version:1, files}));
    tab.open();
    await tab.reply({...setting(), version:digest(legacy).toString('hex')});
    await tab.reply(legacy);
    assert.equal(tab.workers.length, 0);
    assert.equal(tab.scene.children.length, 0);
    assert.equal(tab.root.dataset.theme, 'spring');
    tab.window.dispatchEvent(new Event('online'));
    await tab.reply(setting());
    await tab.reply(manifest);
    assert.equal(tab.workers.length, 1);
});

test('a current shutdown releases the live worker and leaves no queued engine retry', async () => {
    const tab = page();
    await tab.start();
    const worker = tab.workers[0];
    worker.frame(1, 0);
    worker.frame(2, .1);
    const timeout = tab.timer(7000);
    tab.timer(15000)();
    await tab.reply(setting(5, false));
    timeout();
    tab.window.dispatchEvent(new Event('resize'));
    assert.equal(worker.stopped, true);
    assert.equal(tab.scene.children.length, 0);
    assert.equal(tab.scene.dataset.engine, undefined);
    assert.equal(tab.root.dataset.theme, undefined);
    assert.equal(tab.workers.length, 1);
    assert.deepEqual([...tab.timers.values()].sort(), [1000,2500]);
});

test('a hidden tab outliving the old deadline still rechecks and recovers in place', async () => {
    const tab = page();
    await tab.start();
    const first = tab.workers[0];
    first.frame(1, 0);
    first.frame(2, .1);
    assert.equal(tab.scene.dataset.engine, 'worker');
    const expire = tab.timer(55000);
    tab.hidden(true);
    tab.advance(1800000);
    expire();
    assert.equal(first.stopped, true);
    assert.equal(tab.scene.dataset.engine, 'still');
    assert.notEqual(tab.scene.hidden, true);
    assert.equal(tab.root.dataset.theme, 'spring');
    tab.hidden(false);
    tab.document.dispatchEvent(new Event('resume'));
    tab.window.dispatchEvent(new Event('online'));
    assert.equal(tab.requests.length, 3);
    assert.equal(tab.requests.at(-1).url, status);
    assert.equal(tab.workers.length, 1);
    await tab.reply(setting());
    assert.equal(tab.workers.length, 2);
    tab.workers[1].frame(1, .1);
    assert.equal(tab.scene.dataset.engine, 'still');
    tab.workers[1].frame(2, .2);
    assert.equal(tab.scene.dataset.engine, 'worker');
    assert.equal(tab.scene.dataset.time, '0.2');
});

test('a queued old expiry cannot cancel a successful renewal', async () => {
    const tab = page();
    tab.open();
    await tab.reply(setting());
    const expire = tab.timer(55000);
    tab.advance(15000);
    tab.timer(15000)();
    await tab.reply(setting());
    expire();
    assert.equal(tab.requests[1].options.signal.aborted, false);
    tab.requests[1].answer(manifest);
    await settle();
    assert.equal(tab.workers.length, 1);
    assert.equal(tab.workers[0].view.validUntil, 170000);
    tab.advance(55000);
    tab.timer(55000)();
    assert.equal(tab.workers[0].stopped, true);
    assert.equal(tab.root.dataset.theme, 'spring');
    tab.window.dispatchEvent(new Event('online'));
    await tab.reply(setting());
    assert.equal(tab.workers.length, 2);
});

test('paused and reduced motion modes survive suspension without watchdog retries', async () => {
    const tab = page();
    await tab.start();
    const worker = tab.workers[0];
    worker.frame(1, 0);
    worker.frame(2, .1);
    const stale = tab.timer(7000);
    tab.controls.pause.click();
    assert.equal(worker.view.paused, true);
    for (const value of [true, false]) {
        tab.reduced.matches = value;
        tab.reduced.dispatchEvent(new Event('change'));
        assert.equal(worker.view.paused, true);
    }
    stale();
    assert.equal(tab.scene.dataset.engine, 'worker');
    tab.hidden(true);
    tab.hidden(false);
    await tab.reply(setting());
    assert.equal(tab.workers.length, 1);
    assert.equal(tab.scene.dataset.engine, 'still');
    tab.controls.pause.click();
    assert.equal(tab.workers.length, 2);
    tab.reduced.matches = true;
    tab.reduced.dispatchEvent(new Event('change'));
    assert.equal(tab.workers[1].stopped, true);
    assert.equal(tab.scene.dataset.engine, 'still');
    assert.deepEqual([...tab.timers.values()].sort(), [15000,55000]);
});

test('stale worker messages and identical clocks cannot keep a stuck renderer alive', async () => {
    const tab = page();
    await tab.start();
    const worker = tab.workers[0];
    worker.frame(1, 0);
    worker.frame(2, .1);
    const stalled = tab.timer(7000);
    const late = worker.onmessage;
    worker.frame(999, .1);
    assert.equal(tab.scene.dataset.frames, '2');
    stalled();
    assert.equal(worker.stopped, true);
    await settle();
    assert.equal(tab.scene.dataset.failed, 'true');
    assert.equal(tab.scene.dataset.engine, 'still');
    tab.timer(1500)();
    assert.equal(tab.workers.length, 2);
    tab.workers[1].frame(1, .1);
    tab.workers[1].frame(2, .2);
    late({data:{type:'loss'}});
    assert.equal(tab.scene.dataset.failed, undefined);
    assert.equal(tab.scene.dataset.engine, 'worker');
    assert.equal(tab.workers[1].stopped, undefined);
    tab.window.dispatchEvent(new Event('music-resume-enter'));
    assert.equal(tab.workers[1].stopped, true);
    assert.equal(tab.timers.size, 0);
    assert.equal(tab.scene.children.length, 0);
    tab.window.dispatchEvent(new Event('online'));
    assert.equal(tab.requests.length, 2);
});

test('failed authority and controls cannot restart animation before a fresh confirmation', async () => {
    const tab = page();
    await tab.start();
    tab.timer(15000)();
    await tab.reply(null);
    assert.equal(tab.workers[0].stopped, true);
    tab.controls.pause.click();
    tab.controls.pause.click();
    tab.document.dispatchEvent(new Event('fullscreenchange'));
    assert.equal(tab.workers.length, 1);
    assert.equal(tab.root.dataset.mode, 'on');
    tab.timer(1000)();
    await tab.reply(setting());
    assert.equal(tab.workers.length, 2);
});

test('each choice selects one matching still and worker without reloading the package', async () => {
    const tab = page();
    await tab.start();
    for (const theme of themes) {
        const previous = tab.workers.at(-1);
        tab.controls[theme].click();
        await settle();
        assert.equal(previous.stopped, true);
        assert.equal(tab.root.dataset.theme, theme);
        assert.equal(tab.storage.get('portal.festival.theme'), theme);
        assert.deepEqual(themes.filter(key => tab.controls[key]['aria-pressed'] === 'true'), [theme]);
        const url = '/static/festival/' + theme;
        assert.equal(tab.workers.at(-1).wasm, url + '.wasm?v=' + files[theme + '.wasm'].slice(0, 16));
        assert.deepEqual(tab.scene.children.filter(el => el.src).map(el => el.src),
            [url + '.webp?v=' + files[theme + '.webp'].slice(0, 16)]);
    }
    assert.equal(tab.requests.length, 2);
});

test('a late still decode cannot override a newer choice or a disable', async () => {
    const tab = page();
    await tab.start();
    let finish;
    tab.document.querySelector('#still-courtyard').decode = () => new Promise(resolve => { finish = resolve; });
    tab.controls.courtyard.click();
    assert.equal(tab.root.dataset.theme, 'spring');
    tab.controls.ice.click();
    await settle();
    finish();
    await settle();
    assert.equal(tab.root.dataset.theme, 'ice');
    tab.controls.courtyard.click();
    tab.timer(15000)();
    await tab.reply(setting(5, false));
    finish();
    await settle();
    assert.equal(tab.root.dataset.theme, undefined);
    assert.equal(tab.storage.get('portal.festival.theme'), 'ice');
    assert.equal(tab.workers.length, 2);
});

test('theme change, wrong-size frames and zero viewport cannot reveal an obsolete surface', async () => {
    const tab = page();
    await tab.start();
    const old = tab.workers[0];
    const stale = old.onmessage;
    tab.controls.christmas.click();
    await settle();
    assert.equal(old.stopped, true);
    assert.equal(tab.root.dataset.theme, 'christmas');
    const active = tab.workers[1], generation = active.view.generation;
    tab.scene.clientWidth = 320;
    tab.window.dispatchEvent(new Event('resize'));
    active.frame(1, 0, generation);
    active.frame(2, .1, generation);
    assert.equal(tab.scene.dataset.engine, 'still');
    stale({data:{type:'loss'}});
    assert.equal(active.stopped, undefined);
    tab.scene.clientWidth = 0;
    tab.window.dispatchEvent(new Event('resize'));
    assert.equal(active.stopped, true);
    tab.scene.clientWidth = 800;
    tab.window.dispatchEvent(new Event('resize'));
    assert.equal(tab.workers.length, 3);
    tab.timer(12000)();
    assert.equal(tab.workers[2].stopped, true);
    await settle();
    assert.equal(tab.scene.dataset.failed, 'true');
});

test('worker coalesces startup resizes into the latest view and aborts its renderer', async () => {
    const messages = [], views = [];
    let ready, signal, closed = false;
    const self = {
        close: () => { closed = true; },
        postMessage: msg => messages.push(msg),
        festivalRenderer(canvas, wasm, view, notify, controller) {
            assert.equal(canvas, 'surface');
            assert.equal(wasm, 'selected.wasm');
            views.push(view);
            signal = controller;
            notify({type:'frame'});
            return new Promise(resolve => {ready = () => resolve({update: next => views.push(next)});});
        },
    };
    // The build prepends the same renderer used by the main-thread fallback.
    const context = {self, AbortController};
    runInNewContext(source('render.js') + source('worker.js'), context);
    assert.equal(typeof context.festivalRenderer, 'function');
    const start = self.onmessage({data:{type:'start', canvas:'surface', wasm:'selected.wasm', view:{width:390}}});
    await self.onmessage({data:{type:'start', canvas:'unused'}});
    await self.onmessage({data:{type:'view', view:{width:1920}}});
    await self.onmessage({data:{type:'view', view:{width:3840}}});
    ready();
    await start;
    assert.deepEqual(views, [{width:390}, {width:3840}]);
    assert.deepEqual(messages, [{type:'frame'}]);
    await self.onmessage({data:{type:'dispose'}});
    assert.equal(signal.aborted, true);
    assert.equal(closed, true);
});

test('a disposed worker ignores a late first frame and never applies a queued view', async () => {
    const messages = [];
    let complete;
    const self = {
        close() {},
        postMessage: msg => messages.push(msg),
        festivalRenderer(canvas, wasm, view, notify) {
            return new Promise(resolve => {
                complete = () => {
                    notify({type:'frame'});
                    resolve({update:next => messages.push(next)});
                };
            });
        },
    };
    runInNewContext(source('worker.js'), {self, AbortController});
    const pending = self.onmessage({data:{type:'start', view:{width:390}}});
    await self.onmessage({data:{type:'view', view:{width:800}}});
    await self.onmessage({data:{type:'dispose'}});
    complete();
    await pending;
    assert.deepEqual(messages, []);
});
