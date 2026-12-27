import assert from 'node:assert/strict';
import fs from 'node:fs';
import vm from 'node:vm';

const script = fs.readFileSync(new URL('../static/js/network-observation.js', import.meta.url), 'utf8');
const diagnosticsScript = fs.readFileSync(new URL('../static/js/playback-continuity-diagnostics.js', import.meta.url), 'utf8');
const audioPage = fs.readFileSync(new URL('../static/media/audio-player.html', import.meta.url), 'utf8');
const videoPage = fs.readFileSync(new URL('../static/media/video-player.html', import.meta.url), 'utf8');
new vm.Script(diagnosticsScript);
assert.doesNotMatch(script, /playback-continuity-handoff|PlaybackContinuityHandoff|loadPlaybackContinuityCore/);

// Only the audio player installs MSE. Observation and diagnostics must
// never bootstrap a second player.
const continuous = '/static/js/audio-continuous-stream.js';
assert.equal(audioPage.split(continuous).length - 1, 1);
assert(!videoPage.includes(continuous));
assert(!script.includes(continuous));
assert(!diagnosticsScript.includes(continuous));

const flush = async () => { for (let i = 0; i < 12; i++) await Promise.resolve(); };
const urls = Array.from({length: 6}, (_, i) => `stun:storage-${i}.fixture.test:${3478+i}`);
function harness(embedded, sharedLocks, stallReport = false, hidden = false, configured = [...urls, urls[0]], shared = null) {
    const peers = [], reports = [], timers = new Map(), events = new Map();
    let timerId = 0, live = 0, maximumLive = 0;
    const window = {dispatchEvent() {}, addEventListener(name, fn) {events.set(name, fn);}};
    if (!embedded) Object.assign(window, {frontierCloudStunUrls: configured, frontierCloudWebrtcIntervalMs: 45000});
    const context = {
        window, navigator: sharedLocks ? {locks: sharedLocks} : {},
        document: {hidden, addEventListener(name, fn) {events.set(name, fn);}, getElementById: () => embedded ? {textContent: JSON.stringify({stun_urls: configured, interval_ms: 45000})} : null},
        CustomEvent: class {},
        AbortController, AbortSignal, performance,
        location: {pathname: '/'},
        HTMLMediaElement: class {},
        fetch(url, options) {
            reports.push(JSON.parse(options.body));
            return stallReport ? new Promise(() => {}) : Promise.resolve({});
        },
        RTCPeerConnection: class {
            constructor(config) {this.config = config; this.listeners = new Map(); this.closed = false; peers.push(this); live++; maximumLive = Math.max(maximumLive, live);}
            createDataChannel() {}
            addEventListener(name, fn) {this.listeners.set(name, fn);}
            createOffer() {return Promise.resolve({});}
            setLocalDescription() {assert.equal(this.closed, false); return Promise.resolve();}
            close() {if (!this.closed) {this.closed = true; live--;}}
            candidate(address) {this.listeners.get('icecandidate')({candidate: {type: 'srflx', address}});}
            complete() {this.listeners.get('icecandidate')({candidate: null});}
        },
        setTimeout(fn, ms) {const id = ++timerId; timers.set(id, {fn, ms}); return id;},
        clearTimeout(id) {timers.delete(id);},
    };
    if (shared) {
        window.localStorage = shared.storage;
        context.Date = class extends Date { static now() { return shared.now; } };
    }
    function fire(ms) {const item = [...timers].find(([,value]) => value.ms === ms); assert.ok(item, `missing ${ms} timer`); timers.delete(item[0]); item[1].fn();}
    vm.runInNewContext(script, context);
    return {context, peers, reports, timers, events, fire, maximum: () => maximumLive};
}

// Background starts and interrupted visibility rounds never persist partial observations.
const background = harness(true, undefined, false, true);
await flush();
assert.equal(background.peers.length, 0);
assert.equal(background.reports.length, 0);
background.context.document.hidden = false;
background.events.get('visibilitychange')();
background.fire(45000); await flush();
assert.equal(background.peers.length, 1);
background.context.document.hidden = true;
background.events.get('visibilitychange')(); await flush();
assert.ok(background.peers[0].closed);
assert.equal(background.reports.length, 0, 'hidden sweep cannot persist a partial or false observation');
assert.equal(background.timers.size, 0);
background.context.document.hidden = false;
background.events.get('visibilitychange')();
background.fire(45000); await flush();
assert.equal(background.peers.length, 2);
background.events.get('pagehide')(); await flush();

