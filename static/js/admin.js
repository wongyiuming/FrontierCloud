let selected = new Set();
let selectionKind = null;
let selectionAnchorPath = null;
let visibleMediaItems = [];
const selectedItemKinds = new Map();
const selectedItemResourceIDs = new Map();
let currentPath = '';
let csrfCookieName = '__Host-admin-csrf';
let uploadRunning = false;
let uploadInterrupted = false;
const activeUploadRequests = new Set();
function trackedUploadRequest() {
    const xhr = new XMLHttpRequest();
    activeUploadRequests.add(xhr);
    xhr.addEventListener('loadend', () => activeUploadRequests.delete(xhr), {once: true});
    return xhr;
}
function interruptUploadRequests() {
    uploadInterrupted = true;
    for (const xhr of activeUploadRequests) xhr.abort();
}
window.addEventListener('pagehide', interruptUploadRequests);
window.addEventListener('offline', interruptUploadRequests);
let mediaSearchTimer = null;
let securityTimer = null;
let storagePoolTimer = null;
let storagePoolLoading = false;
let securityPage = 1;
let securityPages = 1;
let networkPage = 1;
let networkPages = 1;
let networkView = 'public';
const networkExpandedGroups = new Set();
let priorityPage = 1;
let priorityPages = 1;
let priorityLoading = false;
let priorityScope = '';
let lyricCatalog = null;
let lyricOrigin = null;
let lyricEdits = new Map();
let lyricSaving = false;
let lyricLoading = false;
let lyricCatalogRequest = 0;
let lyricCatalogController = null;
let lyricTrackAnchor = null;
let lyricScopes = {track: 'music', lyric: 'lyrics'};
let lyricSearchTimer = null;
let lyricCursors = {track: '', lyric: ''};
let lyricCursorHistory = {track: [], lyric: []};

function resetLyricPage(kind) {
    lyricCursors[kind] = '';
    lyricCursorHistory[kind] = [];
}
const ADMIN_ACTIVITY_GRACE_MS = 60 * 1000;
let adminLastActivityAt = Date.now();
let uploadLimits = {
    max_upload_file_size: 800 * 1024 * 1024,
    max_upload_task_files: 5000,
    max_lyric_file_size: 2 * 1024 * 1024,
};

const $ = id => document.getElementById(id);

for (const eventName of ['pointermove', 'pointerdown', 'keydown', 'touchstart', 'wheel']) {
    document.addEventListener(eventName, event => {
        if (event.isTrusted) adminLastActivityAt = Date.now();
    }, {capture: true, passive: true});
}

function activityRequestOptions(options = {}) {
    const headers = {...(options.headers || {})};
    const alreadyMarked = Object.keys(headers).some(name => name.toLowerCase() === 'x-admin-activity');
    if (!alreadyMarked) {
        headers['X-Admin-Activity'] = Date.now() - adminLastActivityAt <= ADMIN_ACTIVITY_GRACE_MS
            ? 'active'
            : 'passive';
    }
    return {...options, headers};
}

function expandAdminModule(target) {
    const shouldExpand = !target.classList.contains('expanded');
    for (const module of document.querySelectorAll('.admin-module')) {
        const expanded = module === target && shouldExpand;
        module.classList.toggle('expanded', expanded);
        const heading = module.querySelector?.('.module-heading');
        if (heading) {
            heading.setAttribute('aria-expanded', String(expanded));
            const indicator = heading.querySelector('b');
            if (indicator) indicator.textContent = expanded ? '−' : '＋';
        }
    }
}

for (const module of document.querySelectorAll('.admin-module')) {
    const heading = module.querySelector('.module-heading');
    if (heading) heading.onclick = () => {
        expandAdminModule(module);
        if (module.dataset.adminModule === 'lyrics' && !lyricCatalog) {
            loadLyricCatalog().catch(error => {
                $('lyricsModeStatus').textContent = `加载失败：${error.message}`;
            });
        }
        if (module.dataset.adminModule === 'network') {
            loadNetworkObservations().catch(error => {
                $('networkSummary').textContent = `加载失败：${error.message}`;
            });
        }
        if (module.dataset.adminModule === 'priority') {
            loadMediaPriority().catch(error => {
                $('prioritySummary').textContent = `加载失败：${error.message}`;
            });
        }
    };
}

function getCookie(name) {
    return document.cookie
        .split('; ')
        .find(value => value.startsWith(`${name}=`))
        ?.split('=')
        .slice(1)
        .join('=') || '';
}

function csrf() {
    return getCookie(csrfCookieName);
}

function requestHeaders(json = true) {
    const result = {
        'X-CSRF-Token': csrf(),
        'X-Admin-Activity': Date.now() - adminLastActivityAt <= ADMIN_ACTIVITY_GRACE_MS
            ? 'active'
            : 'passive',
    };
    if (json) result['Content-Type'] = 'application/json';
    return result;
}

function formatErrorDetail(detail) {
    if (!detail) return '操作失败';
    if (typeof detail === 'string') return detail;
    if (Array.isArray(detail)) {
        return detail.map(item => {
            if (typeof item === 'string') return item;
            const location = Array.isArray(item.loc) ? item.loc.join('.') : '';
            return `${location ? `${location}: ` : ''}${item.msg || JSON.stringify(item)}`;
        }).join('；');
    }
    if (typeof detail === 'object') return detail.message || JSON.stringify(detail);
    return String(detail);
}

async function api(url, options = {}) {
    const response = await fetch(url, activityRequestOptions(options));
    if (response.status === 401) {
        if (securityTimer) clearInterval(securityTimer);
        if (storagePoolTimer) clearInterval(storagePoolTimer);
        alert('特权模式已失效，请重新提权');
        location.href = '/api/v1/media';
        throw new Error('特权模式已失效');
    }
    const data = await response.json().catch(() => ({}));
    if (!response.ok) {
        const error = new Error(formatErrorDetail(data.detail));
        error.status = response.status;
        error.responseData = data;
        throw error;
    }
    return data;
}

async function refreshStoragePool() {
    if (storagePoolLoading) return;
    storagePoolLoading = true;
    try {
        const pool = await api('/api/v1/media/admin/storage-pool', {cache: 'no-store'});
        const target = $('uploadStorageMember');
        const previous = target.value;
        const writable = (pool.members || []).filter(member =>
            member.storage_enabled && member.health === 'online' && member.writable);
        target.replaceChildren();
        if (!writable.length) {
            const option = document.createElement('option');
            option.value = '';
            option.textContent = '暂无可写存储节点';
            option.disabled = true;
            option.selected = true;
            target.append(option);
        } else {
            for (const member of writable) {
                const option = document.createElement('option');
                option.value = member.member_id;
                if (member.member_kind === 'Auto') {
                    option.textContent = `自动选择 · 当前可写 ${(Number(member.available_bytes || 0) / 1073741824).toFixed(2)} GiB`;
                } else {
                    const name = member.member_kind === 'MasterLocal' ? 'Master Local' : member.member_id;
                    option.textContent = `${name} · ${member.transport} · 物理总容量 ${(Number(member.physical_total_bytes || 0) / 1073741824).toFixed(2)} GiB · 当前物理 ${(Number(member.physical_free_bytes || 0) / 1073741824).toFixed(2)} GiB · 当前分配 ${(Number(member.current_allocated_bytes ?? member.allocated_bytes ?? 0) / 1073741824).toFixed(2)} GiB · 当前项目资源占用 ${(Number(member.project_used_bytes ?? member.used_bytes ?? 0) / 1073741824).toFixed(2)} GiB`;
                }
                target.append(option);
            }
            if ([...target.options].some(option => option.value === previous)) target.value = previous;
        }
        target.classList.remove('hidden');
    } finally {
        storagePoolLoading = false;
    }
}

function escapeHtml(value) {
    return String(value).replace(/[&<>'"]/g, character => ({
        '&': '&amp;', '<': '&lt;', '>': '&gt;', "'": '&#39;', '"': '&quot;',
    }[character]));
}

function formatSize(value) {
    if (value == null) return '';
    const units = ['B', 'KB', 'MB', 'GB'];
    let index = 0;
    while (value >= 1024 && index < units.length - 1) {
        value /= 1024;
        index += 1;
    }
    return `${value.toFixed(index ? 1 : 0)} ${units[index]}`;
}

function showModal(title, body, onConfirm) {
    $('modalTitle').textContent = title;
    $('modalBody').textContent = body;
    $('modal').classList.remove('hidden');
    $('modalCancel').onclick = () => $('modal').classList.add('hidden');
    $('modalOk').onclick = async () => {
        try {
            await onConfirm();
            $('modal').classList.add('hidden');
        } catch (error) {
            alert(error.message);
        }
    };
}

function updateToolbar() {
    const count = selected.size;
    const selectionLabel = selectionKind === 'directory'
        ? '目录'
        : (selectionKind === 'file' ? '文件' : '对象');
    $('selection').textContent = count
        ? `已选择 ${count} 个${selectionLabel}`
        : '未选择';
    const selectedRows = [...document.querySelectorAll('.tree-row.selected')];
    const mutationPending = selectedRows.some(row => row.dataset.mutationState);
    const roots = [...selected].some(path => !path.includes('/'));
    $('download').disabled = !count || mutationPending || roots;
    $('delete').disabled = !count || mutationPending || roots;
    const canHide = count && selectionKind === 'directory'
        && selectedRows.length === count
        && selectedRows.every(row => row.dataset.hideable === 'true');
    $('hide').disabled = !canHide || mutationPending;
    if (count && selectionKind === 'directory') {
        const rows = [...document.querySelectorAll('.tree-row.selected')];
        $('hide').textContent = rows.every(row => row.dataset.hidden === 'true') ? '恢复' : '隐藏';
    } else {
        $('hide').textContent = '隐藏';
    }
}

function refreshSelectionKind() {
    const kinds = new Set(
        [...selected].map(path => selectedItemKinds.get(path)).filter(Boolean),
    );
    selectionKind = !selected.size ? null : (kinds.size === 1 ? [...kinds][0] : 'mixed');
}

function selectMediaItem(item) {
    selected.add(item.path);
    selectedItemKinds.set(item.path, item.kind);
    if (/^[0-9a-f]{64}$/.test(item.media_id || '')) {
        selectedItemResourceIDs.set(item.path, item.media_id);
    }
}

function mediaMutationText(item) {
    if (item.mutation_state === 'pending_delete') return '删除待完成';
    if (item.mutation_state) return item.rename_target ? `改名恢复中 → ${item.rename_target}` : '资源变更待完成';
    return item.kind === 'file' ? formatSize(item.size) : '';
}

function clearMediaSelection() {
    selected.clear();
    selectedItemKinds.clear();
    selectedItemResourceIDs.clear();
    selectionKind = null;
    selectionAnchorPath = null;
}

