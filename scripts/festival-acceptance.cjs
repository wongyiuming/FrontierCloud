// Isolated renderer acceptance. No release endpoint or actual account is used.
// The real portal and its decoration receive small deterministic API fixtures.
'use strict';
const assert = require('node:assert/strict');
const fs = require('node:fs');
const http = require('node:http');
const {createHash,randomBytes} = require('node:crypto');
const path = require('node:path');
const {chromium, firefox} = require('playwright');
const gecko = process.argv.includes('--firefox');
const display = process.argv.includes('--display');
const root = path.resolve(__dirname, '..');
const destination = path.resolve(process.argv[2] || '.cache/scene/evidence');
const snapshot = new Map();
function content(name) {
    const file = path.join(root, name);
    if (!snapshot.has(file)) snapshot.set(file,fs.readFileSync(file));
    return snapshot.get(file);
}
const digest = data => createHash('sha256').update(data).digest('hex');
const version = data => digest(data).slice(0,16);
const manifest = content('static/festival/manifest.json');
const {version:manifestVersion,files} = JSON.parse(manifest);
assert.equal(manifestVersion,2,'Rebuild the optional renderer before acceptance');
for(const [name, hash] of Object.entries(files)) {
    assert(/^[a-z]+\.(js|wasm|css|webp)$/.test(name));
    const data = content('static/festival/'+name);
    assert(data.length > 0 && data.length <= 8388608);
    assert.equal(digest(data),hash,name+' does not match the manifest');
}
const rendererPath = '/api/v1/media/festival-renderer';
const base = '/api/v1/karaoke/account/';
const sizes = { desktop:[1920,1080], mobile:[390,844], keyboard:[390,449], wide:[2560,1080], screen:[3840,2160] };
const mime = { js:'text/javascript', wasm:'application/wasm', css:'text/css', webp:'image/webp', json:'application/json' };
const assets = {
    PORTAL_JS_URL:'/static/js/portal.js', MUSIC_PROGRESS_JS_URL:'/static/js/music-progress.js',
    MUSIC_RESUME_JS_URL:'/static/js/music-resume.js', MUSIC_RESUME_CSS_URL:'/static/css/music-resume.css',
};
let enabled = true, revision = 1, preparing = false, stage = 'login', fault = '', activity = [], pending, decline;
let cutBefore = '';
function choose(next) {
    if (next !== enabled) revision++;
    enabled = next;
    preparing = false;
}
function state() {
    const trusted = fault !== 'unknown';
    const ready = trusted && enabled && fault !== 'assets-not-ready';
    return {trusted, enabled:trusted?enabled:null, preparing, revision:trusted?revision:null,
        assets_ready:ready, version:ready?digest(manifest):''};
}

