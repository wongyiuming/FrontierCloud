// Compare native templates and their own styles and scripts on identical
// synthetic inputs. The HTTP integration test lives in portal_browser.mjs.
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {readFileSync, mkdirSync} from 'node:fs';
import {createRequire} from 'node:module';
const require = createRequire(import.meta.url);
const {chromium} = require(process.env.FC_PLAYWRIGHT_MODULE || 'playwright');
const base = '3d483a7270564f594ba474aaf0f400430a8a7bcb';
const output = process.env.FC_PORTAL_EVIDENCE;
if (output) mkdirSync(output, {recursive:true});
const origin = 'https://layout.test';
const pages = ['index', 'music', 'video', 'audio-player', 'video-player', 'lyrics', 'karaoke', 'admin'];
const user = {user_id:'fixture', username:'演示账号', used_bytes:0, quota_bytes:209715200};
const entries = [{name:'演示目录', url:'/api/v1/media/music/category?path=music'}];
const assets = new Map();
function asset(path, previous) {
    assert.match(path, /^static\/(?:css|js|media|brand)\/[a-z0-9.-]+$/);
    if (!previous) return readFileSync(path);
    if (!assets.has(path)) assets.set(path, execFileSync('git', ['show', base + ':' + path]));
    return assets.get(path);
}
function markup(view, previous) {
    const template = ['music','video'].includes(view) ? 'category' : view;
    const substitutions = {
        PAGE_TITLE: view.startsWith('video') ? '前沿媒体' : '前沿音乐',
        PUBLIC_SESSION_SCOPE:'fixture', BACK_URL:'/api/v1/media', CATEGORY_LIST_URL:'/api/v1/media/music',
        STUN_URLS_JSON:'[]', STUN_URLS:'[]', WEBRTC_INTERVAL_MS:'5000', ADMIN_ORIGIN_JSON:JSON.stringify(origin),
        MEDIA_PREFETCH_ASSETS_JSON:'[]', MEDIA_JSON:'[]', PLAYBACK_SESSION_ID:'"fixture"', PLAYER_CATALOG_CONFIG_JSON:'null',
        CATALOG_CONFIG_JSON: JSON.stringify({url:'/api/v1/media/catalog/categories?media_type=' + view, cacheKey:view, bootstrap:entries}),
        LINE_COUNT:'3', LYRICS_JSON:'["测试第一列","测试第二列","测试第三列"]',
    };
    let document = asset('static/media/' + template + '.html', previous).toString().replace(/\{\{([A-Z_]+)\}\}/g, (_, key) => {
        if (key in substitutions) return substitutions[key];
        const [, name, kind] = key.match(/^(.+)_(CSS|JS)_URL$/);
        return '/static/' + kind.toLowerCase() + '/' + name.toLowerCase().replaceAll('_','-') + '.' + kind.toLowerCase();
    });
    if (template === 'admin') document = document.replace('</head>', '<link rel="stylesheet" href="/static/css/admin-system-modules.css"></head>')
        .replace('</body>', '<script src="/static/js/maintenance-admin.js"></script></body>');
    return document;
}
const browser = await chromium.launch({headless:true, executablePath:process.env.FC_CHROME_EXECUTABLE || undefined});
try {
    for (const size of [{width:375,height:812}, {width:1440,height:900}]) {
        const reference = new Map();
        for (const version of ['before','after']) {
            const previous = version === 'before';
            const context = await browser.newContext({viewport:size, serviceWorkers:'block'});
            // This fixture renders layout only and provides no worker origin.
            await context.addInitScript(() => Object.defineProperty(navigator, 'serviceWorker', {value:undefined}));
            const errors = [];
            await context.route('**/*', async route => {
                const url = new URL(route.request().url());
                assert.equal(url.origin, origin);
                assert.ok(!url.pathname.includes('/festival/'));
                const view = url.pathname.slice(1);
                if (pages.includes(view)) return route.fulfill({contentType:'text/html; charset=utf-8', body:markup(view, previous)});
                if (view.startsWith('static/')) {
                    const type = view.endsWith('.css') ? 'text/css' : 'text/javascript';
                    return route.fulfill({contentType:type, body:asset(view, previous)});
                }
                if (view.includes('/brand/logo/')) return route.fulfill({contentType:'image/webp',
                    body:asset('static/brand/frontier-' + view.split('/').pop() + '.webp', previous)});
                const json = view.endsWith('/context') ? {title:'演示曲目', type:'audio', stream_url:'/mock'} :
                    {user, scope:'fixture', available:true, authenticated:true, credential_kind:'persistent', entries, items:[],
                        pagination:{page:1,pages:1,total:0}};
                return route.fulfill({json});
            });
            const page = await context.newPage();
            page.on('pageerror', e => errors.push(e.message));
            for (const view of pages) {
                await page.goto(origin + '/' + view + (view === 'karaoke' ? '?media=fixture' : ''));
                await page.mouse.move(0, 0);
                await page.evaluate(() => document.fonts.ready);
                if (['music','video'].includes(view)) await page.locator('#categoryGrid .card').first().waitFor({timeout:2000});
                if (view === 'karaoke') await page.locator('#media').waitFor({state:'hidden', timeout:3000});
                const personal = page.locator('#personal-entry');
                if (!previous && !['index','lyrics','admin'].includes(view)) {
                    assert.equal(await personal.count(), 1);
                    const box = await personal.boundingBox();
                    assert.ok(box && box.x + box.width <= size.width && box.y >= 0, view + ' personal link must fit');
                    const hit = await personal.evaluate(el => {
                        const r = el.getBoundingClientRect();
                        return el.contains(document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2));
                    });
                    assert.ok(hit, view + ' personal link must not be covered');
                } else assert.equal(await personal.count(), 0);
                const png = await page.screenshot({animations:'disabled', path:output ? output + '/' + version + '-' + view + '-' + size.width + '.png' : undefined});
                if (previous) reference.set(view, png);
                else if (view === 'index' || view === 'lyrics') assert.ok(reference.get(view).equals(png), view + ' changed');
            }
            assert.deepEqual(errors, []);
            await context.close();
        }
        console.log('Visual comparison passed for ' + size.width + 'px');
    }
} finally { await browser.close(); }