function toggleSelection(item, event = {}) {
    const additive = Boolean(event.ctrlKey || event.metaKey);
    const rangeEnd = visibleMediaItems.findIndex(candidate => candidate.path === item.path);
    const rangeStart = visibleMediaItems.findIndex(candidate => candidate.path === selectionAnchorPath);

    if (event.shiftKey && rangeStart >= 0 && rangeEnd >= 0) {
        if (!additive) {
            selected.clear();
            selectedItemKinds.clear();
            selectedItemResourceIDs.clear();
        }
        const start = Math.min(rangeStart, rangeEnd);
        const end = Math.max(rangeStart, rangeEnd);
        for (const candidate of visibleMediaItems.slice(start, end + 1)) selectMediaItem(candidate);
    } else if (additive) {
        if (selected.has(item.path)) {
            selected.delete(item.path);
            selectedItemKinds.delete(item.path);
            selectedItemResourceIDs.delete(item.path);
        } else {
            selectMediaItem(item);
        }
        selectionAnchorPath = item.path;
    } else {
        selected.clear();
        selectedItemKinds.clear();
        selectedItemResourceIDs.clear();
        selectMediaItem(item);
        selectionAnchorPath = item.path;
    }

    refreshSelectionKind();
    for (const row of document.querySelectorAll('.tree-row[data-path]')) {
        row.classList.toggle('selected', selected.has(row.dataset.path));
    }
    updateToolbar();
}

let latestTreeRequest = 0;

async function renderTree() {
    const rawQuery = $('mediaSearch').value.trim();
    const searching = Boolean(rawQuery);
    if (searching && !currentPath) {
        $('mediaSearch').value = '';
        alert('禁止在 data/media 执行全局搜索，请先进入 music、vido 或 lyrics');
    }
    const activeQuery = currentPath ? $('mediaSearch').value.trim() : '';
    const scopedSearch = Boolean(activeQuery);
    const endpoint = scopedSearch
        ? `/api/v1/media/admin/tree/search?q=${encodeURIComponent(activeQuery)}&path=${encodeURIComponent(currentPath)}`
        : `/api/v1/media/admin/tree?path=${encodeURIComponent(currentPath)}`;
    const request = ++latestTreeRequest;
    let data;
    try {
        data = await api(endpoint);
    } catch (error) {
        if (request !== latestTreeRequest) return;
        throw error;
    }
    if (request !== latestTreeRequest) return;
    visibleMediaItems = data.items || [];
    for (const item of visibleMediaItems) {
        const resourceID = selectedItemResourceIDs.get(item.path);
        if (resourceID && item.media_id !== resourceID) {
            selected.delete(item.path);
            selectedItemKinds.delete(item.path);
            selectedItemResourceIDs.delete(item.path);
        }
    }
    refreshSelectionKind();
    $('mediaSearch').disabled = !currentPath;
    $('mediaSearch').placeholder = currentPath
        ? `仅搜索 /data/media/${currentPath} 及其子目录`
        : '请先进入 music、vido 或 lyrics 后搜索';
    $('pathbar').textContent = scopedSearch
        ? `/${currentPath} 内搜索：${activeQuery} · ${data.items.length}${data.truncated ? '+' : ''} 项`
        : `/${currentPath}`;
    const tree = $('tree');
    tree.innerHTML = '';

    if (currentPath && !scopedSearch) {
        const up = document.createElement('div');
        up.className = 'tree-row';
        up.innerHTML = '<span class="kind">↩</span><span class="name">返回上级</span>';
        up.onclick = () => {
            currentPath = currentPath.split('/').slice(0, -1).join('/');
            clearMediaSelection();
            renderTree();
        };
        tree.appendChild(up);
    }

    for (const item of data.items) {
        const row = document.createElement('div');
        row.className = `tree-row${selected.has(item.path) ? ' selected' : ''}${item.hidden ? ' hidden-item' : ''}`;
        row.dataset.path = item.path;
        row.dataset.hidden = String(item.hidden);
        row.dataset.hideable = String(item.hideable === true);
        row.dataset.mutationState = item.mutation_state || '';
        const pathDetail = scopedSearch
            ? `<small class="tree-path">媒体路径 ${expandableFilename(`/${item.path.split('/').slice(1).join('/')}`, 72)}</small>`
            : '';
        row.innerHTML = `<span class="kind">${item.kind === 'directory' ? '📁' : '📄'}</span>`
            + `<span class="tree-label"><span class="name" title="${escapeHtml(item.name)}">${expandableFilename(item.name, 52)}</span>${pathDetail}</span>`
            + `<small>${escapeHtml(mediaMutationText(item))}</small>`;
        bindExpandableFilenames(row);
        row.onclick = event => {
            event.stopPropagation();
            toggleSelection(item, event);
        };
        row.ondblclick = event => {
            event.stopPropagation();
            if (item.kind === 'directory' && !item.mutation_state) {
                currentPath = item.path;
                clearMediaSelection();
                renderTree();
            }
        };
        tree.appendChild(row);
    }
    updateToolbar();
}

function setUploadControlsDisabled(disabled) {
    uploadRunning = disabled;
    $('uploadBtn').disabled = disabled;
    $('uploadFiles').disabled = disabled;
    $('uploadFolder').disabled = disabled;
    $('uploadLyrics').disabled = disabled;
    $('uploadLyricsFolder').disabled = disabled;
    $('fileInput').disabled = disabled;
    $('folderInput').disabled = disabled;
    $('lyricsInput').disabled = disabled;
    $('lyricsFolderInput').disabled = disabled;
}

function setProgress(elementId, percentId, value) {
    const bounded = Math.max(0, Math.min(100, value));
    $(elementId).value = bounded;
    $(percentId).textContent = `${Math.round(bounded)}%`;
}

function addUploadResult(name, status, message) {
    const row = document.createElement('div');
    row.className = `upload-result ${status}`;
    const marker = status === 'ok' ? '✓' : status === 'skip' ? '–' : '✗';
    row.textContent = `${marker} ${name}${message ? ` — ${message}` : ''}`;
    $('uploadResults').appendChild(row);
    $('uploadResults').scrollTop = $('uploadResults').scrollHeight;
}

function parseXhrData(xhr) {
    if (xhr.response && typeof xhr.response === 'object') return xhr.response;
    try {
        return JSON.parse(xhr.responseText || '{}');
    } catch (_error) {
        return {};
    }
}

function unlinkedLyricTracks(tracks) {
    return (tracks || []).filter(track => !track.lyric_path);
}

function lyricUsageMatches(item, kind) {
    const filter = $(kind === 'track' ? 'lyricsTrackUsage' : 'lyricsFileUsage').value;
    if (kind === 'lyric' && item.linked_count == null) return filter === 'all';
    const used = kind === 'track' ? Boolean(item.lyric_path) : Number(item.linked_count || 0) > 0;
    return filter === 'all' || (filter === 'used' && used) || (filter === 'unused' && !used);
}

function visibleLyricItems(kind) {
    const source = kind === 'track' ? lyricCatalog?.tracks : lyricCatalog?.lyrics;
    return (source || []).filter(item => lyricUsageMatches(item, kind));
}

function updateLyricActions() {
    $('lyricsAutoLink').disabled = !lyricCatalog || lyricLoading || lyricSaving;
    $('lyricsSaveLink').disabled = lyricSaving || (!lyricEdits.size);
}

function renderLyricRelationJson() {
    updateLyricActions();
    const paths = new Set(lyricOrigin ? lyricCatalog.tracks.filter(track => track.lyric_path === lyricOrigin.path).map(track => track.path) : []);
    for (const [path, linked] of lyricEdits) {
        if (linked) paths.add(path);
        else paths.delete(path);
    }
    $('lyricsRelationJson').textContent = JSON.stringify({
        '歌词': lyricOrigin?.path || null,
        '曲目': [...paths].sort((left, right) => left.localeCompare(right, 'zh-Hans-CN')),
        '待解除关联': [...lyricEdits].filter(([, linked]) => !linked).map(([path]) => path),
    }, null, 2);
}

function clearLyricSelection() {
    lyricOrigin = null;
    lyricEdits.clear();
    lyricTrackAnchor = null;
    $('lyricsSaveLink').classList.add('hidden');
}

function exitLyricSelection(message = '请选择一份歌词') {
    if (lyricSaving) return;
    clearLyricSelection();
    $('lyricsModeStatus').textContent = message;
    renderLyricObjects();
    renderLyricRelationJson();
}

function activateLyric(path) {
    lyricOrigin = {kind: 'lyric', path};
    lyricEdits.clear();
    lyricTrackAnchor = null;
    $('lyricsSaveLink').classList.remove('hidden');
    $('lyricsModeStatus').textContent = `正在编辑：${path}；点击曲目添加或取消，Esc 退出`;
    renderLyricObjects();
    renderLyricRelationJson();
}

function toggleLyricTrack(path, event) {
    if (!lyricOrigin) return;
    const items = visibleLyricItems('track');
    const index = items.findIndex(item => item.path === path);
    if (index < 0) return;
    const link = !lyricTrackSelected(items[index]);
    const anchor = event.shiftKey && lyricTrackAnchor !== null ? lyricTrackAnchor : index;
    for (const item of items.slice(Math.min(anchor, index), Math.max(anchor, index) + 1)) {
        setLyricTrackEdit(item, link);
    }
    lyricTrackAnchor = index;
    renderLyricObjects();
    renderLyricRelationJson();
}

function lyricTrackSelected(item) {
    if (!lyricOrigin) return false;
    return lyricEdits.get(item.path) ?? (item.lyric_path === lyricOrigin.path);
}

function setLyricTrackEdit(item, linked) {
    if (linked === (item.lyric_path === lyricOrigin.path)) lyricEdits.delete(item.path);
    else lyricEdits.set(item.path, linked);
}

function selectLyricObject(kind, path, event) {
    if (lyricSaving) return;
    if (kind === 'lyric') {
        if (lyricOrigin?.path === path) exitLyricSelection();
        else activateLyric(path);
        return;
    }
    toggleLyricTrack(path, event);
}

