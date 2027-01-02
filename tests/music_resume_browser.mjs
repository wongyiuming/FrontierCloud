// The browser serves all requests from this fixture. No live account, media,
// service worker or playback permission override is involved.
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {createRequire} from 'node:module';
import {createHash} from 'node:crypto';
import {attachMarkerProbe, markerTrack, readMarkerProbe} from './music_position_audio.mjs';

const {chromium} = createRequire(import.meta.url)(process.env.FC_PLAYWRIGHT_MODULE || 'playwright');
const origin = 'https://resume.test';
const home = '/api/v1/media';
const account = '/api/v1/karaoke/account';
const checkpoint = account + '/listening-position';
const category = home + '/music/category';
const stream = home + '/stream';
const catalog = home + '/catalog/media';
const csrf = '__Host-karaoke_csrf';
const directory = 'music/live';
const duration = 275000;
const queue = Array.from({length: 9}, (_, i) => {
    const n = String(i + 1);
    const resource_id = n.repeat(64);
    const media_path = directory + '/' + n + '.wav';
    return {
        type:'audio', title:'测试曲目' + n, media_path, media_id:resource_id, resource_id,
        artist:'测试', has_lyrics:true, content_version:n.repeat(64),
        url:stream + '?' + new URLSearchParams({file_path:media_path, resource_id}),
    };
});
function position(n = 8, ms = 137420) {
    const {resource_id, content_version, title} = queue[n - 1];
    return {resource_id, content_version, title, path:directory, track_number:n,
        position_ms:ms, duration_ms:duration, state:'paused'};
}
const csp = "default-src 'self'; script-src 'self' 'nonce-Zml4dHVyZQ=='; script-src-attr 'none'; " +
    "style-src 'self' 'unsafe-inline'; connect-src 'self'; media-src 'self' blob:; img-src 'self' data: blob:; " +
    "object-src 'none'; base-uri 'none'; frame-src 'none'; frame-ancestors 'none'; form-action 'self'";
const portalCSP = "default-src 'self'; script-src 'self' 'nonce-cG9ydGFs' 'wasm-unsafe-eval'; script-src-attr 'none'; " +
    "style-src 'self' 'nonce-cG9ydGFs'; connect-src 'self' https:; media-src 'self' blob: https:; " +
    "img-src 'self' data: blob: https:; font-src 'self' data:; worker-src 'self' blob:; " +
    "object-src 'none'; base-uri 'none'; frame-src 'none'; frame-ancestors 'none'; form-action 'self'";
