// Browser-independent guards. Actual rendering is covered by festival-acceptance.
import { strict as assert } from 'node:assert';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import { runInNewContext, Script } from 'node:vm';

const source = name => readFileSync(new URL('../festival/assets/' + name, import.meta.url), 'utf8');
const portal = new Script(source('portal.js'), { filename: 'festival/assets/portal.js' });
const settle = () => new Promise(resolve => setImmediate(resolve));

function page() {
    const requests = [], timers = new Map();
    const root = {removeAttribute() {}};
    const scene = {replaceChildren() {}, dataset:{}};
    const tools = {replaceChildren() {}, removeAttribute() {}};
    const document = Object.assign(new EventTarget(), {
        currentScript: {dataset:{revision:'4', version:'0123456789abcdef'}},
        documentElement: root, hidden: false,
        querySelector: name => ({'#portal-scene':scene,'#portal-tools':tools})[name],
    });
    const window = Object.assign(new EventTarget(), {frontierPortal:{}});
    const context = {
        window, document, AbortController, Date, matchMedia: () => ({matches:false}),
        fetch(url, options) {
            let answer;
            const pending = new Promise(resolve => {answer = resolve;});
            requests.push({url, options, answer: object => answer({ok:true,json:async () => object})});
            return pending;
        },
        setTimeout(fn, delay) { timers.set(fn, delay); return fn; },
        clearTimeout(fn) { timers.delete(fn); },
    };
    return {requests, document, window, scene, timers, start: () => portal.runInNewContext(context)};
}

test('missing revision cannot start a scene from the local preference', () => {
    const tab = page();
    delete tab.document.currentScript.dataset.revision;
    tab.start();
    assert.equal(tab.requests.length, 0);
    assert.equal(tab.timers.size, 0);
});

test('late enable after suspension cannot start downloads or extend the new revision', async () => {
    const tab = page();
    tab.start();
    const stale = tab.requests[0];
    assert.equal(stale.url, '/api/v1/media/festival-renderer');
    assert.equal(stale.options.credentials, 'omit');
    assert.equal(stale.options.cache, 'no-store');
    tab.document.hidden = true;
    tab.document.dispatchEvent(new Event('visibilitychange'));
    assert.equal(stale.options.signal.aborted, true);
    tab.document.hidden = false;
    tab.document.dispatchEvent(new Event('visibilitychange'));
    stale.answer({enabled:true, revision:4});
    tab.requests[1].answer({enabled:true, revision:6});
    await settle();
    assert.equal(tab.requests.length, 2);
    assert.equal(tab.timers.size, 0);
    tab.document.dispatchEvent(new Event('visibilitychange'));
    assert.equal(tab.requests.length, 2);
});

test('returning during startup unhides only after a fresh confirmation', async () => {
    const tab = page();
    tab.start();
    tab.requests[0].answer({enabled:true, revision:4});
    await settle();
    assert.match(tab.requests[1].url, /manifest/);
    tab.document.hidden = true;
    tab.document.dispatchEvent(new Event('visibilitychange'));
    tab.document.hidden = false;
    tab.document.dispatchEvent(new Event('visibilitychange'));
    assert.equal(tab.scene.hidden, true);
    tab.requests[2].answer({enabled:true, revision:4});
    await settle();
    assert.equal(tab.scene.hidden, false);
    assert.equal(tab.requests.length, 3);
});

test('disabling cancels an outstanding manifest request and every scheduled check', async () => {
    const tab = page();
    tab.start();
    tab.requests[0].answer({enabled:true, revision:4});
    await settle();
    const manifest = tab.requests[1];
    assert.equal(manifest.url, '/static/festival/manifest.json?v=0123456789abcdef');
    assert.equal(manifest.options.cache, 'default');
    assert.equal(manifest.options.credentials, 'omit');
    assert.deepEqual([...tab.timers.values()].sort(), [15000,55000]);
    for (const [tick, delay] of tab.timers) if (delay === 15000) tick();
    tab.requests[2].answer({enabled:false, revision:5});
    await settle();
    assert.equal(manifest.options.signal.aborted, true);
    assert.equal(tab.timers.size, 0);
    assert.equal(tab.requests.length, 3);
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