function lyricObjectButton(item, kind) {
    const button = document.createElement('button');
    button.type = 'button';
    button.className = 'lyrics-object';
    const path = item.path;
    const isOrigin = lyricOrigin?.path === path;
    const isTarget = kind === 'track' && lyricTrackSelected(item);
    const used = kind === 'track' ? Boolean(item.lyric_path) : Number(item.linked_count || 0) > 0;
    button.classList.toggle('selected', isOrigin);
    button.classList.toggle('linked', isTarget || (!lyricOrigin && used));
    button.disabled = kind === 'track' && !lyricOrigin;
    const count = kind === 'track' ? (item.lyric_path ? '已关联' : '未关联') : (item.linked_count == null ? '关联数未知' : `${item.linked_count} 首`);
    const displayPath = `/${path.split('/').slice(1).join('/')}`;
    button.innerHTML = `<span class="lyrics-object-label" title="${escapeHtml(path)}"><strong>${expandableFilename(item.name, 34)}</strong><small>媒体路径 ${expandableFilename(displayPath, 52)}</small></span><small>${count}</small>`;
    bindExpandableFilenames(button);
    button.onclick = event => {
        if (event.detail > 1) return;
        selectLyricObject(kind, path, event);
    };
    if (kind === 'lyric') {
        button.ondblclick = async event => {
            event.preventDefault();
            event.stopPropagation();
            if (lyricSaving) return;
            if (lyricOrigin?.path !== path) activateLyric(path);
            const filename = path.split('/').pop() || item.name;
            $('lyricsTrackFilter').value = filename.replace(/\.lrc$/i, '');
            $('lyricsTrackUsage').value = 'unused';
            resetLyricPage('track');
            lyricTrackAnchor = null;
            try {
                if (!await loadLyricCatalog()) return;
                if (lyricOrigin?.path !== path || lyricSaving) return;
                const unlinkedTracks = unlinkedLyricTracks(lyricCatalog.tracks);
                for (const track of unlinkedTracks) setLyricTrackEdit(track, true);
                $('lyricsModeStatus').textContent = `已选择歌词，并选中 ${unlinkedTracks.length} 条本页未关联搜索结果；请确认后保存`;
                renderLyricObjects();
                renderLyricRelationJson();
            } catch (error) {
                alert(error.message);
            }
        };
    }
    return button;
}

function lyricDirectoryButton(item, kind) {
    const button = document.createElement('button');
    button.type = 'button';
    button.className = 'lyrics-object lyrics-directory';
    button.innerHTML = `<span class="lyrics-object-label" title="${escapeHtml(item.path)}"><strong>📁 ${expandableFilename(item.name, 34)}</strong><small>/data/media/${expandableFilename(item.path, 52)}</small></span><small>进入</small>`;
    bindExpandableFilenames(button);
    button.onclick = () => {
        lyricScopes[kind] = item.path;
        resetLyricPage(kind);
        const filter = kind === 'track' ? $('lyricsTrackFilter') : $('lyricsFileFilter');
        filter.value = '';
        lyricTrackAnchor = null;
        loadLyricCatalog().catch(error => alert(error.message));
    };
    return button;
}

function lyricUpButton(kind) {
    const root = kind === 'track' ? 'music' : 'lyrics';
    if (lyricScopes[kind] === root) return null;
    const button = document.createElement('button');
    button.type = 'button';
    button.className = 'lyrics-object lyrics-directory';
    button.innerHTML = '<span class="lyrics-object-label"><strong>↩ 返回上级</strong></span>';
    button.onclick = () => {
        lyricScopes[kind] = lyricScopes[kind].split('/').slice(0, -1).join('/');
        resetLyricPage(kind);
        const filter = kind === 'track' ? $('lyricsTrackFilter') : $('lyricsFileFilter');
        filter.value = '';
        lyricTrackAnchor = null;
        loadLyricCatalog().catch(error => alert(error.message));
    };
    return button;
}

function lyricPageButton(kind, next) {
    const available = next ? lyricCatalog.next?.[kind] : lyricCursorHistory[kind].length;
    if (!available) return null;
    const button = document.createElement('button');
    button.type = 'button';
    button.className = 'lyrics-object lyrics-directory';
    button.textContent = next ? '下一页' : '上一页';
    button.onclick = async () => {
        lyricTrackAnchor = null;
        const old = lyricCursors[kind];
        const history = [...lyricCursorHistory[kind]];
        if (next) {
            lyricCursorHistory[kind].push(old);
            lyricCursors[kind] = lyricCatalog.next[kind];
        } else {
            lyricCursors[kind] = lyricCursorHistory[kind].pop();
        }
        try {
            await loadLyricCatalog();
        } catch (error) {
            lyricCursors[kind] = old;
            lyricCursorHistory[kind] = history;
            alert(`翻页失败，请刷新目录后重试：${error.message}`);
        }
    };
    return button;
}

function renderLyricObjects() {
    if (!lyricCatalog) return;
    const tracks = $('lyricsTrackList');
    const files = $('lyricsFileList');
    tracks.innerHTML = '';
    files.innerHTML = '';
    const trackSearching = Boolean($('lyricsTrackFilter').value.trim());
    const lyricSearching = Boolean($('lyricsFileFilter').value.trim());
    const trackUp = !trackSearching ? lyricUpButton('track') : null;
    const lyricUp = !lyricSearching ? lyricUpButton('lyric') : null;
    if (lyricUp) files.appendChild(lyricUp);
    if (trackUp) tracks.appendChild(trackUp);
    if (!lyricSearching) {
        for (const item of lyricCatalog.lyric_directories || []) files.appendChild(lyricDirectoryButton(item, 'lyric'));
    }
    if (!trackSearching) {
        for (const item of lyricCatalog.track_directories || []) tracks.appendChild(lyricDirectoryButton(item, 'track'));
    }
    for (const item of visibleLyricItems('lyric')) files.appendChild(lyricObjectButton(item, 'lyric'));
    for (const item of visibleLyricItems('track')) tracks.appendChild(lyricObjectButton(item, 'track'));
    for (const [kind, list] of [['track', tracks], ['lyric', files]]) {
        for (const next of [false, true]) {
            const button = lyricPageButton(kind, next);
            if (button) list.appendChild(button);
        }
    }
    if (!files.children.length) files.innerHTML = '<div class="lyrics-empty">没有符合条件的歌词</div>';
    if (!tracks.children.length) tracks.innerHTML = '<div class="lyrics-empty">没有符合条件的曲目</div>';
}

async function loadLyricCatalog() {
    const request = ++lyricCatalogRequest;
    lyricCatalogController?.abort();
    const controller = new AbortController();
    lyricCatalogController = controller;
    lyricLoading = true;
    updateLyricActions();
    const params = new URLSearchParams({
        track_path: lyricScopes.track,
        lyric_path: lyricScopes.lyric,
    });
    const trackQuery = $('lyricsTrackFilter').value.trim();
    const lyricQuery = $('lyricsFileFilter').value.trim();
    const lyricUsage = $('lyricsFileUsage');
    if (trackQuery) params.set('track_q', trackQuery);
    if (lyricQuery) params.set('lyric_q', lyricQuery);
    if (lyricUsage.value !== 'all') params.set('lyric_usage', lyricUsage.value);
    if (lyricCursors.track) params.set('track_cursor', lyricCursors.track);
    if (lyricCursors.lyric) params.set('lyric_cursor', lyricCursors.lyric);
    let data;
    try {
        data = await api(`/api/v1/media/admin/lyrics/catalog?${params}`, {signal: controller.signal});
    } catch (error) {
        if (!controller.signal.aborted && request === lyricCatalogRequest) throw error;
        return;
    } finally {
        if (request === lyricCatalogRequest) {
            lyricCatalogController = null;
            lyricLoading = false;
            updateLyricActions();
        }
    }
    if (controller.signal.aborted || request !== lyricCatalogRequest) return;
    lyricCatalog = data;
    lyricScopes = {...lyricScopes, ...lyricCatalog.scopes};
    for (const id of ['lyricsTrackFilter', 'lyricsFileFilter']) {
        $(id).placeholder = '搜索当前目录及其子目录';
    }
    lyricUsage.disabled = lyricCatalog.lyric_usage_filter !== true;
    lyricUsage.title = lyricUsage.disabled ? '未能完整统计当前范围，请缩小目录后重试' : '按当前曲目目录及子目录统计';
    if (lyricUsage.disabled) lyricUsage.value = 'all';
    const pathLabel = (kind, query) => {
        const base = `/data/media/${lyricScopes[kind]}`;
        const scope = query ? ` 内搜索：${query}` : '';
        return base + (scope || '（当前目录）');
    };
    const trackPathLabel = pathLabel('track', trackQuery);
    const lyricPathLabel = pathLabel('lyric', lyricQuery);
    $('lyricsTrackPath').innerHTML = expandableFilename(trackPathLabel, 88);
    $('lyricsFilePath').innerHTML = expandableFilename(lyricPathLabel, 88);
    bindExpandableFilenames($('lyricsTrackPath'));
    bindExpandableFilenames($('lyricsFilePath'));
    const pageCounts = lyricCatalog.counts_scope === 'page';
    const countPrefix = pageCounts ? '本页 ' : '';
    const trackDirectories = lyricCatalog.track_directories?.length || 0;
    const lyricDirectories = lyricCatalog.lyric_directories?.length || 0;
    const countLabel = (count, directories) => pageCounts && count === 0 && directories
        ? `本页 ${directories} 个目录` : countPrefix + count;
    $('lyricsTrackCount').textContent = countLabel(lyricCatalog.counts.tracks, trackDirectories);
    $('lyricsFileCount').textContent = countLabel(lyricCatalog.counts.lyrics, lyricDirectories);
    $('lyricsRelationCount').textContent = pageCounts && lyricCatalog.counts.tracks === 0 && trackDirectories
        ? '进入曲目目录查看' : countPrefix + lyricCatalog.counts.relations;
    $('lyricsAutoLink').title = '匹配当前曲目和歌词目录及其子目录';
    renderLyricObjects();
    renderLyricRelationJson();
    return true;
}

$('lyricsRefresh').onclick = () => {
    resetLyricPage('track');
    resetLyricPage('lyric');
    lyricTrackAnchor = null;
    loadLyricCatalog().catch(error => alert(error.message));
};
$('lyricsAutoLink').onclick = async () => {
    if (!lyricCatalog || lyricLoading || lyricSaving) return;
    if (lyricEdits.size) {
        $('lyricsModeStatus').textContent = '请先保存或退出当前编辑，再执行同名关联';
        return;
    }
    lyricSaving = true;
    updateLyricActions();
    const status = $('lyricsModeStatus');
    const previousStatus = status.textContent;
    status.textContent = '正在按同名关联…';
    const body = {manual: true, track_path: lyricScopes.track, lyric_path: lyricScopes.lyric};
    let summary = '';
    try {
        const result = await api('/api/v1/media/admin/lyrics/auto-relate', {
            method: 'POST', headers: requestHeaders(), body: JSON.stringify(body),
        });
        summary = `同名关联完成：关联 ${result.linked}，保留 ${result.preserved}，无匹配 ${result.unmatched}，歧义 ${result.ambiguous}`;
        resetLyricPage('track');
        resetLyricPage('lyric');
        lyricTrackAnchor = null;
        await loadLyricCatalog();
        status.textContent = summary;
    } catch (error) {
        if (summary) {
            status.textContent = `${summary}；刷新失败，可点击刷新重试`;
            renderLyricObjects();
            renderLyricRelationJson();
        } else {
            status.textContent = previousStatus;
            alert(error.message);
        }
    } finally {
        lyricSaving = false;
        updateLyricActions();
    }
};
for (const id of ['lyricsTrackFilter', 'lyricsFileFilter']) {
    $(id).oninput = () => {
        clearTimeout(lyricSearchTimer);
        lyricCatalogController?.abort();
        lyricTrackAnchor = null;
        resetLyricPage(id === 'lyricsTrackFilter' ? 'track' : 'lyric');
        lyricSearchTimer = setTimeout(() => loadLyricCatalog().catch(error => alert(error.message)), 220);
    };
}
for (const id of ['lyricsTrackUsage', 'lyricsFileUsage']) {
    $(id).onchange = () => {
        lyricTrackAnchor = null;
        if (id === 'lyricsFileUsage') {
            resetLyricPage('lyric');
            return loadLyricCatalog().catch(error => alert(error.message));
        }
        renderLyricObjects();
    };
}
$('mediaSearch').oninput = () => {
    ++latestTreeRequest;
    clearTimeout(mediaSearchTimer);
    clearMediaSelection();
    mediaSearchTimer = setTimeout(() => renderTree().catch(error => alert(error.message)), 220);
};