function portalPage() {
    const content = name => readFileSync('static/' + name);
    const values = {
        PORTAL_NONCE:'cG9ydGFs', PORTAL_MODE:'off', PORTAL_REVISION:'3', PORTAL_THEME:'pelican',
        PORTAL_THEME_ATTR:'', PORTAL_RETURN_URL:home, PORTAL_STYLE:content('css/portal.css').toString(),
        PORTAL_SHELL:content('js/portal-shell.js').toString(), PORTAL_BRAND:content('brand/frontier-entertainment.webp').toString('base64'),
        PORTAL_PELICAN:content('media/portal-pelican.webp').toString('base64'),
        PORTAL_ICE:content('media/portal-ice.webp').toString('base64'),
        PORTAL_CHRISTMAS:content('media/portal-christmas.webp').toString('base64'),
        MUSIC_RESUME_CSS_URL:'/static/css/music-resume.css',
    };
    let html = content('media/portal.html').toString();
    for (const name of ['music-progress', 'music-resume', 'portal']) {
        const token = name.toUpperCase().replace('-', '_') + '_JS_URL';
        const file = 'js/' + name + '.js';
        const hash = createHash('sha256').update(content(file)).digest();
        values[token] = '/static/' + file + '?v=' + hash.toString('hex').slice(0, 16);
        html = html.replace('<script defer src="{{' + token + '}}"',
            '<script defer integrity="sha256-' + hash.toString('base64') + '" src="{{' + token + '}}"');
    }
    return html.replace(/<script(?=[ >])/g, '<script nonce="cG9ydGFs"').replace(/\{\{([A-Z_]+)\}\}/g, (_, key) => {
        assert.ok(Object.hasOwn(values, key), key);
        return values[key];
    });
}
function render(template, scope) {
    let html = readFileSync('static/media/' + template + '.html', 'utf8');
    if (template === 'audio-player') {
        html = html.replace('<span>四大发明</span>', '<span id="playerDirectoryLabel">当前目录</span>')
            .replace('<script', '<script src="/static/js/business-navigation.js"></script><script')
            .replace('</body>', '<script src="/static/js/player-directory-label.js"></script></body>');
    }
    const values = {
        ADMIN_ORIGIN_JSON:JSON.stringify(origin), STUN_URLS_JSON:'[]', WEBRTC_INTERVAL_MS:'60000',
        PUBLIC_SESSION_SCOPE:scope, MEDIA_JSON:'[]', PLAYBACK_SESSION_ID:'"fixture"',
        CATEGORY_LIST_URL:home + '/music', PAGE_TITLE:'前沿音乐 - live',
        PLAYER_CATALOG_CONFIG_JSON:JSON.stringify({
            url:catalog + '?media_type=music&path=music%2Flive&playback_session_id=fixture',
            cacheKey:'media:music:music/live:public',
        }),
    };
    return html.replace(/<script(?=[ >])/g, '<script nonce="Zml4dHVyZQ=="')
        .replace(/\{\{([A-Z_]+)_(JS|CSS)_URL\}\}/g, (_, name, type) => {
            const ext = type.toLowerCase();
            return '/static/' + ext + '/' + name.toLowerCase().replaceAll('_', '-') + '.' + ext;
        }).replace(/\{\{([A-Z_]+)\}\}/g, (_, key) => {
            assert.ok(Object.hasOwn(values, key), 'Unexpected template field ' + key);
            return values[key];
        });
}

