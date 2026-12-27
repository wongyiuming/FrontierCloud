'use strict';

const uploadSiteLabels = {
    primary: '主站',
    direct: '直连站点',
    relay: '中继站点',
};

function ensureUploadSiteTypeSelector() {
    let selector = document.getElementById('uploadSiteType');
    if (selector) return selector;
    selector = document.createElement('select');
    selector.id = 'uploadSiteType';
    selector.className = 'upload-site-type';
    selector.setAttribute('aria-label', '上传目标存储节点');
    selector.innerHTML = '<option value="" selected>请选择目标存储节点</option>';
    const legacy = document.getElementById('uploadStorageMember');
    if (legacy?.parentNode) {
        legacy.hidden = true;
        legacy.setAttribute('aria-hidden', 'true');
        legacy.setAttribute('tabindex', '-1');
        legacy.parentNode.insertBefore(selector, legacy);
    }
    return selector;
}

const uploadSiteType = ensureUploadSiteTypeSelector();
const uploadDestinations = new Map();
let uploadPoolReady = false;
let uploadPoolRefresh = null;

for (const [buttonId, inputId, folder, lyric] of [
    ['uploadFiles', 'fileInput', false, false],
    ['uploadFolder', 'folderInput', true, false],
    ['uploadLyrics', 'lyricsInput', false, true],
    ['uploadLyricsFolder', 'lyricsFolderInput', true, true],
]) {
    $(buttonId).onclick = () => $(inputId).click();
    $(inputId).onchange = async event => {
        const files = [...event.target.files].filter(file => !lyric || file.name.toLowerCase().endsWith('.lrc'));
        const paths = folder ? files.map(file => file.webkitRelativePath || file.name) : null;
        try { await runUploadTask(files, paths, lyric); }
        finally { event.target.value = ''; }
    };
}

function siteTypeFromItem(item) {
    const destination = uploadDestinations.get(item?.storage_member_id);
    if (destination) return destination.site_type;
    if (item?.site_type && uploadSiteLabels[item.site_type]) return item.site_type;
    if (item?.transport === 'Direct') return 'direct';
    if (item?.transport === 'Relay') return 'relay';
    if (item?.transport === 'Local' || item?.storage_address_local === true) return 'primary';
    return '';
}

function mediaStorageAddress(item) {
    const destination = uploadDestinations.get(item.storage_member_id);
    const value = item.storage_address || destination?.address
        || (item.storage_address_local === true ? window.location.origin : '');
    if (typeof value !== 'string' || !value) return '';
    try {
        const address = new URL(value);
        if (!['https:', 'http:'].includes(address.protocol) || address.username || address.password
            || address.search || address.hash) return '';
        return address.origin + address.pathname.replace(/\/$/, '');
    } catch (_) { return ''; }
}

function updateMediaUploadGate() {
    const destination = uploadDestinations.get(uploadSiteType?.value);
    const waitingForPool = !uploadPoolReady;
    const blocked = waitingForPool || uploadRunning || !destination?.writable;
    $('uploadFiles').disabled = blocked;
    $('uploadFolder').disabled = blocked;
    const lyricBlocked = blocked || destination.site_type !== 'primary';
    for (const id of ['uploadLyrics', 'uploadLyricsFolder']) {
        $(id).disabled = lyricBlocked;
        $(id).title = uploadPoolReady ? '请选择主站作为歌词的目标存储节点' : '';
    }
    if (uploadSiteType) uploadSiteType.disabled = uploadRunning;
}

function refreshUploadSiteTypes() {
    if (!uploadPoolRefresh) {
        uploadPoolRefresh = loadUploadSiteTypes().catch(error => {
            uploadPoolReady = false;
            updateMediaUploadGate();
            throw error;
        }).finally(() => { uploadPoolRefresh = null; });
    }
    return uploadPoolRefresh;
}

async function loadUploadSiteTypes() {
    const pool = await api('/api/v1/media/admin/storage-pool', {cache: 'no-store'});
    if (!Array.isArray(pool.upload_destinations)) throw new Error('无法确认上传节点');
    const previous = uploadSiteType.value;
    const empty = document.createElement('option');
    empty.value = '';
    empty.textContent = '请选择目标存储节点';
    const options = [empty];
    const next = new Map();

    for (const destination of pool.upload_destinations || []) {
        if (!/^[a-f0-9]{32}$/.test(destination.member_id || '') || !uploadSiteLabels[destination.site_type]
            || next.has(destination.member_id)) continue;
        next.set(destination.member_id, destination);
        const option = document.createElement('option');
        option.value = destination.member_id;
        option.disabled = !destination.writable;
        const address = destination.address || (pool.standalone ? window.location.origin : '地址不可用');
        option.textContent = `${address} · ${uploadSiteLabels[destination.site_type]} · ${destination.member_id}${option.disabled ? ' · 不可上传' : ''}`;
        options.push(option);
    }
    uploadDestinations.clear();
    for (const [id, destination] of next) uploadDestinations.set(id, destination);
    uploadSiteType.replaceChildren(...options);
    uploadSiteType.value = next.get(previous)?.writable ? previous : '';
    uploadPoolReady = true;
    updateMediaUploadGate();
    if (visibleMediaItems.length) decorateMediaSiteBadges();
    return pool;
}

