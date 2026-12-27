import assert from 'node:assert/strict';
import {createHash} from 'node:crypto';
import fs from 'node:fs';
import vm from 'node:vm';

class Element {
    constructor() {
        this.children = []; this.dataset = {}; this.value = ''; this.listeners = new Map();
        this.classList = {add() {}, remove() {}, toggle() {}};
    }
    get options() { return this.children; }
    append(...items) { this.children.push(...items); }
    appendChild(item) { this.append(item); }
    replaceChildren(...items) { this.children = items; }
    setAttribute() {}
    addEventListener(type, listener) { this.listeners.set(type, listener); }
    showModal() { this.open = true; }
    close() { this.open = false; }
    remove() { this.removed = true; }
    click() { this.clicks = (this.clicks || 0) + 1; }
    querySelector() { return null; }
}
const nodes = new Map();
const node = id => {
    if (!nodes.has(id)) nodes.set(id, new Element());
    return nodes.get(id);
};

const destinations = [
    ['Standalone', 'Local', 'primary', 'https://master.test'],
    ['MasterLocal', 'Local', 'primary', 'https://master.test'],
    ['Follower', 'Direct', 'direct', 'https://direct.test'],
    ['Follower', 'Relay', 'relay', 'https://relay.test:8443'],
].map(([member_kind, transport, site_type, address], i) =>
    ({member_kind, transport, site_type, address, member_id: String(i + 1).repeat(32), writable: true}));