globalThis.addEventListener?.('keydown', event => {
    if (event.key === 'Escape' && lyricOrigin) exitLyricSelection();
});

$('lyricsSaveLink').onclick = async () => {
    if (!lyricOrigin || lyricSaving) return;
    if (!lyricEdits.size) return;
    const limit = Math.min(200, uploadLimits.max_batch_files || 200);
    if (lyricEdits.size > limit) {
        alert(`一次最多保存 ${limit} 条关联变更，请减少本次勾选后重试`);
        return;
    }
    lyricSaving = true;
    updateLyricActions();
    const savedPath = lyricOrigin.path;
    const body = {
        origin_kind: 'lyric', origin_path: savedPath,
        linked_paths: [...lyricEdits].filter(([, linked]) => linked).map(([path]) => path),
        unlinked_paths: [...lyricEdits].filter(([, linked]) => !linked).map(([path]) => path),
    };
    let saved = false;
    try {
        await api('/api/v1/media/admin/lyrics/relations', {
            method: 'POST', headers: requestHeaders(), body: JSON.stringify(body),
        });
        saved = true;
        // The mutation succeeded even if the subsequent read fails.
        for (const track of lyricCatalog.tracks) {
            if (lyricEdits.has(track.path)) track.lyric_path = lyricEdits.get(track.path) ? savedPath : null;
        }
        lyricEdits.clear();
        resetLyricPage('track');
        lyricTrackAnchor = null;
        await loadLyricCatalog();
        if (lyricOrigin?.path === savedPath) {
            $('lyricsModeStatus').textContent = `已保存：${savedPath}；再次点击歌词或按 Esc 退出`;
        }
        renderLyricObjects();
        renderLyricRelationJson();
    } catch (error) {
        if (saved) {
            $('lyricsModeStatus').textContent = `已保存：${savedPath}；刷新失败，可点击刷新重试`;
            renderLyricObjects();
            renderLyricRelationJson();
        } else {
            alert(error.message);
        }
    } finally {
        lyricSaving = false;
        updateLyricActions();
    }
};

function securityButton(label, className, handler) {
    const button = document.createElement('button');
    button.type = 'button';
    button.textContent = label;
    if (className) button.className = className;
    button.onclick = async () => {
        button.disabled = true;
        try {
            await handler();
            await loadSecurityStatus(true);
        } catch (error) {
            alert(error.message);
        } finally {
            button.disabled = false;
        }
    };
    return button;
}

function renderSecurityList(data) {
    const validCount = (value, minimum = 0) => Number.isSafeInteger(value) && value >= minimum;
    const validEntry = entry => typeof entry?.ip === 'string' && entry.ip && validCount(entry.attack_count);
    const page = data?.pagination;
    if (!validCount(data?.active_ban_count) || !validCount(data.whitelist_count) || !validCount(data.legal_api_count) ||
        !validCount(data.threshold) || !validCount(page?.total) || !validCount(page.page, 1) || !validCount(page.pages, 1) ||
        !Array.isArray(data.events) || !data.events.every(event => validEntry(event) && validCount(event.ban_count)) ||
        !Array.isArray(data.whitelist) || !data.whitelist.every(validEntry) || !Array.isArray(data.port_whitelist)) {
        throw new Error('IP 安全统计数据无效');
    }
    $('legalApiCount').textContent = String(data.legal_api_count);
    $('activeBanCount').textContent = String(data.active_ban_count);
    $('whitelistCount').textContent = String(data.whitelist_count);
    $('securitySummary').textContent = data.threshold === 0
        ? 'HTTPS 404/405 和 TCP 443 连接不计入自动封禁'
        : `HTTP 路由错误阈值 ${data.threshold} 次，TCP 443 连接不计入自动封禁`;

    const banList = $('banList');
    banList.innerHTML = '';
    if (!data.events.length) {
        const empty = document.createElement('div');
        empty.className = 'security-empty';
        empty.textContent = '当前页没有非白名单 IP';
        banList.appendChild(empty);
    }
    for (const event of data.events) {
        const row = document.createElement('div');
        row.className = `security-row ${event.status || ''}${event.active ? ' active' : ''}${event.whitelisted ? ' whitelisted' : ''}`;
        const main = document.createElement('div');
        main.className = 'security-row-main';
        const ip = document.createElement('div');
        ip.className = 'security-ip';
        ip.textContent = event.ip;
        const meta = document.createElement('div');
        meta.className = 'security-meta';
        const statuses = {
            active: '临时封禁',
            observed: '攻击观察中（未封禁）',
            history: '历史封禁过',
            permanent: '已永久封禁',
        };
        const lastAttack = event.last_attack_at || '无攻击时间';
        meta.textContent = `${statuses[event.status] || event.status} · 攻击 ${event.attack_count} 次 · 最近攻击 ${lastAttack} · 累计封禁 ${event.ban_count} 次`;
        const path = document.createElement('div');
        path.className = 'security-path';
        if (event.banned_at) meta.textContent += ` · 最近封禁 ${event.banned_at}`;
        path.textContent = event.reason || '';
        main.append(ip, meta, path);
        const actions = document.createElement('div');
        actions.className = 'security-actions';
        if (event.active) {
            actions.appendChild(securityButton('解封', 'danger', () => api('/api/v1/media/admin/security/unban', {
                method: 'POST', headers: requestHeaders(), body: JSON.stringify({ip: event.ip}),
            })));
        }
        if (!event.whitelisted) {
            actions.appendChild(securityButton('加白', 'allow', () => api('/api/v1/media/admin/security/whitelist', {
                method: 'POST', headers: requestHeaders(), body: JSON.stringify({ip: event.ip, note: 'Admin 封禁列表加白'}),
            })));
            if (!event.active) {
                actions.appendChild(securityButton('重新封禁', 'danger', async () => {
                    const reason = prompt('请输入重新封禁原因:');
                    if (!reason?.trim()) return;
                    await api('/api/v1/media/admin/security/reban', {
                        method: 'POST',
                        headers: requestHeaders(),
                        body: JSON.stringify({ip: event.ip, reason: reason.trim()}),
                    });
                }));
            }
            if (!event.active || event.ban_kind !== 'permanent') {
                actions.appendChild(securityButton('永久拉黑', 'danger', async () => {
                    const reason = prompt(`请输入永久拉黑 ${event.ip} 的原因:`);
                    if (!reason?.trim()) return;
                    if (!confirm(`确认永久拉黑 ${event.ip}？该封禁不会自动到期。`)) return;
                    await api('/api/v1/media/admin/security/permanent-ban', {
                        method: 'POST',
                        headers: requestHeaders(),
                        body: JSON.stringify({ip: event.ip, reason: reason.trim()}),
                    });
                }));
            }
        }
        row.append(main, actions);
        banList.appendChild(row);
    }

    renderPortRules(data.port_whitelist);
    const whitelistList = $('whitelistList');
    whitelistList.innerHTML = '';
    if (!data.whitelist.length) {
        const empty = document.createElement('div');
        empty.className = 'security-empty';
        empty.textContent = '当前页没有白名单 IP';
        whitelistList.appendChild(empty);
    }
    for (const entry of data.whitelist) {
        const row = document.createElement('div');
        row.className = 'security-row whitelisted';
        const main = document.createElement('div');
        main.className = 'security-row-main';
        const ip = document.createElement('div');
        ip.className = 'security-ip';
        ip.textContent = entry.ip;
        const meta = document.createElement('div');
        meta.className = 'security-meta';
        const lastAttack = entry.last_attack_at || '无攻击时间';
        meta.textContent = `白名单 · 攻击 ${entry.attack_count} 次 · 最近攻击 ${lastAttack} · ${entry.note || '无备注'}`;
        main.append(ip, meta);
        if (entry.protected_by) {
            meta.textContent = '系统保护 · 已配对存储节点';
            for (const owner of entry.protected_by.split('\n')) {
                const line = document.createElement('div');
                line.textContent = owner;
                meta.appendChild(line);
            }
            row.appendChild(main);
            whitelistList.appendChild(row);
            continue;
        }
        const actions = document.createElement('div');
        actions.className = 'security-actions';
        actions.appendChild(securityButton('移出', 'danger', () => api('/api/v1/media/admin/security/whitelist/remove', {
            method: 'POST', headers: requestHeaders(), body: JSON.stringify({ip: entry.ip}),
        })));
        row.append(main, actions);
        whitelistList.appendChild(row);
    }

    securityPage = page.page;
    securityPages = page.pages;
    $('securityPageInfo').textContent = `第 ${securityPage} / ${securityPages} 页，共 ${page.total} 个 IP（含白名单）`;
    $('securityPrev').disabled = securityPage <= 1;
    $('securityNext').disabled = securityPage >= securityPages;
}

function showHostPolicy(state) {
    let result = '未确认';
    if (state === 'healthy') result = '正常';
    if (state === 'unavailable') result = '不可用';
    if (state === 'stale') result = '状态已过期';
    $('hostPolicyStatus').textContent = '主站本机防火墙同步' + result;
}

