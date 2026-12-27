'use strict';

const MAX_RECORDING_BYTES = 256 * 1024 * 1024;
const elements = Object.fromEntries([
  'back', 'kind', 'title', 'original', 'accompaniment', 'media', 'lyrics',
  'record', 'pauseResume', 'stop', 'upload', 'fullLyrics', 'status', 'inputDevice', 'outputDevice',
  'refreshDevices', 'songGain', 'songValue', 'songMute', 'voiceGain', 'voiceValue',
  'monitorGain', 'monitorValue', 'monitor', 'aec', 'capabilities', 'previewCard',
  'preview', 'previewHint', 'lyricsOverlay', 'overlayLines', 'account', 'accountName',
].map(id => [id, document.getElementById(id)]));

const state = {
  ready: false,
  phase: 'idle',
  context: null,
  lyrics: [],
  sourceLyrics: [],
  sourceLyricsStatus: 'unlinked',
  recordingSnapshot: null,
  activeLyric: -2,
  audioContext: null,
  graph: null,
  microphone: null,
  recorder: null,
  chunks: [],
  recordedBytes: 0,
  previewUrl: null,
  accompaniment: false,
  recordedBlob: null,
  account: null,
  accountStatus: null,
  recordingUploadBusy: false,
  recordingPreviewID: null,
  authMode: 'login',
};

function errorText(error) {
  if (!error) return '未知错误';
  const name = error.name && error.name !== 'Error' ? `${error.name}: ` : '';
  return `${name}${error.message || String(error)}`;
}

function setStatus(message, isError = false) {
  elements.status.textContent = message;
  elements.status.style.color = isError ? '#ff9f9f' : '';
}

function percentage(id) {
  return Number(elements[id].value) / 100;
}

function applyLevels() {
  if (!state.graph) return;
  state.graph.songGain.gain.value = elements.songMute.checked ? 0 : percentage('songGain');
  state.graph.recordGain.gain.value = Math.min(6, Math.max(0, percentage('voiceGain')));
  state.graph.monitorGain.gain.value = elements.monitor.checked
    ? Math.min(2, Math.max(0, percentage('monitorGain')))
    : 0;
}

function setAccompaniment(enabled) {
  state.accompaniment = enabled;
  elements.original.classList.toggle('selected', !enabled);
  elements.accompaniment.classList.toggle('selected', enabled);
  if (!state.graph) return;
  state.graph.mediaSource.disconnect();
  state.graph.mediaSource.connect(enabled ? state.graph.splitter : state.graph.songGain);
}

function prepareAudioGraph() {
  if (state.graph) {
    void state.audioContext.resume();
    return state.graph;
  }
  const AudioContextClass = window.AudioContext || window.webkitAudioContext;
  const context = new AudioContextClass({latencyHint: 'interactive'});
  state.audioContext = context;
  void context.resume();

  const songGain = context.createGain();
  songGain.connect(context.destination);

  const highPass = context.createBiquadFilter();
  highPass.type = 'highpass';
  highPass.frequency.value = 80;
  const lowPass = context.createBiquadFilter();
  lowPass.type = 'lowpass';
  lowPass.frequency.value = 14000;
  highPass.connect(lowPass);

  const recordGain = context.createGain();
  const limiter = context.createDynamicsCompressor();
  limiter.threshold.value = -3;
  limiter.knee.value = 6;
  limiter.ratio.value = 12;
  limiter.attack.value = 0.003;
  limiter.release.value = 0.25;
  const recordDestination = context.createMediaStreamDestination();
  lowPass.connect(recordGain);
  recordGain.connect(limiter);
  limiter.connect(recordDestination);

  const monitorGain = context.createGain();
  monitorGain.gain.value = 0;
  lowPass.connect(monitorGain);
  monitorGain.connect(context.destination);

  const splitter = context.createChannelSplitter(2);
  const left = context.createGain();
  const right = context.createGain();
  right.gain.value = -1;
  const merger = context.createChannelMerger(2);
  splitter.connect(left, 0);
  splitter.connect(right, 1);
  left.connect(merger, 0, 0);
  right.connect(merger, 0, 0);
  left.connect(merger, 0, 1);
  right.connect(merger, 0, 1);
  merger.connect(songGain);

  // This binding may only be created once for a media element. Store it before
  // any later asynchronous work so repeated record clicks always reuse it.
  const mediaSource = context.createMediaElementSource(elements.media);
  const graph = {
    context, songGain, highPass, lowPass, recordGain, limiter, recordDestination,
    monitorGain, splitter, mediaSource, microphoneSource: null,
  };
  state.graph = graph;
  mediaSource.connect(state.accompaniment ? splitter : songGain);
  applyLevels();
  void applyOutputDevice();
  return graph;
}

