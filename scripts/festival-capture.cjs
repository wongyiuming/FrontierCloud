// Render stills and silent video straight from the shipped WASM and shaders.
// This page has only a canvas, no application state or authentication facility.
'use strict';
const fs = require('node:fs');
const path = require('node:path');
const {createHash} = require('node:crypto');
const {chromium} = require('playwright');
const root = path.resolve(__dirname, '../static/festival');
const out = path.resolve(process.argv[2] || '.cache/scene/capture');
const record = process.argv.includes('--record');
const compact = process.argv.includes('--compact');
const egl = process.argv.includes('--egl');
const sceneIds = {christmas:0, ice:2, pelican:1};
const sha = data => createHash('sha256').update(data).digest('hex');
const {files} = JSON.parse(fs.readFileSync(path.join(root,'manifest.json')));
const fetchAsset = name => {
    const bytes = fs.readFileSync(path.join(root,name));
    if (files[name] !== sha(bytes)) throw new Error('Asset does not match the build manifest');
    return bytes;
};

async function capture(browser,theme) {
    const page = await browser.newPage({viewport:{width:3840,height:2160},acceptDownloads:true});
    try {
        await page.route('http://localhost/**',route=>{
            const name = new URL(route.request().url()).pathname.slice(1);
            if(!name) return route.fulfill({contentType:'text/html',
                body:'<!doctype html><style>*{margin:0}canvas{display:block}</style><canvas></canvas><script src="/render.js"></script>'});
            if(name==='render.js'||name===theme+'.wasm') return route.fulfill({
                body:fetchAsset(name),contentType:name.endsWith('.js')?'text/javascript':'application/wasm',
            });
            return route.abort();
        });
        page.on('console',message=>{if(message.type()==='error')console.error(message.text().slice(0,180));});
        await page.goto('http://localhost/');
        const frame = await page.evaluate(async name=>{
            const canvas=document.querySelector('canvas');
            const abort=new AbortController();
            const view={width:3840,height:2160,dinner:true,dpr:1,paused:true};
            let receive;
            const pending=new Promise((resolve,reject)=>{receive=info=>{
                if(info.type==='loss')return reject(new Error('Rendering failed'));
                resolve({image:canvas.toDataURL('image/webp',.966),stats:info});
            };});
            window.engine=await window.festivalRenderer(canvas,'/'+name+'.wasm',view,receive,abort.signal);
            return pending;
        },theme);
        const bytes = Buffer.from(frame.image.split(',')[1],'base64');
        fs.writeFileSync(path.join(out,theme+'.webp'),bytes);
        const result={theme, ...frame.stats, sha256:sha(bytes)};
        if(record) {
            const download = page.waitForEvent('download',{timeout:780000});
            const movie = await page.evaluate(async ({name,compact,scene})=>{
                const canvas=document.querySelector('canvas');
                const width=compact?1280:3840, height=compact?720:2160;
                const stream=canvas.captureStream(compact?16:30);
                const opts={mimeType:'video/webm;codecs=vp8',videoBitsPerSecond:compact?2600000:20000000};
                const recorder=new MediaRecorder(stream,opts);
                const chunks=[];
                recorder.ondataavailable=event=>{if(event.data.size)chunks.push(event.data);};
                const finished=new Promise((resolve,reject)=>{
                    recorder.onstop=resolve;
                    recorder.onerror=()=>reject(new Error('MediaRecorder failed'));
                });
                // Observe the frame clock sent by Rust without altering the renderer.
                const original=WebGL2RenderingContext.prototype.uniform4fv;
                let previous=0,frames=0,wrapped=false;
                WebGL2RenderingContext.prototype.uniform4fv=function(location,values){
                    if(values.length===4 && values[2]===scene && values[3]===0 && values[0]>0) {
                        if(previous>175 && values[0]<5)wrapped=true;
                        if(values[0]!==previous) frames++;
                        previous=values[0];
                    }
                    return original.apply(this,arguments);
                };
                const duration=performance.now();
                window.engine.update({width,height,dinner:true,dpr:1,paused:false});
                recorder.start(4000);
                while(!wrapped && performance.now()-duration<720000) await new Promise(r=>setTimeout(r,500));
                recorder.stop();
                await finished;
                for(const track of stream.getTracks())track.stop();
                window.engine.dispose();
                const file=new Blob(chunks,{type:'video/webm'});
                const link=document.createElement('a');
                link.href=URL.createObjectURL(file);
                link.download=name+'.webm';
                link.click();
                return {width,height,durationMs:performance.now()-duration,frames,wrapped,bytes:file.size,format:opts.mimeType};
            },{name:theme,compact,scene:sceneIds[theme]});
            const clip = await download;
            await clip.saveAs(path.join(out,theme+'.webm'));
            result.recording = movie;
            if (!movie.wrapped || !movie.frames || !movie.bytes) throw new Error('Incomplete animation recording');
        }
        fs.writeFileSync(path.join(out,theme+'.json'),JSON.stringify(result,null,2));
        console.log(result);
    } finally {await page.close();}
}
(async()=>{
    fs.mkdirSync(out,{recursive:true});
    const browser = await chromium.launch({
        executablePath:process.env.EDGE||undefined,
        args:egl ? ['--enable-gpu','--use-angle=gl-egl','--enable-webgl'] : ['--enable-unsafe-swiftshader'],
    });
    try {
        const variants = Object.keys(sceneIds);
        const requested = process.argv.slice(3).filter(arg => !arg.startsWith('--'));
        for (const theme of requested.length ? requested : variants) {
            if (!variants.includes(theme)) throw new Error('Unknown theme');
            await capture(browser, theme);
        }
    } finally {await browser.close();}
})().catch(error=>{console.error(error);process.exitCode=1;});