// Keep the two local browser harnesses on the same portal template, nonce
// handling, public contract and immutable asset URLs as the HTTP fixture.
const themes = ['christmas','spring','ice','courtyard'];
function portal(response,theme=new Date().getMonth()===11?'christmas':'spring') {
    assert(themes.includes(theme));
    const nonce = randomBytes(32).toString('base64').replace(/=+$/,'');
    const s = state();
    const mode = !s.trusted?'unknown':s.preparing?'preparing':s.enabled?'on':'off';
    const template = content('static/media/portal.html').toString('utf8')
        .replace(/<script defer src="\{\{([A-Z_]+)\}\}">/g,(tag,key)=>{
            const sri = createHash('sha256').update(content(assets[key])).digest('base64');
            return tag.replace('<script defer','<script defer integrity="sha256-'+sri+'"');
        })
        .replace(/<script(?=[ >])/g,'<script nonce="'+nonce+'"');
    const substitutions = {
        PORTAL_STYLE:content('static/css/portal.css').toString('utf8'),
        PORTAL_SHELL:content('static/js/portal-shell.js').toString('utf8'),
        PORTAL_NONCE:nonce, PORTAL_RETURN_URL:'/api/v1/media',
        PORTAL_BRAND:content('static/brand/frontier-entertainment.webp').toString('base64'),
        PORTAL_MODE:mode, PORTAL_REVISION:s.revision??'', PORTAL_THEME:theme,
        PORTAL_THEME_ATTR:mode==='off'?'':'data-theme="'+theme+'"',
        PORTAL_SPRING:content('static/media/portal-spring.webp').toString('base64'),
        PORTAL_ICE:content('static/media/portal-ice.webp').toString('base64'),
        PORTAL_COURTYARD:content('static/media/portal-courtyard.webp').toString('base64'),
        PORTAL_CHRISTMAS:content('static/media/portal-christmas.webp').toString('base64'),
    };
    const html = template.replace(/\{\{([A-Z_]+)\}\}/g, (_,key)=>{
        if (assets[key]) return assets[key]+'?v='+version(content(assets[key]));
        assert(Object.hasOwn(substitutions,key),'Missing placeholder '+key);
        return substitutions[key];
    });
    response.setHeader('Content-Security-Policy',"default-src 'self'; script-src 'self' 'nonce-"+nonce+
        "' 'wasm-unsafe-eval'; script-src-attr 'none'; style-src 'self' 'nonce-"+nonce+
        "'; connect-src 'self' https:; media-src 'self' blob: https:; img-src 'self' data: blob: https:; "+
        "font-src 'self' data:; worker-src 'self' blob:; object-src 'none'; base-uri 'none'; frame-src 'none'; "+
        "frame-ancestors 'none'; form-action 'self'");
    response.setHeader('Referrer-Policy','no-referrer');
    response.setHeader('X-Fc-Portal','2');
    response.setHeader('Content-Type','text/html; charset=utf-8');
    if (cutBefore) {
        const split = html.indexOf(cutBefore);
        assert(split > 0, 'Missing chunk boundary '+cutBefore);
        response.write(html.slice(0,split));
        setTimeout(()=>response.end(html.slice(split)),650);
        return;
    }
    response.end(html);
}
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
        return portal(response);
    }
    if(route===rendererPath) {
        assert(!request.headers.cookie);
        response.setHeader('X-Fc-Portal','2');
        if(fault==='authority') return response.writeHead(503).end();
        if(fault==='invalid') return json({enabled:false});
        if(fault==='stale-off') return json({...state(),enabled:false,revision:revision-1,assets_ready:false,version:''});
        if(fault==='timeout') return;
        return json(state());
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
    if(Object.values(assets).includes(route)){
        const body = content(route);
        if(url.search!=='?v='+version(body)) return response.writeHead(404).end();
        return send(mime[route.split('.').at(-1)],body);
    }
    if(state().assets_ready && /^\/static\/festival\/[a-z]+\.[a-z]+$/.test(route)){
        const name = route.split('/').at(-1);
        if(!files[name] && name!=='manifest.json') return response.writeHead(404).end();
        const data = content(route);
        if(url.search!=='?v='+version(data)) return response.writeHead(404).end();
        if(name==='manifest.json'&&fault==='manifest') return send(mime.json,JSON.stringify({version:manifestVersion,files:{}}));
        if(name===fault) return response.writeHead(503).end();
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
        if(name==='worker.js') response.setHeader('Content-Security-Policy', "default-src 'none'; script-src 'self' 'wasm-unsafe-eval'; connect-src 'self'; worker-src 'self'; object-src 'none'; base-uri 'none'");
        response.setHeader('Cache-Control','public, max-age=31536000, immutable');
        return send(mime[name.split('.').at(-1)],data);
    }
    response.writeHead(404).end();
});
const sleep = ms => new Promise(resolve=>setTimeout(resolve,ms));
function record(test,data) {
    const checkedAt = new Date(Date.now()+8*3600000).toISOString().replace('Z','+08:00');
    log.push({test,checkedAt,...data});
    fs.writeFileSync(path.join(destination,display?'display.json':'acceptance.json'),JSON.stringify(log,null,2));
    console.log(test);
}

// The DOM probe runs from document creation. It records neither credentials nor
// text. These observations complement compositor captures and cannot measure
// old operating-system snapshots or guarantee a physical display's output.
function observePortal() {
    const trace = window.portalTrace = {frames:0, light:0, noScene:0, unstyled:0, privateDuringDinner:0, maxGapMs:0, transitions:[]};
    let previous, last;
    function sample(now) {
        requestAnimationFrame(sample);
        const root = document.documentElement;
        if (!root || !document.getElementById('portal')) return;
        trace.frames++;
        if (previous) trace.maxGapMs = Math.max(trace.maxGapMs,now-previous);
        previous = now;
        const {mode,theme,revision} = root.dataset;
        const panel = document.querySelector('#portal-panel, #portal .portal-status');
        const picture = document.getElementById('still-' + theme);
        const scene = document.getElementById('portal-scene');
        const posted = root.hasAttribute('data-dinner') ?
            getComputedStyle(root).backgroundImage !== 'none' :
            !!(picture?.clientWidth && picture.clientHeight && picture.complete && picture.naturalWidth && picture.naturalHeight);
        const painted = !!scene?.querySelector('canvas.painted');
        const styled = !!getComputedStyle(root).getPropertyValue('--glass') &&
            (!panel || getComputedStyle(panel).backgroundImage !== 'none');
        if (!theme || mode==='off') trace.light++;
        if (!posted && !painted) trace.noScene++;
        if (!styled) trace.unstyled++;
        if (root.hasAttribute('data-dinner') && document.querySelector('#portal-panel,input,dialog[open],audio,video')) {
            trace.privateDuringDinner++;
        }
        if (!trace.interactive && document.querySelector('input:enabled, #portal-panel button:enabled')?.clientWidth) trace.interactive = now;
        const next = {theme,mode,revision,posted,painted,styled};
        const key = JSON.stringify(next);
        if (last !== key) {
            trace.transitions.push({frame:trace.frames,at:performance.timeOrigin+performance.now(),...next});
            last = key;
        }
    }
    requestAnimationFrame(sample);
}