function microphoneConstraints() {
  const audio = {
    echoCancellation: elements.aec.checked,
    noiseSuppression: false,
    autoGainControl: false,
    channelCount: 1,
  };
  if (elements.inputDevice.value) audio.deviceId = {exact: elements.inputDevice.value};
  return {audio, video: false};
}

async function openMicrophone() {
  return navigator.mediaDevices.getUserMedia(microphoneConstraints());
}

function replaceMicrophone(stream) {
  const graph = prepareAudioGraph();
  if (graph.microphoneSource) graph.microphoneSource.disconnect();
  graph.microphoneSource = graph.context.createMediaStreamSource(stream);
  graph.microphoneSource.connect(graph.highPass);
}

function stopMicrophone() {
  if (!state.microphone) return;
  for (const track of state.microphone.getTracks()) track.stop();
  state.microphone = null;
  if (state.graph?.microphoneSource) {
    state.graph.microphoneSource.disconnect();
    state.graph.microphoneSource = null;
  }
}

function clearPreview() {
  elements.preview.pause();
  elements.preview.removeAttribute('src');
  if (elements.preview.currentSrc) elements.preview.load();
  state.recordingPreviewID = null;
  if (state.previewUrl) URL.revokeObjectURL(state.previewUrl);
  state.previewUrl = null;
  state.recordedBlob = null;
  state.recordingSnapshot = null;
  elements.previewCard.hidden = true;
}

function preferredRecordingOptions() {
  for (const mimeType of ['audio/webm;codecs=opus', 'audio/webm', 'audio/ogg;codecs=opus']) {
    if (MediaRecorder.isTypeSupported(mimeType)) return {mimeType};
  }
  return undefined;
}

function releaseCapture() {
  // Detach ownership before stop() posts its final data and stop events.
  const recorder = state.recorder;
  state.recorder = null;
  state.recordingSnapshot = null;
  if (recorder && recorder.state !== 'inactive') recorder.stop();
  stopMicrophone();
  state.chunks = [];
  state.recordedBytes = 0;
  state.phase = 'idle';
  elements.record.disabled = !state.ready;
  elements.pauseResume.disabled = true;
  elements.stop.disabled = true;
  elements.aec.disabled = false;
}

function recordingFailed(message) {
  releaseCapture();
  showLyrics(state.sourceLyrics);
  setStatus(`录音失败：${message}`, true);
}

function recordingTitle(value) {
  // Match the server's Unicode TrimSpace when storing the recording title.
  return String(value || '').replace(/^\p{White_Space}+|\p{White_Space}+$/gu, '') || '卡拉OK录音';
}

function addRecordingMetadata(blob, snapshot = state.recordingSnapshot) {
  return appendRecordingFooter(blob, {
    version: 1, title: recordingTitle(snapshot?.title || state.context?.title),
    lyrics: snapshot?.lyrics || state.lyrics,
  });
}

function appendRecordingFooter(blob, metadata) {
  const encoded = new TextEncoder().encode(JSON.stringify(metadata));
  if (encoded.byteLength > 2 * 1024 * 1024) throw new Error('录音元数据超过 2 MiB 限制');
  const length = new Uint8Array(8);
  new DataView(length.buffer).setBigUint64(0, BigInt(encoded.byteLength));
  return new Blob([blob, encoded, length, new TextEncoder().encode('FRONTIERCLOUD-KARAOKE-V1')], {type: blob.type});
}

async function finishRecording() {
  stopMicrophone();
  const mimeType = state.recorder?.mimeType || state.chunks[0]?.type || 'audio/webm';
  let blob;
  try {
    blob = addRecordingMetadata(new Blob(state.chunks, {type: mimeType}));
    state.previewUrl = URL.createObjectURL(blob);
  } catch (error) {
    recordingFailed(errorText(error));
    return;
  }
  state.chunks = [];
  state.recordedBytes = 0;
  state.recordedBlob = blob;
  elements.preview.src = state.previewUrl;
  elements.previewCard.hidden = false;
  state.phase = 'preview';
  elements.record.disabled = true;
  elements.pauseResume.disabled = false;
  elements.pauseResume.textContent = '暂停';
  elements.stop.disabled = true;
  elements.aec.disabled = false;
  state.recorder = null;
  updateRecordingUploadControls();
  elements.previewHint.textContent = '尚未上传，刷新或关闭后清除。';
  setStatus(state.account ? '录音已停止，可试听或上传到个人空间。' : '录音已停止；登录后可上传，当前可试听。');
  void applyOutputDevice();
}

