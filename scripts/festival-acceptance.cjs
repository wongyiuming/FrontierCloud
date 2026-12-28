// Isolated renderer acceptance. No release endpoint or actual account is used.
// The real portal and its decoration receive small deterministic API fixtures.
'use strict';
const assert = require('node:assert/strict');
const fs = require('node:fs');
const http = require('node:http');
const {createHash} = require('node:crypto');
const path = require('node:path');
const {chromium, firefox} = require('playwright');
const gecko = process.argv.includes('--firefox');
const display = process.argv.includes('--display');
const root = path.resolve(__dirname, '..');
const destination = path.resolve(process.argv[2] || '.cache/scene/evidence');
const content = name => fs.readFileSync(path.join(root, name));
const version = data => createHash('sha256').update(data).digest('hex').slice(0, 16);
const manifest = content('static/festival/manifest.json');
const {files} = JSON.parse(manifest);
const rendererPath = '/api/v1/media/festival-renderer';
const base = '/api/v1/karaoke/account/';
const sizes = { desktop:[1920,1080], mobile:[390,844], keyboard:[390,449], wide:[2560,1080], screen:[3840,2160] };
const mime = { js:'text/javascript', wasm:'application/wasm', css:'text/css', webp:'image/webp', json:'application/json' };
const script = '<script defer src="/static/festival/portal.js?v=' + files['portal.js'].slice(0,16) +
    '" data-version="' + version(manifest) + '" data-revision="1"></script>';
let enabled = true, stage = 'login', fault = '', activity = [], pending, decline;
const log = [];
const account = {username:'Demo',created_at:'2026-01-01T06:00Z',last_login_at:'2026-02-02T07:00Z',
    factor_status:'bound',used_bytes:1048576,quota_bytes:104857600};
const server = http.createServer((request,response)=>{
    const url = new URL(request.url, 'http://localhost');
    const route = url.pathname;
    const send = (type, data) => {
        response.setHeader('Content-Type',type);
        response.end(data);
    };
    const json = data => send('application/json',JSON.stringify(data));
    activity.push(route);
    response.setHeader('Cache-Control','no-store');
    if (['/auth','/auth/register','/auth/2fa','/account','/auth/recover'].includes(route)){
        const html = content('static/media/portal.html').toString('utf8')
            .replace('{{PORTAL_CSS_URL}}','/static/css/portal.css')
            .replace('{{PORTAL_JS_URL}}','/static/js/portal.js')
            .replace('{{PORTAL_RETURN_URL}}','/api/v1/media')
            .replace('{{PORTAL_SCENE}}',enabled ? script : '');
        const policy = "default-src 'self'; script-src 'self'" + (enabled ? " 'wasm-unsafe-eval'" : '') +
            "; worker-src 'self'; object-src 'none'; img-src 'self' data:";
        response.setHeader('Content-Security-Policy',policy);
        return send('text/html; charset=utf-8',html);
    }
    if(route===rendererPath) {
        assert(!request.headers.cookie);
        if(fault==='authority') return response.writeHead(503).end();
        return json({enabled,revision:enabled?1:2});
    }
    if(route===base+'status' && fault==='login-status'){
        decline=()=>response.writeHead(503,{'Content-Type':'application/json'}).end('{}');
        return;
    }
    if(route===base+'status') return json({authenticated:stage==='account',scope:'demo'});
    if(route===base+'profile') return json({user:account,scope:'demo'});
    if(route===base+'flow') return json({step:stage==='verify'?'verify':'login',
        csrf:'demo',expires_at:new Date(Date.now()+300000).toISOString()});
    if(route===base+'captcha') return json({challenge:'demo',image_url:'/example.svg',audio_url:'/unused'});
    if(route==='/example.svg') return send('image/svg+xml','<svg xmlns="http://www.w3.org/2000/svg" width="120" height="42"><text x="15" y="28" fill="black" font-size="19">SAMPLE</text></svg>');
    if(route==='/api/v1/media/brand/logo/entertainment') return send('image/webp', content('static/brand/frontier-entertainment.webp'));
    if(route==='/static/css/portal.css'||route==='/static/js/portal.js') return send(mime[route.split('.').at(-1)],content(route));
    if(enabled && /^\/static\/festival\/[a-z]+\.[a-z]+$/.test(route)){
        const name = route.split('/').at(-1);
        if(!files[name] && name!=='manifest.json') return response.writeHead(404).end();
        const data = content(route);
        if(url.search!=='?v='+version(data)) return response.writeHead(409).end();
        if(name==='render.js'&&fault==='bridge') return response.writeHead(503).end();
        if(name.endsWith('.webp')&&fault==='all-graphics') return response.writeHead(503).end();
        if(name.endsWith('.wasm')){
            if(fault==='wasm'||fault==='all-graphics') return response.writeHead(503).end();
            if(fault==='pending'){
                pending = {aborted:false};
                const waiter = pending;
                response.on('close',()=>{waiter.aborted=true;});
                return;
            }
        }
        if(name==='worker.js') response.setHeader('Content-Security-Policy', "default-src 'none'; script-src 'self' 'wasm-unsafe-eval'; connect-src 'self'");
        response.setHeader('Cache-Control','public, max-age=3600, immutable');
        return send(mime[name.split('.').at(-1)],data);
    }
    response.writeHead(404).end();
});
const sleep = ms => new Promise(resolve=>setTimeout(resolve,ms));
function record(test,data) {
    log.push({test,...data});
    fs.writeFileSync(path.join(destination,display?'display.json':'acceptance.json'),JSON.stringify(log,null,2));
    console.log(test);
}

