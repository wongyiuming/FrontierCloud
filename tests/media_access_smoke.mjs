// Model a native player's follow-up request to the URL exposed by respondWith.
// The two local servers exercise a real HTTP redirect, not a fabricated response.
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {createServer} from 'node:http';
import {runInNewContext} from 'node:vm';

const listeners = {};
const self = {
    location: {}, clients: {get:async () => ({postMessage:message => messages.push(message)})},
    addEventListener(name, listener) { listeners[name] = listener; },
};
const messages = [];
const holders = new Map();
const requests = [];
const local = createServer((req, res) => {
    if (req.url.endsWith('denied')) return res.writeHead(401).end();
    if (req.url.endsWith('relay')) return res.writeHead(206, {'Content-Range':'bytes 0-1/6'}).end('ab');
    const ticket = String(holders.size);
    holders.set(ticket, req.headers['x-media-holder']);
    res.writeHead(307, {Location:storage + '/' + ticket}).end();
});
const owner = createServer((req, res) => {
    const holder = req.headers['x-media-holder'];
    if (!holder || holder !== holders.get(req.url.slice(1))) return res.writeHead(401).end();
    const range = req.headers.range;
    requests.push([range, req.headers['if-range'], holder]);
    const probe = range === 'bytes=0-1';
    res.writeHead(206, {
        'Content-Range': probe ? 'bytes 0-1/6' : 'bytes 2-5/6',
        'Content-Length': probe ? '2' : '4',
        'Accept-Ranges': 'bytes', ETag: '"fixture"', 'Content-Type': 'audio/mpeg',
        'X-Media-Read-Ahead': '300', 'Cache-Control': 'private, no-store',
    }).end(probe ? 'ab' : 'cdef');
});
async function listen(server) {
    await new Promise(resolve => server.listen(0, '127.0.0.1', resolve));
    return 'http://127.0.0.1:' + server.address().port;
}
const storage = await listen(owner);
const origin = self.location.origin = await listen(local);
const entry = origin + '/api/v1/media/stream?resource_id=fixture';

async function read(url, destination, range, extra = {}) {
    const headers = new Headers({Range:range, ...extra});
    let result;
    const request = {url, destination, headers, method:'GET', signal:new AbortController().signal};
    listeners.fetch({request, clientId:'client', respondWith(promise) { result = promise; }});
    // An off-origin follow-up escapes this worker and therefore has no holder.
    return result || fetch(url, {headers});
}

try {
    runInNewContext(readFileSync('static/js/media-access.js', 'utf8'),
        {self, URL, Headers, Response, crypto, btoa, fetch});
    for (const destination of ['audio', 'video']) {
        const first = await read(entry, destination, 'bytes=0-1');
        assert.equal(first.status, 206);
        assert.equal(first.headers.get('Content-Range'), 'bytes 0-1/6');
        assert.equal(await first.text(), 'ab');
        const follow = await read(first.url || entry, destination, 'bytes=2-', {'If-Range':'"fixture"'});
        assert.equal(follow.status, 206, 'native follow-up lost its holder');
        assert.equal(first.url, '');
        assert.equal(follow.url, '');
        assert.equal(follow.headers.get('Content-Range'), 'bytes 2-5/6');
        assert.equal(follow.headers.get('Accept-Ranges'), 'bytes');
        assert.equal(follow.headers.get('ETag'), '"fixture"');
        assert.equal(follow.headers.get('Content-Length'), '4');
        assert.equal(follow.headers.get('X-Media-Read-Ahead'), '300');
        assert.equal(follow.headers.get('Cache-Control'), 'private, no-store');
        assert.equal(await follow.text(), 'cdef');
        assert.deepEqual(requests.at(-1).slice(0, 2), ['bytes=2-', '"fixture"']);
    }
    assert.equal(new Set(holders.values()).size, 4);
    const script = await read(entry, '', 'bytes=0-1');
    assert.equal(new URL(script.url).origin, storage);
    assert.equal(await script.text(), 'ab');
    assert.equal((await fetch(script.url)).status, 401);
    const relay = await read(entry + 'relay', 'audio', 'bytes=0-1');
    assert.equal(relay.url, entry + 'relay');
    assert.equal(await relay.text(), 'ab');
    assert.equal((await read(entry + 'denied', 'video', 'bytes=0-1')).status, 401);
    assert.deepEqual(messages, ['public-session-recheck']);
} finally {
    for (const server of [local, owner]) {
        server.close();
        server.closeAllConnections();
    }
}