async function startRecording() {
  if (!state.ready) return;
  if (state.phase === 'initializing' || state.phase === 'recording') return;
  state.phase = 'initializing';
  elements.record.disabled = true;
  elements.stop.disabled = true;
  elements.aec.disabled = true;
  clearPreview();
  const snapshot = {
    lyrics: state.sourceLyrics.map(entry => ({time: entry.time, text: entry.text})),
    title: recordingTitle(state.context?.title),
    media: new URLSearchParams(location.search).get('media'),
  };
  state.recordingSnapshot = snapshot;
  showLyrics(snapshot.lyrics);
  setStatus('正在初始化麦克风和纯人声录音支路…');
  try {
    // Create and retain the media binding synchronously inside the trusted click.
    // Every later recording reuses this graph and replaces only the microphone.
    prepareAudioGraph();
    stopMicrophone();
    const stream = await openMicrophone();
    if (state.recordingSnapshot !== snapshot) {
      for (const track of stream.getTracks()) track.stop();
      return;
    }
    state.microphone = stream;
    replaceMicrophone(stream);
    await state.audioContext.resume();
    if (state.recordingSnapshot !== snapshot) return;
    await applyOutputDevice();
    if (state.recordingSnapshot !== snapshot) return;

    state.chunks = [];
    state.recordedBytes = 0;
    const recorder = new MediaRecorder(state.graph.recordDestination.stream, preferredRecordingOptions());
    state.recorder = recorder;
    recorder.addEventListener('dataavailable', event => {
      if (state.recorder !== recorder || !event.data?.size) return;
      state.recordedBytes += event.data.size;
      if (state.recordedBytes > MAX_RECORDING_BYTES) {
        setStatus('录音达到 256MB 安全上限，已自动停止。', true);
        if (recorder.state !== 'inactive') recorder.stop();
        return;
      }
      state.chunks.push(event.data);
    });
    recorder.addEventListener('stop', () => {
      if (state.recorder === recorder) void finishRecording();
    }, {once: true});
    recorder.addEventListener('error', event => {
      if (state.recorder === recorder) recordingFailed(errorText(event.error));
    }, {once: true});
    recorder.start(1000);
    state.phase = 'recording';
    elements.stop.disabled = false;
    elements.pauseResume.disabled = false;
    setStatus('正在录制纯人声支路；媒体和返听数字信号不会进入录音。');
    elements.media.play().catch(error => {
      if (state.recorder !== recorder || recorder.state !== 'recording' || error?.name === 'AbortError') return;
      setStatus('Recording continues. Pause and resume to retry playback.', true);
    });
  } catch (error) {
    if (state.recordingSnapshot === snapshot) recordingFailed(errorText(error));
  }
}

function stopRecording() {
  if (state.recorder && state.recorder.state !== 'inactive') state.recorder.stop();
  elements.media.pause();
}

function pauseResume() {
  if (state.phase === 'recording' && state.recorder) {
    if (state.recorder.state === 'recording') {
      state.recorder.pause(); elements.media.pause(); elements.pauseResume.textContent = '恢复';
      setStatus('录音与媒体已暂停。');
    } else if (state.recorder.state === 'paused') {
      state.recorder.resume(); elements.media.play().catch(() => {}); elements.pauseResume.textContent = '暂停';
      setStatus('录音与媒体已恢复。');
    }
    return;
  }
  if (state.phase === 'preview') {
    if (elements.preview.paused) {
      elements.preview.play().then(() => { elements.pauseResume.textContent = '暂停'; })
        .catch(error => setStatus(errorText(error), true));
    } else {
      elements.preview.pause(); elements.pauseResume.textContent = '恢复';
    }
  }
}

async function applyOutputDevice() {
  const sinkId = elements.outputDevice.value;
  if (!sinkId) return;
  if (state.audioContext && typeof state.audioContext.setSinkId === 'function') {
    await state.audioContext.setSinkId(sinkId);
  }
  if (typeof elements.preview.setSinkId === 'function') await elements.preview.setSinkId(sinkId);
}

