// Additional TestPortalInChromium scenarios. The parent fixture supplies
// two loopback HTTPS origins, an isolated browser and disposable account data.
import assert from 'node:assert/strict';
import {randomBytes} from 'node:crypto';
import {mkdtemp, rm} from 'node:fs/promises';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {setTimeout as delay} from 'node:timers/promises';

// Start a new browser process for every visit. Only the profile directory
// survives between launches. Never import cookies or Playwright storage state.
export async function checkSessionReopen(control, origin, {chromium, launchOptions, username, password, account, captcha, code, scan}) {
    const profile = await mkdtemp(join(tmpdir(), 'fc-session-'));
    const music = origin + '/api/v1/media/music';
    const at = (tab, name) => tab.getByRole('heading', {name, exact:true}).waitFor();
    const click = (tab, name) => tab.getByRole('button', {name, exact:true}).click();
    async function visit(check) {
        const context = await chromium.launchPersistentContext(profile, {...launchOptions, ignoreHTTPSErrors:true});
        const browser = context.browser();
        try {
            context.setDefaultTimeout(15000);
            const tab = context.pages()[0] || await context.newPage();
            const errors = [];
            tab.on('pageerror', error => errors.push(error.name));
            const result = await check(tab);
            assert.deepEqual(errors, []);
            return result;
        } finally {
            await context.close();
            assert.equal(browser.isConnected(), false);
        }
    }
    async function expiries(tab) {
        const cookies = await tab.context().cookies(origin);
        return ['session', 'csrf'].map(kind => {
            const cookie = cookies.find(c => c.name === '__Host-karaoke_' + kind);
            assert.ok(cookie?.secure && cookie.httpOnly === (kind === 'session'));
            assert.ok(Math.abs(cookie.expires - Date.now() / 1000 - 90 * 86400) < 60, 'Expected a persistent 90-day cookie');
            return cookie.expires;
        });
    }
    async function sameUser(tab) {
        await at(tab, '个人中心');
        assert.ok(await tab.locator('dd').first().innerText() === username);
    }
    try {
        const issued = await visit(async tab => {
            await tab.goto(origin + '/auth/register?return_to=%2Faccount');
            await at(tab, '创建账号');
            await captcha(tab);
            await tab.fill('#username', username);
            await tab.fill('#password', password);
            await tab.fill('#confirm_password', password);
            await click(tab, '注册');
            await at(tab, '登录');
            await tab.fill('#username', username);
            await tab.fill('#password', password);
            await click(tab, '登录');
            await at(tab, '绑定验证器');
            const seed = await scan(tab);
            await tab.fill('#code', code(seed));
            await click(tab, '确认绑定');
            await at(tab, '保存恢复码');
            await click(tab, '我已保存，继续');
            await sameUser(tab);
            return expiries(tab);
        });

        await control.goto(music);
        await at(control, '登录');
        await delay(2200); // Move past cookie timestamp granularity with the signed-in browser closed.
        await visit(async tab => {
            await expiries(tab);
            let challenged = false;
            tab.on('request', request => {
                const path = new URL(request.url()).pathname;
                if (path.startsWith('/auth') || path === account + '/login' || path === account + '/verify') challenged = true;
            });
            const [renewal] = await Promise.all([
                tab.waitForResponse(r => r.url() === origin + account + '/status' && r.request().method() === 'POST'),
                tab.goto(music),
            ]);
            assert.equal(renewal.status(), 200);
            await renewal.finished();
            await tab.locator('#categoryGrid a').first().waitFor();
            assert.equal(await tab.evaluate(() => window.publicMediaReady), true);
            const renewed = await expiries(tab);
            assert.ok(renewed.every((expiry, i) => expiry > issued[i]), 'Both cookies must renew on return');
            await tab.click('#personal-entry');
            await sameUser(tab);
            assert.equal(challenged, false);
            await click(tab, '退出登录');
            await click(tab, '确认退出登录');
            await tab.waitForURL(origin + '/api/v1/media');
        });
        await visit(async tab => {
            await tab.goto(music);
            await at(tab, '登录');
            assert.equal(await tab.evaluate(async path => (await fetch(path + '/profile')).status, account), 401);
        });
        console.error('Ingress 2FA, independent profile denial, browser restart, 90-day renewal and post-logout restart passed');
    } finally {
        await rm(profile, {recursive:true, force:true, maxRetries:5});
    }
}