const errors = [];
const browser = await chromium.launch({
    headless:true, executablePath:process.env.FC_CHROME_EXECUTABLE || undefined,
    ignoreDefaultArgs:['--mute-audio'], args:['--disable-background-networking'],
});
const button = (page, name) => page.getByRole('button', {name, exact:true});
const dialog = page => page.getByRole('dialog');
const resume = page => button(page, '继续上次位置');
const opened = async (page, time = '02:17') => {
    await dialog(page).getByText(time, {exact:false}).first().waitFor();
    await resume(page).waitFor();
};
const settled = async page => {
    await page.waitForLoadState();
    await page.waitForTimeout(350);
};
async function fixture(scope = '', viewport = {width:1280, height:800},
    cloud = {record:position(), generation:1, revision:1}) {
    const context = await browser.newContext({serviceWorkers:'block', viewport});
    // Model Local playback without service-worker support. Playwright's
    // blocked register() resolves without an active controller and would
    // force the separate Direct handshake to time out on every run.
    await context.addInitScript(() => Object.defineProperty(navigator, 'serviceWorker', {value:undefined}));
    context.setDefaultTimeout(6500);
    context.on('page', page => page.on('pageerror', error => errors.push(error.message)));
    const state = {
        context, scope, cloud, reads:0, writes:[], paths:[],
        async identity(next) {
            state.scope = next;
            await context.clearCookies();
            if (next) await context.addCookies([{url:origin, name:csrf, value:'fixture-' + next, secure:true}]);
        },
        async visit(now) {
            const page = await context.newPage();
            if (now) await page.addInitScript(at => { Date.now = () => at; }, now);
            await page.goto(origin + home);
            return page;
        },
        noPlayback() {
            assert.deepEqual(state.paths.filter(path => [stream, catalog, category, home + '/playback'].includes(path)), []);
            assert.deepEqual(state.writes, []);
        },
    };
    await state.identity(scope);
    await context.route('**/*', async route => {
        const request = route.request();
        const url = new URL(request.url());
        assert.equal(url.origin, origin);
        const path = url.pathname;
        const headers = {'Cache-Control':'private, no-store'};
        const json = (body, status = 200) => route.fulfill({json:body, status, headers});
        const page = body => route.fulfill({contentType:'text/html; charset=utf-8', body,
            headers:{...headers, 'Content-Security-Policy':csp, 'Referrer-Policy':'no-referrer'}});
        state.paths.push(path);
        if (path === home || path === home + '/') return page(render('index', ''));
        if (path === '/account' || (path === '/auth' && state.passwordOnly)) return route.fulfill({contentType:'text/html; charset=utf-8', body:portalPage(),
            headers:{...headers, 'Content-Security-Policy':portalCSP, 'Referrer-Policy':'no-referrer'}});
        if (path === account + '/flow' && state.passwordOnly) return json({step:'login', csrf:'temporary'});
        if (path === account + '/login' && state.passwordOnly) {
            assert.equal(request.headers()['x-karaoke-csrf'], 'temporary');
            await state.identity(state.passwordScope || 'password');
            return json({step:'complete', scope:state.scope});
        }
        if (path === home + '/festival-renderer') {
            return json({trusted:true, enabled:false, revision:3, preparing:false, assets_ready:false, version:''});
        }
        if (path === account + '/profile') return json({scope:state.scope, user:{username:'演示用户', factor_status:'bound'}});
        if (path === '/auth') {
            return page('<script src="/static/js/music-progress.js"></script><script src="/static/js/music-resume.js"></script>');
        }
        if (path === category) {
            assert.equal(url.searchParams.get('path'), directory);
            assert.ok(!url.searchParams.has('include_hidden'));
            // Neither a fetched stylesheet block nor its nonce belongs to
            // the admitting account document, including during mixed builds.
            const html = render('audio-player', state.scope);
            return page(state.oldPlayer ? html.replace('</head>', '<style nonce="Zml4dHVyZQ==">body{display:none}</style></head>') : html);
        }
        if (/^\/static\/(js|css)\/[a-z0-9-]+\.(js|css)$/.test(path)) {
            return route.fulfill({contentType:path.endsWith('.js') ? 'text/javascript' : 'text/css',
                body:readFileSync('.' + path)});
        }
        if (path.startsWith(home + '/brand/') || path === '/favicon.ico') {
            return route.fulfill({contentType:'image/svg+xml', body:'<svg xmlns="http://www.w3.org/2000/svg"/>'});
        }
        if (path === account + '/status') {
            return json({available:true, authenticated:!!state.scope, scope:state.scope});
        }
        if (path === checkpoint) {
            if (!state.scope) return json({}, 401);
            if (request.method() === 'GET') {
                state.reads++;
                const prompt_scope = createHash('sha256').update('music-prompt:' + (state.owner || state.scope))
                    .digest('hex').slice(0, 32);
                const body = {scope:state.scope, prompt_scope, generation:cloud.generation, revision:cloud.revision,
                    position:cloud.record, unavailable:false};
                if (state.hold) await state.hold(body);
                return json(body);
            }
            assert.equal(request.method(), 'POST');
            assert.equal(request.headers()['x-karaoke-csrf'], 'fixture-' + state.scope);
            const data = request.postDataJSON();
            assert.equal(data.scope, state.scope);
            if (data.generation !== cloud.generation) return json({}, 409);
            if (data.sequence === 1) {
                cloud.generation++;
                cloud.writer = data.writer;
            }
            assert.equal(cloud.writer, data.writer);
            cloud.revision++;
            cloud.record = {...position(8, data.position_ms), state:data.state};
            state.writes.push(data);
            return json({scope:state.scope, generation:cloud.generation, revision:cloud.revision,
                sequence:data.sequence, updated_ms:Date.now()});
        }
        if (path === catalog) {
            assert.equal(url.searchParams.get('media_type'), 'music');
            assert.equal(url.searchParams.get('path'), directory);
            return json({entries:queue});
        }
        if (path === home + '/lyrics/content') {
            return json({entries:[{time:0, text:'开头'}, {time:40, text:'续播段落'}]});
        }
        if (path === stream) {
            const track = queue.find(item => item.resource_id === url.searchParams.get('resource_id'));
            assert.ok(track);
            const bytes = track === queue[7] ? cloud.audio : cloud.other;
            const range = /^bytes=(\d+)-(\d*)$/.exec(request.headers().range || '');
            const start = Number(range?.[1] || 0);
            const end = Math.min(bytes.length - 1, Number(range?.[2] || bytes.length - 1));
            headers['Accept-Ranges'] = 'bytes';
            if (range) headers['Content-Range'] = 'bytes ' + start + '-' + end + '/' + bytes.length;
            return route.fulfill({headers, contentType:'audio/wav', status:range ? 206 : 200,
                body:bytes.subarray(start, end + 1)});
        }
        if (path === home + '/network-observation') return json({});
        throw new Error('Unexpected fixture route ' + path);
    });
    return state;
}