function fillDeviceOptions(select, devices, defaultLabel, fallbackLabel) {
  const selected = select.value;
  select.replaceChildren(new Option(defaultLabel, ''));
  devices.forEach((device, index) => select.add(new Option(device.label || `${fallbackLabel} ${index + 1}`, device.deviceId)));
  if ([...select.options].some(option => option.value === selected)) select.value = selected;
}

async function refreshDevices() {
  const permission = await openMicrophone();
  permission.getTracks().forEach(track => track.stop());
  const devices = await navigator.mediaDevices.enumerateDevices();
  fillDeviceOptions(elements.inputDevice, devices.filter(device => device.kind === 'audioinput'), '系统默认麦克风', '麦克风');
  fillDeviceOptions(elements.outputDevice, devices.filter(device => device.kind === 'audiooutput'), '系统默认输出', '输出设备');
  setStatus('输入和输出设备列表已刷新。');
}

function activeLyricIndex(time) {
  let low = 0;
  let high = state.lyrics.length - 1;
  let found = -1;
  while (low <= high) {
    const middle = (low + high) >> 1;
    if (Number(state.lyrics[middle].time) <= time) {
      found = middle;
      low = middle + 1;
    } else {
      high = middle - 1;
    }
  }
  return found;
}

function renderEmptyLyrics(container) {
  container.replaceChildren();
  const line = document.createElement('p');
  const sourceNotice = {
    unlinked: '当前媒体没有已关联歌词。',
    loading: '正在载入歌词，可开始卡拉OK。',
    unavailable: '歌词暂不可用，可开始卡拉OK。',
    ready: '当前歌词没有可显示的内容。',
  };
  line.textContent = state.recordingSnapshot || state.recordingPreviewID
    ? '本次录音暂无歌词。' : sourceNotice[state.sourceLyricsStatus];
  container.append(line);
}

function renderLyricContainer(container, active) {
  if (!state.lyrics.length) {
    renderEmptyLyrics(container);
    return;
  }
  container.replaceChildren();
  const center = Math.max(0, active);
  const start = Math.max(0, center - 1);
  for (let index = start; index < Math.min(state.lyrics.length, start + 4); index += 1) {
    const line = document.createElement('p');
    line.textContent = state.lyrics[index].text;
    if (index === active) line.className = 'current';
    container.append(line);
  }
}

function showLyrics(lyrics) {
  state.lyrics = lyrics;
  state.activeLyric = -2;
  renderLyrics(-1);
}

function renderLyrics(active) {
  // Preserve the inline loading/error notice even when karaoke-ui wraps the renderer.
  if (state.lyrics.length) renderLyricContainer(elements.lyrics, active);
  else renderEmptyLyrics(elements.lyrics);
  renderLyricContainer(elements.overlayLines, active);
}

function lyricClock() {
  const clock = (!elements.preview.paused && elements.preview.currentSrc) ? elements.preview : elements.media;
  const active = activeLyricIndex(clock.currentTime);
  if (active !== state.activeLyric) {
    state.activeLyric = active;
    renderLyrics(active);
  }
  requestAnimationFrame(lyricClock);
}

function capabilityReport() {
  const AudioContextClass = window.AudioContext || window.webkitAudioContext;
  const missing = [];
  if (!AudioContextClass) missing.push('AudioContext');
  if (!navigator.mediaDevices?.getUserMedia) missing.push('麦克风访问');
  if (!window.MediaRecorder) missing.push('MediaRecorder');
  if (missing.length) throw new Error(`当前浏览器缺少：${missing.join('、')}`);

  const supported = navigator.mediaDevices.getSupportedConstraints?.() || {};
  if (!supported.echoCancellation) elements.aec.checked = false;
  const outputSelection = typeof AudioContextClass.prototype.setSinkId === 'function';
  elements.outputDevice.disabled = !outputSelection;
  elements.capabilities.textContent = `AEC ${supported.echoCancellation ? '可用' : '降级'} · 输出设备选择 ${outputSelection ? '可用' : '使用系统默认'} · 触控点 ${navigator.maxTouchPoints || 0}`;
}

async function initialize() {
  capabilityReport();
  const mediaId = new URLSearchParams(location.search).get('media');
  if (!mediaId) throw new Error('缺少当前媒体身份');
  const response = await fetch(`/api/v1/karaoke/context?media=${encodeURIComponent(mediaId)}`, {cache: 'no-store'});
  if (!response.ok) throw new Error(`无法读取当前媒体（HTTP ${response.status}）`);
  state.context = await response.json();
  elements.title.textContent = state.context.title;
  elements.kind.textContent = state.context.type === 'video' ? '视频' : '音乐';
  elements.media.src = state.context.stream_url;
  if (state.context.type === 'audio') elements.media.style.display = 'none';
  setStatus('浏览器能力检查通过。授权设备后即可开始 卡拉OK。');
}