export async function checkUHD(page, origin, {account, paths, evidence, PNG}) {
    page.setDefaultTimeout(40000);
    await page.setViewportSize({width:3840,height:2160});
    await page.goto(origin + '/auth');
    await page.locator('#username').waitFor();
    const control = name => page.locator('#portal-tools [data-action=' + name + ']');
    async function checkScene(theme, dinner) {
        await page.locator('#portal-scene canvas.painted').waitFor({state:'visible'});
        await page.waitForFunction(() => document.querySelector('#portal-scene canvas.painted') &&
            document.querySelector('#portal-scene').dataset.resolution === '3840x2160');
        const measured = await page.evaluate(() => {
            const scene = document.querySelector('#portal-scene');
            const canvas = scene.querySelector('canvas');
            return {
                viewport:[innerWidth, innerHeight, devicePixelRatio],
                canvas:[canvas.clientWidth, canvas.clientHeight],
                overflow:document.documentElement.scrollWidth > innerWidth,
                fullscreen:Boolean(document.fullscreenElement),
                engine:scene.dataset.engine, resolution:scene.dataset.resolution,
                triangles:Number(scene.dataset.triangles),
            };
        });
        assert.deepEqual(measured.viewport, [3840,2160,1]);
        assert.deepEqual(measured.canvas, [3840,2160]);
        assert.equal(measured.fullscreen, dinner);
        assert.ok(measured.triangles > 0 && ['worker','main'].includes(measured.engine));
        assert.equal(measured.overflow, false);

        // Counters update only every 90 frames. Compare actual scene pixels
        // away from the form, cursor and controls after the first-frame fade.
        await page.waitForTimeout(2400);
        const clip = {x:dinner ? 1130 : 420, y:420, width:1410, height:1150};
        const pixels = async () => PNG.sync.read(await page.screenshot({clip})).data;
        const before = await pixels();
        let changed = 0;
        for (let i = 0; i < 3 && changed <= 100; i++) {
            await page.waitForTimeout(1750);
            const after = await pixels();
            changed = 0;
            for (let j = 0; j < before.length; j += 4) {
                if (Math.abs(before[j] - after[j]) > 5) changed++;
            }
        }
        assert.ok(changed > 100, 'the scene must continue animating');
        assert.ok(await page.evaluate(() => document.querySelector('#portal-scene').dataset.resolution === '3840x2160'
            && !!document.querySelector('canvas.painted')));
        const title = theme + (dinner ? '-dinner' : '-login') + '-uhd';
        console.error(title, JSON.stringify({...measured, changed}));
        if (dinner) await page.waitForSelector('html[data-scene-idle]', {state:'attached'});
        if (evidence) await page.screenshot({path:evidence + '/' + title + '.jpg', quality:91});
    }

    for (const theme of ['christmas','ice','pelican']) {
        await control(theme).click();
        await page.waitForSelector('html[data-theme=' + theme + ']', {state:'attached'});
        await page.focus('#username');
        await page.keyboard.press('Tab');
        assert.ok(await page.evaluate(() => document.activeElement.id === 'password'));
        await page.mouse.move(2500, 1700);
        await checkScene(theme, false);
        const before = paths.filter(path => path.startsWith(account)).length;
        await control('dinner').click();
        await page.waitForSelector('html[data-dinner]', {state:'attached'});
        assert.equal(await page.locator('#portal *').count(), 0);
        await page.waitForFunction(() => document.fullscreenElement === document.documentElement);
        await page.mouse.move(1900, 2100);
        assert.equal(await control('quality').count(), 0);
        await page.mouse.move(2000, 2000);
        await control('pause').click();
        assert.equal(await control('pause').innerText(), '继续动画');
        await control('pause').click();
        assert.equal(await control('pause').innerText(), '暂停动画');
        await checkScene(theme, true);
        assert.equal(paths.filter(path => path.startsWith(account)).length, before);
        assert.equal(await page.locator('#portal *').count(), 0);
        await page.mouse.move(1820, 2075);
        await control('dinner').click();
        await page.waitForSelector('#username');
    }
    console.error('4K login, controls, fullscreen dinner and anonymous return passed');
}