async function loadHostPorts(force) {
    const status = $('hostMonitorStatus');
    const result = $('hostPortsResult');
    try {
        const report = await readHostPorts('/api/v1/media/admin/security/host-ports', force);
        if (report === undefined) return;
        // The Master determines freshness against its own clock.
        const checked = typeof report?.checked_at === 'string' ? Date.parse(report.checked_at) : NaN;
        const when = Number.isFinite(checked) ? new Date(checked).toLocaleString() : '';
        if (report?.state !== 'healthy' || !when) {
            showHostPolicy();
            const reason = report?.state === 'stale' ? '报告已过期' : '报告不可用';
            status.textContent = `主站端口监测未确认（${reason}）`;
            result.textContent = [reason, when].filter(Boolean).join(' · ');
            return;
        }
        const rows = [];
        for (const family of ['ipv4', 'ipv6']) {
            const ports = report[family] === undefined ? [] : report[family];
            if (!Array.isArray(ports)) throw new Error('端口报告格式无效');
            for (const port of ports) {
                if (!['tcp', 'udp'].includes(port?.Protocol) || typeof port.Destination !== 'string' || !port.Destination ||
                    !Number.isInteger(port.Port) || port.Port < 1 || port.Port > 65535) throw new Error('端口报告格式无效');
                rows.push([family.toUpperCase(), port.Protocol.toUpperCase(), port.Destination, port.Port].join('  '));
            }
        }
        const {self_ips: addresses = []} = report;
        if (!Array.isArray(addresses) || !addresses.every(ip => typeof ip === 'string' && ip.trim())) {
            throw new Error('主站地址格式无效');
        }
        showHostPolicy(report.policy_state);
        if (report.capture_state === 'healthy' && addresses.length) {
            status.textContent = '主站端口监测正常（不含其他节点）';
        } else {
            const reason = report.capture_state === 'stale' ? '采集已过期' : '采集状态不可用';
            status.textContent = `主站端口监测未确认（${reason}）`;
        }
        result.textContent = ['最近检测 ' + when,
            ...(addresses.length ? ['宿主机自身地址（系统保护）', ...addresses] : ['主站地址不可用']),
            ...(rows.length ? rows : ['未检测到监听或映射端口'])].join('\n');
    } catch (error) {
        showHostPolicy();
        status.textContent = '主站端口监测未确认（读取失败）';
        result.textContent = '读取端口状态失败：' + error.message;
    }
}

// Each list owns its current request. Polls yield to operator actions,
// and a response already being decoded cannot undo a newer selection.
function createListReader() {
    let pending = null;
    return async (url, force = true) => {
        if (pending && !force) return;
        pending?.abort();
        const request = new AbortController();
        pending = request;
        try {
            const data = await api(url, {signal: request.signal});
            if (!request.signal.aborted) return data;
        } catch (error) {
            if (!request.signal.aborted) throw error;
        } finally {
            if (pending === request) pending = null;
        }
    };
}

const readSecurity = createListReader();
const readHostPorts = createListReader();
const readNetwork = createListReader();

async function loadSecurityStatus(force = false) {
    if (document.hidden && !force) return;
    void loadHostPorts(force);
    try {
        const params = new URLSearchParams({
            sort_order: $('securityIpOrder').value,
            page: String(securityPage),
            page_size: '100',
        });
        const ip = $('securityIpFilter').value.trim();
        const status = $('securityStatusFilter').value;
        params.set('match_mode', $('securityMatchMode').value);
        if (ip) params.set('ip', ip);
        if (status) params.set('status', status);
        const data = await readSecurity(`/api/v1/media/admin/security/blocks?${params}`, force);
        if (data !== undefined) renderSecurityList(data);
    } catch (error) {
        for (const id of ['legalApiCount', 'activeBanCount', 'whitelistCount', 'portRuleCount']) $(id).textContent = '未知';
        for (const id of ['banList', 'whitelistList', 'portRuleList']) $(id).replaceChildren();
        $('securityPrev').disabled = $('securityNext').disabled = true;
        $('securityPageInfo').textContent = 'IP 列表不可用';
        $('securitySummary').textContent = `加载失败：${error.message}`;
    }
}

$('securityRefresh').onclick = () => loadSecurityStatus(true);
$('securityFilterForm').onsubmit = event => {
    event.preventDefault();
    securityPage = 1;
    loadSecurityStatus(true);
};

function updateIpSearchPlaceholders() {
    const securityFuzzy = $('securityMatchMode').value === 'fuzzy';
    $('securityIpFilter').placeholder = securityFuzzy ? 'IP 片段（至少 3 个字符）' : '精确 IP（可选）';
    const networkFuzzy = $('networkMatchMode').value === 'fuzzy';
    $('networkPublicIp').placeholder = networkFuzzy ? '公网 IP 片段（至少 3 字符）' : '公网 IP（精确查询）';
    $('networkWebrtcIp').placeholder = networkFuzzy ? 'WebRTC IP 片段（至少 3 字符）' : 'WebRTC IP（精确查询）';
}

function middleEllipsis(value, maximum = 42) {
    const characters = Array.from(String(value));
    if (characters.length <= maximum) return {text: characters.join(''), truncated: false};
    const head = Math.ceil((maximum - 3) / 2);
    const tail = Math.floor((maximum - 3) / 2);
    return {text: `${characters.slice(0, head).join('')}...${characters.slice(-tail).join('')}`, truncated: true};
}

function expandableFilename(value, maximum = 42) {
    const full = String(value);
    const display = middleEllipsis(full, maximum);
    if (!display.truncated) return `<span class="filename-full">${escapeHtml(full)}</span>`;
    return `<span class="filename-toggle" role="button" tabindex="0" aria-expanded="false" data-full="${escapeHtml(full)}" data-short="${escapeHtml(display.text)}" title="点击展开完整名称">${escapeHtml(display.text)}</span>`;
}

function bindExpandableFilenames(root) {
    for (const element of root.querySelectorAll('.filename-toggle')) {
        const toggle = event => {
            event.stopPropagation();
            const expanded = element.getAttribute('aria-expanded') === 'true';
            element.setAttribute('aria-expanded', String(!expanded));
            element.textContent = expanded ? element.dataset.short : element.dataset.full;
            element.title = expanded ? '点击展开完整名称' : '点击收起名称';
        };
        element.onclick = toggle;
        element.onkeydown = event => {
            if (event.key === 'Enter' || event.key === ' ') {
                event.preventDefault();
                toggle(event);
            }
        };
    }
}

$('securityMatchMode').onchange = updateIpSearchPlaceholders;
$('networkMatchMode').onchange = updateIpSearchPlaceholders;
updateIpSearchPlaceholders();
$('securityPrev').onclick = () => {
    if (securityPage > 1) {
        securityPage -= 1;
        loadSecurityStatus(true);
    }
};
$('securityNext').onclick = () => {
    if (securityPage < securityPages) {
        securityPage += 1;
        loadSecurityStatus(true);
    }
};
function changePortRule(operation, rule) {
    return api('/api/v1/media/admin/security/port-whitelist/' + operation, {
        method: 'POST', headers: requestHeaders(), body: JSON.stringify(rule),
    });
}
function renderPortRules(rules) {
    const list = $('portRuleList');
    list.innerHTML = '';
    $('portRuleCount').textContent = '(' + rules.length + ')';
    for (const rule of rules) {
        const row = document.createElement('div');
        row.className = 'security-row whitelisted';
        const label = document.createElement('span');
        const scope = rule.ip === '::' ? '所有 IPv6' : rule.ip === '0.0.0.0' ? '所有 IPv4' : rule.ip;
        label.textContent = scope + ' → ' + rule.protocol.toUpperCase() + ' / ' + rule.port;
        row.append(label, securityButton('移出', 'danger', () => changePortRule('remove', rule)));
        list.appendChild(row);
    }
}
$('portRuleForm').onsubmit = async event => {
    event.preventDefault();
    const rule = {ip: $('portRuleIP').value.trim(), protocol: $('portRuleProtocol').value, port: $('portRulePort').valueAsNumber};
    if (!rule.ip || !Number.isInteger(rule.port) || rule.port < 1 || rule.port > 65535) return;
    if (!confirm('确认在所有节点添加来源 ' + rule.ip + ' → ' + rule.protocol.toUpperCase() + ' / ' + rule.port + '？已封禁 IP 也可通过对应的主机端口检查。')) return;
    try {
        await changePortRule('add', rule);
        $('portRuleForm').reset();
        await loadSecurityStatus(true);
    } catch (error) { alert(error.message); }
};
$('whitelistForm').onsubmit = async event => {
    event.preventDefault();
    const ip = $('whitelistIp').value.trim();
    if (!ip) return;
    try {
        await api('/api/v1/media/admin/security/whitelist', {
            method: 'POST',
            headers: requestHeaders(),
            body: JSON.stringify({ip, note: $('whitelistNote').value.trim()}),
        });
        $('whitelistIp').value = '';
        $('whitelistNote').value = '';
        await loadSecurityStatus(true);
    } catch (error) {
        alert(error.message);
    }
};
$('permanentBanForm').onsubmit = async event => {
    event.preventDefault();
    const ip = $('permanentBanIp').value.trim();
    const reason = $('permanentBanReason').value.trim();
    if (!ip || !reason) return;
    if (!confirm(`确认永久拉黑 ${ip}？该封禁不会自动到期。`)) return;
    try {
        await api('/api/v1/media/admin/security/permanent-ban', {
            method: 'POST', headers: requestHeaders(), body: JSON.stringify({ip, reason}),
        });
        $('permanentBanForm').reset();
        await loadSecurityStatus(true);
    } catch (error) {
        alert(error.message);
    }
};

function networkTimeLine(item) {
    return `首次 ${escapeHtml(item.first_seen || '-')} · 最近 ${escapeHtml(item.last_seen || '-')}`;
}

function prioritySectionLabel(text, count) {
    const label = document.createElement('div');
    label.className = 'priority-section-label';
    label.innerHTML = `<strong>${expandableFilename(text, 68)}</strong><span>${Number(count || 0)}</span>`;
    bindExpandableFilenames(label);
    return label;
}

function attachPriorityNumber(control) {
    const slider = control.querySelector('input[type="range"]');
    const numeric = document.createElement('input');
    numeric.type = 'number'; numeric.className = 'priority-number';
    numeric.min = slider.min; numeric.max = slider.max; numeric.step = '1';
    numeric.value = slider.value; numeric.inputMode = 'numeric';
    numeric.required = true;
    numeric.setAttribute('aria-label', `${slider.getAttribute('aria-label')}精确数值`);
    const input = slider.oninput;
    slider.oninput = () => { input?.(); numeric.value = slider.value; };
    const change = slider.onchange;
    slider.onchange = async () => {
        numeric.disabled = true;
        try { await change(); }
        finally { numeric.value = slider.value; numeric.disabled = false; }
    };
    numeric.onchange = async () => {
        if (!numeric.checkValidity()) { numeric.reportValidity(); numeric.value = slider.value; return; }
        slider.value = numeric.value;
        control.querySelector('output').textContent = slider.value;
        await slider.onchange();
    };
    numeric.onkeydown = event => { if (event.key === 'Enter') { event.preventDefault(); numeric.blur(); } };
    control.append(numeric);
}