const originalSetUploadControlsDisabled = setUploadControlsDisabled;
setUploadControlsDisabled = function setUploadControlsDisabledWithSiteType(disabled) {
    originalSetUploadControlsDisabled(disabled);
    updateMediaUploadGate();
};

uploadSiteType.onchange = updateMediaUploadGate;
refreshStoragePool = refreshUploadSiteTypes;

function decorateMediaSiteBadges() {
    const itemsByPath = new Map(visibleMediaItems.map(item => [item.path, item]));
    for (const row of document.querySelectorAll('.tree-row[data-path]')) {
        row.querySelector('.media-site-badge')?.remove();
        row.querySelector('.media-node-address')?.remove();
        const item = itemsByPath.get(row.dataset.path);
        if (item?.kind !== 'file') continue;
        const address = mediaStorageAddress(item);
        const nodeAddress = document.createElement('small');
        nodeAddress.className = 'media-node-address';
        nodeAddress.textContent = address ? address.slice(address.indexOf('://') + 3) : '地址不可用';
        nodeAddress.title = address || '节点地址不可用';
        nodeAddress.setAttribute('aria-label', `节点地址：${address || '不可用'}`);
        row.append(nodeAddress);
        const root = item.path.split('/', 1)[0];
        if (root !== 'music' && root !== 'vido') continue;
        const siteType = siteTypeFromItem(item);
        if (!siteType) continue;
        const badge = document.createElement('span');
        badge.className = `media-site-badge site-${siteType}`;
        badge.textContent = uploadSiteLabels[siteType];
        badge.title = `实际归属：${uploadSiteLabels[siteType]}`;
        row.append(badge);
    }
}

const originalRenderTree = renderTree;
renderTree = async function renderTreeWithPlacementObservation() {
    await originalRenderTree();
    decorateMediaSiteBadges();
};

const uploadBase = '/api/v1/media/admin/upload';

function uploadPost(route, body = {}) {
    return api(route, {method: 'POST', headers: requestHeaders(), body: JSON.stringify(body), cache: 'no-store'});
}

function checkedUploadURL(ticket, destination) {
    if (!/^[0-9a-f]{32}$/.test(ticket?.upload_id) || !/^[0-9a-f]{64}$/.test(ticket.media_id)
        || ticket.member_id !== destination.member_id || ticket.transport !== destination.transport) {
        throw new Error('上传凭证与所选节点不一致，请重新选择');
    }
    const direct = ticket.transport === 'Direct';
    const url = new URL(ticket.upload_url, window.location.origin);
    const expected = direct ? `/internal/v1/storage/${ticket.media_id}` : `${uploadBase}/session/${ticket.upload_id}/bytes`;
    if (url.username || url.password || url.search || url.hash || url.pathname !== expected
        || (direct ? url.protocol !== 'https:' || url.origin !== new URL(destination.address).origin
            || typeof ticket.capability !== 'string' || !ticket.capability || ticket.capability.length > 4096
            : url.origin !== window.location.origin || ticket.capability)) {
        throw new Error('上传地址无效');
    }
    return url;
}

async function putUpload(url, file, capability) {
    const controller = new AbortController();
    activeUploadRequests.add(controller);
    try {
        const headers = capability ? {'X-Storage-Capability': capability} : requestHeaders(false);
        headers['Content-Type'] = 'application/octet-stream';
        const response = await fetch(url, {
            method: 'PUT', body: file, headers, signal: controller.signal, redirect: 'error',
            credentials: capability ? 'omit' : 'same-origin', cache: 'no-store', referrerPolicy: 'no-referrer',
        });
        const result = await response.json().catch(() => ({}));
        if (!response.ok) {
            throw Object.assign(new Error(result.detail || '所选节点未能接收文件'), {
                status: response.status, responseData: result,
            });
        }
        return result;
    } finally {
        activeUploadRequests.delete(controller);
    }
}

