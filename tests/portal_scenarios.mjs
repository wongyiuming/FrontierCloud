// Additional TestPortalInChromium scenarios. The parent fixture supplies
// two loopback HTTPS origins, an isolated browser and disposable account data.
import assert from 'node:assert/strict';
import {randomBytes} from 'node:crypto';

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

    for (const theme of ['christmas','spring']) {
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

export async function checkDeletion(page, origin, themed, {password, account, captcha, code, scan}) {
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
    assert.equal(await page.evaluate(() => window.deletionStatus), 'deleted');
    assert.equal(await page.evaluate(() => sessionStorage.getItem('fc:account:receipt')), null);
    await page.locator('#account-result').filter({hasText: '账号已注销'}).waitFor();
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