for (const embedded of [true, false]) {
    const h = harness(embedded);
    await flush();
    for (let i = 0; i < urls.length; i++) {
        assert.equal(h.peers.length, i+1, 'exactly one sequential ICE connection starts per node');
        const peer = h.peers[i];
        assert.equal(peer.config.iceServers.length, i === 0 ? 1 : 0);
        if (i === 0) assert.equal(peer.config.iceServers[0].urls, urls[i]);
        assert.equal(h.timers.size, 1, 'no interval/round timer while a peer is active');
        if (i === 2) h.fire(3000); else {peer.candidate(`198.51.100.${i+1}`); peer.complete();}
        await flush();
        assert.ok(peer.closed, 'peer closes before the next node starts');
        assert.equal(h.peers.length, i+1);
        h.fire(250); await flush();
    }
    assert.equal(h.peers[urls.length].config.iceServers.length, 0);
    h.fire(3000); await flush();
    assert.equal(h.maximum(), 1, 'no concurrent node probing');
    assert.equal(h.reports.length, 1, 'one report for the complete sweep');
    assert.equal(h.reports[0].addresses.length, 1);
    assert.equal(h.reports[0].failure, null, 'one failed node does not erase other observations');
    assert.equal(h.timers.size, 1);
    h.fire(45000); await flush();
    assert.equal(h.peers.length, urls.length+2, 'next sweep starts only after previous sweep and cooldown');
    h.events.get('pagehide')(); await flush();
    assert.ok(h.peers.at(-1).closed, 'navigation cancels active peer');
    assert.equal(h.timers.size, 0, 'navigation leaves no probes scheduled');
}
// A Storage timer ending cannot rewrite the ordinary Master gathering result.
const emptyGather = harness(true);
await flush();
for (let i = 0; i < urls.length; i++) {
    if (i === 0) emptyGather.peers[i].complete();
    else emptyGather.fire(3000);
    await flush();
    emptyGather.fire(250);
    await flush();
}
emptyGather.fire(3000); await flush();
assert.equal(emptyGather.reports.length, 1);
assert.equal(emptyGather.reports[0].failure, 'no_srflx');
emptyGather.events.get('pagehide')();

for (const embedded of [true, false]) {
    const missingMaster = harness(embedded, undefined, false, false, ['stun::3478', urls[1]]);
    await flush();
    assert.equal(missingMaster.peers.length, 1);
    assert.equal(missingMaster.peers[0].config.iceServers.length, 0);
    missingMaster.fire(3000); await flush();
    missingMaster.fire(250); await flush();
    assert.equal(missingMaster.reports[0].failure, 'disabled');
    missingMaster.events.get('pagehide')();
}

// The origin-wide lease has no queue: another tab never starts an overlapping round.
let held = false;
const locks = {async request(_name, options, fn) {
    assert.equal(options.ifAvailable, true);
    if (held) return fn(null);
    held = true; try {return await fn({name: 'lease'});} finally {held = false;}
}};
const first = harness(true, locks), second = harness(true, locks);
await flush();
assert.equal(first.peers.length, 1); assert.equal(second.peers.length, 0);
second.fire(45000); await flush(); assert.equal(second.peers.length, 0, 'repeat tick cannot bypass origin lease');
first.events.get('pagehide')(); await flush(); second.fire(45000); await flush();
assert.equal(second.peers.length, 1, 'lease releases after navigation'); second.events.get('pagehide')(); await flush();

// Refreshes and new tabs can acquire an already released lock. They must
// still honor the last complete sweep's cooldown without sharing identities.
for (const lock of [locks, undefined]) {
    const store = new Map();
    const shared = {now: 1700000000000, storage: {
        setItem: (key, value) => store.set(key, value), getItem: key => store.get(key),
    }};
    const open = () => harness(true, lock, false, false, [urls[0]], shared);
    const original = open();
    await flush();
    original.peers[0].candidate('198.51.100.1');
    original.peers[0].complete(); await flush();
    original.fire(250); await flush();
    shared.now += 5000;
    original.fire(3000); await flush();
    assert.equal(original.reports.length, 1);
    assert.deepEqual([...store], [['frontiercloud-stun-next-check', '1700000050']]);
    assert.equal(held, false);
    original.events.get('pagehide')();
    shared.now += 6000;
    const refreshed = open(), another = open();
    await flush();
    assert.equal(refreshed.peers.length + another.peers.length, 0);
    assert.equal(refreshed.reports.length + another.reports.length, 0);
    shared.now += 39000;
    refreshed.fire(39000); await flush();
    assert.equal(refreshed.peers.length, 1);
    refreshed.events.get('pagehide')(); await flush();
    another.events.get('pagehide')();
    const interrupted = open();
    await flush();
    assert.equal(interrupted.peers.length, 0, 'navigation during an active round keeps the cooldown');
    interrupted.events.get('pagehide')();
}
{
    const unavailable = () => { throw new Error('storage denied'); };
    const h = harness(true, locks, false, false, [], {now: 1700000000000,
        storage: {getItem: unavailable, setItem: unavailable}});
    await flush();
    assert.equal(h.reports.length, 1);
    h.fire(45000); await flush();
    assert.equal(h.reports.length, 2, 'storage denial retains per-page scheduling');
    h.events.get('pagehide')();
}

// A persisted page restores serial probing without duplicating timers or origin leases.
const restored = harness(true, locks);
await flush();
restored.events.get('pagehide')();
restored.events.get('pageshow')({persisted: true});
await flush();
assert.equal(restored.timers.size, 1);
restored.fire(45000); await flush();
assert.equal(restored.peers.length, 2);
assert.equal(restored.maximum(), 1);
restored.events.get('pagehide')(); await flush();
assert.equal(restored.timers.size, 0);
assert.equal(held, false);

// Even a stalled fetch that ignores abort cannot retain the origin lease.
for (const navigate of [false, true]) {
    const stalled = harness(true, locks, true);
    await flush();
    for (let i = 0; i < urls.length; i++) {
        stalled.peers[i].complete(); await flush(); stalled.fire(250); await flush();
    }
    stalled.fire(3000); await flush();
    assert.equal(held, true);
    if (navigate) stalled.events.get('pagehide')(); else stalled.fire(2000);
    await flush();
    assert.equal(held, false, 'bounded report releases the origin lease');
    assert.equal(stalled.timers.size, navigate ? 0 : 1);
    if (!navigate) stalled.events.get('pagehide')();
}

console.log('network-observation-smoke-ok');