function priorityDirectoryButton(directory) {
    const button = document.createElement('button');
    button.type = 'button';
    button.className = 'priority-directory';
    button.innerHTML = `<span class="priority-directory-label"><strong>📁 ${expandableFilename(directory.name, 48)}</strong>`
        + `<small>/data/media/${expandableFilename(directory.path, 68)}</small></span>`
        + `<span>${Number(directory.count || 0)} 个媒体&nbsp;&nbsp;进入</span>`;
    bindExpandableFilenames(button);
    button.onclick = () => {
        priorityScope = directory.path;
        priorityPage = 1;
        $('prioritySearch').value = '';
        loadMediaPriority(true).catch(error => alert(error.message));
    };
    return button;
}

function priorityMediaRow(item, data) {
    const row = document.createElement('div');
    row.className = 'priority-row';
    row.dataset.priorityPath = item.media_path;
    row.dataset.priorityKind = 'media';
    const resourceId = item.media_id || null;
    const fileName = item.media_path.split('/').pop() || item.title;
    const preference = Number(item.preference || 0);
    row.innerHTML = `
        <div class="priority-main">
            <strong>${expandableFilename(item.title, 48)}</strong>
            <small><span>${item.type === 'audio' ? '音乐' : '视频'}</span><code>${expandableFilename(fileName, 58)}${item.hidden ? ' · 已隐藏' : ''}</code></small>
        </div>
        <label class="priority-control">
            <span>排序优先级 <output>${preference}</output></span>
            <input type="range" min="${Number(data.minimum)}" max="${Number(data.maximum)}" value="${preference}" step="1" aria-label="${escapeHtml(item.title)}的排序优先级">
        </label>`;
    bindExpandableFilenames(row);
    const slider = row.querySelector('input[type="range"]');
    const output = row.querySelector('output');
    let committed = preference;
    slider.oninput = () => { output.textContent = slider.value; };
    slider.onchange = async () => {
        const value = Number(slider.value);
        if (value === committed) return;
        slider.disabled = true;
        try {
            const result = await api('/api/v1/media/admin/media-priority', {
                method: 'POST',
                headers: requestHeaders(),
                body: JSON.stringify({media_path: item.media_path, resource_id: resourceId, value}),
            });
            committed = Number(result.preference);
            item.preference = committed;
            slider.value = String(committed);
            output.textContent = String(committed);
            await loadMediaPriority(true);
        } catch (error) {
            slider.value = String(committed);
            output.textContent = String(committed);
            alert(error.message);
        } finally {
            slider.disabled = false;
        }
    };
    attachPriorityNumber(row.querySelector('.priority-control'));
    return row;
}

function renderMediaPriority(data) {
    const list = $('priorityList');
    list.innerHTML = '';
    priorityScope = data.scope || '';
    const currentPath = `/data/media${priorityScope ? `/${priorityScope}` : ''}`;
    $('priorityPath').innerHTML = expandableFilename(currentPath, 88);
    bindExpandableFilenames($('priorityPath'));
    $('priorityPath').title = currentPath;
    $('priorityUp').disabled = !priorityScope;
    if (data.searching) {
        const groups = new Map();
        for (const item of data.items || []) {
            const directory = item.media_path.split('/').slice(0, -1).join('/');
            if (!groups.has(directory)) groups.set(directory, []);
            groups.get(directory).push(item);
        }
        for (const directory of [...groups.keys()].sort((left, right) => left.localeCompare(right, 'zh-Hans-CN'))) {
            const items = groups.get(directory);
            list.appendChild(prioritySectionLabel(`📁 /data/media/${directory}`, items.length));
            for (const item of items) list.appendChild(priorityMediaRow(item, data));
        }
    } else {
        if (data.directories?.length) {
            list.appendChild(prioritySectionLabel('目录', data.directories.length));
            for (const directory of data.directories) list.appendChild(priorityDirectoryButton(directory));
        }
        if (data.items?.length) {
            list.appendChild(prioritySectionLabel('当前目录媒体', data.pagination?.total));
            for (const item of data.items) list.appendChild(priorityMediaRow(item, data));
        }
    }
    if (!list.children.length) list.innerHTML = '<div class="priority-empty">当前目录没有符合条件的媒体或子目录</div>';
    priorityPage = data.pagination?.page || 1;
    priorityPages = data.pagination?.pages || 1;
    $('prioritySummary').textContent = data.searching
        ? `在 ${currentPath} 中找到 ${data.pagination?.total || 0} 个本机与跨节点媒体，结果按所在目录分类`
        : `${currentPath} 及其子目录共 ${data.catalog_total || 0} 个本机与跨节点媒体；进入目录后调整优先级`;
    $('priorityPageInfo').textContent = `第 ${priorityPage} / ${priorityPages} 页`;
    $('priorityPrev').disabled = priorityPage <= 1;
    $('priorityNext').disabled = priorityPage >= priorityPages;
}

async function loadMediaPriority(force = false) {
    if (priorityLoading && !force) return;
    priorityLoading = true;
    try {
        const params = new URLSearchParams({page: String(priorityPage), page_size: '100'});
        const query = $('prioritySearch').value.trim();
        const mediaType = $('priorityType').value;
        if (query) params.set('q', query);
        if (mediaType) params.set('media_type', mediaType);
        if (priorityScope) params.set('path', priorityScope);
        renderMediaPriority(await api(`/api/v1/media/admin/media-priority?${params}`));
    } finally {
        priorityLoading = false;
    }
}

$('priorityFilterForm').onsubmit = event => {
    event.preventDefault();
    priorityPage = 1;
    loadMediaPriority(true).catch(error => alert(error.message));
};
$('priorityRefresh').onclick = () => loadMediaPriority(true).catch(error => alert(error.message));
$('priorityUp').onclick = () => {
    if (!priorityScope) return;
    priorityScope = priorityScope.includes('/') ? priorityScope.split('/').slice(0, -1).join('/') : '';
    priorityPage = 1;
    $('prioritySearch').value = '';
    loadMediaPriority(true).catch(error => alert(error.message));
};
$('priorityType').onchange = () => {
    priorityScope = $('priorityType').value === 'audio' ? 'music'
        : ($('priorityType').value === 'video' ? 'vido' : '');
    priorityPage = 1;
    $('prioritySearch').value = '';
    loadMediaPriority(true).catch(error => alert(error.message));
};
$('priorityPrev').onclick = () => {
    if (priorityPage > 1) {
        priorityPage -= 1;
        loadMediaPriority(true).catch(error => alert(error.message));
    }
};
$('priorityNext').onclick = () => {
    if (priorityPage < priorityPages) {
        priorityPage += 1;
        loadMediaPriority(true).catch(error => alert(error.message));
    }
};

function renderNetworkGroups(list, data) {
    const reverse = data.view === 'webrtc';
    for (const group of data.groups || []) {
        const stateKey = `${data.view}:${group.key}`;
        const card = document.createElement('section');
        card.className = 'network-group';
        card.dataset.networkGroup = stateKey;
        const header = document.createElement('button');
        header.type = 'button';
        header.className = 'network-group-header';
        const relationCount = Number(group.relation_count ?? group.relations?.length ?? 0);
        header.innerHTML = `<div><strong>${escapeHtml(group.key)}</strong><small>${networkTimeLine(group)}</small></div>`
            + `<span>${group.observation_count || 0} 次 · N=${relationCount}</span>`;
        const branches = document.createElement('div');
        branches.className = 'network-branches';
        for (const relation of group.relations || []) {
            const child = document.createElement('div');
            child.className = 'network-branch';
            const target = reverse ? relation.client_ip : (relation.webrtc_ip || '未获取');
            const source = relation.verification_status === 'verified' ? '服务端已验证 · 节点 ' + escapeHtml(relation.observation_node_id) : relation.webrtc_ip ? 'WebRTC 地址由客户端声明，尚未验证' : '客户端未提供 WebRTC 地址';
            child.innerHTML = `<div><strong>${escapeHtml(target)}</strong><small>${networkTimeLine(relation)}</small></div>`
                + `<span>${source} · ${Number(relation.observation_count) || 0} 次</span>`;
            branches.appendChild(child);
        }
        const setExpanded = expanded => {
            header.setAttribute('aria-expanded', String(expanded));
            branches.hidden = !expanded;
            if (expanded) networkExpandedGroups.add(stateKey);
            else networkExpandedGroups.delete(stateKey);
        };
        header.onclick = () => setExpanded(header.getAttribute('aria-expanded') !== 'true');
        card.append(header, branches);
        setExpanded(networkExpandedGroups.has(stateKey));
        list.appendChild(card);
    }
}

function renderNetworkObservations(data) {
    const list = $('networkList');
    list.innerHTML = '';
    const attempts = data.view === 'attempts';
    if (attempts) {
        for (const item of data.items || []) {
            const row = document.createElement('div');
            row.className = 'network-branch';
            row.innerHTML = `<div><strong>${escapeHtml(item.client_ip)}</strong><small>${networkTimeLine(item)}</small></div><span>采样 ${Number(item.sampled_count)} 次</span>`;
            list.appendChild(row);
        }
    } else {
        renderNetworkGroups(list, data);
    }
    if (!list.children.length) {
        list.innerHTML = attempts ? '<div class="security-empty">没有符合条件的提交记录</div>' : '<div class="security-empty">没有符合条件的 WebRTC 关系记录</div>';
    }
    networkPage = data.pagination?.page || 1;
    networkPages = data.pagination?.pages || 1;
    const summaries = {
        public: `公网 IP ${data.pagination?.total || 0} 个；展开查看它对应的全部 WebRTC IP`,
        webrtc: `WebRTC IP ${data.pagination?.total || 0} 个；展开查看它对应的全部公网 IP`,
    };
    $('networkSummary').textContent = attempts ? `共 ${data.pagination?.total || 0} 个来源 IP 提交过服务端验证字段` : `${summaries[data.view] || summaries.public}；展开可查看地址来源及验证状态`;
    $('networkPageInfo').textContent = `第 ${networkPage} / ${networkPages} 页`;
    $('networkPrev').disabled = networkPage <= 1;
    $('networkNext').disabled = networkPage >= networkPages;
}

async function loadNetworkObservations() {
    const params = new URLSearchParams({page: String(networkPage), page_size: '100', view: networkView});
    const publicIp = $('networkPublicIp').value.trim();
    const webrtcIp = $('networkWebrtcIp').value.trim();
    params.set('match_mode', $('networkMatchMode').value);
    if (publicIp) params.set('public_ip', publicIp);
    if (webrtcIp && networkView !== 'attempts') params.set('webrtc_ip', webrtcIp);
    const data = await readNetwork(`/api/v1/media/admin/network/observations?${params}`);
    if (networkView === data?.view) renderNetworkObservations(data);
}

$('networkFilterForm').onsubmit = event => {
    event.preventDefault();
    networkPage = 1;
    loadNetworkObservations().catch(error => alert(error.message));
};

