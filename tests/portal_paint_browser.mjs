// Isolated compositor sampling for a cold portal with blocked external CSS,
// scripts and renderer status. CDP emits changed frames only. It cannot
// measure a display refresh rate or recover missed OS/browser snapshots.
import {strict as assert} from 'node:assert';
import {mkdirSync, readFileSync, writeFileSync} from 'node:fs';
import {createServer} from 'node:http';
import {createRequire} from 'node:module';
import {join} from 'node:path';
import {setTimeout as wait} from 'node:timers/promises';

const require = createRequire(import.meta.url);
const {chromium} = require('playwright');
const {PNG} = require('pngjs');
const {choose, portal, observePortal} = require('../scripts/festival-acceptance.cjs');
const folder = process.env.FC_PAINT_EVIDENCE || '.cache/portal-paint';
const viewport = {width:1366,height:768};
const themes = ['christmas', 'ice', 'spring', 'courtyard'];
const controls = ['off', ...themes];
const refs = {};
const samples = [];
let current, revision;
mkdirSync(folder, {recursive:true});
const save = (name, body) => writeFileSync(join(folder,name), body);
const beijing = ms => new Date(ms + 8 * 3600000).toISOString().replace('Z', '+08:00');

const listener = createServer(async (req, res) => {
    res.setHeader('Cache-Control', 'no-store');
    if (req.url === '/api/v1/media/brand/logo/entertainment') {
        res.setHeader('Content-Type', 'image/webp');
        return res.end(readFileSync('static/brand/frontier-entertainment.webp'));
    }
    if (req.url === '/api/v1/media/festival-renderer' && current === 'off') {
        res.setHeader('Content-Type','application/json');
        return res.end(JSON.stringify({enabled:false, trusted:true, preparing:false, assets_ready:false, revision, version:''}));
    }
    if (req.url !== '/auth') return res.writeHead(503).end();
    let body;
    choose(current !== 'off');
    portal({setHeader:(k,v) => res.setHeader(k,v), end:html => { body = html; }},
        current === 'off' ? 'spring' : current);
    revision = Number(body.match(/data-revision="([0-9]+)"/)[1]);
    // The inline still images follow the head. Split inside the first
    // image regardless of the size of the preceding styles and scripts.
    const headEnd = body.indexOf('<body>');
    const image = body.indexOf('data:image/webp;base64,', headEnd);
    const imageEnd = body.indexOf('"', image);
    assert.ok(image > headEnd && imageEnd > image);
    const stops = [headEnd, Math.floor((image + imageEnd) / 2), body.lastIndexOf('<script')];
    let offset = 0;
    for (const stop of stops) {
        assert.ok(stop > offset);
        res.write(body.slice(offset, stop));
        await wait(180);
        offset = stop;
    }
    res.end(body.slice(offset));
});

function distance(png, ref, left, right, top = 115, bottom = 666) {
    assert.equal(png.width, ref.width);
    assert.equal(png.height, ref.height);
    let total = 0, pixels = 0;
    for (let y = top; y < bottom; y += 4) {
        for (let x = left; x < right; x += 4) {
            const i = (y * png.width + x) * 4;
            for (let c = i; c < i+3; c++) total += (png.data[c]-ref.data[c]) ** 2;
            pixels++;
        }
    }
    return +Math.sqrt(total / (pixels * 3)).toFixed(2);
}

function classify(frame) {
    const png = PNG.sync.read(frame);
    const scores = {};
    for (const [theme, ref] of Object.entries(refs)) {
        scores[theme] = [distance(png,ref,120,760), distance(png,ref,845,1330), distance(png,ref,12,570,8,100)];
    }
    const label = controls.find(theme => scores[theme].every(error => error < 7)) || 'unclassified';
    return {scores,label};
}

