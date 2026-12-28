import assert from 'node:assert/strict';
import fs from 'node:fs';
import vm from 'node:vm';

const js = name => fs.readFileSync('static/js/'+name+'.js','utf8');
function excerpt(src,begin,end) {
    const i = src.indexOf(begin), j = src.indexOf(end,i);
    assert(i >= 0 && i < j);
    return src.slice(i,j);
}
{
    const pending = [];
    const controls = {
        mediaSearch: {value: ''},
        tree: {
            children: [],
            set innerHTML(value) { this.children = []; },
            appendChild(el) { this.children.push(el); },
        },
        pathbar: {},
    };
    const cx = vm.createContext({
        $: id => controls[id], currentPath: 'music/A',
        selected: new Set(), selectedItemResourceIDs: new Map(), visibleMediaItems: [],
        refreshSelectionKind() {}, updateToolbar() {},
        api: url => new Promise((resolve, reject) => pending.push({url, resolve, reject})),
        document: {createElement() { return {dataset: {}}; }},
        mediaMutationText() { return ''; },
        escapeHtml: v => v, expandableFilename: v => v, bindExpandableFilenames() {},
    });
    vm.runInContext(excerpt(js('admin'),'let latestTreeRequest', 'function setUploadControlsDisabled'),cx);
    const p1=cx.renderTree();
    cx.currentPath='music/B';
    const p2=cx.renderTree();
    for(const [i,dir,p] of [[1,'B',p2],[0,'A',p1]]) {
      pending[i].resolve({items:[{kind:'file',name:'clip.mp3',path:'music/'+dir+'/clip.mp3'}]});
      await p;
    }
    assert.equal(controls.pathbar.textContent, '/music/B');
    assert.equal(controls.tree.children.at(-1).dataset.path, 'music/B/clip.mp3');
    const old=cx.renderTree(), fresh=cx.renderTree();
    pending[3].resolve({items:[]});
    await fresh;
    pending[2].reject(Error('obsolete'));
    await old;
}
{
    const nodes = new Map();
    function node() {
        return {
            value: '', dataset: {}, classList: {toggle() {}}, hidden: false, children: [], textContent: '',
            addEventListener() {}, add() {}, removeAttribute() {}, load() {}, play: async () => {},
            append(...children) { this.children.push(...children); },
            replaceChildren() { this.children = []; },
            pause() { this.paused = true; },
        };
    }
    const get = id => {
        if (!nodes.has(id)) nodes.set(id, node());
        return nodes.get(id);
    };
    let user = {user_id: 'a', username: 'A', used_bytes: 4, quota_bytes: 9};
    let failStatus = false, failList = false;
    const handlers = new Map();
    const cx = vm.createContext({
        console, location: {search: '?media=fixture'}, navigator: {mediaDevices: {addEventListener() {}}},
        requestAnimationFrame() {}, document: {getElementById: get, createElement: node},
        addEventListener(name, handler) { handlers.set(name, handler); }, Option: class {}, URL, URLSearchParams, TextEncoder, Blob,
    });
    cx.window=cx;
    vm.runInContext(js('karaoke').split('\nrequestAnimationFrame(lyricClock);')[0],cx);
    cx.karaokeHeaders=()=>({});
    cx.accountApi=async path=>{
      if(path==='/profile'){if(failStatus)throw Error('status offline');return {user,storage_available:true,};}
      if(path==='/recordings'){if(failList)throw Error('list offline');return {items:[{recording_id:'a'.repeat(32),filename:'A-recording.webm',size_bytes:4,created_at:1}]};}
      if(path==='/logout'){user=null;return {};}
      throw Error('unexpected endpoint');
    };
    await cx.refreshAccount();
    vm.runInContext("state.recordingPreviewID='a'.repeat(32);elements.preview.paused=false",cx);
    const karaokeTemplate = fs.readFileSync('static/media/karaoke.html', 'utf8');
    assert.doesNotMatch(karaokeTemplate, /id="(?:authPassword|currentPassword|newPassword)"/);
    get('uploadFileInput').value = 'fixture';
    const first=cx.accountApi;
    let resolveStatus;
    cx.accountApi=path=>new Promise(resolve=>{resolveStatus=resolve;});
    const pending=cx.refreshAccount();
    cx.accountApi=first;
    failStatus=true;
    handlers.get('public-session-ended')();
    resolveStatus({user:{user_id:'a',username:'A'}});
    await pending;
    assert.equal(get('profile').hidden, true);
    assert.equal(get('recordingList').children.length, 0);
    assert.equal(get('preview').paused, true);
    assert.equal(get('uploadFileInput').value, '');
    failStatus=false;
    user={user_id:'a',username:'A'};
    await cx.refreshAccount();
    assert.equal(get('recordingList').children.length,1);
    user={user_id:'b',username:'B'};
    failList=true;
    await assert.rejects(cx.refreshAccount(),/list offline/);
    assert.equal(get('accountName').textContent,'B');
    assert.equal(get('recordingList').children.length,0);
}
// A permission prompt, recorder stop or metadata failure can complete
// after the page has already relinquished its microphone and preview.
{
    const elements = new Map(), handlers = new Map();
    const element = () => ({style:{}, dataset:{}, value:'', classList:{toggle(){}},
        addEventListener(){}, append(){}, replaceChildren(){}, removeAttribute(){},
        load(){}, pause(){}, async play(){}});
    const get = id => {
        if (!elements.has(id)) elements.set(id, element());
        return elements.get(id);
    };
    let started = 0, released = 0, prompts = 0;
    let grant;
    const stream = () => ({getTracks: () => [{stop() { released++; }}]});
    const cx = vm.createContext({
        console, location:{search:''}, navigator:{mediaDevices:{addEventListener(){}}},
        requestAnimationFrame(){}, document:{getElementById:get,createElement:element},
        addEventListener(name, handler) { handlers.set(name,handler); },
        URL, URLSearchParams, TextEncoder, Blob,
        MediaRecorder: class extends EventTarget {
            static isTypeSupported() { return true; }
            start() { this.state = 'recording'; started++; }
            stop() { this.state = 'inactive'; }
        },
    });
    cx.window = cx;
    const run = text => vm.runInContext(text, cx);
    run(js('karaoke').split('\nrequestAnimationFrame(lyricClock);')[0]);
    run('state.ready = true; state.graph = {recordDestination:{}}; state.audioContext = {async resume(){}, async suspend(){}, async close(){}}');
    cx.prepareAudioGraph = cx.replaceMicrophone = () => {};
    cx.openMicrophone = () => { prompts++; return new Promise(resolve => { grant = resolve; }); };
    const pending = cx.startRecording();
    handlers.get('pagehide')({persisted:true});
    grant(stream());
    await pending;
    assert.equal(started, 0, 'a late permission grant must never restart hidden capture');
    assert.equal(released, 1);
    cx.refreshAccount = async () => {};
    handlers.get('pageshow')({persisted:true});
    assert.equal(prompts, 1, 'history restoration must not reopen the microphone');
    assert.equal(get('record').disabled, false);
    cx.openMicrophone = async () => stream();
    await cx.startRecording();
    const previous = run('state.recorder');
    assert.equal(started, 1);
    get('profile').hidden = false;
    get('profileSummary').textContent = 'private';
    get('uploadFileInput').value = 'fixture';
    handlers.get('pagehide')({persisted:true});
    previous.dispatchEvent(Object.assign(new Event('dataavailable'), {data:new Blob(['private'])}));
    previous.dispatchEvent(new Event('stop'));
    await new Promise(setImmediate);
    assert.equal(released, 2);
    assert.equal(get('profile').hidden, true);
    assert.equal(get('profileSummary').textContent, '');
    assert.equal(get('uploadFileInput').value, '');
    assert.equal(run('state.chunks.length'), 0);
    assert.equal(run('state.recordedBlob'), null, 'a delayed stop cannot recreate a private preview');
    assert.equal(get('previewCard').hidden, true);
    handlers.get('pageshow')({persisted:true});
    await cx.startRecording();
    run("state.recordingSnapshot.lyrics = [{time:0, text:'x'.repeat(2 * 1024 * 1024)}]");
    const current = run('state.recorder');
    current.stop();
    current.dispatchEvent(new Event('stop'));
    await new Promise(setImmediate);
    assert.equal(released, 3, 'metadata serialization failure must release capture');
    assert.equal(run('state.phase'), 'idle');
    assert.equal(run('state.recordedBlob'), null);
    assert.equal(get('record').disabled, false);
}
console.log('account-navigation-smoke-ok');