for (const button of document.querySelectorAll('[data-network-view]')) {
    button.onclick = () => {
        networkView = button.dataset.networkView;
        $('networkWebrtcIp').disabled = networkView === 'attempts';
        $('networkExpandAll').hidden = $('networkCollapseAll').hidden = networkView === 'attempts';
        networkExpandedGroups.clear();
        networkPage = 1;
        for (const candidate of document.querySelectorAll('[data-network-view]')) {
            candidate.classList.toggle('selected', candidate === button);
        }
        loadNetworkObservations().catch(error => alert(error.message));
    };
}
$('networkExpandAll').onclick = () => {
    for (const card of document.querySelectorAll('[data-network-group]')) {
        const header = card.querySelector('.network-group-header');
        if (header?.getAttribute('aria-expanded') !== 'true') header?.click();
    }
};
$('networkCollapseAll').onclick = () => {
    for (const card of document.querySelectorAll('[data-network-group]')) {
        const header = card.querySelector('.network-group-header');
        if (header?.getAttribute('aria-expanded') === 'true') header?.click();
    }
};
$('networkReset').onclick = () => {
    $('networkFilterForm').reset();
    updateIpSearchPlaceholders();
    networkExpandedGroups.clear();
    networkPage = 1;
    loadNetworkObservations().catch(error => alert(error.message));
};
$('networkPrev').onclick = () => {
    if (networkPage > 1) {
        networkPage -= 1;
        loadNetworkObservations().catch(error => alert(error.message));
    }
};
$('networkNext').onclick = () => {
    if (networkPage < networkPages) {
        networkPage += 1;
        loadNetworkObservations().catch(error => alert(error.message));
    }
};

async function changeAdminKey(payload) {
    const data = await api('/api/v1/media/admin/key/rotate', {
        method: 'POST', headers: requestHeaders(), body: JSON.stringify(payload),
    });
    $('newKeyValue').textContent = data.admin_key;
    $('newKeyTitle').textContent = '请立即保存新的长期 Admin Key';
    $('newKeyDetail').textContent = '长期有效；本次轮换已使其他管理会话和未使用临时 Key 失效';
    $('copyKey').textContent = '复制';
    $('newKeyResult').classList.remove('hidden');
}

$('randomKey').onclick = async () => {
    if (!confirm('确认生成随机强 Key？其他已登录会话将立即失效。')) return;
    try { await changeAdminKey({mode: 'random'}); } catch (error) { alert(error.message); }
};
$('temporaryKeyForm').onsubmit = async event => {
    event.preventDefault();
    const minutes = Number($('temporaryKeyMinutes').value);
    try {
        const data = await api('/api/v1/media/admin/key/temporary', {
            method: 'POST', headers: requestHeaders(), body: JSON.stringify({minutes}),
        });
        $('newKeyValue').textContent = data.admin_key;
        $('newKeyTitle').textContent = '一次性临时 Admin Key';
        $('newKeyDetail').textContent = `未使用时 ${data.minutes} 分钟后失效；首次登录立即作废，并建立 ${data.minutes} 分钟滑动会话`;
        $('copyKey').textContent = '复制';
        $('newKeyResult').classList.remove('hidden');
    } catch (error) { alert(error.message); }
};
$('customKeyForm').onsubmit = async event => {
    event.preventDefault();
    const key = $('customKey').value;
    const confirmation = $('customKeyConfirm').value;
    if (key !== confirmation) { alert('两次输入的 Admin Key 不一致'); return; }
    if (!confirm('确认使用这个自定义 Key？其他已登录会话将立即失效。')) return;
    try {
        await changeAdminKey({mode: 'custom', key, confirmation});
        $('customKeyForm').reset();
    } catch (error) { alert(error.message); }
};
$('copyKey').onclick = async () => {
    await navigator.clipboard.writeText($('newKeyValue').textContent);
    $('copyKey').textContent = '已复制';
};
$('dismissKey').onclick = () => $('newKeyResult').classList.add('hidden');

$('delete').onclick = () => {
    if ($('delete').disabled) return;
    const paths = [...selected];
    if (paths.length > (uploadLimits.max_batch_files || 200)) {
        alert(`一次最多选择 ${uploadLimits.max_batch_files || 200} 项`);
        return;
    }
    const objectLabel = selectionKind === 'directory'
        ? '目录及其全部内容'
        : (selectionKind === 'file' ? '文件' : '对象');
    showModal(
        '确认删除',
        `将删除选中的 ${paths.length} 个${objectLabel}。此操作不可恢复。`,
        async () => {
            const ok = $('modalOk');
            ok.disabled = true;
            try {
                const result = await api('/api/v1/media/admin/delete', {
                    method: 'POST', headers: requestHeaders(), body: JSON.stringify({paths}),
                });
                clearMediaSelection();
                const pending = result?.pending_delete?.length || 0;
                let message = `删除已完成 ${result.deleted || 0} 项`;
                if (pending) message += `，${pending} 项等待存储节点确认，系统会自动重试`;
                try { await renderTree(); } catch (_) { message += ' · 列表刷新失败'; }
                $('selection').textContent = message;
            } finally {
                ok.disabled = false;
            }
        },
    );
};

$('hide').onclick = () => {
    if ($('hide').disabled) return;
    const paths = [...selected];
    const hidden = $('hide').textContent === '隐藏';
    showModal(
        hidden ? '确认隐藏' : '确认恢复',
        hidden
            ? `从默认列表隐藏所选的 ${paths.length} 个目录。已知地址和隐藏入口仍可播放。`
            : `恢复所选的 ${paths.length} 个目录及其子目录的隐藏设置。上级目录的隐藏仍然有效。`,
        async () => {
            const confirmButton = $('modalOk');
            confirmButton.disabled = true;
            try {
                await api('/api/v1/media/admin/hide', {
                    method: 'POST', headers: requestHeaders(), body: JSON.stringify({paths, hidden}),
                });
                clearMediaSelection();
                let message = hidden ? '目录已隐藏' : '隐藏设置已恢复';
                try {
                    await renderTree();
                } catch (_) {
                    message += ' · 刷新失败';
                }
                if (!selected.size) $('selection').textContent = message;
            } finally {
                confirmButton.disabled = false;
            }
        },
    );
};

async function publicSiteURL() {
    const node = await api('/api/v1/media/admin/nodes');
    if (node.role === 'Standalone') return new URL('/api/v1/media/', location.origin).href;
    const routing = await api('/api/v1/media/admin/nodes/public-routing');
    const origin = new URL(routing?.ingress?.public_origin);
    if (origin.protocol !== 'https:' || origin.username || origin.password || origin.pathname !== '/' || origin.search || origin.hash) {
        throw new Error('公共入口状态不可用，请在公共入口模块检查后重试');
    }
    return new URL('/api/v1/media/', origin).href;
}
async function openPublicSite(event) {
    event.preventDefault();
    try { location.href = await publicSiteURL(); }
    catch (error) { alert(error.message || '公共入口状态不可用'); }
}
$('backPublic').onclick = openPublicSite;
document.querySelectorAll('a[data-public-site], a.admin-navigation-brand').forEach(link => { link.onclick = openPublicSite; });
$('logout').onclick = async () => {
    const button = $('logout');
    button.disabled = true;
    let destination = '/api/v1/media/admin/login';
    try { destination = await publicSiteURL(); } catch (_) { /* Logout still proceeds if routing is unavailable. */ }
    try {
        const response = await fetch('/api/v1/media/admin/logout', {
            method: 'POST', headers: requestHeaders(false), redirect: 'error',
        });
        if (!response.ok || (await response.json()).status !== 'logged_out') throw new Error();
    } catch {
        button.disabled = false;
        alert('未能确认退出，管理员会话可能仍然有效，请重试。');
        return;
    }
    if (securityTimer) clearInterval(securityTimer);
    if (storagePoolTimer) clearInterval(storagePoolTimer);
    location.replace(destination);
};

document.addEventListener('DOMContentLoaded', async () => {
    const showMediaTreeError = error => {
        if (error?.status !== 401) $('tree').textContent = `媒体目录加载失败：${error.message}`;
    };
    try {
        const status = await api('/api/v1/media/admin/status');
        uploadLimits = {...uploadLimits, ...status.limits};
        csrfCookieName = status.csrf_cookie_name || csrfCookieName;
        if (status.node_role === 'Follower') {
            document.body.classList.add('follower-admin');
            for (const module of document.querySelectorAll('.admin-module')) {
                if (module.dataset.adminModule === 'nodes') continue;
                module.classList.remove('expanded');
                module.classList.add('role-disabled');
                module.querySelectorAll('button,input,select,textarea').forEach(control => { control.disabled = true; });
            }
            const notice = document.createElement('aside');
            notice.className = 'follower-role-notice';
            notice.textContent = `业务由 Master 管理${status.master_url ? ` · ${status.master_url}` : ''}`;
            document.querySelector('.admin-console')?.prepend(notice);
            return;
        }
        if (status.node_role === 'Master') {
            installRegistrationPolicy();
            refreshStoragePool().catch(() => {});
            storagePoolTimer = setInterval(() => refreshStoragePool().catch(() => {}), 10000);
        }
        if (status.credential_kind !== 'persistent') {
            for (const id of ['randomKey', 'customKey', 'customKeyConfirm', 'customKeySubmit', 'temporaryKeyMinutes', 'temporaryKey']) {
                $(id).disabled = true;
            }
            $('temporaryKey').textContent = '临时会话不可签发';
        }
        await renderTree().catch(showMediaTreeError);
        await loadSecurityStatus(true);
        securityTimer = setInterval(loadSecurityStatus, 15000);
    } catch (error) {
        showMediaTreeError(error);
    }
}, {once: true});

function installRegistrationPolicy() {
    const panel = $('usersPanel');
    if (!panel) return;
    const endpoint = '/api/v1/media/admin/site/registration-policy';
    const checkbox = $('registrationRequire2FA');
    const save = $('registrationPolicySave');
    const refresh = $('registrationPolicyRefresh');
    const status = $('registrationPolicyStatus');
    let policy;
    $('registrationPolicy').hidden = false;
    checkbox.indeterminate = true;

    function updateSave() {
        save.disabled = checkbox.disabled || policy.require_2fa === checkbox.checked;
    }
    async function sync(write) {
        if (refresh.disabled || write && save.disabled) return;
        const requested = checkbox.checked;
        save.disabled = checkbox.disabled = refresh.disabled = true;
        status.textContent = write ? '正在保存注册策略…' : '正在读取注册策略…';
        let message = '';
        if (write) {
            try {
                const result = await api(endpoint, {
                    method: 'POST', headers: requestHeaders(), signal: AbortSignal.timeout(12000),
                    body: JSON.stringify({require_2fa: requested, revision: policy.revision}),
                });
                if (result?.require_2fa !== requested || result.revision !== policy.revision + 1) throw new Error();
                message = '注册策略已保存。';
            } catch (error) {
                message = error.status === 409 ? '其他管理员已修改策略，请核对后重新操作。' : '未确认保存结果，请核对当前策略。';
            }
        }
        // Reconcile conflicts and uncertain writes without replaying the POST.
        try {
            const current = await api(endpoint, {cache: 'no-store', signal: AbortSignal.timeout(12000)});
            if (typeof current.require_2fa !== 'boolean' || !Number.isSafeInteger(current.revision) || current.revision < 0) {
                throw new Error('注册策略数据无效。');
            }
            policy = current;
            checkbox.indeterminate = false;
            checkbox.checked = current.require_2fa;
            checkbox.disabled = false;
            const mode = current.require_2fa ? '新用户必须绑定验证器' : '新用户可选择是否绑定验证器';
            status.textContent = message + mode + ' · 修订 ' + current.revision;
        } catch {
            checkbox.indeterminate = true;
            status.textContent = message + '无法读取当前策略，请刷新重试。';
        } finally {
            refresh.disabled = false;
            updateSave();
        }
    }
    checkbox.onchange = updateSave;
    refresh.onclick = () => sync(false);
    save.onclick = () => sync(true);
    const onOpen = () => { if (panel.classList.contains('expanded')) void sync(false); };
    panel.querySelector('.module-heading').addEventListener('click', onOpen);
    onOpen();
}

