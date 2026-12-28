// Deterministic network ordering complements the real Chromium history run.
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import vm from 'node:vm';

const source = readFileSync('static/js/public-session.js', 'utf8');
const turn = () => new Promise(resolve => setImmediate(resolve));
const transition = type => Object.assign(new Event(type), {persisted:true});
const status = (scope = 'A') => Response.json({available:true, authenticated:true, scope});

function fixture() {
    const requests = [], navigations = [], controls = [];
    const cache = new Map([['frontier:plain:catalog:legacy','old'], ['frontier:plain:resume:B','old'], ['admin','keep']]);
    const sessionStorage = {
        get length() { return cache.size; },
        key: index => [...cache.keys()][index],
        getItem: key => cache.get(key), setItem: (key,v) => cache.set(key,v), removeItem: key => cache.delete(key),
    };
    const window = new EventTarget();
    const document = Object.assign(new EventTarget(), {
        cookie:'__Host-karaoke_csrf=first', documentElement:{hidden:false},
        querySelector: () => ({content:'A'}), querySelectorAll: () => [],
        body:{replaceChildren() {}, append: el => controls.push(el)},
        createElement: () => Object.assign(new EventTarget(), {focus() {}}),
    });
    const location = {pathname:'/api/v1/media/music', search:'', protocol:'https:',
        replace: target => navigations.push(target), reload: () => navigations.push('reload')};
    const fetch = (url, options) => new Promise(resolve => requests.push({url, options, resolve}));
    vm.runInNewContext(source, {window, document, location, sessionStorage, fetch, navigator:{},
        Event, AbortController, AbortSignal, setTimeout, clearTimeout, setInterval: () => 1, clearInterval() {}});
    return {window, document, cache, requests, navigations, controls, session:window.FrontierPublicSession};
}
{
    const {cache, document, requests, navigations, session} = fixture();
    assert.deepEqual([...cache.keys()], ['admin']);
    session.saveResume({time:12, track:'opaque'});
    assert.equal(session.takeResume().time, 12);
    assert.equal(session.takeResume(), undefined);
    assert.equal(session.canReuse(), true);
    document.cookie = '__Host-karaoke_csrf=other';
    assert.equal(session.canReuse(), false);
    assert.equal(session.csrf(), 'first', 'a different cookie cannot silently redirect a write');
    document.cookie = '__Host-karaoke_csrf=first';
    const permission = session.fetch('/resource');
    requests.shift().resolve(new Response(null, {status:403}));
    await permission;
    assert.equal(requests.length, 0);
    const expired = session.fetch('/resource');
    requests.shift().resolve(new Response(null, {status:401}));
    await expired;
    const recheck = session.verify();
    assert.equal(requests.length, 1);
    requests.shift().resolve(status());
    assert.equal(await recheck, true);
    const networkFailure = session.verify();
    requests.shift().resolve(new Response(null, {status:503}));
    assert.equal(await networkFailure, false);
    assert.equal(session.canReuse(), false);
    assert.deepEqual(navigations, []);
    assert.equal(session.signal.aborted, false);
}
{
    const {session, window, requests, document, cache, navigations} = fixture();
    session.saveResume({track:'current'});
    const media = session.fetch('/media', {signal:new AbortController().signal});
    const inFlight = requests.shift();
    const stale = session.verify();
    const old = requests.shift();
    window.dispatchEvent(transition('pagehide'));
    window.dispatchEvent(transition('pageshow'));
    assert.equal(old.options.signal.aborted, true);
    old.resolve(status());
    assert.equal(await stale, false);
    assert.equal(document.documentElement.hidden, true);
    requests.shift().resolve(status('B'));
    await turn();
    assert.equal(inFlight.options.signal.aborted, true);
    inFlight.resolve(status());
    await assert.rejects(media, {name:'AbortError'});
    assert.equal(session.signal.aborted, true);
    assert.deepEqual([...cache.keys()], ['admin']);
    assert.deepEqual(navigations, ['/auth?return_to=%2Fapi%2Fv1%2Fmedia%2Fmusic']);
}
{
    const {window, requests, document, controls, navigations} = fixture();
    window.dispatchEvent(transition('pagehide'));
    window.dispatchEvent(transition('pageshow'));
    requests.shift().resolve(new Response(null, {status:503}));
    await turn();
    assert.deepEqual(navigations, []);
    assert.equal(document.documentElement.hidden, false);
    assert.equal(controls.length, 1);
    controls[0].dispatchEvent(new Event('click'));
    assert.deepEqual(navigations, ['reload']);
}
{
    const {session, requests, document, navigations} = fixture();
    const playback = session.fetch('/media');
    const current = requests.shift();
    const stale = session.verify();
    const old = requests.shift();
    const visibility = hidden => {
        document.hidden = hidden;
        document.dispatchEvent(new Event('visibilitychange'));
    };
    visibility(true);
    assert.equal(document.documentElement.hidden, true);
    assert.equal(old.options.signal.aborted, true);
    old.resolve(status());
    assert.equal(await stale, false);
    const hiddenPoll = session.verify();
    requests.shift().resolve(status());
    assert.equal(await hiddenPoll, true);
    assert.equal(document.documentElement.hidden, true);
    assert.equal(session.canReuse(), false);
    const background = session.verify();
    const late = requests.shift();
    visibility(false);
    assert.equal(late.options.signal.aborted, true);
    late.resolve(status());
    assert.equal(await background, false);
    assert.equal(document.documentElement.hidden, true);
    assert.equal(current.options.signal.aborted, false, 'restored player keeps its current stream');
    const fresh = session.verify();
    assert.equal(requests.length, 1);
    requests.shift().resolve(status());
    assert.equal(await fresh, true);
    assert.equal(session.canReuse(), true);
    assert.equal(document.documentElement.hidden, false);
    current.resolve(status());
    assert.ok((await playback).ok);
    assert.deepEqual(navigations, []);
}
console.log('Public session expiry, resource failure, stale history, visibility and retry checks passed');