export async function checkDeletion(page, origin, themed, {password, account, captcha, code, scan, pending}) {
    page.setDefaultTimeout(20000);
    const user = '注销测试' + randomBytes(6).toString('hex');
    const auth = origin + '/auth?return_to=%2Faccount';
    const click = name => page.getByRole('button', {name, exact:true}).click();
    const at = name => page.getByRole('heading', {name, exact:true}).waitFor();
    const response = (path, method) => page.waitForResponse(r => r.url() === origin + account + path &&
        r.request().method() === method);
    const login = async () => {
        await at('登录');
        await page.fill('#username', user);
        await page.fill('#password', password);
        await page.press('#password', 'Enter');
    };
    const bind = async () => {
        const seed = await scan(page);
        if (Date.now() % 30000 > 27500) await page.waitForTimeout(2500);
        await page.fill('#code', code(seed, -1));
        await click('确认绑定');
        await at('保存恢复码');
        const recovery = (await page.locator('.codes').innerText()).trim().split('\n')[0];
        assert.ok(recovery);
        await click('我已保存，继续');
        return {seed, recovery};
    };
    const profile = async () => {
        await at('个人中心');
        assert.ok(await page.locator('dd').first().textContent() === user);
        if (themed) await page.waitForSelector('#portal-scene canvas.painted');
        else assert.equal(await page.locator('#portal-tools *').count(), 0);
    };

    await page.goto(auth);
    await click('注册账号');
    await captcha(page);
    await page.fill('#username', user);
    await page.fill('#password', password);
    await page.fill('#confirm_password', password);
    await click('注册');
    await login();
    await at('绑定验证器');
    const first = await bind();
    await profile();
    await click('退出登录');
    await click('确认退出登录');
    await page.waitForURL(origin + '/api/v1/media');

    await page.goto(auth);
    await click('找回账号');
    await captcha(page);
    await page.fill('#username', user);
    await page.fill('#password', password);
    await page.fill('#recovery_code', first.recovery);
    await click('验证身份');
    await at('绑定新验证器');
    const second = await bind();
    assert.ok(first.seed !== second.seed);
    await login();
    await at('两步验证');
    await page.fill('#code', code(second.seed));
    await click('验证并登录');
    await profile();

    await click('注销账号');
    await at('注销账号');
    const warning = await page.locator('#portal-panel > p').first().innerText();
    assert.ok(warning.includes('录音') && warning.includes('配额'));
    if (themed) assert.ok(!await page.locator('[data-action=dinner]').isVisible());
    async function submit(current) {
        await page.fill('#current_password', current);
        await page.fill('#code', code(second.seed, 1));
        const result = response('', 'DELETE');
        await click('确认注销并删除全部录音');
        return result;
    }
    assert.equal((await submit(password + '!')).status(), 400);
    await page.locator('.notice[role=alert]').waitFor();
    assert.ok(await page.evaluate(async path => (await fetch(path + '/profile')).ok, account));

    // A cross-document redirect can retire the old document's response body.
    // Read the one-time receipt before the home page consumes it.
    await page.addInitScript(() => {
        if (location.pathname === '/api/v1/media') window.deletionStatus = sessionStorage.getItem('fc:account:receipt');
    });
    const receipt = await submit(password);
    assert.equal(receipt.status(), 200);
    await page.waitForURL(origin + '/api/v1/media');
    assert.equal(await page.evaluate(() => window.deletionStatus), pending ? 'deleting' : 'deleted');
    assert.equal(await page.evaluate(() => sessionStorage.getItem('fc:account:receipt')), null);
    await page.locator('#account-result').filter({hasText: pending ? '注销申请已受理' : '账号已注销'}).waitFor();
    assert.ok(!(await page.context().cookies(origin)).some(cookie => cookie.name.endsWith('karaoke_session')));
    assert.deepEqual(await page.evaluate(async path => {
        const status = await (await fetch(path + '/status')).json();
        const profile = await fetch(path + '/profile');
        return [status.authenticated, profile.status];
    }, account), [false, 401]);
    await page.goto(auth);
    const rejected = response('/login', 'POST');
    await login();
    assert.equal((await rejected).status(), 401);
    await page.locator('.notice[role=alert]').waitFor();
    assert.equal(await page.locator('dd, .qr, .codes').count(), 0);
    console.error(themed ? 'Themed' : 'Lightweight', new URL(origin).hostname, 'recovery, deletion and subsequent access denial passed');
    return user;
}

