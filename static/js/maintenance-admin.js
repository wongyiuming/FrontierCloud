(() => {
    const PANEL_ID = 'siteAccessPanel';
    const ENDPOINT = '/api/v1/media/admin/site/maintenance';
    let timer = null;
    let lastState = null;
    const element = id => document.getElementById(id);

    function setExpanded(panel) {
        const open = !panel.classList.contains('expanded');
        for (const module of document.querySelectorAll('.admin-module')) {
            const selected = module === panel && open;
            module.classList.toggle('expanded', selected);
            const heading = module.querySelector('.module-heading');
            if (!heading) continue;
            heading.setAttribute('aria-expanded', String(selected));
            const marker = heading.querySelector('b');
            if (marker) marker.textContent = selected ? '−' : '＋';
        }
        return open;
    }

    function schedule(delay = 3000) {
        if (timer) clearTimeout(timer);
        const panel = element(PANEL_ID);
        if (!panel?.classList.contains('expanded')) {
            timer = null;
            return;
        }
        timer = setTimeout(() => refresh().catch(showError), delay);
    }

    function showError(error) {
        const detail = element('siteAccessDetail');
        if (detail) detail.textContent = error.message;
        schedule(5000);
    }

    function render(value) {
        lastState = value;
        const pill = element('siteAccessState');
        const maintenance = Boolean(value.maintenance);
        pill.textContent = maintenance ? '维护中' : '正常开放';
        pill.className = `site-state-pill ${maintenance ? 'maintenance' : 'open'}`;
        element('siteAccessDetail').textContent = value.detail || (maintenance ? '站点维护中' : '站点正常开放');
        element('siteAccessSource').textContent = value.source || '-';
        element('siteAccessManual').textContent = value.manual ? '已启用' : '未启用';
        element('siteEnterMaintenance').disabled = maintenance && value.manual;
        element('siteEndMaintenance').disabled = !maintenance;
        element('siteAccessSummary').textContent = maintenance
            ? `当前站点维护中 · ${value.detail || ''}`
            : '当前站点正常开放';
        schedule();
    }

    async function refresh() {
        const value = await api(ENDPOINT);
        render(value);
        return value;
    }

    async function setMaintenance(enabled) {
        const wording = enabled ? '进入维护' : '结束维护';
        if (!confirm(`确认${wording}？`)) return;
        element('siteAccessDetail').textContent = `${wording}处理中…`;
        try {
            const value = await api(ENDPOINT, {
                method: 'POST', headers: requestHeaders(), body: JSON.stringify({enabled}),
            });
            render(value);
        } catch (error) {
            showError(error);
        }
    }

    const rendererURL = '/api/v1/media/admin/site/festival-renderer';
    let configuration = null;
    let lastConfirmed = null;
    let preparationTimer;
    let revisionRequest = 0;
    let saving = false;

    function rendererBusy(loading) {
        const locked = loading || !configuration || configuration.preparing;
        element('festivalEnabled').disabled = locked;
        element('festivalSave').disabled = locked;
        element('festivalRead').disabled = loading;
    }

    async function rendererRequest(options = {}) {
        const controller = new AbortController();
        const timer = setTimeout(() => controller.abort(), 12000);
        try {
            return await api(rendererURL, {...options, signal: controller.signal, cache: 'no-store'});
        } finally {
            clearTimeout(timer);
        }
    }

    function verifyRenderer(state) {
        if (state?.trusted !== true) throw new Error(state?.reason || '无法确认主站配置。');
        if (typeof state.enabled !== 'boolean' || !Number.isSafeInteger(state.revision) || state.revision < 0 ||
            typeof state.preparing !== 'boolean' || state.preparing && state.enabled ||
            typeof state.assets_ready !== 'boolean' || state.effective !== (state.enabled && state.assets_ready) ||
            typeof state.updated_at !== 'string' || typeof state.reason !== 'string' ||
            (state.revision === 0 ? state.enabled || state.updated_at !== '' : !Number.isFinite(Date.parse(state.updated_at)))) {
            throw new Error('站点配置无效。');
        }
        // The read after a write must also respect the revision returned by the write.
        if (lastConfirmed && (state.revision < lastConfirmed.revision ||
            state.revision === lastConfirmed.revision && state.enabled !== lastConfirmed.enabled)) {
            throw new Error('站点配置修订不一致。');
        }
        lastConfirmed = state;
        return state;
    }

    async function readRenderer(message = '', rejectedRevision) {
        clearTimeout(preparationTimer);
        const sequence = ++revisionRequest;
        configuration = null;
        rendererBusy(true);
        const detail = element('festivalDetail');
        detail.textContent = '正在读取站点设置…';
        try {
            const state = await rendererRequest();
            if (sequence !== revisionRequest) return;
            configuration = verifyRenderer(state);
            if (rejectedRevision !== undefined && state.revision !== rejectedRevision) {
                message = '其他管理员已修改设置，请核对新修订后再次保存。';
            }
            element('festivalEnabled').indeterminate = false;
            element('festivalEnabled').checked = state.enabled;
            element('festivalConfigured').textContent = (state.enabled ? '已开启' : '已关闭') + ' · 修订 ' + state.revision;
            element('festivalAssets').textContent = state.assets_ready ? '资源完整' : '资源异常';
            element('festivalEffective').textContent = state.preparing ? '正在准备开启' :
                !state.enabled ? '简洁门户' : state.effective ? '节日门户' : '节日静帧 · 动画正在恢复';
            element('festivalUpdated').textContent = state.updated_at ? new Date(state.updated_at).toLocaleString('zh-CN') : '尚未设置';
            detail.textContent = [message, state.reason, !state.assets_ready ? '请核对两套场景文件与版本清单。' : '',
                '仅作用于公共认证和个人中心。主站无法确认各设备的实际画面。'].filter(Boolean).join(' ');
            if (state.preparing) {
                preparationTimer = setTimeout(() => {
                    if (sequence === revisionRequest && element(PANEL_ID)?.classList.contains('expanded')) return readRenderer();
                }, 1000);
            }
        } catch (error) {
            if (sequence !== revisionRequest) return;
            configuration = null;
            element('festivalEnabled').indeterminate = true;
            for (const id of ['festivalConfigured', 'festivalAssets', 'festivalEffective', 'festivalUpdated']) element(id).textContent = '状态未知';
            detail.textContent = '未能核实当前设置，请刷新重试。' + error.message;
        } finally {
            if (sequence === revisionRequest) rendererBusy(false);
        }
    }

    async function saveRenderer() {
        if (saving || !configuration || configuration.preparing) return;
        ++revisionRequest;
        saving = true;
        rendererBusy(true);
        const enabled = element('festivalEnabled').checked;
        const revision = configuration.revision;
        element('festivalDetail').textContent = enabled && !configuration.enabled
            ? '已提交开启请求，等待主站完成启用准备…' : '正在保存站点设置…';
        let message = '已重新读取主站配置。';
        let rejectedRevision;
        try {
            const result = await rendererRequest({
                method: 'POST', headers: requestHeaders(), body: JSON.stringify({enabled, revision}),
            });
            verifyRenderer(result);
            if (result.preparing || result.enabled !== enabled) throw new Error('主站未确认新设置。');
        } catch (error) {
            if (error.status === 409) rejectedRevision = revision;
            message = '未确认保存成功，请核对主站当前设置。' + error.message;
        } finally {
            await readRenderer(message, rejectedRevision);
            saving = false;
        }
    }

    function init() {
        if (element(PANEL_ID)) return;
        const panel = document.createElement('section');
        panel.id = PANEL_ID;
        panel.className = 'admin-module site-access-panel';
        panel.dataset.adminModule = 'site';
        panel.innerHTML = `
            <button class="module-heading" type="button" aria-expanded="false">
                <span><strong>站点开放状态</strong><small id="siteAccessSummary">观察当前站点开放 / 维护状态，并可手动切换</small></span><b>＋</b>
            </button>
            <div class="system-module-content">
                <div class="system-toolbar">
                    <span id="siteAccessState" class="site-state-pill">正在加载</span>
                    <span class="spacer"></span>
                    <button id="siteAccessRefresh" type="button">刷新状态</button>
                </div>
                <div class="site-access-overview">
                    <div class="site-access-stat"><small>状态来源</small><strong id="siteAccessSource">-</strong></div>
                    <div class="site-access-stat"><small>手动维护</small><strong id="siteAccessManual">-</strong></div>
                </div>
                <div id="siteAccessDetail" class="site-access-note">尚未加载</div>
                <div class="site-access-actions">
                    <button id="siteEnterMaintenance" class="danger" type="button">进入维护</button>
                    <button id="siteEndMaintenance" type="button">结束维护</button>
                </div>
                <section class="site-festival" aria-labelledby="festivalTitle">
                    <div class="system-toolbar">
                        <h3 id="festivalTitle">节日氛围渲染器</h3>
                        <span class="spacer"></span><button id="festivalRead" type="button">刷新设置</button>
                    </div>
                    <div class="site-access-overview">
                        <div class="site-access-stat"><small>站点设置</small><strong id="festivalConfigured">-</strong></div>
                        <div class="site-access-stat"><small>渲染资源</small><strong id="festivalAssets">-</strong></div>
                        <div class="site-access-stat"><small>门户显示策略</small><strong id="festivalEffective">-</strong></div>
                        <div class="site-access-stat"><small>最近变更</small><strong id="festivalUpdated">-</strong></div>
                    </div>
                    <div id="festivalDetail" class="site-access-note" role="status"></div>
                    <div class="site-access-actions">
                        <label><input id="festivalEnabled" type="checkbox" disabled> 启用节日氛围渲染器</label>
                        <button id="festivalSave" type="button" disabled>保存设置</button>
                    </div>
                </section>
            </div>
        `;
        const release = element('systemVersionPanel');
        const nodes = element('nodesPanel');
        const anchor = release || nodes;
        (anchor?.parentElement || document.querySelector('.admin-console'))?.insertBefore(panel, anchor || null);
        panel.querySelector('.module-heading').onclick = () => {
            const open = setExpanded(panel);
            if (open) {
                refresh().catch(showError);
                if (!saving) void readRenderer();
            }
            else schedule(0);
        };
        element('festivalRead').onclick = () => { if (!saving) return readRenderer(); };
        element('festivalSave').onclick = saveRenderer;
        element('siteAccessRefresh').onclick = () => refresh().catch(showError);
        element('siteEnterMaintenance').onclick = () => setMaintenance(true);
        element('siteEndMaintenance').onclick = () => setMaintenance(false);
    }

    init();
})();