async function loadOptionalLyrics() {
  if (!state.context.has_lyrics || !state.context.lyrics_url) {
    elements.fullLyrics.disabled = true;
    showLyrics(state.sourceLyrics);
    return;
  }
  state.sourceLyricsStatus = 'loading';
  showLyrics(state.sourceLyrics);
  try {
    const lyricResponse = await fetch(state.context.lyrics_url, {cache: 'no-store'});
    if (!lyricResponse.ok) throw new Error(`无法读取歌词（HTTP ${lyricResponse.status}）`);
    const payload = await lyricResponse.json();
    state.sourceLyrics = Array.isArray(payload.entries) ? payload.entries : [];
    state.sourceLyricsStatus = 'ready';
  } catch {
    state.sourceLyricsStatus = 'unavailable';
  }
  if (state.phase === 'idle' && !state.recordingPreviewID) showLyrics(state.sourceLyrics);
}

elements.back.addEventListener('click', () => {
  if (history.length > 1) history.back();
  else location.assign('/api/v1/media');
});
elements.record.addEventListener('click', startRecording);
elements.pauseResume.addEventListener('click', pauseResume);
elements.stop.addEventListener('click', stopRecording);
elements.refreshDevices.addEventListener('click', () => refreshDevices().catch(error => setStatus(`无法读取设备：${errorText(error)}`, true)));
elements.outputDevice.addEventListener('change', () => applyOutputDevice().catch(error => setStatus(`无法切换输出设备：${errorText(error)}`, true)));
elements.inputDevice.addEventListener('change', () => {
  if (state.phase === 'recording') {
    stopRecording();
    setStatus('输入设备已变化，本次录音已安全停止。', true);
  }
});
elements.original.addEventListener('click', () => {
  setAccompaniment(false);
  setStatus('已选择原唱。');
});
elements.accompaniment.addEventListener('click', () => {
  setAccompaniment(true);
  setStatus('已选择中置消除伴奏；不同音源的分离效果会有差异。');
});
for (const [input, output] of [['songGain', 'songValue'], ['voiceGain', 'voiceValue'], ['monitorGain', 'monitorValue']]) {
  elements[input].addEventListener('input', () => {
    elements[output].textContent = `${elements[input].value}%`;
    applyLevels();
  });
}
elements.songMute.addEventListener('change', applyLevels);
elements.monitor.addEventListener('change', applyLevels);
navigator.mediaDevices?.addEventListener?.('devicechange', () => {
  if (state.phase === 'recording') stopRecording();
  setStatus('音频设备已变化，录音已安全停止；请刷新设备后继续。', true);
});

const accountElements = Object.fromEntries([
  'accountModal', 'accountClose', 'guestAccount', 'profile', 'showLogin', 'showRegister',
  'authForm', 'authUsername', 'authPassword', 'authSubmit', 'authMessage', 'captchaRow',
  'captchaImage', 'captchaValue', 'captchaRefresh', 'profileSummary',
  'recordingStorageStatus',
  'uploadFile', 'uploadFileInput', 'logoutAccount', 'passwordForm',
  'currentPassword', 'newPassword', 'recordingList', 'deleteAccount',
].map(id => [id, document.getElementById(id)]));

function cookie(name) {
  return document.cookie.split(';').map(item => item.trim()).find(item => item.startsWith(`${name}=`))?.split('=').slice(1).join('=') || '';
}

function karaokeHeaders(json = true) {
  const headers = {};
  if (json) headers['Content-Type'] = 'application/json';
  const name = location.protocol === 'https:' ? '__Host-karaoke_csrf' : 'karaoke_csrf';
  const token = decodeURIComponent(cookie(name));
  if (token) headers['X-Karaoke-CSRF'] = token;
  return headers;
}

async function accountApi(path, options = {}) {
  const response = await fetch(`/api/v1/karaoke/account${path}`, {cache: 'no-store', credentials: 'same-origin', redirect: 'error', referrerPolicy: 'no-referrer', ...options});
  const payload = await response.json().catch(() => ({}));
  if (!response.ok) {
    const error = new Error(payload.detail || `请求失败（HTTP ${response.status}）`);
    error.status = response.status;
    error.captchaRequired = response.headers.get('X-Captcha-Required') === '1';
    throw error;
  }
  return payload;
}

