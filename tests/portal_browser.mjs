// Invoked by TestPortalInChromium. Browser and QR dependencies are test-only.
// Challenge answers are provided by the disposable fixture over stdin.
import assert from 'node:assert/strict';
import {randomBytes} from 'node:crypto';
import {mkdir} from 'node:fs/promises';
import {createRequire} from 'node:module';
import {createInterface} from 'node:readline';
import {checkDeletion, checkRegistrationPolicy, checkSessionReopen, checkUHD} from './portal_scenarios.mjs';

const require = createRequire(import.meta.url);
const {chromium} = require(process.env.FC_PLAYWRIGHT_MODULE || 'playwright');
const jsQR = require('jsqr');
const {TOTP} = require('otpauth');
const {PNG} = require('pngjs');
const [address, entry] = process.argv.slice(2);
assert.match(entry, /^127\.0\.0\.1:\d+$/);
assert.match(address, /^127\.0\.0\.1:\d+$/);
const values = createInterface({input: process.stdin});
const answers = values[Symbol.asyncIterator]();
const key = (await answers.next()).value;
const username = '测试用户' + randomBytes(5).toString('hex');
const password = randomBytes(16).toString('hex') + 'A3b!';
const account = '/api/v1/karaoke/account';
const origin = 'https://master.test';
const ingress = 'https://entry.test';
const home = origin + '/api/v1/media';
const evidence = process.env.FC_PORTAL_EVIDENCE;
const themes = ['christmas', 'ice', 'pelican'];
if (evidence) await mkdir(evidence, {recursive: true});

function code(secret, offset = 0) {
    return new TOTP({secret}).generate({timestamp: Date.now() + offset * 30000});
}