async function privacyAndVisits() {
    const site = await fixture('', {width:320, height:640});
    const page = await site.visit();
    await settled(page);
    assert.deepEqual(site.paths.filter(path => path.startsWith(account)), []);
    site.noPlayback();
    site.cloud.record = {...position(), title:'测试曲目8 <img> ' + '长标题'.repeat(15),
        path:directory + '/' + '没有空格的长目录'.repeat(12)};
    await site.identity('first');
    await page.reload();
    await opened(page);
    const info = await dialog(page).innerText();
    for (const value of ['测试曲目8', 'live', '第 8 首', '04:35']) assert.ok(info.includes(value), value);
    assert.equal(await dialog(page).locator('img').count(), 0);
    assert.ok(await page.evaluate(() => !JSON.stringify([localStorage, sessionStorage]).includes('测试曲目8')));
    assert.ok(await dialog(page).evaluate(el => el.scrollWidth <= el.clientWidth));
    await page.keyboard.press('Escape');
    await dialog(page).waitFor({state:'hidden'});
    await page.reload();
    const peer = await site.visit();
    await settled(peer);
    assert.equal(await dialog(page).count() + await dialog(peer).count(), 0);
    site.noPlayback();
    await Promise.all([page.close(), peer.close()]);
    const recent = await site.visit();
    await settled(recent);
    assert.equal(await dialog(recent).count(), 0, 'closing every tab cannot bypass the cooldown');
    await recent.close();
    const reopened = await site.visit(Date.now() + 120000);
    await opened(reopened);
    await button(reopened, '前往首页').click();
    await dialog(reopened).waitFor({state:'hidden'});
    assert.equal(reopened.url(), origin + home);
    site.noPlayback();
    await site.context.close();
}

async function offerFrequency() {
    const site = await fixture('first-login', {width:375, height:812});
    site.owner = 'account-a';
    const start = Date.now();
    const first = await site.visit(start);
    await opened(first);
    await first.evaluate(() => {
        Object.defineProperty(document, 'hidden', {configurable:true, value:true});
        document.dispatchEvent(new Event('visibilitychange'));
    });
    assert.equal(await dialog(first).count(), 0);
    await first.evaluate(() => {
        delete document.hidden;
        document.dispatchEvent(new Event('visibilitychange'));
    });
    await settled(first);
    assert.equal(await dialog(first).count(), 0, 'returning from the background must not repeat an offer');
    await first.close();

    // A different login scope for the same account must observe the old deadline.
    await site.identity('second-login');
    const recent = await site.visit(start + 119999);
    await settled(recent);
    assert.equal(await dialog(recent).count(), 0);
    await recent.close();
    await site.identity('third-login');
    const later = await site.visit(start + 120000);
    await opened(later);
    await button(later, '关闭').click();
    const reads = site.reads;
    await later.evaluate(() => { location.assign('/api/v1/media/'); });
    await later.waitForURL(origin + home + '/');
    await settled(later);
    assert.equal(await later.evaluate(() => document.referrer), '');
    assert.equal(site.reads, reads, 'internal navigations should not even fetch another offer');
    assert.equal(await dialog(later).count(), 0);
    await later.close();

    // Switching accounts never hides another user's offer. Returning to the
    // first account must still use its own original display timestamp.
    site.owner = 'account-b';
    await site.identity('another-user');
    const other = await site.visit(start + 120001);
    await opened(other);
    await other.close();
    site.owner = 'account-a';
    await site.identity('fourth-login');
    const again = await site.visit(start + 120002);
    await settled(again);
    assert.equal(await dialog(again).count(), 0);
    site.noPlayback();
    await site.context.close();
}

