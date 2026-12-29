(() => {
    const PLAYER_SIDEBAR_IDLE_MS = 15000;
    const body = document.body;
    const sidebar = document.getElementById('playerSidebar');
    const toggle = document.getElementById('sidebarToggle');
    if (!body.classList.contains('audio-player-page') || !sidebar || !toggle) return;

    let idleTimer = null;
    let layoutFrame = null;
    let wideLayout = false;
    let collapsed = false;
    let lastMetrics = null;

    const clamp = (value, minimum, maximum) => Math.min(maximum, Math.max(minimum, value));

    const readViewport = () => {
        const viewport = window.visualViewport;
        const width = Math.max(1, Math.round(viewport?.width || window.innerWidth || document.documentElement.clientWidth || 1));
        const height = Math.max(1, Math.round(viewport?.height || window.innerHeight || document.documentElement.clientHeight || 1));
        return {width, height, ratio: width / height};
    };

    const preferredSidebarWidth = ({width, height, ratio}) => {
        const fraction = ratio >= 2 ? 0.17 : (ratio >= 1.6 ? 0.19 : 0.22);
        return Math.round(clamp(Math.min(width * fraction, height * 0.42), 260, 360));
    };

    const resizeLyrics = () => {
        requestAnimationFrame(() => {
            if (typeof sizeSynchronizedLyrics === 'function') sizeSynchronizedLyrics();
            if (typeof sizeFullscreenLyrics === 'function') sizeFullscreenLyrics();
        });
    };

    const clearIdleTimer = () => {
        if (idleTimer !== null) window.clearTimeout(idleTimer);
        idleTimer = null;
    };

    const scheduleCollapse = () => {
        clearIdleTimer();
        if (!wideLayout || collapsed) return;
        idleTimer = window.setTimeout(() => setCollapsed(true, false), PLAYER_SIDEBAR_IDLE_MS);
    };

    const setCollapsed = (next, restartTimer = true) => {
        collapsed = wideLayout ? Boolean(next) : false;
        body.classList.toggle('sidebar-collapsed', collapsed);
        sidebar.setAttribute('aria-hidden', collapsed ? 'true' : 'false');
        sidebar.toggleAttribute('inert', collapsed);
        toggle.setAttribute('aria-expanded', collapsed ? 'false' : 'true');
        toggle.setAttribute('aria-label', collapsed ? '展开播放队列' : '收起播放队列');
        toggle.textContent = collapsed ? '☰' : '‹';
        clearIdleTimer();
        if (restartTimer && !collapsed) scheduleCollapse();
        window.setTimeout(resizeLyrics, 240);
    };

    const syncLayout = () => {
        layoutFrame = null;
        const metrics = readViewport();
        lastMetrics = metrics;
        body.style.setProperty('--player-viewport-height', `${metrics.height}px`);
        wideLayout = metrics.width > 700 && metrics.ratio >= 1.15;
        body.classList.toggle('player-wide-layout', wideLayout);

        if (wideLayout) {
            const sidebarWidth = preferredSidebarWidth(metrics);
            body.style.setProperty('--player-sidebar-width', `${sidebarWidth}px`);
            body.dataset.playerViewport = `${metrics.width}x${metrics.height}`;
            body.dataset.playerSidebarWidth = String(sidebarWidth);
            if (!collapsed) scheduleCollapse();
        } else {
            body.style.removeProperty('--player-sidebar-width');
            delete body.dataset.playerSidebarWidth;
            if (collapsed) setCollapsed(false, false);
            else clearIdleTimer();
        }
        resizeLyrics();
    };

    const scheduleLayout = () => {
        if (layoutFrame !== null) return;
        layoutFrame = requestAnimationFrame(syncLayout);
    };

    const noteActivity = () => {
        if (wideLayout && !collapsed) scheduleCollapse();
    };

    toggle.addEventListener('click', event => {
        event.stopPropagation();
        setCollapsed(!collapsed);
    });

    // Embedded browsers can suspend painting while the document still reports visible.
    let lastPaint = Date.now();
    const expandOnReturn = () => {
        lastPaint = Date.now();
        if (document.visibilityState === 'hidden') {
            clearIdleTimer();
            return;
        }
        syncLayout();
        if (wideLayout) setCollapsed(false);
    };
    document.addEventListener('visibilitychange', expandOnReturn);
    document.addEventListener('resume', expandOnReturn);
    window.addEventListener('pageshow', expandOnReturn);
    window.addEventListener('focus', expandOnReturn);

    const samplePaint = () => {
        const now = Date.now();
        if (now - lastPaint >= 3000 && document.visibilityState !== 'hidden') expandOnReturn();
        lastPaint = now;
        window.setTimeout(() => requestAnimationFrame(samplePaint), 1000);
    };
    requestAnimationFrame(samplePaint);

    document.addEventListener('pointerdown', noteActivity, {capture: true, passive: true});
    document.addEventListener('wheel', noteActivity, {capture: true, passive: true});
    document.addEventListener('keydown', noteActivity, {capture: true});
    window.addEventListener('resize', scheduleLayout, {passive: true});
    window.addEventListener('orientationchange', scheduleLayout, {passive: true});
    window.visualViewport?.addEventListener('resize', scheduleLayout, {passive: true});
    window.visualViewport?.addEventListener('scroll', scheduleLayout, {passive: true});
    sidebar.addEventListener('transitionend', resizeLyrics);

    if ('ResizeObserver' in window) {
        new ResizeObserver(scheduleLayout).observe(document.documentElement);
    }

    syncLayout();
    window.FrontierPlayerLayout = {
        collapse: () => setCollapsed(true, false),
        expand: () => setCollapsed(false),
        refresh: syncLayout,
        metrics: () => ({...(lastMetrics || readViewport()), collapsed, wideLayout}),
    };
})();