async function loadCaptcha() {
  const data = await accountApi('/captcha');
  accountElements.captchaImage.dataset.challenge = data.challenge;
  accountElements.captchaImage.src = `${data.image_url}?v=${Date.now()}`;
  accountElements.captchaValue.value = '';
}

function showCaptcha(show) {
  accountElements.captchaRow.hidden = !show;
  accountElements.captchaValue.required = show;
  if (show) loadCaptcha().catch(error => { accountElements.authMessage.textContent = errorText(error); });
}

function setAuthMode(mode) {
  state.authMode = mode;
  accountElements.showLogin.classList.toggle('selected', mode === 'login');
  accountElements.showRegister.classList.toggle('selected', mode === 'register');
  accountElements.authSubmit.textContent = mode === 'login' ? '登录' : '注册';
  accountElements.authPassword.autocomplete = mode === 'login' ? 'current-password' : 'new-password';
  accountElements.authMessage.textContent = mode === 'register' ? '密码需包含大小写字母、数字和特殊字符，至少 10 位。' : '';
  showCaptcha(mode === 'register');
}

function updateRecordingUploadControls() {
  const available = state.accountStatus?.storage_available === true;
  accountElements.recordingStorageStatus.textContent = available ? '系统会自动选择可用的录音存储节点。' : '录音存储暂不可用。';
  const canUpload = Boolean(state.account) && available && !state.recordingUploadBusy;
  elements.upload.disabled = !canUpload || !state.recordedBlob;
  accountElements.uploadFile.disabled = !canUpload;
}

function renderAccount() {
  const authenticated = Boolean(state.account);
  elements.accountName.textContent = authenticated ? state.account.username : '游客';
  elements.account.textContent = authenticated ? '个人主页' : '登录 / 注册';
  updateRecordingUploadControls();
  accountElements.guestAccount.hidden = authenticated;
  accountElements.profile.hidden = !authenticated;
  if (authenticated) {
    accountElements.profileSummary.textContent = `${state.account.username} · 已用 ${(state.account.used_bytes / 1048576).toFixed(1)} / ${(state.account.quota_bytes / 1048576).toFixed(1)} MiB`;
  }
}

let accountRequest = 0;

function clearAccountPanel() {
  accountElements.recordingList.replaceChildren();
  accountElements.profileSummary.textContent = '';
  accountElements.authPassword.value = '';
  accountElements.currentPassword.value = '';
  accountElements.newPassword.value = '';
}

function clearPrivateRecordings() {
  stopRecordingPreview();
  clearAccountPanel();
}

function applyAccount(status) {
  if (state.account?.user_id !== status.user?.user_id) clearPrivateRecordings();
  state.accountStatus = status;
  state.account = status.user || null;
  renderAccount();
}

async function refreshAccount() {
  const request = ++accountRequest;
  const status = await accountApi('/status');
  if (request !== accountRequest) return;
  applyAccount(status);
  if (state.account) await loadRecordings();
}

async function signedOut() {
  applyAccount({});
  try { await refreshAccount(); }
  catch (error) { accountElements.authMessage.textContent = errorText(error); }
}

function recordingButton(label, handler) {
  const button = document.createElement('button'); button.type = 'button'; button.textContent = label;
  button.onclick = async () => {
    button.disabled = true;
    try { await handler(); }
    catch (error) { setStatus(errorText(error), true); }
    finally { button.disabled = false; }
  };
  return button;
}

function stopRecordingPreview(id) {
  if (!state.recordingPreviewID || id !== undefined && id !== state.recordingPreviewID) return;
  state.recordingPreviewID = null;
  elements.preview.pause();
  elements.preview.removeAttribute('src');
  elements.preview.load();
  elements.previewCard.hidden = true;
  elements.previewHint.textContent = '';
  showLyrics(state.recordingSnapshot?.lyrics || state.sourceLyrics);
}