// Keep public identity management on the existing administrator session.
(() => {
    const panel = document.getElementById('usersPanel');
    if (!panel) return;
    const $u = id => document.getElementById(id);
    const endpoint = '/api/v1/media/admin/users';
    const dialog = $u('userOperation');
    const factors = {bound: '已绑定', unbound: '未绑定', password: '尚未绑定（可选）', recovering: '恢复中'};
    const states = {active: '正常', banned: '已封禁', deleting: '注销中'};
    const impact = {
        revoke: '立即撤销所有设备的登录状态及未完成的验证。',
        rebind: '强制所有设备退出，撤销未完成的验证。仅在核验账号归属和本人交付渠道后签发一次性重绑授权。',
        ban: '封禁后，该用户将无法访问音乐、视频和卡拉 OK，并退出全部设备。',
        unban: '解除公共业务封禁。用户需重新登录。',
        unlock: '解除登录失败产生的临时锁定。已有封禁仍然有效。',
        delete: '停止所有公共访问并删除用户的录音，无法撤销。',
    };
    const labels = {revoke: '强制下线', rebind: '协助重绑', ban: '封禁', unban: '解封', unlock: '解除临时锁定', delete: '注销账号'};
    const date = value => value && Number.isFinite(Date.parse(value)) ? new Date(value).toLocaleString('zh-CN', {hour12: false}) : '未知';
    const human = value => (Number(value || 0) / 1048576).toFixed(1) + ' MiB';
    const readUsers = createListReader();
    let page = 1, pages = 1, expiry, writing = false;

    function element(tag, title) {
        const el = document.createElement(tag);
        el.textContent = title;
        return el;
    }
    function action(label, callback) {
        const button = element('button', label);
        button.type = 'button';
        button.onclick = async () => {
            button.disabled = true;
            try { await callback(); }
            catch (error) { alert(error.message); }
            finally { button.disabled = false; }
        };
        return button;
    }
    function close() {
        clearTimeout(expiry);
        if (dialog.open) dialog.close();
        dialog.replaceChildren();
    }
    dialog.addEventListener('cancel', event => {
        event.preventDefault();
        if (!writing) close();
    });
    window.addEventListener('pagehide', close);
    document.addEventListener('visibilitychange', () => {
        if (document.hidden && dialog.open) close();
    });

    function operation(user, title) {
        close();
        const heading = element('h3', title + ' · ' + user.username);
        heading.id = 'userOperationTitle';
        dialog.append(heading, element('small', user.user_id));
        dialog.showModal();
    }
    async function audit(user) {
        const data = await api(endpoint + '/' + user.user_id + '/audit', {cache: 'no-store'});
        operation(user, '脱敏审计');
        const list = element('ol', '');
        for (const record of data.items) {
            const row = element('li', date(record.created_at) + ' · ' + record.action + ' · ' + record.result);
            if (record.reason) row.append(element('p', record.reason));
            if (record.actor) row.append(element('small', '操作会话标识 ' + record.actor));
            if (record.request_id) row.append(element('small', '请求 ID ' + record.request_id));
            list.append(row);
        }
        dialog.append(data.items.length ? list : element('p', '暂无审计记录。'), action('关闭', close));
    }
    async function mutate(user, data) {
        return api(endpoint + '/' + user.user_id, {
            method: 'POST', headers: requestHeaders(), body: JSON.stringify(data),
        });
    }
    function review(user, key) {
        operation(user, labels[key]);
        dialog.append(element('p', impact[key]));
        const input = element('form', '');
        const reason = element('textarea', '');
        reason.required = true;
        reason.maxLength = 200;
        reason.autocomplete = 'off';
        reason.placeholder = '请填写原因，请勿包含账号凭证。';
        const prompt = element('label', '操作原因');
        prompt.append(reason);
        input.append(prompt);
        const verified = document.createElement('input');
        if (key === 'rebind') {
            verified.type = 'checkbox';
            verified.required = true;
            const check = element('label', '已核验归属，可当面将授权码交给本人');
            check.prepend(verified);
            input.append(check);
        }
        const cancel = action('取消', close);
        const send = element('button', '确认' + labels[key]);
        send.type = 'submit';
        const error = element('p', '');
        error.setAttribute('role', 'alert');
        input.append(error, cancel, send);
        dialog.append(input);
        input.onsubmit = async event => {
            event.preventDefault();
            if (writing) return;
            if (!reason.value.trim()) {
                error.textContent = '请填写操作原因。';
                reason.focus();
                return;
            }
            if (!confirm('确定对 ' + user.username + ' 执行「' + labels[key] + '」？\n' + impact[key])) return;
            send.disabled = cancel.disabled = writing = true;
            try {
                const result = await mutate(user, {action: key, reason: reason.value.trim(), verified: verified.checked, confirmed: true});
                // A different operation may already own the dialog after a
                // tab switch. Never deliver a grant to its successor.
                if (!input.isConnected || !dialog.open || document.hidden) {
                    $u('usersSummary').textContent = key === 'rebind'
                        ? '授权未显示。请查看审计记录，重新核验归属后再签发。'
                        : '操作已提交，请刷新列表确认。';
                    return;
                }
                if (key === 'rebind') {
                    if (!result.grant || !(result.expires_in > 0)) throw new Error('未获得有效授权，请检查审计记录。');
                    operation(user, '请当面交给已核实的本人');
                    const grant = element('code', result.grant);
                    dialog.append(element('p', '一次性重绑授权仅显示一次。有效期 ' + result.expires_in + ' 秒，切换窗口时将隐藏。'),
                        grant, action('已交付并关闭', close));
                    expiry = setTimeout(close, result.expires_in * 1000);
                } else close();
                const receipt = key !== 'delete' ? '' : result.status === 'deleted'
                    ? '账号已注销，录音和配额已清理。' : result.status === 'deleting'
                        ? '注销申请已受理，账号已停止使用。录音和配额正在清理。'
                        : '注销结果待确认，请查看审计记录。';
                await load(receipt).catch(err => {
                    $u('usersSummary').textContent = (receipt || '操作已提交。') + '刷新失败。' + err.message;
                });
            } catch (err) {
                if (input.isConnected) error.textContent = err.message;
                else $u('usersSummary').textContent = '操作结果未确认，请查看审计记录。';
            } finally {
                send.disabled = cancel.disabled = writing = false;
            }
        };
    }

    function userRow(user) {
        const row = element('tr', '');
        const id = element('td', user.username);
        id.append(element('small', user.user_id), element('small', '注册 ' + date(user.created_at)),
            element('small', '上次完整登录 ' + date(user.last_login_at)));
        const locked = Date.parse(user.locked_until) > Date.now();
        const state = element('td', states[user.status] || '未知');
        state.append(element('small', '两步验证 ' + (factors[user.factor_status] || '未知')),
            element('small', '密码 ' + (user.password_set ? '已设置' : '未设置')),
            element('small', '上次改密 ' + date(user.password_changed_at)),
            element('small', '近期失败 ' + user.recent_failures + ' 次'),
            element('small', locked ? '锁定至 ' + date(user.locked_until) : '未临时锁定'));
        const usage = element('td', human(user.used_bytes) + ' / ' + human(user.quota_bytes));
        const quota = element('input', '');
        quota.type = 'number';
        quota.min = '1';
        quota.max = '10485760';
        quota.required = true;
        quota.value = String(Math.ceil(user.quota_bytes / 1048576));
        quota.setAttribute('aria-label', user.username + ' 配额 MiB');
        usage.append(quota, action('保存配额', async () => {
            if (!quota.reportValidity()) return;
            await mutate(user, {action: 'quota', quota_mib: Number(quota.value)});
            await load();
        }));
        const operations = element('td', '');
        operations.append(action('脱敏审计', () => audit(user)));
        const keys = user.status === 'deleting' ? ['delete'] : [
            user.status === 'banned' ? 'unban' : 'ban', ...(locked ? ['unlock'] : []), 'revoke',
            ...(user.status === 'active' && ['bound', 'recovering'].includes(user.factor_status) ? ['rebind'] : []), 'delete',
        ];
        for (const key of keys) operations.append(action(labels[key], () => review(user, key)));
        row.append(id, state, usage, operations);
        return row;
    }
    async function load(receipt = '') {
        const params = new URLSearchParams({page: String(page), page_size: '50'});
        const query = $u('usersQuery').value.trim();
        if (query) params.set('q', query);
        if ($u('usersStatus').value) params.set('status', $u('usersStatus').value);
        const data = await readUsers(endpoint + '?' + params);
        if (!data) return;
        page = data.pagination.page;
        pages = data.pagination.pages;
        $u('usersSummary').textContent = receipt + '共 ' + data.pagination.total + ' 个用户';
        $u('usersPageInfo').textContent = '第 ' + page + ' / ' + pages + ' 页';
        $u('usersPrev').disabled = page <= 1;
        $u('usersNext').disabled = page >= pages;
        $u('usersList').replaceChildren(...data.items.map(userRow));
    }
    const refresh = () => load().catch(error => { $u('usersSummary').textContent = error.message; });
    const heading = panel.querySelector?.('.module-heading');
    if (heading) heading.addEventListener('click', () => { if (panel.classList.contains('expanded')) refresh(); });
    $u('usersFilterForm').onsubmit = event => { event.preventDefault(); page = 1; refresh(); };
    $u('usersStatus').onchange = () => { page = 1; refresh(); };
    $u('usersRefresh').onclick = refresh;
    $u('usersPrev').onclick = () => { if (page > 1) { page -= 1; refresh(); } };
    $u('usersNext').onclick = () => { if (page < pages) { page += 1; refresh(); } };
})();