async function passwordLogin() {
    const site = await fixture();
    site.passwordOnly = true;
    site.owner = 'password-user';
    const page = await site.context.newPage();
    await page.goto(origin + '/auth');
    await page.fill('#username', '演示用户');
    await page.fill('#password', 'fixture');
    // The completed login must supersede the previous visit's recovery guard.
    await page.evaluate(() => window.FrontierMusicProgress.login('password', true));
    await button(page, '登录').click();
    await page.waitForURL(origin + home);
    await opened(page);
    assert.equal(site.paths.filter(path => path === account + '/login').length, 1);
    assert.ok(!site.paths.includes(account + '/verify'));
    await button(page, '关闭').click();
    await site.identity('');
    site.passwordScope = 'password-again';
    await page.goto(origin + '/auth');
    await page.fill('#username', '演示用户');
    await page.fill('#password', 'fixture');
    await button(page, '登录').click();
    await page.waitForURL(origin + home);
    await settled(page);
    assert.equal(site.scope, 'password-again');
    assert.equal(await dialog(page).count(), 0, 'a completed login respects a recent offer');
    site.noPlayback();
    await site.context.close();
}

async function codesAndConcurrentTabs() {
    const site = await fixture();
    const shell = await site.context.newPage();
    await shell.goto(origin + '/auth');
    await site.identity('after-binding');
    // Emulate the portal callbacks. The separate portal fixture exercises
    // form submission, factor verification and the one-time code display.
    await shell.evaluate(() => window.FrontierMusicProgress.login('after-binding', true));
    const blocked = await site.visit();
    await settled(blocked);
    assert.equal(site.reads, 0);
    assert.equal(await dialog(blocked).count(), 0);
    await blocked.close();
    await shell.evaluate(() => window.FrontierMusicProgress.confirmed('after-binding'));
    const tabs = await Promise.all([site.visit(), site.visit()]);
    await Promise.any(tabs.map(page => opened(page)));
    await Promise.all(tabs.map(settled));
    const visible = await Promise.all(tabs.map(page => dialog(page).isVisible()));
    assert.equal(visible.filter(Boolean).length, 1, 'one active dialog across tabs');
    const page = tabs[visible.indexOf(true)];
    await site.identity('');
    await shell.evaluate(() => new BroadcastChannel('fc:public:changed').postMessage('recheck'));
    await dialog(page).waitFor({state:'hidden'});
    assert.ok(!(await page.content()).includes('测试曲目8'));
    site.noPlayback();
    await site.context.close();
}

async function noStaleChoice() {
    const site = await fixture('one');
    const page = await site.visit();
    await opened(page);
    site.cloud.record = position(7, 42300);
    site.cloud.revision++;
    await resume(page).click();
    await opened(page, '00:42');
    assert.ok((await dialog(page).innerText()).includes('测试曲目7'));
    site.noPlayback();
    await page.keyboard.press('Escape');
    await site.identity('two');
    site.cloud.record = {...position(9, 3671987), duration_ms:3850000};
    await page.reload();
    await opened(page, '1:01:11');
    assert.ok(!(await page.content()).includes('测试曲目7'));
    const release = Promise.withResolvers();
    const held = page.waitForRequest(origin + checkpoint);
    site.hold = () => release.promise;
    await resume(page).click();
    await held;
    await site.identity('three');
    release.resolve();
    await dialog(page).waitFor({state:'hidden'});
    assert.ok(!(await page.content()).includes('测试曲目9'));
    site.noPlayback();
    await site.context.close();
}

