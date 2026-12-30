import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import vm from 'node:vm';

const client = readFileSync('static/js/music-progress.js', 'utf8');
const turn = () => new Promise(resolve => setImmediate(resolve));
const envelope = {scope:'A', generation:6, revision:20, position:null, unavailable:false};
const media = {resource_id:'d'.repeat(64), content_version:'a'.repeat(64)};
const sample = (position_ms, state = 'playing') => ({media, position_ms, duration_ms:200000, state});

function fixture() {
    const window = new EventTarget(), requests = [];
    const document = {cookie:'__Host-karaoke_csrf=proof'};
    const lifetime = new AbortController();
    function fetch(url, options) {
        assert.equal(url, '/api/v1/karaoke/account/listening-position');
        assert.equal(options.redirect, 'error');
        assert.equal(options.cache, 'no-store');
        assert.equal(options.credentials, 'same-origin');
        return new Promise(resolve => requests.push({options, resolve, body: options.body && JSON.parse(options.body)}));
    }
    window.FrontierPublicSession = {scope:'A', signal:lifetime.signal, csrf:() => 'proof', fetch, verify:() => false};
    vm.runInNewContext(client, {window, document, location:{protocol:'https:'}, fetch, AbortSignal, AbortController, DOMException,
        crypto, Event, setTimeout, clearTimeout, navigator:{}});
    return {requests, window, document, lifetime, progress:window.FrontierMusicProgress};
}

{
    const {progress, requests} = fixture();
    progress.sample(sample(500), true);
    assert.equal(requests.length, 0, 'preselection cannot take over');
    progress.begin();
    await turn();
    assert.equal(requests.length, 1);
    progress.sample(sample(137120));
    progress.sample(sample(137420, 'paused'), true);
    assert.equal(requests.length, 1, 'first samples wait for the read fence');
    requests.shift().resolve(Response.json(envelope));
    await turn();
    assert.equal(requests.length, 1);
    const first = requests.shift();
    assert.equal(first.options.headers['X-Karaoke-CSRF'], 'proof');
    assert.equal(first.options.method, 'POST');
    assert.equal(first.options.keepalive, true);
    assert.match(first.body.writer, /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/);
    assert.deepEqual(first.body, {...media, ...{scope:'A', generation:6, sequence:1, writer:first.body.writer},
        position_ms:137420, duration_ms:200000, state:'paused'});
    progress.sample(sample(42300, 'paused'), true);
    first.resolve(Response.json({scope:'A', generation:7, revision:21, sequence:1}));
    await turn();
    const next = requests.shift();
    assert.deepEqual(next.body, {...first.body, position_ms:42300, generation:7, sequence:2});
    next.resolve(new Response(null, {status:409}));
    await turn();
    progress.sample(sample(88000, 'paused'), true);
    assert.equal(requests.length, 0, 'stale writer cannot reacquire on delayed pause');
}
{
    const {window, progress, requests, lifetime} = fixture();
    progress.begin(envelope);
    progress.sample(sample(2500));
    await turn();
    const first = requests.shift();
    first.resolve(new Response(null, {status:503}));
    await turn();
    progress.sample(sample(3510));
    window.dispatchEvent(new Event('online'));
    await turn();
    const retry = requests.shift();
    assert.deepEqual(retry.body, first.body, 'an ambiguous takeover must retain the original sequence and payload');
    retry.resolve(Response.json({scope:'A', generation:7, revision:21, sequence:1}));
    await turn();
    const next = requests.shift();
    assert.equal(next.body.position_ms, 3510);
    assert.equal(next.body.sequence, 2);
    lifetime.abort();
    window.dispatchEvent(new Event('public-session-ended'));
    next.resolve(Response.json({scope:'A', generation:7, revision:22, sequence:2}));
    await turn();
    progress.sample(sample(4600));
    window.dispatchEvent(new Event('online'));
    await turn();
    assert.equal(requests.length, 0);
}
{
    const {document, progress, requests} = fixture();
    progress.begin();
    await turn();
    progress.sample(sample(2300));
    document.cookie = '__Host-karaoke_csrf=other';
    requests.shift().resolve(Response.json(envelope));
    await turn();
    assert.equal(requests.length, 0, 'an in-flight check cannot target another identity');
}
{
    const {progress, requests} = fixture();
    progress.begin(envelope);
    progress.sample(sample(2500));
    await turn();
    const first = requests.shift();
    progress.sample(sample(3100), true);
    progress.begin();
    progress.sample({...sample(250), media:{...media, resource_id:'b'.repeat(64)}});
    first.resolve(Response.json({scope:'A', generation:7, revision:21, sequence:1}));
    await turn();
    const last = requests.shift();
    assert.equal(last.body.position_ms, 3100, 'the previous song retains its final natural observation');
    assert.equal(last.body.sequence, 2);
    last.resolve(Response.json({scope:'A', generation:7, revision:22, sequence:2}));
    await turn();
    requests.shift().resolve(Response.json({...envelope, generation:7, revision:22}));
    await turn();
    const switched = requests.shift();
    assert.equal(switched.body.generation, 7);
    assert.equal(switched.body.sequence, 1);
    assert.equal(switched.body.position_ms, 250);
    assert.notEqual(switched.body.writer, last.body.writer);
    switched.resolve(Response.json({scope:'A', generation:8, revision:23, sequence:1}));
    await turn();
}
console.log('Music progress confirmed-time writes, takeover, stale writer, retry and isolation checks passed');
