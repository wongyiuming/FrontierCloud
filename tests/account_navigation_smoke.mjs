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
    const cx = vm.createContext({
        console, location: {search: '?media=fixture'}, navigator: {mediaDevices: {addEventListener() {}}},
        requestAnimationFrame() {}, document: {getElementById: get, createElement: node},
        addEventListener() {}, Option: class {}, URL, URLSearchParams, TextEncoder, Blob,
    });
    cx.window=cx;
    vm.runInContext(js('karaoke').split('\nrequestAnimationFrame(lyricClock);')[0],cx);
    cx.karaokeHeaders=()=>({});
    cx.accountApi=async path=>{
      if(path==='/status'){if(failStatus)throw Error('status offline');return {user,storage_available:true,};}
      if(path==='/recordings'){if(failList)throw Error('list offline');return {items:[{recording_id:'a'.repeat(32),filename:'A-recording.webm',size_bytes:4,created_at:1}]};}
      if(path==='/logout'){user=null;return {};}
      throw Error('unexpected endpoint');
    };
    await cx.refreshAccount();
    vm.runInContext("state.recordingPreviewID='a'.repeat(32);elements.preview.paused=false",cx);
    for (const id of ['authPassword', 'currentPassword', 'newPassword']) get(id).value = 'fixture';
    const first=cx.accountApi;
    let resolveStatus;
    cx.accountApi=path=>new Promise(resolve=>{resolveStatus=resolve;});
    const pending=cx.refreshAccount();
    cx.accountApi=first;
    failStatus=true;
    await get('logoutAccount').onclick();
    resolveStatus({user:{user_id:'a',username:'A'}});
    await pending;
    assert.equal(get('profile').hidden, true);
    assert.equal(get('recordingList').children.length, 0);
    assert.equal(get('preview').paused, true);
    for (const id of ['authPassword', 'currentPassword', 'newPassword']) assert.equal(get(id).value, '');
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
console.log('account-navigation-smoke-ok');
