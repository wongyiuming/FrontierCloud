(() => {
    'use strict';

    const root = document.getElementById('portal');
    const home = '/api/v1/media';
    const api = '/api/v1/karaoke/account';
    const target = root.dataset.return || home;
    const brandSource = document.querySelector('#portal-check .brand img')?.src || '/api/v1/media/brand/logo/entertainment';
    const music = window.FrontierMusicProgress;
    let retired = false;
    let waitingForSite = document.documentElement.dataset.mode === 'unknown';
    const paths = {login: '/auth', register: '/auth/register', recover: '/auth/recover', factor: '/auth/2fa', account: '/account'};
    const titles = {
        login: '登录', register: '创建账号', recover: '找回账号', verify: '两步验证',
        bind: '绑定验证器', rebind: '绑定新验证器', reset: '设置新密码', codes: '保存恢复码',
        account: '个人中心', password: '修改密码', enable: '启用两步验证', replace: '更换验证器', renew: '重新生成恢复码',
        delete: '注销账号', logout: '退出登录', all: '全部设备下线', retry: '暂时无法连接',
        deleting: '注销申请已受理', deleted: '账号已注销', uncertain: '注销结果待确认',
    };
    const dateText = value => value && Number.isFinite(Date.parse(value)) ? new Date(value).toLocaleString('zh-CN', {hour12: false}) : '未知';
    const bytes = value => Number.isFinite(value) ? (value / (1024 * 1024)).toFixed(1) + ' MiB' : '未知';
    const factorText = {bound: '已绑定', password: '未绑定（可选）', unbound: '未绑定', recovering: '正在恢复'};
    const changeEvent = 'fc:public:changed';
    let active = new AbortController();
    let busy = false;
    let dining = false;
    let suspended = false;
    let checking = null;
    let bootstrapRead = null;
    let step = '';
    let panel, form, feedback;
    let flowCSRF = '';
    let sessionCSRF = '';
    let scope = '';
    let challenge, countdown, watcher;
    let codeNext = 'login';

    function node(tag, text, className) {
        const item = document.createElement(tag);
        if (text !== undefined) item.textContent = text;
        if (className) item.className = className;
        return item;
    }
    function button(text, action, className = 'secondary') {
        const item = node('button', text, className);
        item.type = 'button';
        item.addEventListener('click', action);
        return item;
    }
    function link(text, url) {
        const a = node('a', text);
        a.href = url;
        return a;
    }
    function pageURL(path) {
        return path + (target === home ? '' : '?return_to=' + encodeURIComponent(target));
    }
    function currentCSRF() {
        const key = location.protocol === 'https:' ? '__Host-karaoke_csrf=' : 'karaoke_csrf=';
        const value = document.cookie.split('; ').find(item => item.startsWith(key));
        return value ? decodeURIComponent(value.slice(value.indexOf('=') + 1)) : '';
    }
    const channel = 'BroadcastChannel' in window ? new BroadcastChannel(changeEvent) : null;
    function clearBusinessState() {
        try {
            for (let index = sessionStorage.length - 1; index >= 0; index--) {
                const name = sessionStorage.key(index);
                if (name.startsWith('frontier:plain:catalog:') || name.startsWith('frontier:plain:resume:') ||
                    name.startsWith('frontier:hidden-reveal:')) sessionStorage.removeItem(name);
            }
        } catch {}
    }
    function broadcast() {
        clearBusinessState();
        if (channel) channel.postMessage('recheck');
        else try { localStorage.setItem(changeEvent, String(Date.now())); } catch {}
    }
    function statusPanel(message, retry) {
        const container = node('section', undefined, 'portal-status');
        const brand = link('', home);
        brand.className = 'brand';
        const logo = node('img');
        logo.src = brandSource;
        logo.alt = '前沿娱乐';
        brand.append(logo);
        const text = node('p', message, 'notice');
        text.setAttribute('role', 'status');
        container.append(brand, text);
        if (retry) container.append(button('重试', retry));
        root.replaceChildren(container);
    }

    // Tie every response and clock to the currently visible operation.
    async function request(path, method = 'GET', data, signedIn = false) {
        const signal = active.signal;
        const headers = {'Accept': 'application/json'};
        let body;
        if (method !== 'GET') {
            const token = signedIn ? sessionCSRF : flowCSRF;
            if (!token) throw new Error('登录状态已变化，请重新验证。');
            headers['Content-Type'] = 'application/json';
            headers['X-Karaoke-CSRF'] = token;
            body = JSON.stringify(data);
        }
        const pending = new AbortController();
        const abort = () => pending.abort();
        signal.addEventListener('abort', abort, {once: true});
        const timeout = setTimeout(abort, 20000);
        try {
            const response = await fetch(api + path, {
                method, headers, body, cache: 'no-store', credentials: 'same-origin',
                referrerPolicy: 'no-referrer', redirect: 'error', signal: pending.signal,
            });
            const value = await response.json().catch(() => null);
            signal.throwIfAborted();
            if (!response.ok || !value) {
                const retry = Number(response.headers.get('Retry-After'));
                let detail = typeof value?.detail === 'string' ? value.detail : '请求失败，请稍后重试。';
                if (retry > 0) detail += ' 请在 ' + retry + ' 秒后重试。';
                throw Object.assign(new Error(detail), {
                    status: response.status, captcha: response.headers.get('X-Captcha-Required') === '1',
                    expired: response.headers.get('X-Public-Flow-Expired') === '1',
                });
            }
            return value;
        } catch (error) {
            signal.throwIfAborted();
            if (!error.status) throw new Error('网络连接暂时不可用，请检查网络后重试。');
            throw error;
        } finally {
            clearTimeout(timeout);
            signal.removeEventListener('abort', abort);
        }
    }

    function dispose() {
        if (!retired) music?.cancel();
        active.abort();
        active = new AbortController();
        clearInterval(countdown);
        clearInterval(watcher);
        step = '';
        busy = false;
        challenge = null;
        checking = null;
        bootstrapRead = null;
        suspended = false;
        if (panel) {
            for (const input of panel.querySelectorAll('input')) input.value = '';
            panel.querySelector('audio')?.pause();
            panel.querySelector('.qr')?.removeAttribute('src');
            for (const item of panel.querySelectorAll('code, .codes')) item.textContent = '';
        }
        root.replaceChildren();
        panel = form = feedback = null;
    }
    function canDisplay() {
        return !retired && !busy && !dining && !suspended && ['login', 'register', 'account'].includes(step);
    }
    function syncControls() {
        if (panel) {
            panel.setAttribute('aria-busy', String(busy));
            for (const input of panel.querySelectorAll('button, input, select')) input.disabled = busy;
        }
        window.dispatchEvent(new CustomEvent('portal-step', {detail: {canDisplay: canDisplay()}}));
    }
    function enterDinner() {
        if (!canDisplay()) return false;
        dining = true;
        dispose();
        scope = flowCSRF = sessionCSRF = '';
        root.hidden = true;
        document.title = '前沿娱乐';
        return true;
    }
    function exitDinner() {
        if (retired || !dining) return;
        dining = false;
        root.hidden = false;
        start(location.pathname === paths.account ? 'account' : 'login');
    }
    window.frontierPortal = Object.freeze({canDisplay, enterDinner, exitDinner, panelReady: () => !!panel && !suspended});
    window.dispatchEvent(new Event('portal-ready'));

    function notice(message, error = false) {
        if (!feedback) return;
        feedback.setAttribute('role', error ? 'alert' : 'status');
        feedback.textContent = message;
    }
    function show(next, hint, path) {
        dispose();
        if (dining) return;
        step = next;
        if (path) history.replaceState(null, '', pageURL(path));
        panel = node('section');
        panel.id = 'portal-panel';
        panel.setAttribute('aria-labelledby', 'portal-title');
        const brand = link('', home);
        brand.className = 'brand';
        const logo = node('img');
        logo.src = brandSource;
        logo.alt = '前沿娱乐';
        brand.append(logo);
        const title = node('h1', titles[step]);
        if (step === 'login') title.className = 'portal-login-title';
        title.id = 'portal-title';
        title.tabIndex = -1;
        document.title = titles[step] + ' · 前沿娱乐';
        panel.append(brand, title);
        if (hint) panel.append(node('p', hint));
        feedback = node('p', '', 'notice');
        feedback.setAttribute('role', 'status');
        feedback.setAttribute('aria-live', 'polite');
        panel.append(feedback);
        if (document.hidden && (scope || next === 'codes')) suspend();
        else root.append(panel);
        title.focus({preventScroll: true});
        root.scrollTop = 0;
        window.scrollTo(0, 0);
        if (scope) watcher = setInterval(checkSession, 20000);
        syncControls();
    }
    function controls(...items) {
        const bar = node('div', undefined, 'choices');
        bar.append(...items);
        panel.append(bar);
    }
    function startForm() {
        form = node('form');
        form.method = 'post';
        form.addEventListener('submit', submit);
        panel.append(form);
    }
    function field(name, label, type = 'text', autocomplete = 'off', hint) {
        const group = node('label', label);
        const input = node('input');
        input.id = input.name = name;
        input.type = type;
        input.autocomplete = autocomplete;
        input.required = true;
        input.autocapitalize = 'off';
        input.spellcheck = false;
        const error = node('small', '', 'feedback');
        error.id = name + '-error';
        input.setAttribute('aria-describedby', error.id);
        input.addEventListener('input', () => {
            input.removeAttribute('aria-invalid');
            error.textContent = '';
        });
        group.append(input);
        if (hint) group.append(node('small', hint));
        group.append(error);
        form.append(group);
        return input;
    }
    function username(registration = false) {
        return field('username', '用户名', 'text', 'username', registration ? '3–32 个字符，支持中文、字母、数字和下划线。' : '');
    }
    function password(name = 'password') {
        return field(name, name === 'current_password' ? '当前密码' : '密码', 'password', 'current-password');
    }
    function newPasswords(registration = false) {
        field(registration ? 'password' : 'new_password', registration ? '密码' : '新密码', 'password', 'new-password',
            '10–128 个字符，需包含大写字母、小写字母、数字和特殊字符。');
        field('confirm_password', '确认密码', 'password', 'new-password');
    }
    function otp() {
        const input = field('code', '验证器动态码', 'text', 'one-time-code');
        input.inputMode = 'numeric';
        input.pattern = '[0-9]{6}';
        input.placeholder = '6 位数字';
        input.addEventListener('input', () => { input.value = input.value.replace(/[\s-]/g, ''); });
        return input;
    }
    function primary(text, destructive = false) {
        const send = node('button', text, destructive ? 'danger' : 'primary');
        send.type = 'submit';
        form.append(send);
    }
    function errorAt(key, message) {
        const field = form?.elements.namedItem(key);
        if (!field) return notice(message, true);
        field.setAttribute('aria-invalid', 'true');
        document.getElementById(key + '-error').textContent = message;
        field.focus();
    }
    function validate(data) {
        if (data.username !== undefined && !/^[\p{L}\p{N}_\u3400-\u9fff]{3,32}$/u.test(data.username.normalize('NFKC').trim())) {
            errorAt('username', '请输入 3–32 位中文、字母、数字或下划线。');
            return false;
        }
        if (data.confirm_password !== undefined) {
            const value = data.new_password ?? data.password;
            const n = Array.from(value).length;
            if (n < 10 || n > 128 || !/[A-Z]/.test(value) || !/[a-z]/.test(value) || !/\p{Nd}/u.test(value) || !/[^A-Za-z0-9]/.test(value)) {
                errorAt(data.new_password === undefined ? 'password' : 'new_password', '请按密码规则输入。');
                return false;
            }
            if (value !== data.confirm_password) {
                errorAt('confirm_password', '两次输入的密码不一致。');
                return false;
            }
        }
        return true;
    }

    async function loadChallenge() {
        const signal = active.signal;
        challenge = null;
        const input = form.elements.namedItem('captcha');
        input.value = '';
        const media = form.querySelector('.challenge');
        media.querySelector('audio')?.pause();
        media.replaceChildren(node('small', '正在获取验证码…'));
        try {
            const result = await request('/captcha?purpose=' + step);
            if (signal.aborted) return;
            const image = node('img');
            image.alt = '图形验证码，无法辨认时可切换到语音';
            image.src = result.image_url;
            const audio = node('audio');
            audio.controls = true;
            audio.preload = 'none';
            audio.src = result.audio_url;
            audio.setAttribute('aria-label', '语音验证码');
            audio.hidden = true;
            const listen = button('听语音', () => {
                audio.hidden = false;
                audio.play().catch(() => { if (!signal.aborted) notice('语音暂不可用，请刷新验证码。', true); });
            }, 'quiet');
            media.replaceChildren(image, button('换一张', loadChallenge, 'quiet'), listen, audio);
            challenge = result.challenge;
        } catch (error) {
            if (signal.aborted) return;
            if (error.status === 401 || error.status === 403) return failure(error.message);
            media.replaceChildren(node('small', error.message), button('重试', loadChallenge));
        }
    }
    function addChallenge() {
        if (!form.elements.namedItem('captcha')) {
            const send = form.querySelector('button[type=submit]');
            const area = node('div', undefined, 'challenge');
            const label = field('captcha', '人机验证码').parentElement;
            if (send) form.insertBefore(label, send);
            form.insertBefore(area, label);
        }
        return loadChallenge();
    }
    function credentials(type, message = '') {
        const register = type === 'register';
        show(type, register ? '若站点要求两步验证，首次登录时需绑定验证器。' : undefined, paths[type]);
        startForm();
        username(register);
        if (register) {
            newPasswords(true);
            addChallenge();
        } else {
            password();
        }
        primary(register ? '注册' : '登录');
        controls(
            button(register ? '已有账号，去登录' : '注册账号', () => credentials(register ? 'login' : 'register'), 'quiet'),
            ...register ? [] : [button('找回账号', () => recovery(), 'quiet')],
            link('返回首页', home),
        );
        notice(message);
    }
    function recovery(mode = 'lost') {
        show('recover', '仅已绑定验证器的账号可自助找回。恢复后请重新登录。', paths.recover);
        startForm();
        const group = node('label', '恢复方式');
        const choice = node('select');
        choice.name = 'mode';
        for (const [value, title] of [['lost', '验证器丢失'], ['forgot', '忘记密码'], ['assisted', '已获得人工重绑授权']]) {
            choice.add(new Option(title, value, false, mode === value));
        }
        choice.addEventListener('change', () => recovery(choice.value));
        group.append(choice);
        form.append(group);
        username();
        if (mode === 'forgot') otp();
        else password();
        field('recovery_code', mode === 'assisted' ? '一次性重绑授权码' : '未使用的恢复码', 'password');
        addChallenge();
        primary('验证身份');
        controls(button('返回登录', () => credentials('login'), 'quiet'), link('首页', home));
        panel.append(node('p', '无法提供所需凭证时，请联系管理员核验归属。仅凭用户名或 IP 无法找回账号。'));
    }
    function flow(data, preferred = 'login', message = '') {
        if (data.csrf) flowCSRF = data.csrf;
        const next = data.step;
        if (next === 'login') {
            if (preferred === 'recover') recovery();
            else credentials(preferred === 'register' ? 'register' : 'login', message);
            return;
        }
        if (!['bind', 'rebind', 'verify', 'reset'].includes(next) || !flowCSRF) return failure('请重新确认本次登录状态。');
        const hint = next === 'verify' ? '请输入已绑定验证器当前显示的动态码。'
            : next === 'reset' ? '请设置新密码。密码更新后，其他设备也将退出。'
            : '在验证器中扫描二维码或手动输入密钥，再填写动态码。请勿分享二维码或密钥。';
        show(next, hint, next === 'reset' ? paths.recover : paths.factor);
        if (next === 'bind' || next === 'rebind') {
            if (!data.secret || !data.qr?.startsWith('data:image/png;base64,')) return failure('暂时无法获取绑定信息，请重试。');
            const qr = node('img', undefined, 'qr');
            qr.alt = '验证器绑定二维码';
            qr.src = data.qr;
            const manual = node('details');
            manual.append(node('summary', '手动输入密钥'), node('code', data.secret));
            panel.append(qr, manual);
        }
        const clock = node('p');
        const display = () => {
            const seconds = Math.max(0, Math.ceil((Date.parse(data.expires_at) - Date.now()) / 1000));
            if (!seconds) {
                if (busy) return;
                clearInterval(countdown);
                failure('本次验证已过期，请重新登录。');
                return;
            }
            clock.textContent = '本次验证剩余 ' + Math.floor(seconds / 60) + ' 分 ' + (seconds % 60) + ' 秒';
        };
        panel.append(clock);
        startForm();
        if (next === 'reset') newPasswords();
        else otp();
        primary(next === 'reset' ? '保存新密码' : next === 'verify' ? '验证并登录' : '确认绑定');
        controls(button('取消', cancelFlow, 'quiet'));
        countdown = setInterval(display, 1000);
        display();
    }
    async function cancelFlow() {
        if (busy) return;
        const signal = active.signal;
        busy = true;
        syncControls();
        try {
            await request('/cancel', 'POST', {});
            if (!signal.aborted) start(scope ? 'account' : 'login');
        } catch (error) {
            if (!signal.aborted) failure(error.message);
        }
    }
    function showCodes(codes, next) {
        codeNext = next;
        show('codes', '请立即离线保存。每个恢复码只能用一次，离开后无法再次查看。旧恢复码已失效。');
        panel.append(node('pre', codes.join('\n'), 'codes'));
        const bar = node('div', undefined, 'actions');
        bar.append(button('我已保存，继续', () => {
            const destination = codeNext;
            dispose();
            if (destination === 'continue') {
                music?.confirmed(scope);
                location.replace(target);
            }
            else start(destination, destination === 'login' ? '验证器已更新，请重新登录。' : '');
        }, 'primary'));
        panel.append(bar);
    }
    function account(user) {
        if (!user?.username) return failure('暂时无法读取个人资料，请重试。');
        show('account', undefined, paths.account);
        const details = node('dl');
        for (const [name, value] of [
            ['用户名', user.username],
            ['注册时间', dateText(user.created_at)],
            ['上次完整登录', dateText(user.last_login_at)],
            ['两步验证', factorText[user.factor_status] || '未知'],
            ['录音空间', bytes(user.used_bytes) + ' / ' + bytes(user.quota_bytes)],
        ]) details.append(node('dt', name), node('dd', value));
        const regular = node('div', undefined, 'actions');
        regular.append(button('返回原页面', () => location.assign(target), 'primary'));
        const passwordOnly = user.factor_status === 'password';
        const action = (key, style) => button(titles[key], () => security(key, passwordOnly), style);
        const factors = passwordOnly ? [action('enable')] : [action('replace'), action('renew')];
        regular.append(action('password'), ...factors, action('logout'));
        const risks = node('div', undefined, 'actions separate');
        risks.append(node('h2', '设备与账号管理'), action('all'), action('delete', 'danger'));
        panel.append(details);
        if (passwordOnly) panel.append(node('p', '未启用两步验证，忘记密码后无法自助找回账号。'));
        panel.append(regular, risks);
        if (!suspended && !document.hidden) music?.account(scope);
    }
    function security(key, passwordOnly) {
        const hints = {
            password: '验证通过后，你需要在所有设备重新登录。',
            enable: '请先确认当前密码。绑定后，每次登录都需要验证器动态码，不能改回仅用密码登录。',
            replace: '请先用当前验证器确认身份。确认新验证器之前，旧验证器依然有效。',
            renew: '继续后旧恢复码将全部失效。请妥善保存新恢复码。',
            delete: '注销后无法继续访问音乐、视频或卡拉 OK。个人录音将被删除，录音配额将被收回。此操作不可撤销。',
            logout: '仅退出当前设备，其他设备不受影响。',
            all: '包括当前设备在内的所有设备都需要重新登录。',
        };
        show(key, hints[key]);
        startForm();
        if (!['logout', 'all'].includes(key)) {
            password('current_password');
            if (key === 'password') newPasswords();
            if (!passwordOnly) otp();
        }
        primary(key === 'delete' ? '确认注销并删除全部录音' : '确认' + titles[key], key === 'delete');
        controls(button('取消', () => start('account'), 'quiet'));
    }
    function failure(message) {
        show('retry', message);
        controls(button('重试', () => start(pageStep()), 'primary'), link('返回首页', home));
    }

    function deletionReceipt(status) {
        scope = flowCSRF = sessionCSRF = '';
        broadcast();
        dispose();
        try {
            sessionStorage.setItem('fc:account:receipt', status);
            return location.replace(home);
        } catch {
            show(status, status === 'deleted' ? '录音和配额已清理。' : '账号已停止使用。录音和配额正在清理。');
            controls(link('返回首页', home));
        }
    }
    async function reconcileDeletion() {
        // A lost receipt or a revoked session does not prove final cleanup.
        // Never replay the mutation or ask for the previous code again.
        const signal = active.signal;
        let status;
        try { status = await request('/status'); } catch { /* Offer a read-only retry. */ }
        if (signal.aborted) return;
        if (status?.authenticated && status.scope === scope) {
            notice('未收到注销结果。当前账号仍可使用，请先确认账号状态。', true);
            return;
        }
        if (status?.authenticated === false) broadcast();
        scope = flowCSRF = sessionCSRF = '';
        show('uncertain', '未收到注销结果，无法确认清理是否完成。请核实账号状态，勿重复提交。');
        controls(button('检查账号状态', () => start('account')), link('返回首页', home));
    }

    async function submit(event) {
        event.preventDefault();
        if (retired || busy || !form || dining || suspended) return;
        const signal = active.signal;
        const data = Object.fromEntries(new FormData(form));
        if (!validate(data)) return;
        if (form.elements.namedItem('captcha')) {
            if (!challenge) return notice('请先获取验证码。', true);
            data.challenge = challenge;
        }
        const signedIn = ['enable', 'replace', 'renew', 'password', 'logout', 'all', 'delete'].includes(step);
        const routes = {
            login: '/login', register: '/register', verify: '/verify', bind: '/verify', rebind: '/verify',
            reset: '/reset', recover: '/recover', password: '/password', enable: '/rebind', replace: '/rebind', renew: '/recovery-codes',
            all: '/logout-all', logout: '/logout', delete: '',
        };
        busy = true;
        syncControls();
        notice('正在提交…');
        for (const input of form.querySelectorAll('input')) {
            if (input.name !== 'username') input.value = '';
        }
        try {
            if (step === 'logout' || step === 'all') {
                await music?.flush().catch(() => {});
                if (signal.aborted) return;
            }
            const result = await request(routes[step], step === 'delete' ? 'DELETE' : 'POST', data, signedIn);
            if (signal.aborted) return;
            switch (step) {
            case 'register':
                return start('login', '注册成功，请登录。');
            case 'recover': case 'enable': case 'replace':
                return flow(result);
            case 'login': case 'verify': case 'bind': case 'rebind':
                if (step === 'login' && result.step !== 'complete') return flow(result);
                if (result.step === 'complete' && result.scope) music?.login(result.scope, !!result.recovery_codes?.length);
                broadcast();
                scope = flowCSRF = sessionCSRF = '';
                if (result.recovery_codes?.length) {
                    if (result.step === 'complete') {
                        if (!result.scope) return failure('暂时无法确认登录状态，请重试。');
                        scope = result.scope;
                        sessionCSRF = currentCSRF();
                    }
                    return showCodes(result.recovery_codes, scope ? 'continue' : 'login');
                }
                if (result.step === 'complete') return location.replace(target);
                return start('login', '验证器已更新，请重新登录。');
            case 'renew':
                return showCodes(result.recovery_codes, 'account');
            case 'delete':
                if (result.status !== 'deleting' && result.status !== 'deleted') return await reconcileDeletion();
                return deletionReceipt(result.status);
            default:
                scope = flowCSRF = sessionCSRF = '';
                broadcast();
                if (step === 'all' || step === 'logout') return location.replace(home);
                return start('login', '密码已更新，请重新登录。');
            }
        } catch (error) {
            if (signal.aborted) return;
            if (step === 'delete' && (!error.status || error.status >= 500 || error.status === 200)) {
                return await reconcileDeletion();
            }
            if (error.expired) return failure('本次验证已过期，请重新开始。');
            if (signedIn && error.status === 401) {
                await checkSession();
                if (signal.aborted) return;
            }
            if (!signedIn && (error.status === 403 || (error.status === 401 && step !== 'login'))) {
                return failure(error.message);
            }
            if (error.captcha || data.challenge) await addChallenge();
            if (!signal.aborted) notice(error.message, true);
        } finally {
            if (!signal.aborted) {
                busy = false;
                syncControls();
            }
        }
    }
    function pageStep() {
        return Object.keys(paths).find(key => paths[key] === location.pathname) || 'login';
    }
    function readFlow(signal) {
        // The flow cookie is HttpOnly. Start the fetch inside the lock so the
        // browser sends any cookie installed by another tab's first response.
        const read = () => {
            signal.throwIfAborted();
            return request('/flow');
        };
        return navigator.locks ? navigator.locks.request('fc:public:flow', {signal}, read) : read();
    }
    // Reuse the account status check on entry and on return. Polls alone
    // must never renew a session, including during a presentation.
    async function accountStatus(renew) {
        if (!renew || !sessionCSRF || sessionCSRF !== currentCSRF()) return request('/status');
        try {
            return await request('/status', 'POST', undefined, true);
        } catch (error) {
            if (error.status !== 401 && error.status !== 403) throw error;
            return request('/status');
        }
    }
    async function start(preferred, message) {
        if (retired || waitingForSite || dining) return;
        dispose();
        scope = flowCSRF = sessionCSRF = '';
        const signal = active.signal;
        // Only the initial status sequence can be resumed. A completed panel
        // retires this marker in dispose(), including any input or proof step.
        const read = bootstrapRead = {preferred, message};
        function unavailable(detail, transient) {
            failure(detail);
            if (transient && document.hidden) bootstrapRead = read;
        }
        statusPanel('正在确认登录状态…');
        try {
            if (preferred === 'account') sessionCSRF = currentCSRF();
            const status = await accountStatus(preferred === 'account' && !document.hidden);
            if (signal.aborted) return;
            if (status.available === false || typeof status.authenticated !== 'boolean') return unavailable('账号服务暂不可用。', true);
            if (!status.authenticated) clearBusinessState();
            if (status.authenticated) {
                scope = status.scope;
                sessionCSRF = currentCSRF();
                if (preferred === 'account') {
                    const profile = await request('/profile');
                    if (signal.aborted) return;
                    if (!scope || profile.scope !== scope) return failure('登录账号已变化，请重新确认。');
                    account(profile.user);
                    return;
                }
                if (preferred !== 'factor') return location.replace(target);
            }
            if (preferred === 'account') {
                return location.replace('/auth?return_to=' + encodeURIComponent('/account'));
            }
            const state = await readFlow(signal);
            if (!signal.aborted) {
                if (status.authenticated && state.step === 'login') return location.replace(target);
                flow(state, preferred, message);
            }
        } catch (error) {
            if (!signal.aborted) unavailable(error.message, !error.status || error.status >= 500);
        } finally {
            if (!signal.aborted) bootstrapRead = null;
        }
    }
    // Detach private content while hidden. Keep one-time codes in memory
    // through transient outages, and only reattach after a fresh proof.
    function suspend() {
        music?.cancel();
        checking = null;
        suspended = true;
        statusPanel('正在确认登录状态…');
        syncControls();
    }
    async function checkSession(renew = false) {
        if (retired || dining || checking || (!scope && !suspended) || document.hidden) return;
        const signal = active.signal;
        const attempt = checking = {};
        try {
            const status = await accountStatus(renew && step === 'account');
            if (signal.aborted || checking !== attempt) return;
            if (status.available === false || typeof status.authenticated !== 'boolean') throw new Error();
            if (scope ? !status.authenticated || status.scope !== scope : status.authenticated) {
                clearBusinessState();
                return start(pageStep());
            }
            if (suspended) {
                suspended = false;
                root.replaceChildren(panel);
                syncControls();
                if (step === 'account') music?.account(scope);
            }
        } catch {
            if (signal.aborted || checking !== attempt || !suspended) return;
            statusPanel('暂时无法确认登录状态。', () => checkSession(true));
        } finally {
            if (checking === attempt) checking = null;
        }
    }
    function accountChanged() {
        if (retired) return;
        clearBusinessState();
        if (!dining) start(pageStep());
    }
    if (channel) channel.onmessage = accountChanged;
    window.addEventListener('music-resume-enter', () => {
        retired = true;
        dispose();
        channel?.close();
        scope = flowCSRF = sessionCSRF = '';
    }, {once: true});
    window.addEventListener('storage', event => { if (event.key === changeEvent) accountChanged(); });
    window.addEventListener('pagehide', () => {
        if (retired) return;
        dispose();
        scope = flowCSRF = sessionCSRF = '';
    });
    window.addEventListener('pageshow', event => { if (event.persisted && !dining) start(pageStep()); });
    document.addEventListener('visibilitychange', () => {
        if (retired || dining) return;
        if (document.hidden) {
            if (panel && (scope || step === 'codes')) suspend();
        } else if (bootstrapRead) {
            start(bootstrapRead.preferred, bootstrapRead.message);
        } else if (suspended) {
            checkSession(true);
        }
    });
    if (waitingForSite) {
        window.addEventListener('portal-confirmed', () => {
            waitingForSite = false;
            start(pageStep());
        }, {once: true});
    } else start(pageStep());
})();