async function run(){
    fs.mkdirSync(destination,{recursive:true});
    const browser = gecko ? await firefox.launch() :
        await chromium.launch({executablePath:process.env.EDGE || undefined,args:['--enable-unsafe-swiftshader']});
    const origin = 'http://127.0.0.1:' + server.address().port;
    const errors = [];
    try{
        const page = await browser.newPage();
        page.setDefaultTimeout(30000);
        page.on('pageerror',err=>errors.push(err.message));
        await page.addInitScript(()=>{
            window.probes = {workers:0,webgl:0,keys:0};
            const previous = HTMLCanvasElement.prototype.getContext;
            HTMLCanvasElement.prototype.getContext = function(type,...args){
                if(type==='webgl2'){
                    window.probes.webgl++;
                    if(sessionStorage.noGPU) return null;
                }
                return previous.call(this,type,...args);
            };
            const Worker = window.Worker;
            if(sessionStorage.noWorker) window.Worker = undefined;
            else window.Worker = class extends Worker {
                constructor(...args){super(...args);window.probes.workers++;}
                postMessage(message,...args){
                    if(message.view) window.stacked=message.view.stacked;
                    super.postMessage(message,...args);
                }
            };
            if(sessionStorage.noFullscreen) Element.prototype.requestFullscreen=()=>Promise.reject(new Error('not allowed'));
            addEventListener('keydown',()=>window.probes.keys++);
        });
        const scene = page.locator('#portal-scene');
        const click = async key => {
            // Keyboard interaction reveals controls after the three-second timeout.
            if (await page.locator('html[data-dinner]').count()) await page.keyboard.press('Shift');
            await page.locator('[data-action="'+key+'"]').click();
        };
        const report = () => scene.evaluate(el=>({...el.dataset}));
        const render = async () => {
            await scene.locator('canvas.painted').waitFor();
            await sleep(3700);
        };
        const settle = () => page.waitForFunction(()=>document.getElementById('portal-title')&&window.frontierPortal);
        const visit = async (step, size='desktop')=>{
            stage = step;
            const [width,height]=sizes[size];
            await page.setViewportSize({width,height});
            const dest = {login:'/auth',register:'/auth/register',verify:'/auth/2fa',account:'/account',recover:'/auth/recover'}[step];
            await page.goto(origin+dest);
            await settle();
            if(enabled && fault!=='all-graphics') await page.locator('#portal-tools [data-action=spring]').waitFor();
        };
        const capture = async file=> {
            const overflow = await page.evaluate(()=>document.documentElement.scrollWidth>innerWidth);
            assert.equal(overflow,false,'overflow in '+file);
            await page.screenshot({path:path.join(destination,file+'.png')});
        };
        async function checkDisabled(kind) {
            activity = [];
            enabled = false;
            await visit('login');
            await sleep(650);
            const requests = await page.evaluate(()=>performance.getEntriesByType('resource').map(x=>new URL(x.name).pathname));
            assert.equal(requests.filter(x=>x.includes('/festival')).length,0);
            assert.equal(await page.locator('canvas, #portal-tools button').count(),0);
            assert(!activity.some(path=>path.includes('/festival')));
            const probes = await page.evaluate(()=>probes);
            assert.equal(probes.workers,0);
            assert.equal(probes.webgl,0);
            record(kind,{requests,probes});
        }
        record('environment',{engine:gecko?'firefox':'chromium',browser:browser.version(),inputs:'synthetic',manifest:version(manifest)});
        if (display) {
            // Open directly at each display size. A slow software compositor can
            // still be showing the previous size during the resize stress test.
            enabled=false;
            await page.goto(origin+'/auth');
            enabled=true;
            for (const theme of ['christmas','spring']) {
                for (const size of ['wide','screen']) {
                    await page.evaluate(value=>localStorage.setItem('portal.festival.theme',value),theme);
                    await visit('login',size);
                    await render();
                    await click('dinner');
                    assert.equal(await page.locator('[data-action=quality]').count(), 0);
                    await page.locator('html[data-scene-idle]').waitFor({state:'attached'});
                    const expected=sizes[size].join('x');
                    const stats=await report();
                    assert.equal(stats.resolution,expected);
                    assert.equal(stats.engine,'worker');
                    assert.equal(await page.locator('input,#portal-panel').count(),0);
                    let prior, changes=0;
                    for(let attempt=0;attempt<10 && changes<2;attempt++){
                        await sleep(2400);
                        const next=version(await page.screenshot());
                        if(prior && prior!==next)changes++;
                        prior=next;
                    }
                    assert.equal(changes,2);
                    await capture(theme+'-'+size);
                    record(theme+'-'+size,{...stats,changes});
                    await click('dinner');
                    await page.locator('input[name=username]').waitFor();
                }
            }
            assert.deepEqual(errors,[]);
            record('complete',{passed:true});
            return;
        }
        await checkDisabled('disabled-cold');
        await capture('light-login');
        enabled=true;
        if (gecko) {
            // Headless Firefox can expose the canvas APIs without a usable GPU.
            // Both its native outcome and its reduced-motion path are recorded.
            for(const theme of ['christmas','spring']){
                await page.evaluate(value=>localStorage.setItem('portal.festival.theme',value),theme);
                await visit('login');
                await page.waitForFunction(()=>document.querySelector('canvas.painted') ||
                    document.querySelector('[data-action=pause]')?.textContent==='重试动画');
                await scene.locator('img').evaluate(el=>el.decode());
                await sleep(600);
                const field=page.locator('input[name=username]');
                await field.fill('demo');
                assert.equal(await field.inputValue(),'demo');
                await capture(theme+'-login');
                record(theme+'-login',await report());
                await click('dinner');
                assert.equal(await page.locator('input,#portal-panel').count(),0);
                await click('dinner');
                await field.waitFor();
                await page.emulateMedia({reducedMotion:'reduce'});
                await visit('register','mobile');
                await scene.locator('img').evaluate(el=>el.decode());
                assert.equal(await page.locator('canvas').count(),0);
                await capture(theme+'-register');
                record(theme+'-reduced-motion',await report());
                await page.emulateMedia({reducedMotion:'no-preference'});
            }
            await checkDisabled('disabled-hot');
            assert.deepEqual(errors,[]);
            record('complete',{passed:true});
            return;
        }
        for(const theme of ['christmas','spring']){
            await page.evaluate(value=>localStorage.setItem('portal.festival.theme',value),theme);
            fault='login-status';
            await page.setViewportSize({width:1920,height:1080});
            await page.goto(origin+'/auth');
            await page.locator('#portal > [role=status]').waitFor();
            await scene.locator('img').evaluate(img=>img.decode());
            assert.equal(await scene.locator('canvas').count(),0);
            assert.equal(await page.evaluate(()=>probes.workers),0);
            await capture(theme+'-loading');
            decline();
            await settle();
            assert.equal(await page.locator('#portal-panel .primary').innerText(),'重试');
            await render();
            await capture(theme+'-error');
            fault='';
            await page.locator('#portal-panel .primary').click();
            await page.locator('input[name=username]').waitFor();
            record(theme+'-loading-and-retry',{loginRecovered:true});
            for(const step of ['login','register','verify','account','recover']){
                activity=[];
                await visit(step);
                await render();
                assert.equal(await page.locator('html').getAttribute('data-theme'),theme);
                assert(!activity.some(name=>name.includes(theme==='spring'?'christmas.':'spring.')));
                const title = {login:'登录前沿娱乐',register:'创建账号',verify:'两步验证',account:'个人中心',recover:'找回账号'}[step];
                assert.equal(await page.locator('#portal-title').innerText(),title);
                if(step==='verify')assert(await page.locator('[data-action=dinner]').isHidden());
                if(step==='account')assert(await page.locator('#portal-panel').getByText(account.username).isVisible());
                await capture(theme+'-'+step);
                record(theme+'-'+step,await report());
            }
            await visit('login');
            await render();
            assert.equal(await page.evaluate(()=>window.stacked),false);
            await page.setViewportSize({width:700,height:700});
            await page.waitForFunction(()=>document.querySelector('#portal-scene').dataset.resolution==='700x700');
            assert.equal(await page.evaluate(()=>window.stacked),true);
            // The first resize report can precede compositing the new canvas.
            const frames=Number((await report()).frames);
            await page.waitForFunction(start=>Number(document.querySelector('#portal-scene').dataset.frames)>start,frames);
            await capture(theme+'-square');
            record(theme+'-stacked',await report());
            await visit('login','mobile');
            await render();
            await capture(theme+'-mobile');
            await page.locator('input[name=username]').focus();
            await page.setViewportSize({width:390,height:449});
            await page.locator('button[type=submit]').scrollIntoViewIfNeeded();
            await capture(theme+'-keyboard');
            await click('dinner');
            await click('pause');
            await sleep(500);
            assert.equal(await page.locator('[data-action=pause]').textContent(),'继续动画');
            await click('pause');
            assert.equal(await page.locator('[data-action=quality]').count(),0);
            for(const [label,width,height] of [['portrait',390,844],['wide',2560,1080],['portrait-uhd',2160,3840],['screen',3840,2160]]){
                await page.setViewportSize({width,height});
                await page.waitForFunction(size=>document.querySelector('#portal-scene').dataset.resolution===size,
                    width+'x'+height);
                await sleep(label==='screen'?13500:5000);
                await capture(theme+'-'+label);
                record(theme+'-'+label+'-resolution',await report());
                assert.equal(await page.locator('input').count(),0);
                assert.equal(await page.locator('#portal-tools').evaluate(el=>getComputedStyle(el).opacity),'0');
            }
            assert.equal(await page.locator('input').count(),0);
            record(theme+'-screen',await page.evaluate(()=>({
                width:document.querySelector('canvas').clientWidth,
                height:document.querySelector('canvas').clientHeight,
                visibleTools: getComputedStyle(document.querySelector('#portal-tools')).opacity,
                resolution:document.querySelector('#portal-scene').dataset.resolution,
            })));
            await page.keyboard.press('Escape');
            assert.equal(await page.locator('input').count(),0);
            await click('dinner');
            await page.locator('input[name=username]').waitFor();
        }
        await page.evaluate(()=>window.dispatchEvent(new PageTransitionEvent('pagehide',{persisted:true})));
        assert.equal(await scene.isVisible(),false);
        enabled=false;
        await page.evaluate(()=>window.dispatchEvent(new PageTransitionEvent('pageshow',{persisted:true})));
        await page.locator('html:not([data-theme])').waitFor();
        assert.equal(await page.locator('canvas, #portal-tools button').count(),0);
        record('persisted-page-events',{canvas:false});
        await checkDisabled('disabled-hot');
        enabled=true;
        await visit('login');
        await render();
        const input = page.locator('input[name=username]');
        await input.fill('synthetic');
        for(const name of ['christmas','spring','christmas','spring']) await click(name);
        await render();
        assert.equal(await input.inputValue(),'synthetic');
        assert.equal(await scene.locator('canvas').count(),1);
        await input.focus();
        enabled=false;
        const disabledAt=Date.now();
        await page.locator('html:not([data-theme])').waitFor();
        assert(Date.now()-disabledAt<=30000);
        assert.equal(await page.locator('canvas, #portal-tools button').count(),0);
        assert.equal(await input.inputValue(),'synthetic');
        assert(await input.evaluate(el=>document.activeElement===el));
        record('switch-preserves-focus',{shutdownMs:Date.now()-disabledAt});
        enabled=true;
        const session = await page.context().newCDPSession(page);
        await session.send('Network.clearBrowserCache');
        await page.emulateMedia({reducedMotion:'reduce'});
        activity=[];
        await visit('register');
        await scene.locator('img').waitFor();
        assert.equal(await page.locator('canvas').count(),0);
        assert.equal(activity.filter(x=>x.includes('.wasm')).length,0);
        await capture('reduced-still');
        record('reduced-motion',{requests:activity.filter(x=>x.includes('/festival'))});
        await page.emulateMedia({reducedMotion:'no-preference'});
        await render();
        await page.evaluate(()=>{sessionStorage.noWorker='1';});
        activity=[];
        fault='bridge';
        await visit('login');
        await page.waitForFunction(()=>document.querySelector('[data-action=pause]')?.textContent==='重试动画');
        assert.equal(await page.locator('canvas').count(),0);
        await input.fill('Demo');
        fault='';
        await click('pause');
        await render();
        assert.equal(await input.inputValue(),'Demo');
        assert.equal(activity.filter(x=>x.endsWith('/render.js')).length,2);
        assert.equal(await page.locator('script[src*="/render.js"]').count(),1);
        assert.equal(await page.locator('canvas').count(),1);
        record('bridge-retry',await report());
        assert.equal((await report()).engine,'main');
        await page.evaluate(()=>{
            window.loss = document.querySelector('canvas').getContext('webgl2').getExtension('WEBGL_lose_context');
            window.loss.loseContext();
        });
        await page.locator('#portal-scene[data-engine=still]').waitFor();
        assert.equal(await page.locator('canvas.painted').count(),0);
        assert(await input.isEditable());
        record('worker-unavailable-and-context-loss',await report());
        await page.evaluate(()=>window.loss.restoreContext());
        await render();
        assert.equal((await report()).engine,'main');
        assert.equal(await page.locator('canvas').count(),1);
        record('context-restored',await report());
        await page.evaluate(()=>{sessionStorage.noGPU='1';});
        await visit('login');
        await page.waitForFunction(()=>!document.querySelector('canvas') && document.querySelector('[data-action=pause]')?.textContent==='重试动画');
        assert.equal((await report()).engine,'still');
        assert.equal(await page.locator('canvas').count(),0);
        assert(await input.isEditable());
        record('no-gpu',await report());
        await page.evaluate(()=>{sessionStorage.clear();sessionStorage.noFullscreen='1';});
        fault='wasm';
        enabled=false;
        await checkDisabled('no-assets');
        enabled=true;
        await page.context().clearCookies();
        await session.send('Network.clearBrowserCache');
        activity=[];
        await visit('login');
        await page.waitForFunction(()=>!document.querySelector('canvas') && document.querySelector('[data-action=pause]')?.textContent==='重试动画');
        assert.equal((await report()).engine,'still');
        assert.equal(await page.locator('canvas').count(),0);
        assert(activity.some(x=>x.endsWith('.wasm')));
        assert(await input.isEditable());
        record('wasm-failure',{requests:activity.filter(x=>x.endsWith('.wasm'))});
        fault='all-graphics';
        await session.send('Network.clearBrowserCache');
        await visit('login');
        await page.waitForFunction(()=>performance.getEntriesByType('resource').some(x=>x.name.includes('spring.webp')));
        await page.locator('html:not([data-theme])').waitFor();
        assert.equal(await page.locator('canvas, #portal-tools button').count(),0);
        assert(await input.isEditable());
        record('wasm-and-still-failure',{light:true});
        fault='';
        await visit('account');
        await render();
        await click('dinner');
        await sleep(700);
        assert.equal(await page.locator('input, #portal-panel').count(),0);
        assert.equal(await page.evaluate(()=>!!document.fullscreenElement),false);
        for (const key of ['Enter','Space']) {
            await page.locator('[data-action=dinner]').focus();
            await page.locator('html[data-scene-idle]').waitFor({state:'attached'});
            await page.keyboard.press(key);
            await page.locator('html[data-dinner]:not([data-scene-idle])').waitFor({state:'attached'});
            assert.equal(await page.locator('#portal-panel,input').count(),0);
            assert(!(await page.locator('body').innerText()).includes(account.username));
        }
        record('idle-keys-preserve-privacy',{passed:true});
        const now=Date.now();
        fault='authority';
        await page.locator('#portal-tools button:not([data-action])').waitFor({timeout:62000});
        assert.equal(await page.locator('input,#portal-panel,canvas').count(),0);
        assert(Date.now()-now<=60000);
        record('fullscreen-denied-authority-failure',{shutdownMs:Date.now()-now});
        fault='pending';
        await session.send('Network.clearBrowserCache');
        await visit('login');
        for(let i=0;i<20&&!pending;i++) await sleep(200);
        assert(pending);
        enabled=false;
        const disabling=Date.now();
        await page.locator('html:not([data-theme])').waitFor();
        await sleep(800);
        assert.equal(await page.locator('canvas').count(),0);
        assert(pending.aborted);
        assert(Date.now()-disabling<=30000);
        record('wasm-download-cancellation',{shutdownMs:Date.now()-disabling});
        assert.deepEqual(errors,[]);
        record('complete',{passed:true});
    }finally{await browser.close();}
}
server.listen(0,'127.0.0.1',()=>run().catch(error=>{console.error(error);process.exitCode=1;}).finally(()=>server.close()));