const launchOptions = {
    headless: true, executablePath: process.env.FC_CHROME_EXECUTABLE || undefined,
    ignoreDefaultArgs: ['--disable-back-forward-cache'],
    args: ['--disable-background-networking', '--no-proxy-server', '--ignore-certificate-errors',
        '--host-resolver-rules=MAP master.test ' + address + ', MAP entry.test ' + entry + ', MAP * ~NOTFOUND'],
};
const browser = await chromium.launch(launchOptions);
const context = await browser.newContext({ignoreHTTPSErrors: true, viewport: {width: 1440, height: 900}});
context.setDefaultTimeout(8000);
const paths = [], errors = [];
context.on('request', request => {
    const url = new URL(request.url());
    if (!['https:', 'http:'].includes(url.protocol)) return;
    assert.ok([origin, ingress].includes(url.origin));
    assert.ok(!request.url().includes(password) && !request.url().includes(key));
    paths.push(url.pathname);
});
context.on('page', page => {
    page.on('pageerror', error => errors.push(error.name));
    page.on('response', response => {
        const path = new URL(response.url()).pathname;
        if (path.startsWith(account) && !path.includes('/captcha/')) console.error(path.slice(account.length), response.status());
    });
});
const page = await context.newPage();
const at = name => page.getByRole('heading', {name, exact: true}).waitFor();
const click = name => page.getByRole('button', {name, exact: true}).click();
async function screenshot(view, title, ...mask) {
    if (!evidence) return;
    await view.evaluate(() => document.fonts.ready);
    const options = {fullPage:true, maskColor:'#314759', mask:mask.map(selector => view.locator(selector))};
    await view.screenshot({...options, path:evidence + '/' + title + '.png'});
    if (themes.some(theme => title === theme + '-login')) {
        await view.screenshot({...options, path:evidence + '/' + title + '.jpg', quality:90});
    }
}
async function captcha(page) {
    const challenge = page.locator('.challenge img');
    await challenge.waitFor();
    await challenge.evaluate(img => img.decode());
    const id = (await challenge.getAttribute('src')).split('/').pop();
    process.stdout.write(id + '\n');
    const answer = (await answers.next()).value;
    assert.ok(/^[0-9]{6}$/.test(answer));
    await page.fill('#captcha', answer);
}
async function login() {
    await at('登录');
    await page.fill('#username', username);
    await page.fill('#password', password);
    await page.press('#password', 'Enter');
}
async function scan(page) {
    await page.locator('.qr').evaluate(img => img.decode());
    const png = PNG.sync.read(await page.locator('.qr').screenshot());
    const result = jsQR(new Uint8ClampedArray(png.data), png.width, png.height);
    assert.ok(result, 'The displayed QR code must scan at its actual CSS size');
    const uri = new URL(result.data);
    assert.equal(uri.protocol, 'otpauth:');
    assert.equal(uri.hostname, 'totp');
    assert.ok(uri.searchParams.get('secret') === await page.locator('code').textContent());
    return uri.searchParams.get('secret');
}
const lightweight = () => assert.deepEqual(paths.filter(path => path.includes('/festival/') || path.endsWith('.wasm')), []);
try {
    const scenario = process.env.FC_PORTAL_SCENARIO || 'standard';
    if (scenario === 'standard') await standard();
    else if (scenario === 'session-reopen') {
        await checkSessionReopen(page, ingress, {chromium, launchOptions, username, password, account, captcha, code, scan});
    } else if (scenario === 'registration-policy') {
        const admin = await browser.newContext({ignoreHTTPSErrors:true});
        admin.setDefaultTimeout(12000);
        admin.on('page', tab => tab.on('pageerror', error => errors.push(error.name)));
        const {operator} = await settings(admin);
        await checkRegistrationPolicy(page, operator, origin, ingress, {password, account, captcha, code, scan});
        await admin.close();
    } else {
        assert.ok(['uhd', 'deletion', 'deletion-inverse', 'deletion-pending'].includes(scenario), 'Unknown portal scenario');
        const pending = scenario === 'deletion-pending';
        const fixture = {password, account, captcha, code, scan, pending};
        const deletion = scenario !== 'uhd';
        const inverse = scenario === 'deletion-inverse';
        const owners = [];
        if (deletion) {
            owners.push(await checkDeletion(page, inverse ? ingress : origin, false, fixture));
            lightweight();
        }
        await enableScenes();
        await page.bringToFront();
        if (deletion) {
            owners.push(await checkDeletion(page, inverse ? origin : ingress, true, fixture));
            // Deletion tears down the page immediately. Confirm its final
            // state independently through the same administrator's list.
            await page.goto(home + '/admin');
            for (const name of owners) {
                const rows = await page.evaluate(async name => {
                    const res = await fetch('/api/v1/media/admin/users?page=1&page_size=50&q=' +
                        encodeURIComponent(name), {cache:'no-store'});
                    if (!res.ok) throw new Error('Could not confirm final deletion');
                    return (await res.json()).items.map(row => [row.status, row.used_bytes]);
                }, name);
                assert.deepEqual(rows, pending ? [['deleting', 4096]] : []);
            }
        } else await checkUHD(page, ingress, {account, paths, evidence, PNG});
    }
    assert.deepEqual(errors, []);
} finally {
    values.close();
    await browser.close();
}