// Require both real renderer progress and changes in the scene away from the
// form, input cursor and toolbar. Use the same clip throughout one observation.
async function verifyMotion(page) {
    const {width,height} = page.viewportSize() || await page.evaluate(()=>({width:innerWidth,height:innerHeight}));
    const clip = width >= height && width > 760 ?
        {x:Math.floor(width*.14),y:Math.floor(height*.25),width:Math.floor(width*.32),height:Math.floor(height*.49)} :
        {x:Math.floor(width*.2),y:Math.floor(height*.15),width:Math.floor(width*.6),height:Math.floor(height*.22)};
    const samples = [];
    const read = () => page.evaluate(()=>{
        const {time,frames,engine} = document.getElementById('portal-scene').dataset;
        return {time:Number(time),frames:Number(frames),engine};
    });
    await page.locator('#portal-scene canvas.painted').waitFor();
    await page.waitForTimeout(600);
    for(let i=0;i<10 && samples.length<3;i++) {
        const state = await read();
        const previous = samples.at(-1);
        if (previous) {
            assert.equal(state.engine,previous.engine);
            if (state.frames <= previous.frames || state.time === previous.time) {
                await page.waitForTimeout(400);
                continue;
            }
        }
        assert.ok(Number.isFinite(state.time) && state.frames>0);
        const hash = version(await page.screenshot({clip}));
        if (!previous || previous.hash!==hash) samples.push({...state,hash,at:Date.now()});
        await page.waitForTimeout(400);
    }
    assert.equal(samples.length,3,'Scene pixels or clock stopped advancing');
    return samples;
}

// Playwright's normal focus emulation keeps even a background tab visible.
// Use the browser's own tab lifecycle over a private pipe and a fresh profile.
async function nativeTabs() {
    const executable = process.env.EDGE || chromium.executablePath();
    assert(fs.existsSync(executable),'A local Chromium executable is required');
    const temp = fs.realpathSync(require('node:os').tmpdir());
    const dir = fs.mkdtempSync(path.join(temp,'fc-scene-'));
    const child = require('node:child_process').spawn(executable,[
        '--headless','--no-first-run','--no-default-browser-check','--disable-background-networking',
        '--disable-component-update','--enable-unsafe-swiftshader','--user-data-dir='+dir,
        '--remote-debugging-pipe','about:blank',
    ], {windowsHide:true,stdio:['ignore','ignore','ignore','pipe','pipe']});
    const pipe = {
        send(message){
            // Keep native tab visibility when Playwright requests focus emulation.
            if (message.method === 'Emulation.setFocusEmulationEnabled') message.params.enabled = false;
            child.stdio[3].write(JSON.stringify(message)+'\0');
        },
        close(){ child.stdio[3].end(); },
    };
    let buffer='';
    child.stdio[4].setEncoding('utf8').on('data', chunk=>{
        const messages = (buffer+chunk).split('\0');
        buffer = messages.pop();
        for(const message of messages) pipe.onmessage?.(JSON.parse(message));
    });
    const closed = new Promise(resolve=>child.once('close',()=>{pipe.onclose?.();resolve();}));
    const close = async () => {
        pipe.close();
        const timer = setTimeout(()=>child.kill(),2500);
        await closed;
        clearTimeout(timer);
        assert.equal(path.dirname(fs.realpathSync(dir)),temp);
        fs.rmSync(dir,{recursive:true,force:true,maxRetries:6,retryDelay:250});
    };
    try {
        const browser = await chromium.connectOverCDP(pipe,{noDefaults:true,isLocal:true,timeout:10000});
        return {browser,close};
    } catch(error) {
        await close();
        throw error;
    }
}

async function checkLiveEnable(page) {
    const scene = page.locator('#portal-scene');
    const input = page.locator('input[name=username]');
    const origin = 'http://127.0.0.1:' + server.address().port;
    const submitted = Date.now();
    preparing=true;
    await page.locator('html[data-theme=spring]').waitFor({state:'attached',timeout:3500});
    const prepared = Date.now();
    assert.equal(await scene.locator('canvas').count(),0);
    await sleep(Math.max(0,3500-(prepared-submitted)));
    const received = page.waitForResponse(async response=>{
        if (response.url()!==origin+rendererPath || !response.ok()) return false;
        return (await response.json()).enabled===true;
    });
    choose(true);
    const effective = Date.now();
    const timing = (await received).request().timing();
    assert(timing.responseEnd>=0);
    const confirmed = timing.startTime+timing.responseEnd;
    const samples = await verifyMotion(page);
    assert.equal(await input.inputValue(),'synthetic');
    assert(await input.evaluate(el=>document.activeElement===el));
    const dom = await page.evaluate(()=>window.portalTrace);
    const first = dom.transitions.findIndex(t=>t.mode==='preparing');
    assert(first>=0 && dom.transitions[first].at<=effective);
    // Only the explicit off interval may contain light samples.
    for (const entry of dom.transitions) {
        if (entry.mode==='off' && entry.at<dom.transitions[first].at) continue;
        assert(entry.theme && entry.styled && (entry.posted || entry.painted),JSON.stringify(entry));
    }
    const applied = dom.transitions.slice(first).find(t=>t.mode==='on' && t.theme==='spring');
    assert(applied);
    return {submitted,prepared,effective,confirmed,applied:applied.at,samples,dom};
}