async function directEntry() {
    const site = await fixture('direct');
    const page = await site.context.newPage();
    await page.goto(origin + category + '?path=music%2Flive');
    await opened(page);
    assert.equal(site.paths.filter(path => path === category).length, 1);
    assert.ok(!site.paths.includes(catalog) && !site.paths.includes(stream));
    await button(page, '前往首页').click();
    await page.waitForURL(origin + home);
    await settled(page);
    assert.equal(await dialog(page).count(), 0);
    assert.ok(!site.paths.includes(catalog) && !site.paths.includes(stream));
    assert.deepEqual(site.writes, []);
    await site.context.close();
}

async function storageDenied() {
    const site = await fixture('limited');
    await site.context.addInitScript(() => {
        for (const key of ['localStorage', 'sessionStorage']) {
            Object.defineProperty(window, key, {get() { throw new DOMException('Disabled', 'SecurityError'); }});
        }
    });
    const page = await site.visit();
    await opened(page);
    await button(page, '关闭').click();
    const peer = await site.visit();
    await settled(peer);
    assert.equal(await dialog(peer).count(), 0, 'Web Locks coordinate without local storage');
    site.noPlayback();
    await site.context.close();
}

async function oneClick(site, page, expected) {
    const target = site.cloud.record.position_ms;
    assert.equal(target, expected);
    await page.evaluate(({track, scope}) => {
        sessionStorage.setItem('frontier:plain:resume:' + scope,
            JSON.stringify({track, time:3.2, at:Date.now()}));
    }, {track:queue[0].resource_id, scope:site.scope});
    await attachMarkerProbe(page);
    await resume(page).click();
    const output = await Promise.race([
        readMarkerProbe(page, site.cloud.audio),
        page.getByRole('button', {name:/重试播放/}).waitFor({timeout:20000}).then(() => {
            assert.fail('Playback needed another click, last requests ' + site.paths.slice(-8) +
                ', browser errors ' + errors);
        }),
    ]);
    assert.equal(output.clicks, 1);
    assert.equal(output.startPulse, false, 'the beginning of the track must never be heard first');
    assert.equal(output.seeking, false, 'play() must follow the confirmed native seek');
    assert.equal(Math.floor(output.positionMs / 1000), Math.floor(target / 1000));
    assert.ok(Math.abs(output.positionMs - target) < 1000);
    assert.equal(new URL(page.url()).pathname, category);
    await page.locator('#mediaList .media-item.active[data-index="7"]').waitFor();
    await page.locator('#inlineLyricsTrack .current').filter({hasText:'续播段落'}).waitFor();
    await page.waitForFunction(ms => !art.video.paused && art.currentTime * 1000 > ms + 500, target);
    assert.ok(!site.paths.includes(home + '/playback'), 'progress does not increase the play count');
    console.log('Same-document WAV', site.scope, 'confirmed target (ms)', target, output);
}

async function pauseAndSeek(page, milliseconds) {
    const confirmation = page.waitForResponse(response => {
        if (response.url() !== origin + checkpoint || response.request().method() !== 'POST') return false;
        const body = response.request().postDataJSON();
        return body.state === 'paused' && body.position_ms === milliseconds;
    });
    const actual = await page.evaluate(ms => new Promise(resolve => {
        art.pause();
        art.video.addEventListener('seeked', () => resolve(Math.round(art.currentTime * 1000)), {once:true});
        art.currentTime = ms / 1000;
    }), milliseconds);
    const response = await confirmation;
    assert.equal(response.status(), 200);
    const write = response.request().postDataJSON();
    assert.equal(write.position_ms, actual);
    assert.equal(write.resource_id, queue[7].resource_id);
    assert.equal(write.duration_ms, duration);
    console.log('Paused seek, observed and acknowledged (ms)', actual, write.position_ms);
}