// Use the two TLS names as independent cookie jars. Registration and the
// first password login travel through the selected public ingress.
export async function checkRegistrationPolicy(page, operator, origin, ingress, {password, account, captcha, code, scan}) {
    const media = '/api/v1/media';
    const route = origin + media + '/admin/site/registration-policy';
    const passwordUser = '可选验证' + randomBytes(5).toString('hex');
    const temporaryUser = '密码验证' + randomBytes(5).toString('hex');
    const requiredUser = '必选验证' + randomBytes(5).toString('hex');
    const at = (tab, name) => tab.getByRole('heading', {name, exact:true}).waitFor();
    const click = (tab, name) => tab.getByRole('button', {name, exact:true}).click();
    const readProfile = tab => tab.evaluate(async path => {
        const r = await fetch(path + '/profile', {cache:'no-store'});
        return r.ok ? (await r.json()).user.factor_status : r.status;
    }, account);
    async function login(tab, name, pass = password) {
        await at(tab, '登录');
        await tab.fill('#username', name);
        await tab.fill('#password', pass);
        const response = tab.waitForResponse(r => new URL(r.url()).pathname === account + '/login');
        await click(tab, '登录');
        assert.equal((await response).status(), 200);
    }
    async function register(tab, host, name) {
        await tab.goto(host + '/auth/register?return_to=' + encodeURIComponent(media + '/video'));
        await at(tab, '创建账号');
        await captcha(tab);
        await tab.fill('#username', name);
        await tab.fill('#password', password);
        await tab.fill('#confirm_password', password);
        await click(tab, '注册');
        await at(tab, '登录');
        assert.equal(await readProfile(tab), 401);
    }
    async function checkDirectory(tab, host, factor) {
        await tab.waitForURL(host + media + '/video');
        await tab.locator('#categoryGrid a').first().waitFor();
        assert.equal(await tab.evaluate(() => window.publicMediaReady), true);
        assert.equal(await readProfile(tab), factor);
        await tab.click('#personal-entry');
        await at(tab, '个人中心');
    }
    async function bind(tab) {
        const seed = await scan(tab);
        if (Date.now() % 30000 > 27500) await tab.waitForTimeout(2500);
        await tab.fill('#code', code(seed, -1));
        await click(tab, '确认绑定');
        await at(tab, '保存恢复码');
        assert.ok((await tab.locator('.codes').innerText()).trim().split('\n').length > 1);
        await click(tab, '我已保存，继续');
        return seed;
    }
    const checkbox = tab => tab.locator('#registrationRequire2FA:enabled');
    const policyResponse = (tab, method) => tab.waitForResponse(r => r.url() === route && r.request().method() === method);
    async function openPolicy(tab, required) {
        await tab.click('#usersPanel .module-heading');
        assert.equal(await checkbox(tab).isChecked(), required);
        assert.ok(await tab.locator('#registrationPolicySave').isDisabled());
    }
    async function setPolicy(required) {
        await checkbox(operator).setChecked(required);
        const saved = policyResponse(operator, 'POST');
        await operator.click('#registrationPolicySave');
        const response = await saved;
        assert.equal(response.status(), 200);
        const policy = await response.json();
        assert.equal(policy.require_2fa, required);
        assert.ok(Number.isSafeInteger(policy.revision) && policy.revision > 0);
        const refreshed = policyResponse(operator, 'GET');
        await operator.click('#registrationPolicyRefresh');
        assert.deepEqual(await (await refreshed).json(), policy);
        assert.equal(await checkbox(operator).isChecked(), required);
    }

    await openPolicy(operator, true);
    const other = await operator.context().newPage();
    await other.goto(origin + media + '/admin');
    await openPolicy(other, true);
    await checkbox(other).uncheck();
    await setPolicy(false);
    const stale = policyResponse(other, 'POST');
    await other.click('#registrationPolicySave');
    assert.equal((await stale).status(), 409);
    assert.equal(await checkbox(other).isChecked(), false);
    await other.close();
    await operator.reload();
    await openPolicy(operator, false);

    await register(page, ingress, passwordUser);
    await login(page, passwordUser);
    await checkDirectory(page, ingress, 'password');
    assert.ok(await page.locator('dd').first().innerText() === passwordUser);
    assert.equal(await page.getByRole('button', {name:'重新生成恢复码'}).count(), 0);

    // Requiring enrollment for new registrations cannot retroactively
    // change this user's credentials or the permissions of a new session.
    await setPolicy(true);
    const peer = await page.context().newPage();
    await peer.goto(origin + '/auth?return_to=%2Faccount');
    await login(peer, passwordUser);
    await at(peer, '个人中心');
    assert.equal(await readProfile(peer), 'password');
    assert.ok([401, 403].includes(await peer.evaluate(async url => (await fetch(url)).status, route)));
    await setPolicy(false);
    await page.bringToFront();
    await click(page, '启用两步验证');
    assert.equal(await page.locator('#code').count(), 0);
    await page.fill('#current_password', password);
    await click(page, '确认启用两步验证');
    const seed = await bind(page);
    await at(page, '登录');
    assert.equal(await readProfile(page), 401);
    assert.equal(await readProfile(peer), 401);
    await peer.close();

    await login(page, passwordUser);
    await at(page, '两步验证');
    assert.equal(await readProfile(page), 401);
    await page.fill('#code', code(seed));
    await click(page, '验证并登录');
    await checkDirectory(page, ingress, 'bound');
    await click(page, '注销账号');
    await page.locator('#code').waitFor();
    await click(page, '取消');
    await at(page, '个人中心');
    console.error('Password login, voluntary enrollment, peer revocation and mandatory subsequent OTP passed');

    // An account that never enrolls still needs its current password to
    // change credentials or confirm deletion. Neither form should ask for OTP.
    await register(page, origin, temporaryUser);
    await login(page, temporaryUser);
    await checkDirectory(page, origin, 'password');
    await click(page, '修改密码');
    assert.equal(await page.locator('#code').count(), 0);
    const nextPassword = password + 'x';
    await page.fill('#current_password', password);
    await page.fill('#new_password', nextPassword);
    await page.fill('#confirm_password', nextPassword);
    await click(page, '确认修改密码');
    await at(page, '登录');
    assert.equal(await readProfile(page), 401);
    await login(page, temporaryUser, nextPassword);
    await checkDirectory(page, origin, 'password');
    await click(page, '注销账号');
    assert.equal(await page.locator('#code').count(), 0);
    async function remove(current) {
        await page.fill('#current_password', current);
        const result = page.waitForResponse(r => r.url() === origin + account && r.request().method() === 'DELETE');
        await click(page, '确认注销并删除全部录音');
        return (await result).status();
    }
    assert.equal(await remove(password), 400);
    await page.locator('.notice[role=alert]').waitFor();
    assert.equal(await readProfile(page), 'password');
    assert.equal(await remove(nextPassword), 200);
    await page.waitForURL(origin + media);
    await page.locator('#account-result').filter({hasText:'账号已注销'}).waitFor();
    assert.equal(await readProfile(page), 401);
    console.error('Password change, stale password rejection and self-deletion passed');

    await setPolicy(true);
    await register(page, origin, requiredUser);
    await login(page, requiredUser);
    await at(page, '绑定验证器');
    assert.equal(await readProfile(page), 401);
    await bind(page);
    await checkDirectory(page, origin, 'bound');
    console.error('Administrator switch, stale save, reload and mandatory enrollment for new accounts passed');
}
