// Controlled visibility changes and delayed HTTP responses exercise races
// independently from the real Redis-backed portal_browser.mjs suite.
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {createRequire} from 'node:module';
const {chromium} = createRequire(import.meta.url)(process.env.FC_PLAYWRIGHT_MODULE || 'playwright');
const origin = 'https://portal.test';
const account = '/api/v1/karaoke/account';
const users = '/api/v1/media/admin/users';
const paused = new Map();
const errors = [];
const visitor = {available:true, authenticated:false};
const member = {available:true, authenticated:true, scope:'fixture'};
const user = {user_id:'user', username:'演示用户', status:'active', factor_status:'bound'};
let identity = visitor;
let submitted = 0;
function pause(path) {
    let capture;
    const response = new Promise(resolve => { capture = resolve; });
    paused.set(path, capture);
    return response;
}
const browser = await chromium.launch({headless:true, executablePath:process.env.FC_CHROME_EXECUTABLE || undefined});
try {
    const page = await browser.newPage({serviceWorkers:'block'});
    page.setDefaultTimeout(4000);
    await page.addInitScript(() => Object.defineProperty(navigator, 'locks', {value:undefined}));
    page.on('pageerror', error => errors.push(error.message));
    page.on('dialog', dialog => dialog.accept());
    const visibility = hidden => page.evaluate(value => {
        Object.defineProperty(document, 'hidden', {value, configurable:true});
        document.dispatchEvent(new Event('visibilitychange'));
    }, hidden);
    const click = name => page.getByRole('button', {name,exact:true}).click();
    await page.route('**/*', async route => {
        const url = new URL(route.request().url());
        assert.equal(url.origin, origin);
        const path = url.pathname;
        if (paused.has(path)) {
            const resolve = paused.get(path);
            paused.delete(path);
            resolve(route);
            return;
        }
        if (['/auth', '/account', '/admin'].includes(path)) {
            const template = path === '/admin' ? 'admin' : 'portal';
            const html = readFileSync('static/media/' + template + '.html', 'utf8')
                .replace(/\{\{([A-Z]+)_(JS|CSS)_URL\}\}/g, (_, name, kind) => '/' + name.toLowerCase() + '.' + kind.toLowerCase())
                .replace(/\{\{[A-Z_]+\}\}/g, '');
            return route.fulfill({contentType:'text/html; charset=utf-8', body:html});
        }
        if (/^\/(portal|admin|nodes)\.(css|js)$/.test(path)) {
            const style = path.endsWith('.css');
            return route.fulfill({contentType:style ? 'text/css' : 'text/javascript',
                body:readFileSync('static/' + (style ? 'css' : 'js') + path)});
        }
        if (path === account + '/status') return route.fulfill({json:identity});
        if (path === account + '/profile') return route.fulfill({json:{...identity,user}});
        if (path === account + '/flow') return route.fulfill({json:{step:'login', csrf:'temporary'}});
        if (path === account + '/login') {
            submitted++;
            if (submitted < 3) return route.fulfill({status:401, json:{detail:'验证失败'},
                headers:submitted === 1 ? {'X-Captcha-Required':'0'} : {'X-Public-Flow-Expired':'1'}});
            if (submitted === 3) return route.fulfill({status:403,json:{detail:'请求校验失败'}});
            return route.fulfill({json:{step:'bind', csrf:'next', secret:'fixture',
                qr:'data:image/png;base64,', expires_at:new Date(Date.now() + 60000).toISOString()}});
        }
        if (path === account + '/verify') {
            identity = member;
            return route.fulfill({json:{step:'complete',scope:member.scope,recovery_codes:['fixture-once']}});
        }
        if (path === users) return route.fulfill({json:{items:[user],pagination:{page:1,pages:1,total:1}}});
        return route.fulfill({json:{credential_kind:'persistent',entries:[],items:[],pagination:{page:1,pages:1,total:0}}});
    });
    async function login() {
        await page.fill('#username', user.username);
        await page.fill('#password', 'fixture');
        await click('登录');
    }
    for (const endpoint of ['/status','/flow']) {
        const waiting = pause(account + endpoint);
        await page.goto(origin + '/auth');
        const blocked = await waiting;
        await visibility(true);
        await blocked.abort('timedout');
        await page.getByRole('button', {name:'重试', exact:true}).waitFor();
        await visibility(false);
        await page.waitForSelector('#username');
        assert.equal(submitted, 0, 'returning from a hidden failed read only repeats bootstrap GETs');
    }
    const delayedFlow = pause(account + '/flow');
    await page.goto(origin + '/auth');
    const superseded = await delayedFlow;
    await visibility(true);
    await visibility(false);
    await page.waitForSelector('#username');
    await superseded.fulfill({status:503,json:{}});
    assert.ok(await page.locator('#username').isEditable());
    await page.goto(origin + '/auth');
    await login();
    await page.locator('.notice[role=alert]').waitFor();
    await login();
    await click('重试');
    await page.waitForSelector('#username');
    assert.equal(submitted, 2, 'retry may not replay credentials');
    await login();
    await click('重试');
    await page.waitForSelector('#username');
    assert.equal(submitted, 3, 'a pre-session change must never replay a write on browsers without Web Locks');
    await login();
    await page.fill('#code', '000000');
    await click('确认绑定');
    await page.waitForSelector('.codes');
    await visibility(true);
    assert.ok(!(await page.content()).includes('fixture-once'));
    const restore = pause(account + '/status');
    await visibility(false);
    assert.ok(!(await page.content()).includes('fixture-once'));
    await (await restore).fulfill({status:503,json:{}});
    await click('重试');
    await page.waitForSelector('.codes');
    identity = visitor;
    await visibility(true);
    await visibility(false);
    await page.waitForSelector('#username');
    assert.ok(!(await page.content()).includes('fixture-once'));

    identity = member;
    const profile = pause(account + '/profile');
    await page.goto(origin + '/account');
    const staleProfile = await profile;
    await visibility(true);
    const status = pause(account + '/status');
    await visibility(false);
    const resumed = await status;
    await staleProfile.fulfill({json:{...member,user}});
    assert.ok(!(await page.content()).includes(user.username));
    await resumed.fulfill({json:member});
    await page.waitForSelector('dd');
    await visibility(true);
    assert.ok(!(await page.content()).includes(user.username));
    const late = pause(account + '/status');
    await visibility(false);
    const old = await late;
    await visibility(true);
    const fresh = pause(account + '/status');
    await visibility(false);
    const current = await fresh;
    await old.fulfill({json:member});
    await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
    assert.ok(!(await page.content()).includes(user.username));
    await current.fulfill({json:member});
    await page.waitForSelector('dd');

    for (const action of ['修改密码', '更换验证器', '重新生成恢复码', '注销账号']) {
        await click(action);
        assert.ok(await page.locator('#code').isVisible());
        await click('取消');
    }
    user.factor_status = 'password';
    await page.context().addCookies([{url:origin, name:'__Host-karaoke_csrf', value:'session', secure:true}]);
    await page.reload();
    await page.getByText('未绑定（可选）', {exact:true}).waitFor();
    assert.equal(await page.getByRole('button', {name:/重新生成恢复码|更换验证器/}).count(), 0);
    for (const [action, submit, path] of [['修改密码', '确认修改密码', '/password'], ['注销账号', '确认注销并删除全部录音', '']]) {
        await click(action);
        await page.fill('#current_password', 'incorrect');
        assert.equal(await page.locator('#code').count(), 0);
        if (path) {
            await page.fill('#new_password', 'New-Fixture1');
            await page.fill('#confirm_password', 'New-Fixture1');
        }
        const attempt = pause(account + path);
        await click(submit);
        const denied = await attempt;
        assert.equal(denied.request().method(), path ? 'POST' : 'DELETE');
        assert.equal(denied.request().headers()['x-karaoke-csrf'], 'session');
        assert.ok(!Object.hasOwn(denied.request().postDataJSON(), 'code'));
        await denied.fulfill({status:400, json:{detail:'当前密码不正确'}});
        await page.locator('.notice[role=alert]').waitFor();
        assert.equal(await page.inputValue('#current_password'), '');
        await click('取消');
    }
    await click('启用两步验证');
    await page.fill('#current_password', 'fixture');
    const enrolling = pause(account + '/rebind');
    await click('确认启用两步验证');
    const setup = await enrolling;
    assert.equal(setup.request().headers()['x-karaoke-csrf'], 'session');
    assert.deepEqual(Object.keys(setup.request().postDataJSON()), ['current_password']);
    await setup.fulfill({json:{step:'rebind', csrf:'proof', secret:'fixture',
        qr:'data:image/png;base64,', expires_at:new Date(Date.now() + 60000).toISOString()}});
    await page.fill('#code', '000000');
    const enrollingProof = pause(account + '/verify');
    await click('确认绑定');
    const proof = await enrollingProof;
    assert.equal(proof.request().headers()['x-karaoke-csrf'], 'proof');
    assert.deepEqual(Object.keys(proof.request().postDataJSON()), ['code']);
    user.factor_status = 'bound';
    identity = visitor;
    await proof.fulfill({json:{step:'login', recovery_codes:['fixture-only']}});
    await page.waitForSelector('.codes');
    await click('我已保存，继续');
    await page.waitForSelector('#username');
    assert.ok(!(await page.content()).includes('fixture-only'));

    await page.goto(origin + '/admin');
    await page.click('#usersPanel .module-heading');
    await click('协助重绑');
    await page.fill('#userOperation textarea', 'Fixture');
    await page.check('#userOperation input');
    const grant = pause(users + '/user');
    await click('确认协助重绑');
    const delayed = await grant;
    await visibility(true);
    await visibility(false);
    await click('强制下线');
    await delayed.fulfill({json:{grant:'fixture-grant',expires_in:60}});
    await page.locator('#usersSummary').filter({hasText:'授权未显示'}).waitFor();
    assert.ok(!(await page.content()).includes('fixture-grant'));
    assert.ok((await page.locator('#userOperationTitle').innerText()).includes('强制下线'));
    assert.deepEqual(errors, []);
    console.log('Expired flow, hidden profile, password-only enrollment, recovery codes and abandoned grant passed');
} finally { await browser.close(); }