async function capture(browser, url, theme, run) {
    current = theme;
    const page = await browser.newPage({viewport, serviceWorkers:'block'});
    const cdp = await page.context().newCDPSession(page);
    const stamps = [], frames = [], errors = [], trace = {};
    page.on('pageerror', error => errors.push(error.message));
    page.on('request', req => {
        if (new URL(req.url()).pathname.startsWith('/static/festival/')) errors.push('unexpected animation request');
    });
    await page.addInitScript(observePortal);
    if (run) {
        cdp.on('Tracing.dataCollected', ({value}) => {
            for (const {name} of value) {
                if (['Paint','DrawFrame','CompositeLayers','BeginFrame','DroppedFrame'].includes(name)) {
                    trace[name] = (trace[name] || 0)+1;
                }
            }
        });
        await cdp.send('Tracing.start', {categories:'devtools.timeline,cc,disabled-by-default-devtools.timeline.frame'});
        const initial = new Promise(resolve => cdp.once('Page.screencastFrame', resolve));
        cdp.on('Page.screencastFrame', ({sessionId, metadata, data}) => {
            cdp.send('Page.screencastFrameAck',{sessionId}).catch(() => {});
            stamps.push(metadata.timestamp * 1000);
            frames.push(Buffer.from(data,'base64'));
        });
        await cdp.send('Page.startScreencast', {format:'png',everyNthFrame:1});
        await Promise.race([initial, wait(1000)]);
    }
    // The about:blank baseline has already arrived. CDP and Node wall
    // clocks can differ by milliseconds, so use event order for membership.
    const navigationFrame = frames.length;
    const start = Date.now();
    await page.goto(url + '/auth');
    await page.waitForSelector('#portal-panel');
    await wait(run ? 3050 : 150);
    if (!run) {
        const png = await page.screenshot();
        refs[theme] = PNG.sync.read(png);
        save(theme + '-reference.png', png);
        console.log('saved', theme, 'control');
        await page.close();
        return;
    }
    await cdp.send('Page.stopScreencast');
    const finished = new Promise(resolve => cdp.once('Tracing.tracingComplete', resolve));
    await cdp.send('Tracing.end');
    await finished;
    const dom = await page.evaluate(() => ({...window.portalTrace,
        paints:performance.getEntriesByType('paint').map(item => [item.name,item.startTime])}));
    await page.close();
    const sequence = frames.map((frame, index) => {
        const file = theme + '-' + run + '-' + index + '.png';
        save(file,frame);
        return {file, elapsedMs:+(stamps[index]-start).toFixed(1), ...classify(frame)};
    });
    const visible = sequence.slice(navigationFrame);
    const anomalies = visible.filter(frame => frame.label !== theme);
    const result = {theme, run, started:beijing(start), dom, trace, sequence, errors,
        navigationFrame, observed:visible.length, anomalies:anomalies.length,
        light:visible.filter(frame => frame.label === 'off').length};
    samples.push(result);
    save('paint.json',JSON.stringify({browser:browser.version(), viewport, samples}, null, 2));
    console.log(theme, run, result.observed, 'observed,', result.anomalies, 'anomalies');
}

const browser = await chromium.launch({executablePath:process.env.FC_CHROME_EXECUTABLE || undefined});
try {
    await new Promise(resolve => listener.listen(0,'127.0.0.1',resolve));
    const origin = 'http://127.0.0.1:' + listener.address().port;
    for (const mode of controls) await capture(browser,origin,mode,0);
    for (const theme of themes) {
        for (let i = 1; i <= 5; i++) await capture(browser,origin,theme,i);
    }
    for (const sample of samples) {
        assert.ok(sample.observed > 0, 'no compositor samples');
        assert.equal(sample.anomalies, 0, 'inspect ' + join(folder,'paint.json'));
        assert.deepEqual(sample.errors,[]);
        assert.ok(sample.dom.frames > 0 && sample.trace.Paint > 0, 'missing complementary browser trace');
        assert.equal(sample.dom.light + sample.dom.noScene + sample.dom.unstyled, 0);
    }
} finally {
    listener.close();
    await browser.close();
}
