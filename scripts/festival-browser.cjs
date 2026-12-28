// Run with a locally installed Playwright against an isolated loopback fixture.
// Exercises the real renderer and launch contract without requesting credentials.
const { chromium } = require('playwright');
const fs = require('node:fs');
const path = require('node:path');
const http = require('node:http');
const assert = require('node:assert/strict');
const {createHash} = require('node:crypto');

const assets = path.resolve(__dirname, '../static/festival');
const report = path.resolve(process.argv[2] || '.cache/festival-check');
const theme = process.argv[3] || 'spring';
const seconds = Number(process.argv[4] || '45');
const churn = process.argv.includes('--churn');
const cycle = churn ? 4 : 20;
const uhd = process.argv.includes('--uhd');
const egl = process.argv.includes('--egl');
const viewport = uhd ? {width:3840, height:2160} : {width:1920, height:1080};
assert(['spring', 'christmas'].includes(theme) && Number.isFinite(seconds) && seconds > 0);
const manifest = fs.readFileSync(path.join(assets, 'manifest.json'));
const digest = data => createHash('sha256').update(data).digest('hex');
const files = JSON.parse(manifest).files;
const byURL = new Map([['manifest.json?v=' + digest(manifest).slice(0, 16), manifest]]);
for (const [name, hash] of Object.entries(files)) {
    const body = fs.readFileSync(path.join(assets, name));
    assert.equal(digest(body), hash);
    assert(body.length > 0 && body.length <= 8388608);
    byURL.set(name + '?v=' + hash.slice(0, 16), body);
}
const mime = { js: 'text/javascript', wasm: 'application/wasm', css: 'text/css', webp: 'image/webp', json: 'application/json' };
let enabled = true;
const prefix = '/static/festival/';
const server = http.createServer((request, response) => {
    const end = (contentType, data) => {
        response.setHeader('Content-Type', contentType);
        response.end(data);
    };
    if (request.url === '/') {
        const script = enabled ? '<script src="' + prefix + 'portal.js?v=' + files['portal.js'].slice(0, 16) + '" data-version="' +
            digest(manifest).slice(0, 16) + '" data-revision="1" defer></script>' : '';
        response.setHeader('Content-Security-Policy', "default-src 'self'; script-src 'self' 'wasm-unsafe-eval'; worker-src 'self'");
        return end('text/html; charset=utf-8', '<!doctype html><meta charset="utf-8"><script src="/fixture.js" defer></script>' + script +
            '<body><div id="portal-scene"></div><div id="portal-tools"></div><main id="portal"><section id="portal-panel"><input id="input"></section></main></body>');
    }
    if (request.url === '/fixture.js') return end('text/javascript', `
        document.body.style.margin = '0';
        window.frontierPortal={
            panelReady(){return true;},
            canDisplay(){return true;},
            enterDinner(){document.getElementById('portal').replaceChildren();return true;},
            exitDinner(){document.getElementById('portal').append(document.createElement('input'));}
        };
        localStorage.setItem('portal.festival.theme','${theme}');
    `);
    if (request.url === '/api/v1/media/festival-renderer') {
        response.setHeader('Cache-Control', 'no-store');
        return end('application/json', JSON.stringify({ enabled, revision: enabled ? 1 : 2 }));
    }
    const key = request.url.slice(prefix.length);
    if (enabled && request.url.startsWith(prefix) && byURL.has(key)) {
        if (key.startsWith('worker.js')) response.setHeader('Content-Security-Policy', "default-src 'none'; script-src 'self' 'wasm-unsafe-eval'; connect-src 'self'");
        return end(mime[key.split('?')[0].split('.').at(-1)], byURL.get(key));
    }
    response.writeHead(404).end();
});
const sleep = ms => new Promise(resolve => setTimeout(resolve, ms));