async function loadRecordings() {
  const userID = state.account?.user_id;
  const request = accountRequest;
  const data = await accountApi('/recordings');
  if (request !== accountRequest || state.account?.user_id !== userID) return;
  accountElements.recordingList.replaceChildren();
  for (const item of data.items) {
    if (!/^[a-f0-9]{32}$/.test(item.recording_id)) continue;
    const row = document.createElement('div'); row.className = 'recording-item';
    const info = document.createElement('div');
    const label = item.filename || `录音 ${item.recording_id.slice(0, 8)}`;
    const name = document.createElement('strong'); name.textContent = label;
    const detail = document.createElement('small'); detail.textContent = `${(item.size_bytes / 1048576).toFixed(1)} MiB · ${new Date(item.created_at * 1000).toLocaleString()}`;
    info.append(name, detail);
    const actions = document.createElement('div'); actions.className = 'recording-actions';
    const path = `/recordings/${item.recording_id}`;
    const requireOwner = () => {
      if (!userID || state.account?.user_id !== userID) throw new Error('录音账号已变化');
    };
    actions.append(
      recordingButton('试听', async () => {
        requireOwner();
        state.recordingPreviewID = item.recording_id;
        showLyrics(Array.isArray(item.lyrics) ? item.lyrics : []);
        elements.preview.src = `/api/v1/karaoke/account${path}/stream`;
        elements.previewCard.hidden = false;
        elements.previewHint.textContent = label;
        await elements.preview.play();
        accountElements.accountModal.hidden = true;
      }),
      recordingButton('下载', () => {
        requireOwner();
        const anchor = document.createElement('a');
        anchor.href = `/api/v1/karaoke/account${path}/download`;
        anchor.download = item.filename;
        anchor.referrerPolicy = 'no-referrer';
        anchor.click();
      }),
      recordingButton('删除', async () => {
        requireOwner();
        if (!confirm(`删除 ${label}？`)) return;
        await accountApi(path, {method: 'DELETE', headers: karaokeHeaders(false)});
        stopRecordingPreview(item.recording_id);
        await refreshAccount();
      }),
    );
    row.append(info, actions); accountElements.recordingList.append(row);
  }
  if (!data.items.length) accountElements.recordingList.textContent = '暂无已上传录音。';
}

async function uploadBlob(blob, title, media = null) {
  const userID = state.account?.user_id;
  if (!userID) throw new Error('请先登录卡拉OK账号');
  if (state.recordingUploadBusy) throw new Error('请等待当前录音上传完成');
  state.recordingUploadBusy = true;
  updateRecordingUploadControls();
  try {
    setStatus('正在预留个人空间…');
    const contentType = blob.type || 'application/octet-stream';
    const ticket = await accountApi('/recordings/ticket', {method: 'POST', headers: karaokeHeaders(), body: JSON.stringify({
      size_bytes: blob.size, content_type: contentType, media, title: recordingTitle(title),
    })});
    const id = ticket.recording_id;
    if (!/^[a-f0-9]{32}$/.test(id) || state.account?.user_id !== userID) throw new Error('录音预留无效或账号已变化');
    const path = `/recordings/${id}`;
    const headers = {'Content-Type': contentType};
    try {
      if (ticket.direct) {
        const target = new URL(ticket.upload_url);
        if (target.protocol !== 'https:' || ticket.upload_url !== `${target.origin}/internal/v1/recordings/${id}`
            || !ticket.capability) throw new Error('直传录音授权无效');
        headers['X-Recording-Capability'] = ticket.capability;
      } else {
        if (ticket.upload_url !== `/api/v1/karaoke/account${path}/content`) throw new Error('录音上传地址无效');
        Object.assign(headers, karaokeHeaders(false));
      }
      setStatus('正在上传录音…');
      const uploaded = await fetch(ticket.upload_url, {method: 'PUT', headers, body: blob,
        credentials: ticket.direct ? 'omit' : 'same-origin', redirect: 'error', referrerPolicy: 'no-referrer', cache: 'no-store'});
      if (!uploaded.ok) throw new Error(`录音上传失败（HTTP ${uploaded.status}）`);
      if (state.account?.user_id !== userID) throw new Error('录音账号已变化');
      await accountApi(`${path}/finalize`, {method: 'POST', headers: karaokeHeaders(false)});
    } catch (error) {
      if (state.account?.user_id === userID)
        await accountApi(`${path}/pending`, {method: 'DELETE', headers: karaokeHeaders(false)}).catch(() => {});
      throw error;
    }
    if (state.account?.user_id !== userID) return;
    elements.previewHint.textContent = `已上传：${ticket.filename}`;
    setStatus('录音已上传到个人空间。');
    await refreshAccount();
  } finally {
    state.recordingUploadBusy = false;
    updateRecordingUploadControls();
  }
}