async function publishUpload(file, folder, destination, lyric, onProgress, onStage) {
    const check = () => {
        if (uploadInterrupted) throw new Error('上传已中断');
    };
    if (!file.size) throw new Error('不支持空文件');
    onStage('正在校验文件');
    const digest = await uploadSHA256(file, check, fraction => onProgress(fraction * 0.25));
    const path = [folder, file.name].filter(Boolean).join('/');
    const metadata = {storage_member_id: destination.member_id, path, sha256: digest};
    check();
    if (lyric || destination.member_kind === 'Standalone') {
        onStage('正在上传');
        const result = await putUpload(`${uploadBase}/item?${new URLSearchParams(metadata)}`, file);
        if (!result.path || result.sha256 !== digest || result.size_bytes !== file.size) throw new Error('文件校验失败');
        onProgress(1);
        return result;
    }
    onStage('正在预留存储空间');
    const ticket = await uploadPost(`${uploadBase}/session`, {...metadata, size_bytes: file.size});
    const url = checkedUploadURL(ticket, destination);
    const session = `${uploadBase}/session/${ticket.upload_id}`;
    const confirm = result => {
        if (result.media_id !== ticket.media_id || result.path !== ticket.path) throw new Error('上传结果与原文件不符');
        return result;
    };
    const finalize = async () => confirm(await uploadPost(`${session}/finalize`));
    try {
        check();
        onStage('正在上传');
        const result = await putUpload(url, file, ticket.capability);
        onProgress(0.90);
        if (ticket.transport === 'Direct') {
            if (result.object_id !== ticket.media_id || result.sha256 !== digest || result.size_bytes !== file.size)
                throw new Error('存储节点文件校验失败');
            onStage('正在确认上传结果');
            return await finalize();
        }
        if (result.media_id !== ticket.media_id || result.path !== ticket.path) throw new Error('上传结果与原文件不符');
        return result;
    } catch (error) {
        // A lost response may hide an already committed write. Only the
        // original reservation and owner may confirm or cancel it.
        onStage('正在核对原上传任务');
        try {
            return await finalize();
        } catch (_) {
            try {
                const outcome = await uploadPost(`${session}/cancel`);
                if (outcome.status === 'complete') return confirm(outcome);
            } catch (_) {
                throw new Error('上传结果未确认，主站将自动核对，请稍后刷新目录');
            }
            throw error;
        }
    }
}