async function check() {
    fs.mkdirSync(report, {recursive:true});
    const out = fs.createWriteStream(path.join(report, theme + '.jsonl'));
    function record(event) {
        const line = JSON.stringify({date:new Date().toISOString(), ...event});
        out.write(line + '\n');
        console.log(line);
    }
    const browser = await chromium.launch({
        executablePath:process.env.EDGE || undefined,
        args:['--enable-precise-memory-info', ...(egl ?
            ['--enable-gpu','--use-angle=gl-egl','--enable-webgl'] : ['--enable-unsafe-swiftshader'])],
    });
    try {
        const page = await browser.newPage({viewport});
        const errors = [];
        page.on('pageerror', error => errors.push(error.message));
        const session = await page.context().newCDPSession(page);
        await session.send('Performance.enable');
        const begin = Date.now();
        await page.goto('http://127.0.0.1:' + server.address().port + '/');
        const click = name => page.locator('[data-action="' + name + '"]').click();
        // Returning an ElementHandle would pin every old canvas until navigation.
        const ready = () => page.locator('#portal-scene canvas.painted').waitFor();
        await ready();
        const gpu = await page.evaluate(() => {
            const context = document.createElement('canvas').getContext('webgl2');
            const name = context.getExtension('WEBGL_debug_renderer_info');
            const result = name && context.getParameter(name.UNMASKED_RENDERER_WEBGL);
            context.getExtension('WEBGL_lose_context')?.loseContext();
            return result;
        });
        record({ theme, gpu, browser: browser.version(), startupMs: Date.now()-begin, manifest:digest(manifest) });
        if (egl) assert(gpu && !/SwiftShader|llvmpipe|software/i.test(gpu), 'Hardware rendering was requested');
        await page.locator('input').fill('synthetic');
        await click('dinner');
        await page.locator('html[data-dinner]').waitFor({state:'attached'});
        assert.equal(await page.locator('input').count(), 0);
        const start = Date.now();
        const cadence = seconds > 120 ? 30000 : 3000;
        let round = 0;
        do {
            if (round && round % cycle === 0) {
                await page.mouse.move(27, 38 + round);
                await click('dinner');
                await click(theme === 'spring' ? 'christmas':'spring');
                await ready();
                await click(theme);
                await ready();
                await click('dinner');
            }
            if (churn && round % cycle === 0) await session.send('HeapProfiler.collectGarbage');
            const sample = await page.evaluate(async () => {
                const started = performance.now();
                await new Promise(resolve => setTimeout(resolve, 0));
                return {
                    timerMs:performance.now() - started,
                    fullscreen: !!document.fullscreenElement, ...document.getElementById('portal-scene').dataset,
                    viewport:innerWidth + 'x' + innerHeight,
                };
            });
            const now = Date.now();
            await page.keyboard.press('Shift');
            const inputMs = Date.now()-now;
            const metrics = (await session.send('Performance.getMetrics')).metrics;
            const heap = metrics.find(m => m.name === 'JSHeapUsedSize').value;
            const nodes = metrics.find(m => m.name === 'Nodes').value;
            record({ durationMs: Date.now()-start, sample, inputMs, heap, nodes,
                collected: churn && round % cycle === 0 });
            assert.equal(await page.locator('canvas').count(), 1);
            assert.equal(await page.locator('input').count(), 0);
            assert.equal(sample.engine, 'worker');
            if (uhd) {
                assert.equal(sample.viewport, '3840x2160');
                assert.equal(sample.resolution, sample.viewport);
                assert.equal(sample.fullscreen, true);
            }
            if (round % cycle === 0) {
                await sleep(3300);
                await page.screenshot({ path: path.join(report, theme + '-' + round + '.png') });
            }
            round++;
            await sleep(cadence);
        } while (Date.now()-start < seconds*1000);
        const shutdown = Date.now();
        enabled = false;
        await page.locator('#portal-tools button:not([data-action])').waitFor({timeout:30000});
        assert.equal(await page.locator('canvas,input').count(), 0);
        assert.equal(await page.evaluate(() => document.documentElement.hasAttribute('data-theme')), false);
        assert.deepEqual(errors, []);
        record({passed:true, durationMs:shutdown-start, shutdownMs:Date.now()-shutdown});
    } finally {
        out.end();
        await browser.close();
    }
}
server.listen(0, '127.0.0.1', () => check().catch(error => {
    console.error(error); process.exitCode = 1;
}).finally(() => server.close()));