elements.upload.addEventListener('click', () => {
  if (!state.recordedBlob) return;
  const snapshot = state.recordingSnapshot;
  uploadBlob(state.recordedBlob, snapshot?.title, snapshot?.media).catch(error => setStatus(errorText(error), true));
});
elements.account.addEventListener('click', async () => {
  accountElements.accountModal.hidden = false;
  if (state.account) await loadRecordings();
});
accountElements.accountClose.onclick = () => { accountElements.accountModal.hidden = true; };
accountElements.showLogin.onclick = () => setAuthMode('login');
accountElements.showRegister.onclick = () => setAuthMode('register');
accountElements.captchaRefresh.onclick = loadCaptcha;
accountElements.authForm.onsubmit = async event => {
  event.preventDefault(); accountElements.authMessage.textContent = '处理中…';
  const payload = {
    username: accountElements.authUsername.value, password: accountElements.authPassword.value,
    challenge: accountElements.captchaImage.dataset.challenge || null,
    captcha: accountElements.captchaValue.value || null,
  };
  try {
    await accountApi(`/${state.authMode}`, {method: 'POST', headers: {'Content-Type': 'application/json'}, body: JSON.stringify(payload)});
    accountElements.authPassword.value = '';
    await refreshAccount(); accountElements.authMessage.textContent = ''; setStatus('卡拉OK账号已登录。');
  } catch (error) {
    accountElements.authMessage.textContent = errorText(error);
    if (state.authMode === 'register' || error.captchaRequired) showCaptcha(true);
  }
};
accountElements.uploadFile.onclick = () => accountElements.uploadFileInput.click();
accountElements.uploadFileInput.onchange = async event => {
  const file = event.target.files[0]; if (!file) return;
  try { await uploadBlob(file, file.name.replace(/\.[^.]+$/, ''), null); }
  catch (error) { setStatus(errorText(error), true); }
  finally { event.target.value = ''; }
};
accountElements.logoutAccount.onclick = async () => {
  try {
    await accountApi('/logout', {method: 'POST', headers: karaokeHeaders(false)});
    await signedOut();
  } catch (error) { setStatus(errorText(error), true); }
};
accountElements.passwordForm.onsubmit = async event => {
  event.preventDefault();
  try {
    await accountApi('/password', {method: 'POST', headers: karaokeHeaders(), body: JSON.stringify({current_password: accountElements.currentPassword.value, new_password: accountElements.newPassword.value})});
    accountElements.accountModal.hidden = true;
    await signedOut();
    setStatus('密码已修改，请重新登录。');
  } catch (error) { setStatus(errorText(error), true); }
};
accountElements.deleteAccount.onclick = async () => {
  const message = '注销账号会永久删除全部录音，确定继续？';
  if (!confirm(message)) return;
  accountElements.deleteAccount.disabled = true;
  try {
    const result = await accountApi('', {method: 'DELETE', headers: karaokeHeaders(false)});
    accountElements.accountModal.hidden = true;
    await signedOut();
    setStatus(result.status === 'deleted' ? '账号已注销。' : '账号正在注销。');
  } catch (error) {
    accountElements.recordingStorageStatus.textContent = errorText(error);
    setStatus(errorText(error), true);
  } finally {
    accountElements.deleteAccount.disabled = false;
  }
};

window.addEventListener('pagehide', event => {
  releaseCapture();
  clearPreview();
  elements.media.pause();
  if (event.persisted) {
    accountRequest++;
    accountElements.accountModal.hidden = true;
    accountElements.profile.hidden = true;
    clearAccountPanel();
    // A restored media element must reuse its original AudioContext.
    void state.audioContext?.suspend();
  } else {
    void state.audioContext?.close();
  }
});
window.addEventListener('pageshow', event => {
  if (!event.persisted) return;
  showLyrics(state.sourceLyrics);
  if (state.ready && state.audioContext) setStatus('录音已停止，可重新开始。');
  void refreshAccount().catch(error => { accountElements.authMessage.textContent = errorText(error); });
});

requestAnimationFrame(lyricClock);
initialize().then(() => {
  state.ready = true;
  elements.record.disabled = false;
  void loadOptionalLyrics();
}).catch(error => {
  state.ready = false;
  setStatus(`卡拉OK页面初始化失败：${errorText(error)}`, true);
  elements.record.disabled = true;
});
refreshAccount().catch(error => {
  renderAccount();
  accountElements.authMessage.textContent = errorText(error);
});
setAuthMode('login');