async function runUploadTask(fileList, relativePaths = null, lyricUpload = false) {
    if (uploadRunning) return;
    const files = [...fileList];
    if (!files.length) return;
    if (files.length > uploadLimits.max_upload_task_files) {
        alert(`一次上传任务最多选择 ${uploadLimits.max_upload_task_files} 个文件`);
        return;
    }
    const selectedDestination = uploadDestinations.get(uploadSiteType.value);
    const selectedSiteType = selectedDestination?.site_type;
    const baseFolder = lyricUpload ? (currentPath.startsWith('lyrics/') ? currentPath : 'lyrics') : currentPath;
    if (!uploadPoolReady) {
        alert('上传方式尚未确认，请稍后重试');
        return;
    }
    if (lyricUpload && (!selectedDestination?.writable || selectedSiteType !== 'primary')) {
        alert('请选择主站作为歌词的目标存储节点');
        updateMediaUploadGate();
        return;
    }
    if (!lyricUpload && !selectedDestination?.writable) {
        alert('请先选择具体的目标存储节点');
        updateMediaUploadGate();
        return;
    }
    if (!lyricUpload && (baseFolder.startsWith('lyrics') || (!relativePaths && !/^(music|vido)\//.test(baseFolder)))) {
        alert('上传文件前请先进入 data/media/music 或 data/media/vido 下的分类目录');
        return;
    }

    if (window.navigator?.onLine === false) {
        alert('当前网络已离线，请连接网络后重新选择文件');
        return;
    }
    uploadInterrupted = false;
    setUploadControlsDisabled(true);
    $('uploadProgress').classList.remove('hidden');
    $('uploadResults').innerHTML = '';
    $('uploadTaskTitle').textContent = lyricUpload ? '歌词上传任务' : (relativePaths ? '文件夹上传任务' : '多文件上传任务');
    setProgress('currentProgress', 'currentPercent', 0);
    setProgress('totalProgress', 'totalPercent', 0);

    const totalUnits = files.reduce((sum, file) => sum + Math.max(file.size, 1), 0);
    let completedUnits = 0;
    let successCount = 0;
    let failedCount = 0;
    let skippedCount = 0;
    const knownNames = new Map();
    const summary = () => `成功 ${successCount}，失败 ${failedCount}${skippedCount ? `，跳过 ${skippedCount}` : ''}`;
    try {
        for (let index = 0; index < files.length; index += 1) {
            if (uploadInterrupted) break;
            const file = files[index];
            const displayName = relativePaths ? relativePaths[index] : file.name;
            const fileUnits = Math.max(file.size, 1);
            $('currentFileLabel').textContent = `当前：${displayName}`;
            $('totalTaskLabel').textContent = `任务总进度 ${index + 1}/${files.length}`;
            $('uploadSummary').textContent = summary();
            setProgress('currentProgress', 'currentPercent', 0);

            const relativeFolder = relativePaths ? relativePaths[index].split('/').slice(0, -1).join('/') : '';
            const folder = [baseFolder, relativeFolder].filter(Boolean).join('/');
            if (!knownNames.has(folder)) {
                const directory = new URL('/api/v1/media/admin/tree', window.location.origin);
                directory.searchParams.set('path', folder);
                // An unavailable listing does not decide whether a name is occupied.
                const view = await api(directory.href, {cache: 'no-store'}).catch(() => null);
                knownNames.set(folder, new Set(Array.isArray(view?.items) ? view.items.map(item => item.name) : []));
            }
            if (uploadInterrupted) break;
            if (knownNames.get(folder).has(file.name)) {
                skippedCount += 1;
                completedUnits += fileUnits;
                addUploadResult(displayName, 'skip', '同名资源已存在，已跳过');
                setProgress('currentProgress', 'currentPercent', 100);
                setProgress('totalProgress', 'totalPercent', completedUnits / totalUnits * 100);
                continue;
            }

            const fileLimit = lyricUpload ? uploadLimits.max_lyric_file_size : uploadLimits.max_upload_file_size;
            if (file.size > fileLimit) {
                failedCount += 1;
                completedUnits += fileUnits;
                addUploadResult(displayName, 'error', `超过 ${formatSize(fileLimit)} 限制`);
                setProgress('totalProgress', 'totalPercent', completedUnits / totalUnits * 100);
                continue;
            }

            try {
                const progress = fraction => {
                    setProgress('currentProgress', 'currentPercent', fraction * 100);
                    setProgress(
                        'totalProgress',
                        'totalPercent',
                        (completedUnits + fileUnits * fraction) / totalUnits * 100,
                    );
                };
                const result = await publishUpload(file, folder, selectedDestination, lyricUpload, progress, stage => {
                    $('currentFileLabel').textContent = `当前：${displayName} · ${stage}`;
                });
                progress(1);
                successCount += 1;
                knownNames.get(folder).add(file.name);
                const siteType = lyricUpload ? null : (result?.site_type || selectedSiteType);
                const placementDetail = siteType ? `${result.path} · ${uploadSiteLabels[siteType]}` : result.path;
                addUploadResult(displayName, 'ok', placementDetail);
            } catch (error) {
                if (error.status === 409 && error.responseData?.code === 'upload_name_occupied') {
                    knownNames.get(folder).add(file.name);
                    skippedCount += 1;
                    addUploadResult(displayName, 'skip', '同名资源已存在，已跳过');
                    setProgress('currentProgress', 'currentPercent', 100);
                } else {
                    failedCount += 1;
                    addUploadResult(displayName, 'error', error.message);
                }
            }

            completedUnits += fileUnits;
            // A failed object never presents a successful 100% publication.
            if (failedCount === 0)
                setProgress('currentProgress', 'currentPercent', 100);
            setProgress('totalProgress', 'totalPercent', completedUnits / totalUnits * 100);
        }
    } finally {
        setUploadControlsDisabled(false);
        $('uploadSummary').textContent = uploadInterrupted
            ? `已中断：${summary()}，未上传 ${files.length - successCount - failedCount - skippedCount}`
            : `完成：${summary()}`;
        $('currentFileLabel').textContent = '当前文件处理完成';
        await renderTree().catch(() => {});
        if (lyricUpload) await loadLyricCatalog().catch(() => {});
    }
}

$('download').onclick = async () => {
    const paths = [...selected];
    if (!paths.length || $('download').disabled) return;
    if (paths.length > uploadLimits.max_batch_files) {
        alert(`一次最多下载 ${uploadLimits.max_batch_files} 项`);
        return;
    }
    try {
        const {plan} = await api('/api/v1/media/admin/download/plan', {
            method: 'POST', headers: requestHeaders(), body: JSON.stringify({paths}), cache: 'no-store',
        });
        if (!/^[0-9a-f]{32}$/.test(plan)) throw new Error('下载任务无效，请重新选择文件');
        const anchor = document.createElement('a');
        anchor.href = `/api/v1/media/admin/download/bytes?plan=${plan}`;
        anchor.download = '';
        anchor.referrerPolicy = 'no-referrer';
        anchor.click();
    } catch (error) { alert(error.message); }
};

updateMediaUploadGate();
refreshUploadSiteTypes().catch(() => updateMediaUploadGate());