async function standard() {
    await concurrentFirstVisit();
    await page.goto(home);
    await page.hover('.card:first-child');
    await page.focus('.card:last-child');
    await page.dispatchEvent('.card:last-child', 'touchstart');
    await page.waitForTimeout(250);
    assert.deepEqual(paths.filter(path => /catalog|metadata|stream|cover|\/account\//.test(path)), []);
    await page.evaluate(() => {
        for (const link of document.querySelectorAll('.card')) link.click();
    });
    await at('登录');
    assert.equal(new URL(page.url()).searchParams.get('return_to'), '/api/v1/media/video');
    assert.equal(paths.filter(path => path === account + '/status').length, 2);
    await screenshot(page, 'light-login');
    await page.reload();
    await at('登录');
    await page.setViewportSize({width: 375, height: 812});
    await screenshot(page, 'light-mobile');
    await click('注册账号');
    await at('创建账号');
    await page.locator('.challenge img').waitFor();
    await screenshot(page, 'light-register', '.challenge img');
    await click('换一张');
    await captcha(page);
    await page.fill('#username', username);
    await page.fill('#password', password);
    await page.fill('#confirm_password', password + '!');
    await click('注册');
    await page.locator('#confirm_password[aria-invalid=true]').waitFor();
    await page.fill('#confirm_password', password);
    await click('注册');
    await at('登录');
    assert.ok(!(await context.cookies()).some(cookie => cookie.name.endsWith('karaoke_session')));
    await login();
    await at('绑定验证器');
    const secret = await scan(page);
    assert.equal(await page.evaluate(() => window.frontierPortal.enterDinner()), false);
    await screenshot(page, 'light-bind', '.qr', 'details');
    await page.reload();
    await at('绑定验证器');
    assert.ok(secret === await scan(page), 'refresh must resume enrollment');
    const denied = await page.evaluate(async () => (await fetch('/api/v1/media/catalog/categories?type=music')).status);
    assert.equal(denied, 401);
    if (Date.now() % 30000 > 28000) await page.waitForTimeout(2000);
    const first = code(secret, -1);
    await page.fill('#code', first.slice(0, 3) + ' ' + first.slice(3));
    await click('确认绑定');
    await at('保存恢复码');
    const recoveryCodes = (await page.locator('.codes').innerText()).trim().split('\n');
    assert.ok(recoveryCodes.length > 1);
    assert.equal(await page.evaluate(() => window.frontierPortal.enterDinner()), false);
    const session = (await context.cookies()).find(cookie => cookie.name.endsWith('karaoke_session'));
    assert.ok(session?.secure && session.httpOnly);
    await click('我已保存，继续');
    await page.waitForURL(home + '/video');
    await page.locator('#personal-entry').waitFor();
    await page.locator('#categoryGrid a').first().waitFor();
    await screenshot(page, 'directory-mobile');
    assert.equal(await page.evaluate(() => window.publicMediaReady), true);
    await page.click('#personal-entry');
    await at('个人中心');
    assert.ok((await page.locator('dd').first().innerText()) === username);
    await screenshot(page, 'light-account', 'dd:first-of-type');
    await page.setViewportSize({width: 1440, height: 900});
    await screenshot(page, 'light-account-wide', 'dd:first-of-type');
    const before = paths.length;
    assert.equal(await page.evaluate(() => window.frontierPortal.enterDinner()), true);
    assert.equal(await page.locator('#portal *').count(), 0);
    assert.ok(!(await page.content()).includes(username));
    await page.waitForTimeout(300);
    assert.equal(paths.slice(before).some(path => path.startsWith(account)), false);
    await page.evaluate(() => window.frontierPortal.exitDinner());
    await at('个人中心');
    await click('修改密码');
    await page.fill('#current_password', password);
    assert.equal(await page.evaluate(() => window.frontierPortal.enterDinner()), false);
    await click('取消');
    await click('返回原页面');
    await page.waitForURL(home + '/video');
    await page.locator('#personal-entry').waitFor();
    await page.evaluate(() => {
        window.FrontierPublicSession.saveResume({track:'opaque'});
        sessionStorage.setItem('frontier:plain:catalog:legacy', 'stale');
    });
    await page.click('#personal-entry');
    await at('个人中心');
    const archive = await stageHistory();
    const held = [await holdPage('/account'), await holdPage('/api/v1/media/music')];
    const peer = await context.newPage();
    await peer.goto(home + '/music');
    await peer.locator('#personal-entry').waitFor();
    await page.bringToFront();
    await click('退出登录');
    await click('确认退出登录');
    await page.waitForURL(home);
    await peer.waitForURL(origin + '/auth?*');
    assert.equal(await peer.locator('#personal-entry').count(), 0);
    await switchIdentity(peer, archive, held);
    await peer.close();
    await page.goBack();
    await at('登录');
    assert.ok(!(await page.content()).includes(username));
    assert.deepEqual(await page.evaluate(() => Object.keys(sessionStorage).filter(k => k.startsWith('frontier:plain:'))), []);
    await click('找回账号');
    await at('找回账号');
    await page.selectOption('select', 'forgot');
    await page.locator('input#code').waitFor();
    await page.locator('.challenge img').waitFor();
    await screenshot(page, 'light-recover', '.challenge img');
    await click('返回登录');
    await login();
    await at('两步验证');
    assert.equal(await page.locator('code, .qr').count(), 0);
    await page.fill('#code', code(secret));
    await click('验证并登录');
    await page.waitForURL(home + '/video');
    await page.locator('#personal-entry').waitFor();
    lightweight();
    console.error('Lightweight cold and warm portal, QR scan, protected navigation, cross-tab logout passed');

    await checkAdmin();
    await click('找回账号');
    await captcha(page);
    await page.fill('#username', username);
    await page.fill('#password', password);
    await page.fill('#recovery_code', recoveryCodes[0]);
    await click('验证身份');
    await at('绑定新验证器');
    const next = await scan(page);
    assert.ok(next !== secret);
    if (Date.now() % 30000 > 28000) await page.waitForTimeout(2000);
    await page.fill('#code', code(next, -1));
    await click('确认绑定');
    await at('保存恢复码');
    assert.ok(!(await page.content()).includes(recoveryCodes[0]));
    await click('我已保存，继续');
    await at('登录');
    assert.ok(!(await context.cookies(origin)).some(cookie => cookie.name.endsWith('karaoke_session')));
    await login();
    await at('两步验证');
    await page.fill('#code', code(next));
    await click('验证并登录');
    await page.waitForURL(home + '/video');
    await page.click('#personal-entry');
    await at('个人中心');
    await click('修改密码');
    await page.fill('#current_password', password);
    await page.fill('#new_password', password + '2');
    await page.fill('#confirm_password', password + '2');
    await page.fill('#code', code(next, 1));
    await click('确认修改密码');
    await at('登录');
    assert.ok(!(await context.cookies(origin)).some(cookie => cookie.name.endsWith('karaoke_session')));
    console.error('Recovery, new factor, mandatory full re-login and password change passed');
}

async function concurrentFirstVisit() {
    const fresh = await browser.newContext({ignoreHTTPSErrors:true});
    fresh.setDefaultTimeout(8000);
    try {
        const visit = async () => {
            const tab = await fresh.newPage();
            const issued = tab.waitForResponse(response => response.url() === origin + account + '/flow');
            await tab.goto(origin + '/auth');
            await tab.locator('#username').waitFor();
            const data = await (await issued).json();
            assert.ok(data.csrf && data.step === 'login');
            return data.csrf;
        };
        const [first, second] = await Promise.all([visit(), visit()]);
        assert.ok(first === second, 'simultaneous tabs must share the server-issued pre-session');
        console.error('Two initial tabs shared one pre-session');
    } finally { await fresh.close(); }
}

async function settings(operatorContext = context) {
    const operator = await operatorContext.newPage();
    const route = home + '/admin/site/festival-renderer';
    const denied = await operator.goto(route);
    assert.ok([401, 403].includes(denied.status()));
    await operator.goto(home);
    operator.on('dialog', dialog => {
        if (dialog.type() === 'prompt') return dialog.accept(key);
        if (dialog.type() === 'confirm') return dialog.accept();
        return dialog.dismiss();
    });
    await operator.evaluate(() => {
        for (let i = 0; i < 5; i++) document.getElementById('elevateHotspot').click();
    });
    await operator.waitForURL(home + '/admin');
    await operator.locator('#siteAccessPanel .module-heading').click();
    await operator.waitForSelector('#festivalSave:enabled');
    const toggle = operator.locator('#festivalEnabled');
    assert.ok(!await toggle.isChecked());
    return {operator, route, toggle};
}

async function enableScenes() {
    const {operator, route, toggle} = await settings();
    assert.ok(await operator.locator('#festivalAssets').textContent() === '资源完整', 'Build the optional scene pack');
    await toggle.check();
    const write = operator.waitForResponse(r => r.url() === route && r.request().method() === 'POST');
    await operator.click('#festivalSave');
    assert.ok((await write).ok());
    await operator.waitForSelector('#festivalSave:enabled');
    assert.ok(await toggle.isChecked());
    await operator.close();
}

async function checkAdmin() {
    const {operator, route, toggle} = await settings();
    const users = home + '/admin/users';
    await operator.locator('#festivalSave').scrollIntoViewIfNeeded();
    await screenshot(operator, 'admin-renderer');
    const available = await operator.locator('#festivalAssets').textContent() === '资源完整';
    const second = await context.newPage();
    await second.goto(home + '/admin');
    await second.click('#siteAccessPanel .module-heading');
    await second.waitForSelector('#festivalSave:enabled');
    await toggle.check();
    const write = operator.waitForResponse(r => r.url() === route && r.request().method() === 'POST');
    const read = operator.waitForResponse(r => r.url() === route && r.request().method() === 'GET');
    await operator.click('#festivalSave');
    assert.equal((await write).ok(), available);
    assert.equal((await (await read).json()).enabled, available);
    await operator.waitForSelector('#festivalSave:enabled');
    assert.equal(await toggle.isChecked(), available);
    lightweight();
    if (available) {
        const conflict = second.waitForResponse(r => r.url() === route && r.request().method() === 'POST');
        await second.click('#festivalSave');
        assert.equal((await conflict).status(), 409);
        await second.waitForSelector('#festivalSave:enabled');
        assert.equal(await second.locator('#festivalEnabled').isChecked(), true);
        assert.ok((await second.locator('#festivalDetail').innerText()).includes('其他管理员'));
        const scene = await checkThemed(operator);
        await toggle.uncheck();
        await operator.click('#festivalSave');
        await operator.waitForSelector('#festivalSave:enabled');
        assert.equal(await toggle.isChecked(), false);
        await checkDisabled(scene);
    }
    await second.close();
    await operator.click('#usersPanel .module-heading');
    await operator.fill('#usersQuery', username);
    const loaded = operator.waitForResponse(r => r.url().startsWith(users + '?') && new URL(r.url()).searchParams.has('q'));
    await operator.press('#usersQuery', 'Enter');
    assert.ok((await loaded).ok());
    const row = operator.locator('#usersList tr').filter({hasText: username});
    await row.waitFor();
    assert.ok((await row.innerText()).includes('已绑定'));
    assert.ok(!(await row.innerText()).includes(password));
    await screenshot(operator, 'admin-users', '#usersQuery', '#usersList td:first-child');
    await row.getByRole('button', {name:'脱敏审计'}).click();
    await operator.locator('#userOperation li').first().waitFor();
    assert.ok(!(await operator.locator('#userOperation').innerText()).includes(password));
    await operator.getByRole('button', {name:'关闭', exact:true}).click();
    await row.getByRole('button', {name:'强制下线'}).click();
    await operator.fill('#userOperation textarea', 'Browser fixture');
    const revoke = operator.waitForResponse(r => r.url().startsWith(users + '/') && r.request().method() === 'POST');
    await operator.getByRole('button', {name:'确认强制下线'}).click();
    assert.ok((await revoke).ok());
    await page.bringToFront();
    await page.evaluate(() => window.dispatchEvent(new Event('public-session-recheck')));
    await at('登录');
    assert.ok((await operator.evaluate(async () => (await fetch('/api/v1/media/admin/status')).status)) === 200);
    await operator.close();
    console.error('Administrator authentication, renderer save and read-back, users, audit, forced logout and isolation passed');
}

async function checkThemed(operator) {
    const entry = await context.newPage();
    const user = '预发布' + randomBytes(5).toString('hex');
    const select = name => entry.click('#portal-tools [data-action=' + name + ']');
    async function capture(title, ...mask) {
        for (const theme of themes) {
            await select(theme);
            await entry.locator('html[data-theme=' + theme + '] #portal-scene canvas.painted').waitFor({timeout: 20000});
            const selected = entry.locator('#portal-tools [aria-pressed=true]');
            assert.equal(await selected.getAttribute('data-action'), theme);
            if (evidence) {
                await entry.waitForTimeout(1600);
                await screenshot(entry, theme + '-' + title, ...mask);
            }
        }
    }
    await entry.goto(ingress + '/auth?return_to=%2Faccount');
    await entry.waitForSelector('#username');
    await entry.waitForSelector('#portal-tools [data-action=dinner]');
    const desktop = entry.viewportSize();
    for (const [width,height] of [[320,568], [390,449], [761,650]]) {
        await entry.setViewportSize({width,height});
        const fits = await entry.evaluate(count => {
            const buttons = [...document.querySelectorAll('#portal-tools button:not([hidden])')];
            const panel = document.querySelector('#portal-panel').getBoundingClientRect();
            const row = buttons.map(button => button.getBoundingClientRect());
            return row.length === count && row.every(r => r.width >= 44 && r.height >= 44 && r.top === row[0].top &&
                r.left >= 0 && r.right <= innerWidth && (r.bottom <= panel.top || r.right <= panel.left));
        }, themes.length + 2);
        assert.ok(fits, 'Scene controls must fit on one row clear of the form at ' + width + 'px');
        for (const name of ['极光圣诞', '冰晶圣诞', '鹈鹕骑单车']) {
            assert.ok(await entry.getByRole('button', {name, exact:true}).isVisible());
        }
    }
    await entry.setViewportSize(desktop);
    await capture('login');
    await entry.getByRole('button', {name:'注册账号'}).click();
    await entry.locator('.challenge img').waitFor();
    await entry.fill('#username', user);
    const challenge = await entry.locator('.challenge img').getAttribute('src');
    await capture('register', '.challenge img', '#username');
    assert.ok((await entry.locator('.challenge img').getAttribute('src')) === challenge);
    assert.ok(await entry.inputValue('#username') === user);
    await captcha(entry);
    await entry.fill('#password', password);
    await entry.fill('#confirm_password', password);
    await entry.getByRole('button', {name:'注册', exact:true}).click();
    await entry.getByRole('heading', {name:'登录', exact:true}).waitFor();
    await entry.fill('#username', user);
    await entry.fill('#password', password);
    await entry.press('#password', 'Enter');
    await entry.locator('.qr').waitFor();
    await capture('bind', '.qr', 'details');
    assert.ok(!await entry.locator('#portal-tools [data-action=dinner]').isVisible());
    const seed = await scan(entry);
    await entry.fill('#code', code(seed));
    await entry.press('#code', 'Enter');
    await entry.locator('.codes').waitFor();
    await entry.getByRole('button', {name:'我已保存，继续'}).click();
    await entry.waitForURL(ingress + '/account');
    await entry.getByRole('heading', {name:'个人中心'}).waitFor();
    assert.ok((await entry.locator('dd').first().textContent()) === user);
    await capture('account', 'dd:first-of-type');
    await select('dinner');
    await entry.waitForSelector('html[data-dinner]', {state:'attached'});
    assert.equal(await entry.locator('#portal *').count(), 0);
    assert.ok(!(await entry.content()).includes(user));
    await revokeDinner(entry, user, seed);
    await operator.bringToFront();
    console.error('Public ingress registration, QR scan, factor and profile passed on all themes');
    return entry;
}
async function checkDisabled(entry) {
    await entry.bringToFront();
    await entry.waitForSelector('#portal-scene canvas', {state:'detached', timeout:30000});
    assert.equal(await entry.locator('#portal *').count(), 0);
    await entry.getByRole('button', {name:'返回门户'}).click();
    await entry.getByRole('heading', {name:'个人中心'}).waitFor();
    const before = paths.length;
    await entry.reload();
    await entry.getByRole('heading', {name:'个人中心'}).waitFor();
    assert.equal(await entry.locator('#portal-tools *').count(), 0);
    assert.ok(!paths.slice(before).some(path => path.includes('/festival/') || path.endsWith('.wasm')));
    await entry.close();
    console.error('Public ingress safe disable during dinner and warm return passed');
}

// Watch the first visible state as well as the settled document. Chromium can
// evict private history entries on cookie changes. Record actual restorations
// separately from history requests that require a full navigation.
async function stageHistory() {
    const archive = await context.newPage();
    await archive.addInitScript(first => {
        const check = () => {
            if (!sessionStorage.getItem('fixture:switched') || document.documentElement.hidden) return;
            if (document.querySelector('#portal dd')?.textContent === first ||
                (window.fixtureOldPlayer && document.getElementById('personal-entry'))) {
                sessionStorage.setItem('fixture:stale', '1');
            }
        };
        window.addEventListener('pageshow', event => {
            const navigation = performance.getEntriesByType('navigation')[0];
            window.fixtureHistory = {
                persisted:event.persisted,
                reasons:navigation?.notRestoredReasons?.reasons?.map(entry => entry.reason) || [],
            };
            check();
        });
        new MutationObserver(check).observe(document, {
            childList:true, subtree:true, attributes:true, attributeFilter:['hidden'],
        });
    }, username);
    await archive.goto(home + '/music');
    await archive.locator('#categoryGrid a').first().waitFor();
    await archive.evaluate(() => {
        window.fixtureOldPlayer = true;
        window.FrontierPublicSession.saveResume({track:'archived'});
    });
    await archive.click('#personal-entry');
    await archive.locator('dd').first().waitFor();
    assert.ok(await archive.locator('dd').first().textContent() === username);
    await archive.goBack();
    await archive.locator('#categoryGrid a').first().waitFor();
    await archive.evaluate(() => {
        window.fixtureOldPlayer = true;
        window.FrontierPublicSession.saveResume({track:'archived'});
    });
    console.error('Same-identity directory', await archive.evaluate(() => window.fixtureHistory));
    await archive.goForward();
    await archive.locator('dd').first().waitFor();
    assert.ok(await archive.locator('dd').first().textContent() === username);
    console.error('Same-identity profile', await archive.evaluate(() => window.fixtureHistory));
    await archive.goto(home);
    return archive;
}

// A no-store response may never enter BFCache in this browser. Exercise the
// application's persisted lifecycle separately by freezing each real document
// across the switch. All cookies, authentication and responses remain genuine.
async function holdPage(path) {
    const view = await context.newPage();
    const profile = path === '/account';
    // These pages must miss live account broadcasts, as a suspended document
    // would. Otherwise a live-tab redirect could satisfy this test by itself.
    await view.addInitScript(() => { delete window.BroadcastChannel; });
    await view.goto(origin + path);
    if (profile) {
        await view.locator('dd').first().waitFor();
        assert.ok(await view.locator('dd').first().textContent() === username);
    } else await view.locator('#categoryGrid a').first().waitFor();
    const cdp = await context.newCDPSession(view);
    await view.evaluate(first => {
        window.dispatchEvent(new PageTransitionEvent('pagehide', {persisted:true}));
        const check = () => {
            if (!document.documentElement.hidden && (document.getElementById('personal-entry') ||
                document.querySelector('#portal dd')?.textContent === first)) {
                sessionStorage.setItem('fixture:stale', '1');
            }
        };
        check();
        new MutationObserver(check).observe(document, {
            childList:true, subtree:true, attributes:true, attributeFilter:['hidden'],
        });
    }, username);
    await cdp.send('Page.setWebLifecycleState', {state:'frozen'});
    return async (second, scope) => {
        await cdp.send('Page.setWebLifecycleState', {state:'active'});
        await view.bringToFront();
        await view.evaluate(() => window.dispatchEvent(new PageTransitionEvent('pageshow', {persisted:true})));
        if (profile) {
            await view.locator('dd').first().waitFor();
            assert.ok(await view.locator('dd').first().textContent() === second);
        } else {
            await view.locator('#categoryGrid a').first().waitFor();
            assert.ok(await view.evaluate(() => window.FrontierPublicSession.scope) === scope);
        }
        assert.ok(await view.evaluate(() => !sessionStorage.getItem('fixture:stale')));
        await view.close();
    };
}

async function switchIdentity(peer, archive, held) {
    const second = '换号用户' + randomBytes(5).toString('hex');
    const select = name => peer.getByRole('button', {name,exact:true}).click();
    await peer.bringToFront();
    await select('注册账号');
    await captcha(peer);
    await peer.fill('#username', second);
    await peer.fill('#password', password);
    await peer.fill('#confirm_password', password);
    await select('注册');
    await peer.getByRole('heading', {name:'登录', exact:true}).waitFor();
    await peer.fill('#username', second);
    await peer.fill('#password', password);
    await peer.press('#password', 'Enter');
    const seed = await scan(peer);
    await peer.fill('#code', code(seed));
    await peer.press('#code', 'Enter');
    await select('我已保存，继续');
    await peer.waitForURL(home + '/music');
    const scope = await peer.evaluate(() => window.FrontierPublicSession.scope);
    assert.ok(scope);
    await archive.bringToFront();
    await archive.evaluate(() => sessionStorage.setItem('fixture:switched', '1'));
    async function verify(view) {
        if (view === 'profile') {
            await archive.locator('dd').first().waitFor();
            assert.ok(await archive.locator('dd').first().textContent() === second);
            assert.ok(!(await archive.content()).includes(username));
        } else {
            await archive.locator('#categoryGrid a').first().waitFor();
            assert.ok(await archive.evaluate(() => window.FrontierPublicSession.scope) === scope);
            assert.equal(await archive.evaluate(() => window.FrontierPublicSession.takeResume()), undefined);
        }
        assert.ok(await archive.evaluate(() => !sessionStorage.getItem('fixture:stale')));
        console.error('Switched', view, await archive.evaluate(() => window.fixtureHistory));
    }
    await archive.goBack();
    await verify('profile');
    await archive.goBack();
    await verify('directory');
    await archive.goForward();
    await verify('profile');
    await archive.goForward();
    await archive.waitForURL(home);
    await archive.close();
    for (const restore of held) await restore(second, scope);
    console.error('Simulated persisted restoration on frozen profile and directory passed');
    await peer.bringToFront();
    await peer.click('#personal-entry');
    await select('退出登录');
    await select('确认退出登录');
    await peer.waitForURL(home);
    await page.bringToFront();
    console.error('Same-origin account switch, protected directory and profile history passed');
}

async function revokeDinner(entry, user, seed) {
    const activity = [];
    const record = req => {
        if (new URL(req.url()).pathname.startsWith(account)) activity.push(req.method());
    };
    entry.on('request', record);
    const control = await context.newPage();
    await control.goto(ingress + '/account');
    await control.getByRole('button', {name:'全部设备下线',exact:true}).click();
    await control.getByRole('button', {name:'确认全部设备下线',exact:true}).click();
    await control.waitForURL(ingress + '/api/v1/media');
    await control.close();
    await entry.bringToFront();
    await entry.waitForSelector('html[data-dinner]', {state:'attached'});
    assert.equal(await entry.locator('#portal *').count(), 0);
    assert.ok(!(await entry.content()).includes(user));
    assert.deepEqual(activity, []);
    entry.off('request', record);
    await entry.evaluate(() => {
        new MutationObserver(() => {
            if (document.querySelector('#portal dd')) sessionStorage.setItem('fixture:exposed', '1');
        }).observe(document, {childList:true, subtree:true});
    });
    await entry.mouse.move(20, 20);
    await entry.click('#portal-tools [data-action=dinner]');
    await entry.getByRole('heading', {name:'登录', exact:true}).waitFor();
    assert.ok(!(await entry.content()).includes(user));
    assert.ok(!await entry.evaluate(() => sessionStorage.getItem('fixture:exposed')));
    await entry.fill('#username', user);
    await entry.fill('#password', password);
    await entry.press('#password', 'Enter');
    await entry.waitForSelector('#code');
    await entry.fill('#code', code(seed, 1));
    await entry.press('#code', 'Enter');
    await entry.getByRole('heading', {name:'个人中心'}).waitFor();
    await entry.click('#portal-tools [data-action=dinner]');
    await entry.waitForSelector('html[data-dinner]', {state:'attached'});
    console.error('Dinner stayed private through cross-tab logout-all, required password and fresh TOTP');
}