async function isolatedProfiles() {
    const desktop = await fixture('desktop');
    const cloud = desktop.cloud;
    const mobile = await fixture('narrow', {width:375, height:812}, cloud);
    cloud.audio = markerTrack({durationMs:duration, seed:8});
    cloud.other = markerTrack({durationMs:duration, seed:7});
    const first = await desktop.visit();
    const second = await mobile.visit();
    await Promise.all([opened(first), opened(second)]);
    desktop.noPlayback();
    mobile.noPlayback();
    await oneClick(desktop, first, 137420);
    await pauseAndSeek(first, 188600);
    // The other browser's prompt predates the new seek and must re-read it.
    await oneClick(mobile, second, 188600);
    await pauseAndSeek(second, 42300);
    await first.close();
    const reopened = await desktop.visit(Date.now() + 120000);
    await opened(reopened, '00:42');
    await oneClick(desktop, reopened, 42300);
    for (const site of [desktop, mobile]) {
        assert.ok(site.writes.length > 0 && site.writes.every(item =>
            item.resource_id === queue[7].resource_id && item.position_ms >= 42300));
        await site.context.close();
    }
}

async function deniedPlay() {
    const site = await fixture('blocked');
    site.cloud.audio = markerTrack({durationMs:duration, seed:8});
    site.cloud.other = markerTrack({durationMs:duration, seed:7});
    const page = await site.visit();
    await opened(page);
    await page.evaluate(() => {
        window.refusals = 0;
        HTMLMediaElement.prototype.play = () => {
            window.refusals++;
            return Promise.reject(new DOMException('Simulated browser refusal', 'NotAllowedError'));
        };
    });
    await resume(page).click();
    await page.getByRole('button', {name:/02:17.*重试播放/}).waitFor({timeout:20000});
    assert.ok(await page.evaluate(() => window.refusals > 0));
    assert.deepEqual(site.writes, [], 'a rejected play cannot claim the checkpoint');
    await site.context.close();
}

async function strictAccountResume() {
    const site = await fixture('strict-portal');
    site.oldPlayer = true;
    site.cloud.audio = markerTrack({durationMs:duration, seed:8});
    site.cloud.other = markerTrack({durationMs:duration, seed:7});
    const page = await site.context.newPage();
    await page.addInitScript(() => {
        window.resumeViolations = [];
        document.addEventListener('securitypolicyviolation', event => {
            window.resumeViolations.push([event.effectiveDirective, event.blockedURI]);
        });
    });
    await page.goto(origin + '/account');
    await opened(page);
    assert.equal(await page.locator('html[data-mode=off]:not([data-theme]) #portal').count(), 1);
    assert.ok(site.paths.includes(account + '/profile'));
    site.noPlayback();
    await oneClick(site, page, 137420);
    assert.deepEqual(await page.evaluate(() => window.resumeViolations), []);
    assert.equal(await page.locator('style,meta[http-equiv="Content-Security-Policy"],[data-theme],#portal').count(), 0);
    assert.equal(await page.locator('meta[name="public-session-scope"]').getAttribute('content'), site.scope);
    assert.equal(await page.locator('meta[name="referrer"]').getAttribute('content'), 'no-referrer');
    assert.equal(await page.locator('script[src*="/static/js/player.js"][nonce]').count(), 0);
    assert.equal(await page.locator('#playerSidebar').evaluate(n => getComputedStyle(n).borderRightWidth), '1px');
    assert.equal(await page.locator('body').evaluate(n => getComputedStyle(n).flexDirection), 'row-reverse');
    assert.equal(await page.locator('#sidebarToggle').evaluate(n => getComputedStyle(n).display), 'grid');
    await page.setViewportSize({width:375, height:812});
    await page.waitForFunction(() => getComputedStyle(document.getElementById('sidebarToggle')).display === 'none' &&
        getComputedStyle(document.body).flexDirection === 'column');
    assert.ok(!site.paths.some(path => path.startsWith('/static/festival/')));
    await site.context.close();
    console.log('Strict disabled account CSP, player layout and one-click resume passed');
}

try {
    console.log('Music resume browser', browser.version());
    await strictAccountResume();
    await privacyAndVisits();
    await offerFrequency();
    await passwordLogin();
    await codesAndConcurrentTabs();
    await noStaleChoice();
    await directEntry();
    await storageDenied();
    console.log('Anonymous home, recovery guard, one visit, concurrent tabs and stale choice passed');
    await isolatedProfiles();
    await deniedPlay();
    assert.deepEqual(errors, []);
    console.log('Music resume privacy, visits, account changes, latest choice and playback passed');
} finally {
    await browser.close();
}
