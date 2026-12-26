(() => {
    'use strict';

    // Match whole utterances only. Never interpret arbitrary text as a URL or code.
    const phrases = {
        previous: ['上一首', '上1首', '上首', '上一曲', '上一首歌', '上一首音乐', '上一个', '上一个视频', '上一集', '上一部', 'previous'],
        next: ['下一首', '下1首', '下首', '下一曲', '下一首歌', '下一首音乐', '下一个', '下一个视频', '下一集', '下一部', '切歌', '换一首', '换一曲', '换首歌', '换一首歌', '跳过这首', '跳过这首歌', 'next'],
        play: ['播放', '开始播放', '继续播放', '恢复播放', '继续', '继续放', '接着播', 'play', 'resume'],
        pause: ['暂停', '暂停播放', '暂停一下', '停止播放', '停一下', 'pause'],
        restart: ['重播', '重新播放', '从头播放', '从头开始', '再来一遍', '再听一遍', '重放', 'replay'],
        home: ['首页', '主页', '回首页', '回主页', '回到首页', '回到主页', '回到主页面', '返回首页', '返回主页', '返回到首页', '返回到主页', '回退到首页', '回退到主页', '返回主页面', 'home'],
        parent: ['返回分类', '回到分类', '返回上一级', '返回上级', '回到上一级', '上一级', '返回上一页', 'back'],
        music: ['打开音乐', '音乐首页', '进入音乐', '音乐分类'],
        video: ['打开视频', '视频首页', '进入视频', '视频分类'],
        louder: ['大声点', '大声一点', '声音大点', '声音大一点', '音量大一点', '调高音量', '调大音量', '调大声音', '增大音量', '音量加大', '音量加'],
        quieter: ['小声点', '小声一点', '声音小点', '声音小一点', '音量小一点', '调低音量', '调小音量', '调小声音', '减小音量', '音量减小', '音量减'],
        mute: ['静音', '关闭声音', '关掉声音', 'mute'],
        unmute: ['取消静音', '解除静音', '打开声音', '恢复声音', 'unmute'],
        lyrics: ['歌词', '全屏歌词', '显示歌词', '打开歌词', '打开全屏歌词'],
        hideLyrics: ['关闭歌词', '退出歌词', '退出全屏歌词', '返回播放器'],
        showList: ['打开歌单', '展开队列', '显示歌单', '打开播放列表', '显示播放列表'],
        hideList: ['收起歌单', '收起队列', '隐藏歌单', '关闭播放列表', '收起播放列表'],
        cancel: ['取消', '算了', '取消指令'],
        stopVoice: ['关闭语音', '停止聆听', '退出驾驶模式', '关闭驾驶语音', '关闭麦克风', '停止语音控制', '关闭语音控制'],
    };
    const commands = new Map();
    for (const [action, words] of Object.entries(phrases)) {
        for (const word of words) commands.set(word, action);
    }

    function numberOf(text) {
        if (/^\d{1,4}$/.test(text)) return Number(text);
        const digits = '零一二三四五六七八九';
        const value = text.replaceAll('两', '二').replaceAll('〇', '零');
        if (value.length === 1 && digits.includes(value)) return digits.indexOf(value);
        const parts = /^(?:([一二三四五六七八九])百)?(?:([一二三四五六七八九]?)十|零)?([一二三四五六七八九])?$/.exec(value);
        if (!parts || /百[一二三四五六七八九]$|零$|百十/.test(value)) return NaN;
        return (parts[1] ? digits.indexOf(parts[1]) * 100 : 0)
            + (parts[2] === undefined ? 0 : (digits.indexOf(parts[2]) || 1) * 10)
            + (parts[3] ? digits.indexOf(parts[3]) : 0);
    }

    function compact(text) {
        return text.normalize('NFKC').toLowerCase().replace(/\s+/g, '').replace(/[。.!！?？,，]+$/, '');
    }

    function parse(text) {
        if (!text || text.length > 100) return null;
        const request = compact(text).replace(/^(?:麻烦|请)?,?(?:帮我|给我|替我)?,?/, '');
        const words = request.replace(/吧$/, '');
        const action = commands.get(words);
        if (action) return {action};
        const change = commands.get(words.replace(/^(?:播放|切到|切换到)/, ''));
        if (change === 'previous' || change === 'next') return {action: change};

        const track = /^(?:播放|选择|切到|切换到)?第(.+?)(?:首歌?|个视频|个|集|曲)$/.exec(words);
        if (track) return {action: 'track', value: numberOf(track[1])};
        const volume = /^(?:把)?(?:音量|声音)(?:调到|调成|调为|设为|设置为|到)?(?:百分之)?(.+?)%?$/.exec(words);
        if (volume) return {action: 'volume', value: numberOf(volume[1])};
        const seek = /^(快进|前进|向前跳|快退|后退|回退|倒退|向后跳|跳到|跳转到|定位到)(.*)$/.exec(words);
        if (seek) {
            const absolute = seek[1].endsWith('到');
            const backwards = /退|后/.test(seek[1]);
            const time = /^(?:([\d零〇一二两三四五六七八九十百]+)分钟?)?(?:([\d零〇一二两三四五六七八九十百]+)秒钟?)?$/.exec(seek[2]);
            if (!time || (absolute && !seek[2])) return null;
            const seconds = seek[2] ? numberOf(time[1] || '0') * 60 + numberOf(time[2] || '0') : 10;
            return {action: absolute ? 'seek' : 'skip', value: backwards ? -seconds : seconds};
        }
        const title = /^(?:播放|我想听|我想看|点播)《?([^《》]+)》?$/.exec(request);
        return title ? {action: 'title', value: title[1]} : null;
    }

    async function execute({action, value}) {
        const destinations = {home: '/api/v1/media', music: '/api/v1/media/music', video: '/api/v1/media/video'};
        if (destinations[action]) {
            window.location.assign(destinations[action]);
            return '正在跳转…';
        }
        if (action === 'parent') {
            document.querySelector('a.back-btn').click();
            return '正在返回分类…';
        }
        if (action === 'cancel' || action === 'stopVoice') {
            if (action === 'stopVoice') driving?.disable();
            dialog.close();
            return '';
        }
        if (!art || !currentMediaList.length) return '播放列表为空或仍在加载';
        switch (action) {
            case 'previous': playPrev(); break;
            case 'next': playNext(); break;
            case 'track':
                if (!Number.isInteger(value) || value < 1 || value > currentMediaList.length) {
                    return `请输入 1 到 ${currentMediaList.length} 之间的序号`;
                }
                selectMedia(value - 1);
                break;
            case 'title': {
                const matches = currentMediaList.flatMap((item, index) =>
                    compact(item.title || '') === value ? [index] : []);
                if (!matches.length) return '当前列表没有这个标题，请试试「播放第几首」';
                if (matches.length > 1) return '有多个同名条目，请按序号播放';
                selectMedia(matches[0]);
                break;
            }
            case 'pause':
                art.pause();
                return '已暂停';
            case 'restart':
            case 'play':
                if (action === 'restart') art.currentTime = 0;
                if (!art.playing) await art.play();
                return action === 'restart' ? '已从头播放' : '正在播放';
            case 'skip':
            case 'seek': {
                if (!Number.isFinite(value)) return '请说出时间，例如「快进十秒」';
                if (!(art.duration > 0)) return '正在读取时长，请稍后再试';
                const target = Math.max(0, Math.min(art.duration, action === 'skip' ? art.currentTime + value : value));
                art.currentTime = target;
                return `跳到 ${formatTime(target)}`;
            }
            case 'mute':
            case 'unmute':
                art.video.muted = action === 'mute';
                return art.video.muted ? '已静音' : '已取消静音';
            case 'louder':
            case 'quieter':
            case 'volume': {
                const level = action === 'volume' ? value
                    : Math.min(100, Math.max(0, Math.round(art.video.volume * 100) + (action === 'louder' ? 10 : -10)));
                if (!Number.isInteger(level) || level < 0 || level > 100) return '音量范围为 0 到 100';
                art.video.volume = level / 100;
                if (level > 0) art.video.muted = false;
                if (Math.round(art.video.volume * 100) !== level) return '请用设备音量键调节';
                return `音量 ${level}%`;
            }
            case 'lyrics':
            case 'hideLyrics':
                if (PLAYER_KIND !== 'audio') return '歌词仅在音乐播放器中可用';
                if (action === 'lyrics' && !activeLyricEntries.length) return '当前暂无可显示的歌词';
                dialog.close();
                if (action === 'lyrics') openFullscreenLyrics();
                else closeFullscreenLyrics();
                return '';
            case 'showList':
            case 'hideList':
                if (!window.FrontierPlayerLayout?.metrics().wideLayout) return '仅宽屏音乐播放器支持收放队列';
                if (action === 'showList') window.FrontierPlayerLayout.expand();
                else window.FrontierPlayerLayout.collapse();
                dialog.close();
                return '';
        }
        return `已选择第 ${currentIndex + 1} 项 · ${currentMediaList[currentIndex].title}`;
    }

    const controls = document.querySelector('.player-controls');
    if (!controls || !window.HTMLDialogElement) return;
    const mic = '<svg viewBox="0 0 24 24" aria-hidden="true"><rect x="9" y="2" width="6" height="13" rx="3"/><path d="M5 11a7 7 0 0 0 14 0M12 18v4m-4 0h8"/></svg>';
    const launch = document.createElement('button');
    launch.className = 'control-btn voice-launch';
    launch.type = 'button';
    launch.title = '语音控制（实验） · V';
    launch.setAttribute('aria-label', '语音控制（实验）');
    launch.setAttribute('aria-haspopup', 'dialog');
    launch.setAttribute('aria-keyshortcuts', 'V');
    launch.innerHTML = mic + '语音';
    controls.append(launch);

    const dialog = document.createElement('dialog');
    dialog.id = 'voicePanel';
    dialog.setAttribute('aria-labelledby', 'voiceTitle');
    dialog.innerHTML = `
        <header><h2 id="voiceTitle">语音控制</h2><span>实验</span>
            <button type="button" id="voiceClose" aria-label="关闭语音控制">×</button>
        </header>
        <button type="button" id="voiceListen" aria-pressed="false" aria-describedby="voicePrivacy">
            ${mic}<span>说一句</span>
        </button>
        <p id="voicePrivacy"></p>
        <form autocomplete="off">
            <input id="voiceText" type="text" aria-label="文字指令" maxlength="100" placeholder="输入指令，如「播放第三首」">
            <button type="submit">执行</button>
        </form>
        <p id="voiceStatus" role="status" aria-live="polite"></p>
        <div class="voice-examples" aria-label="常用指令"></div>`;
    document.body.append(dialog);
    const listen = dialog.querySelector('#voiceListen');
    const status = dialog.querySelector('#voiceStatus');
    const input = dialog.querySelector('#voiceText');
    const Recognition = window.SpeechRecognition || window.webkitSpeechRecognition;
    const unavailable = !window.isSecureContext ? '语音需要 HTTPS，请输入文字指令。'
        : !Recognition ? '浏览器不支持语音识别，请输入文字指令。'
        : (document.permissionsPolicy || document.featurePolicy)?.allowsFeature?.('microphone') === false
            ? '此页面无法使用麦克风，请输入文字指令。' : '';
    listen.disabled = Boolean(unavailable);
    dialog.querySelector('#voicePrivacy').textContent = unavailable ||
        '点按后说一句普通话。浏览器可能联网处理语音，本站不保存录音或指令。';

    let active = null;
    function stop(message) {
        if (!active) return;
        const {recognition, timer, mutedVideo} = active;
        active = null;
        clearTimeout(timer);
        try { recognition.abort(); } catch (_) { /* Already disconnected. */ }
        if (mutedVideo) mutedVideo.muted = false;
        listen.setAttribute('aria-pressed', 'false');
        listen.querySelector('span').textContent = '说一句';
        status.textContent = message;
    }

    let sequence = 0;
    async function run(text, feedback) {
        stop('');
        const id = ++sequence;
        const command = parse(text);
        if (!command) {
            if (!feedback) status.textContent = '没听懂，请试试下方指令';
            return;
        }
        let message;
        try {
            message = await execute(command);
        } catch (error) {
            message = error.name === 'NotAllowedError'
                ? '浏览器阻止了播放，请点播放键继续' : '暂时无法执行，请重试';
        }
        if (id !== sequence) return;
        if (feedback) feedback(message);
        if (dialog.open) status.textContent = message;
    }

    listen.addEventListener('click', () => {
        if (active) return stop('已取消聆听');
        if (unavailable || listen.disabled || document.hidden || !dialog.open) return;
        sequence++;
        try {
            const recognition = new Recognition();
            recognition.lang = 'zh-CN';
            recognition.continuous = false;
            recognition.interimResults = false;
            const session = {recognition};
            active = session;
            const current = () => active === session && dialog.open && !document.hidden;
            recognition.onstart = () => {
                if (!current()) return;
                // Suppress speaker feedback without pausing or seeking the media.
                if (art?.video && !art.video.muted) {
                    session.mutedVideo = art.video;
                    art.video.muted = true;
                }
                status.textContent = '正在听，请说一句指令…';
            };
            recognition.onresult = event => {
                if (!current()) return;
                const result = event.results[event.resultIndex];
                if (!result?.isFinal) return;
                const words = result[0].transcript;
                input.value = words.slice(0, 100);
                void run(words);
            };
            recognition.onerror = event => {
                if (!current()) return;
                const errors = {
                    'not-allowed': '麦克风权限被拒绝，请检查网站设置或输入文字',
                    'service-not-allowed': '浏览器禁用了语音服务，请输入文字',
                    'audio-capture': '麦克风不可用，请检查设备',
                    'no-speech': '没有听到声音，请再试一次',
                    'network': '语音服务连接失败，请输入文字',
                    'language-not-supported': '浏览器不支持普通话识别，请输入文字',
                };
                stop(errors[event.error] || '识别失败，请重试或输入文字');
            };
            recognition.onend = recognition.onnomatch = () => {
                if (current()) stop('没有识别到指令，请再试一次');
            };
            session.timer = setTimeout(() => {
                if (active === session) stop('聆听超时，请再试一次');
            }, 12000);
            listen.setAttribute('aria-pressed', 'true');
            listen.querySelector('span').textContent = '取消聆听';
            status.textContent = '正在启动麦克风…';
            recognition.start();
        } catch (_) {
            stop('');
            status.textContent = '无法启动语音识别，请输入文字';
        }
    });

    // The driving session belongs to the audio page, never to the one-shot dialog.
    const driving = PLAYER_KIND === 'audio' ? installDrivingVoice() : null;
    function installDrivingVoice() {
        const row = document.createElement('div');
        row.className = 'voice-drive-row';
        row.innerHTML = `
            <button id="voiceDrive" type="button" aria-pressed="false" aria-describedby="voiceDriveStatus">
                ${mic}<span>开启驾驶语音</span>
            </button>
            <p id="voiceDriveStatus" role="status" aria-live="polite"></p>`;
        controls.insertAdjacentElement('afterend', row);
        const drive = row.querySelector('#voiceDrive');
        const notice = row.querySelector('#voiceDriveStatus');
        const off = document.createElement('button');
        off.id = 'voiceDriveStop';
        off.type = 'button';
        off.textContent = '关闭驾驶语音';
        off.hidden = true;
        document.body.append(off);

        const preference = 'fc.plain.drivingVoice.enabled.v1';
        const hint = '停车时开启，记住选择并持续聆听。浏览器可能联网识别。';
        const ready = '正在听 · 直接说“下一首”或“关闭语音”';
        let enabled = false, current = null, nextStart = null, releaseLock = null;
        let generation = 0, failures = 0, lastWords = '', lastAt = 0, suspended = false;
        drive.disabled = Boolean(unavailable);
        notice.textContent = unavailable || hint;
        if (unavailable) drive.querySelector('span').textContent = '驾驶语音不可用';

        function remember(on) {
            try {
                if (on) window.localStorage.setItem(preference, '1');
                else window.localStorage.removeItem(preference);
            } catch (_) { /* Private browsing can limit the preference to this page. */ }
        }

        function display(on, message) {
            enabled = on;
            off.hidden = !on;
            drive.setAttribute('aria-pressed', String(on));
            drive.querySelector('span').textContent = on ? '关闭驾驶语音' : '开启驾驶语音';
            listen.disabled = on || Boolean(unavailable);
            notice.textContent = message;
        }

        function abortSession() {
            const old = current;
            current = null;
            if (old) {
                try { old.abort(); } catch (_) { /* Already disconnected. */ }
            }
        }

        function disable(message = hint, forget = true) {
            generation++;
            suspended = false;
            lastWords = '';
            clearTimeout(nextStart);
            nextStart = null;
            abortSession();
            releaseLock?.();
            releaseLock = null;
            if (forget) remember(false);
            display(false, message);
        }

        function suspend() {
            if (!enabled) return;
            suspended = true;
            clearTimeout(nextStart);
            nextStart = null;
            abortSession();
            notice.textContent = '车机暂停了语音，返回播放器时将尝试恢复';
        }

        function retry(reason) {
            abortSession();
            // Short restarts and network failures must not create a busy retry loop.
            failures = reason ? Math.min(failures + 1, 6) : 0;
            const delay = Math.min(30000, 750 * 2 ** failures);
            notice.textContent = reason || '继续聆听中…';
            const id = generation;
            nextStart = setTimeout(() => {
                if (enabled && id === generation) begin();
            }, delay);
        }

        function begin() {
            clearTimeout(nextStart);
            nextStart = null;
            if (!enabled || current || suspended) return;
            const id = generation;
            try {
                const micSession = new Recognition();
                current = micSession;
                const valid = () => current === micSession && enabled && id === generation;
                micSession.lang = 'zh-CN';
                micSession.continuous = true;
                micSession.interimResults = false;
                let consumed = 0;
                const since = Date.now();
                micSession.onstart = () => {
                    if (!valid()) return;
                    remember(true);
                    notice.textContent = ready;
                };
                micSession.onresult = event => {
                    if (!valid()) return;
                    failures = 0;
                    // Chromium sends the cumulative list, including old final results.
                    for (let i = Math.max(consumed, event.resultIndex); i < event.results.length && valid(); i++) {
                        const result = event.results[i];
                        if (!result.isFinal) continue;
                        consumed = i + 1;
                        const raw = result[0]?.transcript;
                        if (!raw || raw.length > 100) continue;
                        const words = compact(raw).replace(/^(?:小云){1,2}[,。!！?？、]*/, '');
                        if (!words || !parse(words)) continue;
                        const now = Date.now();
                        if (words === lastWords && now - lastAt < 1200) continue;
                        lastWords = words;
                        lastAt = now;
                        void run(words, message => {
                            if (enabled && generation === id) notice.textContent = message ? '正在听 · ' + message : ready;
                        });
                    }
                };
                micSession.onerror = event => {
                    if (!valid()) return;
                    if (document.hidden && event.error === 'not-allowed') return suspend();
                    const fatal = {
                        'not-allowed': '请停车后允许麦克风，再开启驾驶语音',
                        'service-not-allowed': '车机禁用了语音识别服务',
                        'language-not-supported': '车机不支持普通话识别',
                        'bad-grammar': '车机无法启动普通话识别',
                    }[event.error];
                    if (fatal) return disable(fatal);
                    if (event.error === 'no-speech' && Date.now() - since >= 3000) return retry();
                    retry(event.error === 'network' ? '语音服务未连接，正在重试' : '聆听被中断，正在重试');
                };
                micSession.onend = () => {
                    if (!valid()) return;
                    current = null;
                    retry(Date.now() - since < 3000 ? '聆听被中断，正在重试' : '');
                };
                micSession.start();
            } catch (error) {
                if (error.name === 'InvalidStateError') return retry('麦克风正忙，正在重试');
                disable('无法启动语音服务，请停车后检查车机权限');
            }
        }

        function enable() {
            if (enabled || unavailable || document.hidden) return;
            stop('');
            const id = ++generation;
            lastWords = '';
            failures = 0;
            display(true, '正在启动驾驶语音…');
            // Avoid two restored tabs responding to the same utterance.
            const locks = window.navigator?.locks;
            if (!locks?.request) return begin();
            locks.request(preference, {ifAvailable: true}, lock => {
                if (!enabled || id !== generation) return;
                if (!lock) return disable('另一个播放器正在使用驾驶语音', false);
                if (document.hidden) return disable(hint, false);
                return new Promise(resolve => {
                    releaseLock = resolve;
                    begin();
                });
            }).catch(() => {
                if (id === generation) disable('浏览器无法独占驾驶语音');
            });
        }

        async function restore() {
            if (unavailable || (enabled && !suspended) || document.hidden) return;
            const id = generation;
            try {
                if (window.localStorage.getItem(preference) !== '1') {
                    if (suspended) disable();
                    return;
                }
                const permission = await window.navigator.permissions.query({name: 'microphone'});
                if (id !== generation || document.hidden || active || (dialog.open && !enabled)) return;
                if (permission.state === 'granted') {
                    if (!enabled) return enable();
                    suspended = false;
                    begin();
                } else if (permission.state === 'denied') disable('麦克风已禁用');
                else disable('请停车后重新授权麦克风');
            } catch (_) {
                if (suspended && id === generation) disable('请停车后重新开启驾驶语音');
            }
        }

        function resume() {
            if (document.hidden) return;
            if (!enabled || suspended) return void restore();
            if (nextStart !== null) begin();
        }

        drive.addEventListener('click', () => enabled ? disable() : enable());
        off.addEventListener('click', () => disable());
        window.addEventListener('storage', event => {
            if ((event.key === preference || event.key === null) && !event.newValue) disable(hint, false);
        });
        window.addEventListener('pagehide', () => disable(hint, false));
        window.addEventListener('pageshow', resume);
        window.addEventListener('online', resume);
        document.addEventListener('freeze', suspend);
        document.addEventListener('resume', resume);
        document.addEventListener('visibilitychange', resume);
        void restore();
        return {disable};
    }

    const examples = PLAYER_KIND === 'audio'
        ? ['上一首', '下一首', '全屏歌词'] : ['上一个视频', '下一个视频'];
    examples.push('暂停', '继续播放', '从头播放', '快退10秒', '快进30秒', '音量50%', '静音', '取消静音', '返回分类', '回到主页');
    for (const text of examples) {
        const button = document.createElement('button');
        button.type = 'button';
        button.textContent = text;
        button.addEventListener('click', () => { input.value = text; void run(text); });
        dialog.querySelector('.voice-examples').append(button);
    }

    function open() {
        if (dialog.open) return;
        status.textContent = '说出、输入或点选一条指令';
        dialog.showModal();
        if (!unavailable) listen.focus();
    }
    input.addEventListener('input', () => stop('已切换为文字指令'));
    dialog.querySelector('form').addEventListener('submit', event => {
        event.preventDefault();
        void run(input.value);
    });
    launch.addEventListener('click', open);
    dialog.querySelector('#voiceClose').addEventListener('click', () => dialog.close());
    dialog.addEventListener('keydown', event => event.stopPropagation());
    dialog.addEventListener('close', () => {
        sequence++;
        stop('');
        input.value = '';
        status.textContent = '';
    });
    window.addEventListener('keydown', event => {
        if (event.defaultPrevented || event.repeat || event.isComposing || event.ctrlKey || event.altKey || event.metaKey
            || event.key.toLowerCase() !== 'v' || event.target.closest?.('input,textarea,select,[contenteditable]')) return;
        event.preventDefault();
        open();
    });
    document.addEventListener('visibilitychange', () => {
        if (document.hidden) stop('已停止聆听');
    });
    window.addEventListener('pagehide', () => {
        stop('');
        dialog.close();
    });
})();
