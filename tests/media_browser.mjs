// Test-only synthetic fixture cookies are scoped to a loopback TLS server.
import {createRequire} from 'node:module';
import {readFileSync} from 'node:fs';
import assert from 'node:assert/strict';
const {chromium} = createRequire(import.meta.url)(process.env.FC_PLAYWRIGHT_MODULE || 'playwright');
const [main, storage, target, selectedMode] = process.argv.slice(2);
for (const address of [main, storage]) assert.match(address, /^127\.0\.0\.1:\d+$/);
const recording = selectedMode === 'Recording' || selectedMode === 'StorageRecording';
assert.ok(recording ? target === '/api/v1/karaoke/account/recordings' : target.startsWith('/api/v1/media/stream?'));
if (selectedMode) assert.ok(['Direct','Relay','StorageDirect','StorageRelay','Recording','StorageRecording'].includes(selectedMode));
const remote = selectedMode?.startsWith('Storage');
const silentMP3 = process.env.FC_TEST_SILENCE_MP3;
const site = selectedMode === 'Recording' ? 'record-master.test' : selectedMode ? 'candidate.test' : 'master.test';
const owner = recording ? (remote ? 'direct-storage.test' : 'record-direct.test') :
    remote ? 'storage-resource.test' : selectedMode ? 'resource.test' : 'follower.test';
const expectedHost = selectedMode?.endsWith('Relay') ? site : owner;
const origin = 'https://' + site;
const browser = await chromium.launch({
    executablePath: process.env.FC_CHROME_EXECUTABLE || undefined,
    headless: true,
    args: ['--disable-background-networking', '--no-proxy-server', '--ignore-certificate-errors',
        '--host-resolver-rules=MAP ' + site + ' ' + main + ', MAP ' + owner + ' ' + storage + ', MAP * ~NOTFOUND']
});

async function checkCopiedURL(url) {
    const guest = await browser.newContext({ignoreHTTPSErrors:true});
    try {
        const tab = await guest.newPage();
        // Navigation errors can include the complete signed URL.
        const response = await tab.goto(url).catch(() => {
            throw new Error('Anonymous navigation failed without a denial response');
        });
        assert.equal(response?.status(), 401);
        assert.ok(!response.request().redirectedFrom());
    } finally {
        await guest.close();
    }
}