const alerts = [], requests = [], transfers = [], results = [], links = [];
const base = '/api/v1/media/admin';
const uploadID = 'a'.repeat(32), mediaID = 'b'.repeat(64);
let nextTicket = {}, fileNames = [], failedWrite = false, failedFinalize = false, cancelReply = {status: 'ok'}, pending;
const context = {
    document: {getElementById: node, querySelectorAll: () => [], createElement(tag) {
        const element = new Element();
        if (tag === 'a') links.push(element);
        return element;
    }},
    $: node, alert: message => alerts.push(message), URL, URLSearchParams, AbortController, setTimeout,
    activeUploadRequests: new Set(), location: {origin: 'https://master.test'}, navigator: {onLine: true},
    currentPath: 'music/category', uploadRunning: false, uploadInterrupted: false,
    uploadLimits: {max_upload_task_files: 10, max_upload_file_size: 5000000, max_lyric_file_size: 10000, max_batch_files: 2},
    selected: new Set(), visibleMediaItems: [], console,
    requestHeaders: () => ({'X-CSRF-Token': 'fixture-csrf'}), formatSize: String,
    setProgress() {}, setUploadControlsDisabled(value) { context.uploadRunning = value; },
    renderTree: async () => {}, refreshStoragePool: async () => {}, loadLyricCatalog: async () => {},
    addUploadResult(...result) {results.push(result);},
    async api(url, options = {}) {
        const body = options.body ? JSON.parse(options.body) : undefined;
        requests.push({url, body});
        if (url.includes('/media/admin/tree?')) return {items: fileNames.map(name => ({name}))};
        if (url.endsWith('/storage-pool')) return {upload_destinations: destinations};
        assert.equal(options.method, 'POST');
        assert.equal(options.headers['X-CSRF-Token'], 'fixture-csrf');
        if (url.endsWith('/download/plan')) return {plan: uploadID};
        if (url.endsWith('/upload/session')) {
            const member = destinations.find(d => d.member_id === body.storage_member_id);
            assert.deepEqual(Object.keys(body).sort(), ['path','sha256','size_bytes','storage_member_id']);
            const direct = member.transport === 'Direct';
            pending = {
                upload_id: uploadID, media_id: mediaID, member_id: member.member_id, transport: member.transport,
                path: body.path, capability: direct ? 'signed-test-value' : undefined,
                upload_url: direct ? member.address + '/internal/v1/storage/' + mediaID : base + '/upload/session/' + uploadID + '/bytes',
                ...nextTicket,
            };
            return pending;
        }
        if (url.endsWith('/finalize')) {
            if (failedFinalize) throw new Error('not published');
            return pending;
        }
        if (url.endsWith('/cancel')) return cancelReply;
        throw new Error('unexpected endpoint ' + url);
    },
    async fetch(raw, options) {
        const url = new URL(raw, context.location.origin);
        transfers.push({url, options});
        if (failedWrite) throw new TypeError('interrupted');
        const digest = createHash('sha256').update(Buffer.from(await options.body.arrayBuffer())).digest('hex');
        const result = url.pathname.endsWith('/item')
            ? {path: url.searchParams.get('path'), size_bytes: options.body.size, sha256: digest}
            : {path: pending.path, media_id: mediaID, object_id: mediaID, size_bytes: options.body.size, sha256: digest};
        return {ok: true, json: async () => result};
    },
};
context.window = context;
vm.createContext(context);
for (const file of ['upload-sha256.js', 'admin-upload-integrity.js']) {
    vm.runInContext(fs.readFileSync('static/js/' + file, 'utf8'), context);
}
await context.refreshStoragePool();
assert.equal(node('uploadFiles').disabled, true);
const original = Buffer.concat([Buffer.from('ID3'), Buffer.alloc(1048576 + 55, 27)]);
const file = new File([original], 'demo.mp3');
const digest = createHash('sha256').update(original).digest('hex');
for (const member of destinations) {
    node('uploadSiteType').value = member.member_id;
    node('uploadSiteType').onchange();
    assert.equal(node('uploadFiles').disabled, false);
    assert.equal(node('uploadLyrics').disabled, member.site_type !== 'primary');
    await context.runUploadTask([file]);
    assert.equal(results.at(-1)[1], 'ok', JSON.stringify(results.at(-1)));
    const {url, options} = transfers.at(-1);
    assert.equal(options.body, file, 'original File sent without a transformation');
    assert.equal(options.redirect, 'error');
    assert.equal(options.method, 'PUT');
    if (member.transport === 'Direct') {
        assert.equal(url.origin, member.address);
        assert.equal(options.credentials, 'omit');
        assert.equal(options.headers['X-Storage-Capability'], 'signed-test-value');
        assert.equal(options.headers['X-CSRF-Token'], undefined);
        assert.ok(requests.at(-1).url.endsWith('/finalize'));
    } else {
        assert.equal(url.origin, context.location.origin);
        assert.equal(options.credentials, 'same-origin');
        assert.equal(options.headers['X-CSRF-Token'], 'fixture-csrf');
    }
    if (member.member_kind === 'Standalone') {
        assert.equal(url.searchParams.get('path'), 'music/category/demo.mp3');
        assert.equal(url.searchParams.get('sha256'), digest);
    } else {
        const body = requests.findLast(r => r.url.endsWith('/upload/session')).body;
        assert.deepEqual(body, {path: 'music/category/demo.mp3', storage_member_id: member.member_id,
            size_bytes: file.size, sha256: digest});
    }
}
node('uploadSiteType').value = destinations[1].member_id;
const lyric = new File(['[00:00]测试'], 'demo.lrc');
await context.runUploadTask([lyric], ['album/demo.lrc'], true);
assert.equal(transfers.at(-1).url.searchParams.get('path'), 'lyrics/album/demo.lrc');
assert.equal(transfers.at(-1).options.body, lyric);
fileNames = [file.name];
await context.runUploadTask([file]);
assert.equal(results.at(-1)[1], 'skip');
fileNames = [];
node('uploadSiteType').value = destinations[2].member_id;
const before = transfers.length;
for (const altered of [{member_id: destinations[3].member_id}, {transport: 'Relay'},
    {upload_url: 'https://other.test/internal/v1/storage/' + mediaID}, {capability: ''}]) {
    nextTicket = altered;
    await context.runUploadTask([file]);
    assert.equal(results.at(-1)[1], 'error');
}
assert.equal(transfers.length, before);
nextTicket = {};
failedWrite = true;
await context.runUploadTask([file]);
assert.equal(results.at(-1)[1], 'ok', 'recover a lost response by confirming the original reservation');
failedFinalize = true;
await context.runUploadTask([file]);
assert.equal(results.at(-1)[1], 'error');
assert.ok(requests.at(-1).url.endsWith('/cancel'));
cancelReply = {status: 'complete', media_id: mediaID, path: pending.path};
await context.runUploadTask([file]);
assert.equal(results.at(-1)[1], 'ok', 'recover when both the write and finalize responses were lost');
cancelReply.media_id = 'e'.repeat(64);
await context.runUploadTask([file]);
assert.equal(results.at(-1)[1], 'error', 'never accept a different object during cancellation');
cancelReply.media_id = mediaID;
cancelReply.path = 'music/other/other.mp3';
await context.runUploadTask([file]);
assert.equal(results.at(-1)[1], 'error', 'never accept a different path during cancellation');
context.navigator.onLine = false;
await context.runUploadTask([file]);
assert.match(alerts.pop(), /离线/);
assert.equal(context.activeUploadRequests.size, 0);
context.selected.add('music/category');
await node('download').onclick();
assert.deepEqual(requests.at(-1).body, {paths: ['music/category']});
assert.equal(links.at(-1).href, base + '/download/bytes?plan=' + uploadID);
assert.equal(links.at(-1).clicks, 1);
console.log('admin-plain-upload-smoke-ok');