async function run(){
    const modes = ['--chunks','--background','--display','--firefox','--freeze','--controls-only','--faults-only','--views-only'];
    assert(modes.filter(name=>process.argv.includes(name)).length<=1,'Select one acceptance suite');
    assert(!process.argv.includes('--extended') || process.argv.includes('--freeze'),'Use --extended with --freeze');
    fs.mkdirSync(destination,{recursive:true});
    const tabs = (process.argv.includes('--freeze') || process.argv.includes('--background')) ? await nativeTabs() : null;
    const browser = tabs?.browser || (gecko ? await firefox.launch() :
        await chromium.launch({executablePath:process.env.EDGE || undefined,args:['--enable-unsafe-swiftshader']}));
    const origin = 'http://127.0.0.1:' + server.address().port;
    const errors = [];
    try{
        const page = tabs ? await browser.contexts()[0].newPage() : await browser.newPage();
        page.setDefaultTimeout(30000);
        page.on('pageerror',err=>errors.push(err.message));
        await page.addInitScript(observePortal);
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
                constructor(...args){super(...args);window.probes.workers++;window.lastWorker=this;}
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
        const themed = async expected => {
            await page.waitForFunction(() => window.portalTrace.frames > 0);
            const trace = await page.evaluate(()=>window.portalTrace);
            assert.equal(trace.light,0,JSON.stringify(trace));
            assert.equal(trace.unstyled,0,JSON.stringify(trace));
            assert.equal(trace.noScene,0,JSON.stringify(trace));
            assert.equal(trace.privateDuringDinner,0,JSON.stringify(trace));
            if (expected) {
                assert.equal(trace.transitions[0].theme,expected);
                assert.equal(await page.locator('html').getAttribute('data-theme'),expected);
            }
            const poster = page.locator('#portal-stills');
            assert(await poster.isVisible());
            assert(await poster.evaluate(async el=>{
                const root = document.documentElement;
                const dinner = root.hasAttribute('data-dinner');
                const primary = getComputedStyle(root);
                const image = el.querySelector('#still-' + root.dataset.theme);
                if (!image?.complete || image.decoding !== 'sync' || !image.src.startsWith('data:image/webp;base64,')) return false;
                if (dinner) {
                    if (primary.backgroundImage !== 'url("' + image.src + '")' || primary.backgroundSize !== 'contain') return false;
                } else if (primary.backgroundImage !== 'none' || !image.clientWidth || !image.clientHeight) return false;
                const visible = [...el.querySelectorAll('img')].filter(img => img.clientWidth && img.clientHeight);
                if (visible.length !== (dinner ? 0 : 1)) return false;
                await image.decode();
                return image.naturalWidth>0 && image.naturalHeight>0;
            }));
            return trace;
        };
        const recovered = async (test,theme,started) => {
            const samples = await verifyMotion(page);
            const elapsed = Date.now()-started;
            await sleep(3000);
            assert.equal(await scene.locator('canvas.painted').count(),1);
            record(test,{samples,verifiedAfterMs:elapsed,dom:await themed(theme)});
        };
        const failed = async () => {
            await page.locator('#portal-scene[data-engine=still][data-failed=true]').waitFor();
            assert.equal(await page.locator('canvas').count(),0);
            assert.equal(await page.locator('[data-action=pause]').textContent(),'重试动画');
        };
        const settle = () => page.waitForFunction(()=>document.getElementById('portal-title')&&window.frontierPortal);
        const visit = async (step, size='desktop')=>{
            stage = step;
            const [width,height]=sizes[size];
            await page.setViewportSize({width,height});
            const dest = {login:'/auth',register:'/auth/register',verify:'/auth/2fa',account:'/account',recover:'/auth/recover'}[step];
            await page.goto(origin+dest);
            if(fault==='unknown') {
                await page.locator('#portal-check').waitFor();
                return;
            }
            await settle();
            if(enabled) await page.locator('#portal-tools [data-action=spring]').waitFor();
        };
        const capture = async file=> {
            const overflow = await page.evaluate(()=>document.documentElement.scrollWidth>innerWidth);
            assert.equal(overflow,false,'overflow in '+file);
            await page.screenshot({path:path.join(destination,file+'.png')});
        };
        async function noPoster() {
            assert(await page.locator('#portal-stills').evaluate(el=>
                getComputedStyle(document.documentElement).backgroundImage==='none' &&
                [...el.querySelectorAll('img')].every(img => !img.clientWidth && !img.clientHeight)));
            assert.equal(await scene.locator('img,canvas').count(),0);
        }
        async function checkDisabled(kind,step='login') {
            activity = [];
            choose(false);
            await visit(step);
            await sleep(1550);
            assert.equal(await page.locator('html').getAttribute('data-mode'),'off');
            await noPoster();
            const requests = await page.evaluate(()=>performance.getEntriesByType('resource').map(x=>new URL(x.name).pathname));
            assert.equal(requests.filter(x=>x.startsWith('/static/festival/')).length,0);
            assert.equal(await page.locator('canvas, #portal-tools button:visible').count(),0);
            assert(!activity.some(path=>path.startsWith('/static/festival/')));
            assert(activity.includes(rendererPath));
            const probes = await page.evaluate(()=>window.probes);
            assert.equal(probes.workers,0);
            assert.equal(probes.webgl,0);
            record(kind,{step,requests,probes});
            if (kind==='disabled-hot') {
                for (const next of ['register','verify','account','recover']) {
                    await checkDisabled(kind+'-'+next,next);
                }
            }
        }
        record('environment',{engine:gecko?'firefox':'chromium',browser:browser.version(),inputs:'synthetic',manifest:digest(manifest)});
        if (process.argv.includes('--chunks')) {
            // A parser yield just after <body> can paint the solid page color.
            // A later yield can expose an incomplete card despite a valid poster.
            await page.emulateMedia({reducedMotion:'reduce'});
            await page.goto(origin+'/auth');
            for (const theme of themes) {
                await page.evaluate(value=>localStorage.setItem('portal.festival.theme',value),theme);
                for (const boundary of ['<body>', '<div id="portal-stills"', '<img id="still-christmas"',
                    '<img id="still-spring"', '<img id="still-ice"', '<img id="still-courtyard"', '<div id="portal-scene"',
                    '<main id="portal"', '<h1 id="portal-title"']) {
                    cutBefore = boundary;
                    await page.goto(origin+'/auth');
                    await page.waitForFunction(()=>performance.getEntriesByName('first-contentful-paint').length>0);
                    const timing = await page.evaluate(()=>({
                        first:performance.getEntriesByName('first-paint')[0].startTime,
                        content:performance.getEntriesByName('first-contentful-paint')[0].startTime,
                        responseEnd:performance.getEntriesByType('navigation')[0].responseEnd
                    }));
                    record('chunked-login',{theme,boundary,...timing});
                    assert.equal(timing.first,timing.content,'Paint before content at '+boundary);
                    assert(timing.first>=timing.responseEnd,'Paint before the last chunk at '+boundary);
                    assert.equal(await page.locator('html').getAttribute('data-theme'),theme);
                    assert(await page.locator('#username').isEditable());
                }
            }
            assert.deepEqual(errors,[]);
            record('chunks',{passed:true});
            return;
        }
        if (process.argv.includes('--background')) {
            // A fullscreen tab can lose its composited image layers during the
            // browser's automatic resize back to the window on deactivation.
            const other = page.context().pages().find(tab=>tab!==page);
            assert(other,'Expected the initial blank tab in the same browser window');
            await other.setContent('<title>Standby</title>');
            const session = await page.context().newCDPSession(page);
            await page.bringToFront();
            await page.setViewportSize({width:1100,height:720});
            await page.goto(origin+'/auth');
            for (const action of ['cancel','freeze','unsupported']) {
                await page.locator('#username').waitFor();
                await page.evaluate(action=>{
                    const root = document.documentElement;
                    const button = document.querySelector('[data-action=dinner]');
                    const test = window.fullscreenTest = {calls:0,observerType:PerformanceObserver};
                    test.observer = new PerformanceObserver(list=>{
                        const paint = list.getEntries().find(e=>e.element===test.label && e.renderTime>0);
                        if (paint) test.painted = true;
                    });
                    test.observer.observe({type:'element'});
                    if (action==='unsupported') window.PerformanceObserver = undefined;
                    root.requestFullscreen = async ()=>{ test.calls++; };
                    button.click();
                    if (!root.hasAttribute('data-dinner')) throw Error('Expected presentation mode');
                    test.label = button.querySelector('[elementtiming=portal-return]');
                    if (action==='cancel') button.click();
                    if (action==='freeze') {
                        // Deliver the lifecycle interruption before the next paint.
                        document.dispatchEvent(new Event('freeze'));
                        document.dispatchEvent(new Event('resume'));
                    }
                },action);
                if (action==='cancel') await page.locator('#username').waitFor();
                else {
                    // Observe the actual label through a separate browser observer
                    // even if the application has no Element Timing support.
                    await page.waitForFunction(()=>window.fullscreenTest.painted);
                    assert.equal(await page.locator('input,#portal-panel,dialog[open]').count(),0);
                    await click('dinner');
                    await page.locator('#username').waitFor();
                }
                const attempts = await page.evaluate(()=>{
                    const test = window.fullscreenTest;
                    test.observer.disconnect();
                    window.PerformanceObserver = test.observerType;
                    delete document.documentElement.requestFullscreen;
                    delete window.fullscreenTest;
                    return test.calls;
                });
                record('fullscreen-'+action,{attempts});
                assert.equal(attempts,0,'Unexpected fullscreen request after '+action);
            }
            const frames = [];
            session.on('Page.screencastFrame',event=>{
                session.send('Page.screencastFrameAck',{sessionId:event.sessionId}).catch(()=>{});
                frames.push({at:Math.round(event.metadata.timestamp*1000),data:event.data});
            });
            for (const theme of themes) {
                choose(true);
                await page.evaluate(value=>localStorage.setItem('portal.festival.theme',value),theme);
                let release;
                const blocked = new Promise(resolve=>{ release = resolve; });
                let requested = false;
                await page.route('**/static/festival/manifest.json?*',async route=>{
                    requested = true;
                    await blocked;
                    await route.continue();
                },{times:1});
                await page.goto(origin+'/auth');
                await page.locator('#username').waitFor();
                await themed(theme);
                // A rendering callback alone can still precede compositor output.
                await page.evaluate(()=>{
                    const root = document.documentElement;
                    const request = root.requestFullscreen.bind(root);
                    const entries = [];
                    const observer = new PerformanceObserver(list=>entries.push(...list.getEntries()));
                    observer.observe({type:'element'});
                    root.requestFullscreen = (...args)=>{
                        const label = document.querySelector('[data-action=dinner] [elementtiming=portal-return]');
                        entries.push(...observer.takeRecords());
                        observer.disconnect();
                        const entry = entries.find(e=>e.element===label && e.identifier==='portal-return');
                        window.fullscreenEntry = {renderTime:entry?.renderTime,requestedAt:performance.now(),
                            privateNodes:document.querySelectorAll('#portal-panel,input,dialog[open],audio,video').length};
                        return request(...args);
                    };
                });
                await click('dinner');
                await page.waitForFunction(()=>document.fullscreenElement);
                const entry = await page.evaluate(()=>window.fullscreenEntry);
                record('fullscreen-entry-'+theme,entry);
                assert(entry.renderTime>0,'Require the new return label to be presented before fullscreen');
                assert.equal(entry.privateNodes,0);
                for(let n=0;n<50&&!requested;n++)await sleep(100);
                assert(requested,'Expected to enter presentation mode while the manifest was pending');
                assert.equal(await scene.locator('img,canvas').count(),0);
                await themed(theme);
                release();
                await page.locator('canvas.painted').waitFor();
                await page.locator('html[data-scene-idle]').waitFor({state:'attached'});
                frames.length = 0;
                await session.send('Page.startScreencast',{format:'jpeg',quality:90,everyNthFrame:1});
                await other.bringToFront();
                await sleep(10000);
                assert(await page.evaluate(()=>document.hidden && !document.fullscreenElement));
                const trigger = Date.now();
                await page.bringToFront();
                assert(await page.evaluate(()=>!document.hidden));
                const samples = await verifyMotion(page);
                await sleep(3000);
                await session.send('Page.stopScreencast');
                const first = frames.find(f=>f.at>=trigger);
                assert(first,'Expected a compositor frame after activation');
                const range = await page.evaluate(async data=>{
                    const image = new Image();
                    image.src = 'data:image/jpeg;base64,'+data;
                    await image.decode();
                    const canvas = document.createElement('canvas');
                    canvas.width = canvas.height = 64;
                    const ctx = canvas.getContext('2d');
                    ctx.drawImage(image,0,0,64,64);
                    const rgb = ctx.getImageData(5,12,25,34).data;
                    const green = rgb.filter((_,i)=>i%4===1);
                    return Math.max(...green)-Math.min(...green);
                },first.data);
                record('background-return-'+theme,{firstMs:first.at-trigger,range,samples,dom:await themed(theme)});
                assert(range>10,'Flat background on fullscreen return');
                await other.bringToFront();
                choose(false);
                await page.bringToFront();
                await page.locator('html[data-mode=off]').waitFor();
                await noPoster();
                assert.equal(await page.locator('#portal-panel,input,dialog[open]').count(),0);
                await click('dinner');
                await page.locator('#username').waitFor();
                await noPoster();
            }
            await session.detach();
            assert.deepEqual(errors,[]);
            record('background',{passed:true});
            return;
        }
        if (display) {
            // Open directly at each display size. A slow software compositor can
            // still be showing the previous size during the resize stress test.
            choose(false);
            await page.goto(origin+'/auth');
            choose(true);
            for (const theme of themes) {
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
        choose(true);
        if (tabs) {
            const session = await page.context().newCDPSession(page);
            await session.send('Page.enable');
            // Use real elapsed time and require the browser's native events.
            // This covers forced tab freeze, not operating system sleep.
            const durations = process.argv.includes('--extended') ? [10,54,56,90,300,1800] : [56];
            await page.addInitScript(()=>{
                window.lifecycle=[];
                for(const event of ['freeze','resume','visibilitychange']) {
                    document.addEventListener(event,()=>window.lifecycle.push({event,at:Date.now(),hidden:document.hidden}));
                }
            });
            for (const theme of themes) {
                await page.evaluate(value=>localStorage.setItem('portal.festival.theme',value),theme);
                for(const duration of durations) {
                    for(const step of ['login','account']) {
                        activity=[];
                        await visit(step);
                        await verifyMotion(page);
                        const before=activity.filter(path=>path===rendererPath).length;
                        const other=await page.context().newPage();
                        await other.bringToFront();
                        assert(await page.evaluate(()=>document.hidden));
                        await session.send('Page.setWebLifecycleState',{state:'frozen'});
                        const start=Date.now();
                        await sleep(duration*1000);
                        const end=Date.now();
                        await session.send('Page.setWebLifecycleState',{state:'active'});
                        await page.bringToFront();
                        await other.close();
                        await page.waitForFunction(()=>window.lifecycle.some(e=>e.event==='resume') && !document.hidden);
                        const events=await page.evaluate(()=>window.lifecycle);
                        assert(events.some(e=>e.event==='freeze' && e.hidden));
                        assert(end-start>=duration*1000-1);
                        const label='freeze-'+duration+'-'+theme+'-'+step;
                        record(label+'-events',{events,elapsed:end-start});
                        await recovered(label,theme,end);
                        assert(activity.filter(path=>path===rendererPath).length>before);
                        if(step==='login') assert(await page.locator('input[name=username]').isEditable());
                        else assert(await page.locator('#portal-panel').getByText(account.username).isVisible());
                    }
                }
            }
            assert.deepEqual(errors,[]);
            record('freeze-complete',{passed:true});
            return;
        }
        if (gecko) {
            // Headless Firefox can expose the canvas APIs without a usable GPU.
            // Both its native outcome and its reduced-motion path are recorded.
            for(const theme of themes){
                await page.evaluate(value=>localStorage.setItem('portal.festival.theme',value),theme);
                await visit('login');
                await page.waitForFunction(()=>document.querySelector('canvas.painted') ||
                    document.querySelector('[data-action=pause]')?.textContent==='重试动画');
                await themed(theme);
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
                await themed(theme);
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
        // The old fixture expected the optional graphics failures to remove
        // the theme. Keep the damaged responses in place until both have
        // actually been requested, then watch the same document recover.
        const session = await page.context().newCDPSession(page);
        const input = page.locator('input[name=username]');
        const controlsOnly = process.argv.includes('--controls-only');
        const viewsOnly = process.argv.includes('--views-only');
        if (!controlsOnly && !viewsOnly) {
            for (const theme of themes) {
                await page.evaluate(value=>localStorage.setItem('portal.festival.theme',value),theme);
                await session.send('Network.clearBrowserCache');
                activity=[];
                fault='all-graphics';
                await visit('login');
                await failed();
                assert(activity.includes('/static/festival/'+theme+'.webp'));
                assert(activity.includes('/static/festival/'+theme+'.wasm'));
                assert(await input.isEditable());
                await input.fill('demo');
                await themed(theme);
                await capture(theme+'-wasm-and-still-failure');
                fault='';
                await recovered('wasm-and-still-failure-'+theme,theme,Date.now());
                assert.equal(await input.inputValue(),'demo');
            }

            await page.evaluate(()=>localStorage.setItem('portal.festival.theme','spring'));
            for (const failure of ['unknown','invalid','stale-off','timeout','assets-not-ready','manifest','festival.css','portal.js']) {
                activity=[];
                fault=failure;
                await session.send('Network.clearBrowserCache');
                await visit('login');
                if (failure!=='unknown') await input.fill('demo');
                else assert(await input.isHidden());
                if (failure==='timeout') await sleep(6800);
                if (['manifest','festival.css','portal.js'].includes(failure)) {
                    const path = '/static/festival/'+(failure==='manifest'?'manifest.json':failure);
                    for (let i=0;i<50 && !activity.includes(path);i++) await sleep(100);
                    assert(activity.includes(path),'Fault was not reached: '+path);
                }
                await sleep(300);
                assert(activity.includes(rendererPath));
                assert.equal(await page.locator('canvas').count(),0);
                await themed('spring');
                fault='';
                await recovered('recover-'+failure,'spring',Date.now());
                if (failure!=='unknown') assert.equal(await input.inputValue(),'demo');
                else assert(await input.isEditable());
            }
            assert.equal((await report()).engine,'worker');
            await page.evaluate(()=>window.lastWorker.terminate());
            const terminated = Date.now();
            await page.locator('#portal-scene[data-engine=main] canvas.painted').waitFor();
            await recovered('worker-stopped','spring',terminated);
            assert.equal(await input.inputValue(),'demo');

        }
        if (process.argv.includes('--faults-only')) {
            assert.deepEqual(errors,[]);
            record('faults-only',{passed:true});
            return;
        }
        if (!controlsOnly) {
            for(const theme of themes){
                await page.evaluate(value=>localStorage.setItem('portal.festival.theme',value),theme);
                fault='login-status';
                await page.setViewportSize({width:1920,height:1080});
                await page.goto(origin+'/auth');
                await page.locator('#portal .portal-status [role=status]').waitFor();
                await themed(theme);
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
                    assert(!activity.some(name=>themes.some(other=>other!==theme && name.includes('/'+other+'.'))));
                    if (step==='login') {
                        assert(await input.isEditable());
                        assert(await page.getByRole('button',{name:'登录',exact:true}).isEnabled());
                        assert.equal(await page.locator('[data-action=dinner]').innerText(),'背景版');
                    } else {
                        const title = {register:'创建账号',verify:'两步验证',account:'个人中心',recover:'找回账号'}[step];
                        assert.equal(await page.locator('#portal-title').innerText(),title);
                    }
                    if(step==='verify')assert(await page.locator('[data-action=dinner]').isHidden());
                    if(step==='account')assert(await page.locator('#portal-panel').getByText(account.username).isVisible());
                    await capture(theme+'-'+step);
                    record(theme+'-'+step,{...await report(),dom:await themed(theme)});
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
        }
        if (viewsOnly) {
            assert.deepEqual(errors,[]);
            record('views-only',{passed:true});
            return;
        }
        // Start lifecycle checks from the same login view in both suites.
        // The last scene visited by the view matrix can change independently.
        await page.evaluate(()=>localStorage.setItem('portal.festival.theme','spring'));
        await visit('login');
        await render();
        await page.evaluate(()=>window.dispatchEvent(new PageTransitionEvent('pagehide',{persisted:true})));
        await themed('spring');
        choose(false);
        await page.evaluate(()=>window.dispatchEvent(new PageTransitionEvent('pageshow',{persisted:true})));
        await page.locator('html:not([data-theme])').waitFor();
        assert.equal(await page.locator('canvas, #portal-tools button:visible').count(),0);
        record('persisted-page-events',{canvas:false});
        await checkDisabled('disabled-hot');
        choose(true);
        await visit('login');
        await render();
        await input.fill('synthetic');
        for(const name of ['christmas','ice','courtyard','spring']) await click(name);
        await render();
        assert.equal(await input.inputValue(),'synthetic');
        assert.equal(await scene.locator('canvas').count(),1);
        await input.focus();
        choose(false);
        const disabledAt=Date.now();
        await page.locator('html:not([data-theme])').waitFor();
        assert(Date.now()-disabledAt<=30000);
        assert.equal(await page.locator('canvas, #portal-tools button:visible').count(),0);
        assert.equal(await input.inputValue(),'synthetic');
        assert(await input.evaluate(el=>document.activeElement===el));
        record('switch-preserves-focus',{shutdownMs:Date.now()-disabledAt});
        record('live-enable',await checkLiveEnable(page));
        await session.send('Network.clearBrowserCache');
        await page.emulateMedia({reducedMotion:'reduce'});
        activity=[];
        await visit('register');
        await themed('spring');
        assert.equal(await page.locator('canvas').count(),0);
        assert.equal(activity.filter(x=>x.includes('.wasm')).length,0);
        await capture('reduced-still');
        record('reduced-motion',{requests:activity.filter(x=>x.startsWith('/static/festival/'))});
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
        choose(false);
        await checkDisabled('no-assets');
        choose(true);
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
        await page.locator('canvas').waitFor({state:'detached',timeout:62000});
        assert.equal(await page.locator('input,#portal-panel,canvas,dialog[open]').count(),0);
        assert(!(await page.locator('body').innerText()).includes(account.username));
        assert(Date.now()-now<=60000);
        assert.equal(await page.locator('html[data-dinner]').count(),1);
        record('fullscreen-denied-authority-failure',{suspendedMs:Date.now()-now,dom:await themed('spring')});
        fault='';
        await recovered('dinner-reconnected','spring',Date.now());
        assert.equal(await page.locator('input,#portal-panel,dialog[open]').count(),0);
        assert(!(await page.locator('body').innerText()).includes(account.username));
        await click('dinner');
        await page.locator('#portal-panel').getByText(account.username).waitFor();
        fault='pending';
        await session.send('Network.clearBrowserCache');
        await visit('login');
        for(let i=0;i<20&&!pending;i++) await sleep(200);
        assert(pending);
        choose(false);
        const disabling=Date.now();
        await page.locator('html:not([data-theme])').waitFor();
        await sleep(800);
        assert.equal(await page.locator('canvas').count(),0);
        assert(pending.aborted);
        assert(Date.now()-disabling<=30000);
        record('wasm-download-cancellation',{shutdownMs:Date.now()-disabling});
        assert.deepEqual(errors,[]);
        record(controlsOnly?'controls-only':'complete',{passed:true});
    }finally{
        try { await browser.close(); }
        finally { await tabs?.close(); }
    }
}
module.exports = {server,portal,choose,manifestHash:digest(manifest),observePortal,verifyMotion,nativeTabs,checkLiveEnable};
if (require.main === module) server.listen(0,'127.0.0.1',()=>run().catch(error=>{console.error(error);process.exitCode=1;}).finally(()=>server.close()));