try {
    const context = await browser.newContext({ignoreHTTPSErrors: true});
    const page = await context.newPage();
    await context.addCookies(['session','csrf'].map((kind, i) => ({
        url: origin, name: '__Host-karaoke_' + kind, value: i ? 'q'.repeat(32) : 'p'.repeat(43),
        secure: true, httpOnly: !i, sameSite: 'Lax'
    })));
    page.on('requestfailed', request => {
        const {hostname, pathname} = new URL(request.url());
        const route = pathname === '/api/v1/media/network-observation' ? pathname : '[redacted]';
        console.error('Request failed', hostname, request.method(), route, request.resourceType(), request.failure()?.errorText);
    });
    const response = await page.goto(origin + '/api/v1/media/music', {waitUntil: 'domcontentloaded'});
    assert.equal(response.status(), 200);
    assert.equal(await page.evaluate(() => window.publicMediaReady), true);
    if (recording) {
        const result = await page.evaluate(async ({base, owner}) => {
            const csrf = {'X-Karaoke-CSRF':'q'.repeat(32)};
            const clip = new Blob(['original recording bytes'], {type:'audio/webm'});
            const issue = await fetch(base + '/ticket', {
                method:'POST', headers:{...csrf, 'Content-Type':'application/json'},
                body:JSON.stringify({size_bytes:clip.size, content_type:clip.type, title:'Synthetic'}),
            });
            if (!issue.ok) throw new Error('ticket status ' + issue.status);
            const t = await issue.json();
            if (!t.direct || !t.capability || !t.holder || new URL(t.upload_url).origin !== 'https://' + owner) {
                throw new Error('unexpected ticket');
            }
            const upload = await fetch(t.upload_url, {
                method:'PUT', credentials:'omit', redirect:'error', body:clip,
                headers:{'X-Recording-Capability':t.capability, 'X-Media-Holder':t.holder, 'Content-Type':clip.type},
            });
            if (upload.status !== 200) throw new Error('PUT status ' + upload.status);
            const receipt = await upload.json();
            if (receipt.recording_id !== t.recording_id || receipt.size_bytes !== clip.size) {
                throw new Error('unexpected upload receipt');
            }
            const item = base + '/' + t.recording_id;
            const finish = await fetch(item + '/finalize', {method:'POST', headers:csrf});
            if (!finish.ok) throw new Error('finalize status ' + finish.status);
            const ready = await finish.json();
            if (ready.status !== 'ready' || ready.recording_id !== t.recording_id) {
                throw new Error('unexpected recording finalization');
            }
            const head = await fetch(item + '/stream', {method:'HEAD'});
            const read = await fetch(item + '/stream', {headers:{Range:'bytes=2-5'}});
            const download = await fetch(item + '/download');
            return {head:head.status, range:read.status, sample:await read.text(), stream:read.url,
                status:download.status, attachment:download.headers.get('Content-Disposition')?.startsWith('attachment;'),
                bytes:await download.text(), url:download.url, item};
        }, {base:target, owner});
        assert.equal(result.head, 200);
        assert.equal(result.range, 206);
        assert.equal(result.sample, 'igin');
        assert.equal(result.status, 200);
        assert.equal(result.attachment, true);
        assert.equal(result.bytes, 'original recording bytes');
        for (const url of [result.stream, result.url]) {
            assert.equal(new URL(url).hostname, owner);
            await checkCopiedURL(url);
        }
        const removed = await page.evaluate(async item => {
            const response = await fetch(item, {method:'DELETE', headers:{'X-Karaoke-CSRF':'q'.repeat(32)}});
            if (response.status !== 200) throw new Error('DELETE status ' + response.status);
            return (await response.json()).status;
        }, result.item);
        assert.equal(removed, 'deleted');
        console.log(site, 'Direct recording upload, finalization, HEAD, Range, download and anonymous denial passed');
    } else if (selectedMode && !(remote && silentMP3)) {
        const output = await page.evaluate(async source => {
            const response = await fetch(source, {headers:{Range:'bytes=2-5'}});
            const head = await fetch(source, {method:'HEAD'});
            return {bytes:await response.text(), status:response.status, final:response.url,
                head:head.status, body:await head.text(), range:response.headers.get('Content-Range')};
        }, target);
        assert.equal(output.status, 206);
        assert.equal(output.bytes, remote ? '3345' : '2345');
        assert.equal(output.head, 200);
        assert.equal(output.body, '');
        assert.equal(output.range, 'bytes 2-5/10');
        assert.equal(new URL(output.final).hostname, expectedHost);
        await checkCopiedURL(output.final);
        console.log('Authenticated selected entry', selectedMode, 'GET 206 HEAD 200 anonymous 401');
    } else {
        const {finalURL, chunk, metrics} = await page.evaluate(async source => {
            const audio = new Audio();
            document.body.append(audio);
            audio.muted = true;
            const play = async () => {
                const start = performance.now();
                audio.src = source;
                await audio.play();
                return performance.now() - start;
            };
            const first = await play();
            const start = performance.now();
            await new Promise((resolve, reject) => {
                audio.onseeked = resolve;
                audio.onerror = () => reject(new Error('native seek failed'));
                audio.currentTime = 66;
            });
            const seek = performance.now() - start;
            const position = audio.currentTime;
            const restart = await play();
            audio.pause();
            audio.removeAttribute('src');
            audio.load();
            const head = await fetch(source, {method:'HEAD'});
            const range = await fetch(source, {headers: {Range:'bytes=4000-4100'}});
            const chunk = new Uint8Array(await range.arrayBuffer());
            return {finalURL: range.url, chunk:[...chunk], metrics: {
                first, seek, position, restart, head: head.status, range: range.status,
                lifetime: Number(range.headers.get("X-Media-Read-Ahead")),
                bytes: chunk.byteLength, owner: new URL(range.url).hostname,
            }};
        }, target);
        console.log('Browser delivery (milliseconds)', JSON.stringify(metrics));
        assert.ok(metrics.position >= 65);
        assert.equal(metrics.head, 200);
        assert.equal(metrics.range, 206);
        assert.ok(metrics.lifetime > 0 && metrics.lifetime <= 300);
        assert.equal(metrics.bytes, 101);
        assert.ok(readFileSync(silentMP3).subarray(4000,4101).equals(Buffer.from(chunk)));
        assert.equal(metrics.owner, expectedHost);
        // The issuing session must still be active when the anonymous copy fails.
        await checkCopiedURL(finalURL);
        console.log(selectedMode || 'Direct storage', 'copied URL denied before logout');
    }
    if (!selectedMode) {
        const after = await page.evaluate(async src => {
            const logout = await fetch('/api/v1/karaoke/account/logout', {
                method:'POST', headers: {'X-Karaoke-CSRF': 'q'.repeat(32),'Content-Type':'application/json'},body:'{}'
            });
            const denied = await fetch(src, {headers: {Range:'bytes=0-10'}});
            return [logout.status, denied.status];
        }, target);
        assert.ok([200,204].includes(after[0]));
        assert.equal(after[1],401);
    }
} finally {
    await browser.close();
}
