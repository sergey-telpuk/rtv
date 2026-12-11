(() => {
  'use strict';

  if (!Element.prototype.replaceChildren) {
    Element.prototype.replaceChildren = function replaceChildren(...nodes) {
      this.textContent = '';
      this.append(...nodes);
    };
  }

  (() => {
    const probe = document.createElement('div');
    probe.style.cssText = 'display:flex;flex-direction:column;row-gap:1px;position:absolute;visibility:hidden';
    probe.append(document.createElement('div'), document.createElement('div'));
    document.body.append(probe);
    if (probe.scrollHeight !== 1) document.documentElement.classList.add('no-flex-gap');
    probe.remove();
  })();

  const KEY_LABELS = {
    KEY_POWER: 'Power', KEY_VOLUP: 'Volume +', KEY_VOLDOWN: 'Volume -', KEY_MUTE: 'Mute', KEY_SOURCE: 'Source',
    KEY_UP: 'Up', KEY_DOWN: 'Down', KEY_LEFT: 'Left', KEY_RIGHT: 'Right',
    KEY_ENTER: 'OK', KEY_RETURN: 'Back', KEY_MENU: 'Menu', KEY_CONTENTS: 'Smart Hub', KEY_SMARTHUB: 'Smart Hub', KEY_W_LINK: 'Smart Hub',
    KEY_PLAY: 'Play', KEY_PAUSE: 'Pause', KEY_REWIND: 'Rewind', KEY_FF: 'Fast-forward', KEY_EXIT: 'Exit',
    KEY_PMODE: 'Picture mode', KEY_SMODE: 'Sound mode', KEY_INFO: 'Info',
  };
  const REPEATABLE = new Set(['KEY_VOLUP', 'KEY_VOLDOWN', 'KEY_UP', 'KEY_DOWN', 'KEY_LEFT', 'KEY_RIGHT', 'KEY_REWIND', 'KEY_FF']);
  const SMART_HUB_KEYS = ['KEY_CONTENTS', 'KEY_SMARTHUB', 'KEY_W_LINK'];
  const STORAGE_API = 'rtv.apiBase';
  const STORAGE_DEMO = 'rtv.demoState';
  const STORAGE_TIMER = 'rtv.timerDefault';
  const STORAGE_HUB = 'rtv.hubKey';

  const STORAGE_LINK = 'rtv.linkKey';

  const tg = window.Telegram && window.Telegram.WebApp;
  const initData = (tg && tg.initData) || '';

  // Personal web remote link from the bot's /web command: http://<phone-ip>:8080/#k=<token>.
  let linkKey = '';
  const linkMatch = /(?:^#|&)k=([^&]+)/.exec(location.hash);
  if (linkMatch) {
    linkKey = decodeURIComponent(linkMatch[1]);
    try { localStorage.setItem(STORAGE_LINK, linkKey); } catch (_) { /* storage may be unavailable */ }
    history.replaceState(null, '', location.pathname + location.search);
  } else {
    try { linkKey = localStorage.getItem(STORAGE_LINK) || ''; } catch (_) { /* storage may be unavailable */ }
  }
  // A new link opened in an already loaded tab only changes the hash.
  window.addEventListener('hashchange', () => { if (/(?:^#|&)k=/.test(location.hash)) location.reload(); });

  function authHeaders(extra) {
    const h = Object.assign({}, extra);
    if (initData) h.Authorization = `tma ${initData}`;
    else if (linkKey) h.Authorization = `Link ${linkKey}`;
    return h;
  }

  const $ = (id) => document.getElementById(id);
  const el = {
    modeLabel: $('modeLabel'), remote: $('remote'), toast: $('toast'), banner: $('banner'),
    notice: $('notice'), noticeTitle: $('noticeTitle'), noticeText: $('noticeText'),
    settings: $('settings'), settingsForm: $('settingsForm'), apiInput: $('apiInput'),
    settingsStatus: $('settingsStatus'),
    searchSheet: $('searchSheet'), searchForm: $('searchForm'), searchInput: $('searchInput'),
    searchSubmit: $('searchSubmit'), searchStatus: $('searchStatus'), searchResults: $('searchResults'),
    tvSheet: $('tvSheet'), tvStepFind: $('tvStepFind'), tvStepPair: $('tvStepPair'), tvStepPin: $('tvStepPin'), tvStatus: $('tvStatus'),
    tvList: $('tvList'), tvRescanBtn: $('tvRescanBtn'), tvManualForm: $('tvManualForm'), tvIpInput: $('tvIpInput'),
    closeTvBtn: $('closeTvBtn'), pairTitle: $('pairTitle'), pairText: $('pairText'), pairRetryBtn: $('pairRetryBtn'),
    pairDiagBtn: $('pairDiagBtn'), tvStepDiag: $('tvStepDiag'), diagText: $('diagText'), diagIntro: $('diagIntro'),
    diagCopyBtn: $('diagCopyBtn'), diagRunBtn: $('diagRunBtn'), diagBackBtn: $('diagBackBtn'), tvDiagBtn: $('tvDiagBtn'),
    pinForm: $('pinForm'), pinInput: $('pinInput'), pinSubmitBtn: $('pinSubmitBtn'), pinStatus: $('pinStatus'),
    pinShowBtn: $('pinShowBtn'), pinLegacyBtn: $('pinLegacyBtn'), pinBackBtn: $('pinBackBtn'),
    pinDiagBtn: $('pinDiagBtn'), pinCancelBtn: $('pinCancelBtn'),
    powerBtn: $('powerBtn'), powerLabel: $('powerLabel'), hubBtn: $('hubBtn'),
    kbSheet: $('keyboardSheet'), kbForm: $('kbForm'), kbInput: $('kbInput'), kbSend: $('kbSend'),
    kbHint: $('kbHint'), kbStatus: $('kbStatus'), kbLive: $('kbLive'),
    kbBackspace: $('kbBackspace'), kbClear: $('kbClear'), kbEnter: $('kbEnter'),
    moreSheet: $('moreSheet'), historySheet: $('historySheet'), timerSheet: $('timerSheet'),
  };
  const APP_NAMES = { youtube: 'YouTube' };
  const VIDEO_ID = /^[A-Za-z0-9_-]{11}$/;
  const APP_CLOSING_KEYS = new Set(['KEY_POWER', 'KEY_RETURN', 'KEY_EXIT', 'KEY_CONTENTS', 'KEY_SMARTHUB', 'KEY_W_LINK', 'KEY_SOURCE']);

  // ---------- Built-in demo TV (mirrors the Go mock driver) ----------

  class DemoTV {
    constructor() {
      this.seq = 0;
      this.reset(false);
      try {
        const saved = JSON.parse(localStorage.getItem(STORAGE_DEMO) || 'null');
        if (saved && typeof saved.volume === 'number') Object.assign(this.state, saved);
      } catch (_) { /* ignore corrupted demo state */ }
    }

    reset(persist = true) {
      this.state = { power: true, volume: 20, muted: false, app: '', video: null };
      if (persist) this.save();
    }

    save() {
      try { localStorage.setItem(STORAGE_DEMO, JSON.stringify(this.state)); } catch (_) { /* storage may be unavailable */ }
    }

    snapshot(key) {
      const s = this.state;
      const snap = {
        driver: 'demo', live: true, seq: this.seq, caps: { text: 'supported', powerOffOnly: false },
        state: { power: s.power, volume: s.volume, muted: s.muted, channel: 1, source: 'TV', app: s.app || '', video: s.video || null },
      };
      if (key) { snap.key = key; snap.label = KEY_LABELS[key] || key; }
      return snap;
    }

    launch(slug) {
      const name = APP_NAMES[slug];
      if (!name) throw new Error(`Unsupported app "${slug}"`);
      if (!this.state.power) throw new Error(`Cannot open ${name}: TV is powered off`);
      this.seq++;
      this.state.app = name;
      this.state.video = null;
      this.save();
      return Object.assign(this.snapshot(), { app: name, label: name });
    }

    press(key) {
      if (!(key in KEY_LABELS)) throw new Error(`Unsupported key "${key}"`);
      const s = this.state;
      this.seq++;
      if (!s.power && key !== 'KEY_POWER') return this.snapshot(key);
      if (APP_CLOSING_KEYS.has(key)) { s.app = ''; s.video = null; }
      switch (key) {
        case 'KEY_POWER': s.power = !s.power; break;
        case 'KEY_VOLUP': s.volume = Math.min(100, s.volume + 1); s.muted = false; break;
        case 'KEY_VOLDOWN': s.volume = Math.max(0, s.volume - 1); break;
        case 'KEY_MUTE': s.muted = !s.muted; break;
        default: break;
      }
      this.save();
      return this.snapshot(key);
    }
  }

  // ---------- Go API backend ----------

  class ApiError extends Error {
    constructor(message, status, kind) { super(message); this.status = status; this.kind = kind || ''; }
  }

  class ApiBackend {
    constructor(base) {
      this.base = (base || '').trim().replace(/\/+$/, '');
      this.abort = null;
      this.stopped = false;
    }

    url(path) { return this.base ? `${this.base}/${path}` : path; }

    headers(extra) { return authHeaders(extra); }

    async request(path, opts = {}, expectState = true) {
      let res;
      try {
        res = await fetch(this.url(path), Object.assign({ cache: 'no-store' }, opts, { headers: this.headers(opts.headers) }));
      } catch (err) {
        throw new ApiError(`Cannot reach the API${this.base ? ` at ${this.base}` : ''}.`, 0);
      }
      let body = null;
      try { body = await res.json(); } catch (_) { /* non-JSON response */ }
      if (!res.ok) throw new ApiError((body && body.error) || `HTTP ${res.status}`, res.status, body && body.kind);
      if (!body || (expectState && typeof body.driver !== 'string')) throw new ApiError('Unexpected API response.', res.status);
      return body;
    }

    state() { return this.request('api/state'); }

    press(key) {
      return this.request('api/key', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ key }),
      });
    }

    sendText(text, commit) {
      return this.request('api/text', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ text, commit: !!commit }),
      }, false);
    }

    launch(app, video) {
      const extra = video ? {
        videoId: video.id, title: video.title, channel: video.channel || '', thumbnail: video.thumbnail || '', duration: video.duration || '',
      } : {};
      return this.request('api/app', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(Object.assign({ app }, extra)),
      });
    }

    json(method, path, body) {
      return this.request(path, {
        method,
        headers: { 'Content-Type': 'application/json' },
        body: body === undefined ? undefined : JSON.stringify(body),
      }, false);
    }

    getJSON(path) { return this.request(path, {}, false); }

    async search(query) {
      const body = await this.request(`api/youtube/search?q=${encodeURIComponent(query)}`, {}, false);
      return Array.isArray(body.results) ? body.results : [];
    }

    // TV discovery and pairing, served only by the Android app's backend.
    tvInfo(verify) { return this.request(verify ? 'api/tv?verify=1' : 'api/tv', {}, false); }

    async discover() {
      const body = await this.request('api/tv/discover', { method: 'POST' }, false);
      return Array.isArray(body.devices) ? body.devices : [];
    }

    selectTV(ip, driver) {
      const payload = driver ? { ip, driver } : { ip };
      return this.request('api/tv/select', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(payload),
      }, false);
    }

    pair() { return this.request('api/tv/pair', { method: 'POST' }, false); }

    pinStart(force) {
      return this.request('api/tv/pin/start', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ force: !!force }),
      }, false);
    }

    pinSubmit(pin) {
      return this.request('api/tv/pin', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ pin }),
      }, false);
    }

    diagnose(ip) {
      return this.request('api/tv/diagnose', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ ip: ip || '' }),
      }, false);
    }

    // Server-sent events read via fetch so the Telegram initData header can be sent.
    async stream(onEvent, onDisconnect) {
      while (!this.stopped) {
        this.abort = new AbortController();
        try {
          const res = await fetch(this.url('api/events'), {
            headers: this.headers({ Accept: 'text/event-stream' }),
            cache: 'no-store',
            signal: this.abort.signal,
          });
          if (!res.ok || !res.body) throw new ApiError(`HTTP ${res.status}`, res.status);
          const reader = res.body.getReader();
          const decoder = new TextDecoder();
          let buf = '';
          for (;;) {
            const { value, done } = await reader.read();
            if (done) break;
            buf += decoder.decode(value, { stream: true });
            let idx;
            while ((idx = buf.indexOf('\n\n')) !== -1) {
              const chunk = buf.slice(0, idx);
              buf = buf.slice(idx + 2);
              const lines = chunk.split('\n');
              const evName = (lines.find((l) => l.startsWith('event:')) || 'event: state').slice(6).trim();
              const data = lines.filter((l) => l.startsWith('data:')).map((l) => l.slice(5).trim()).join('\n');
              if (data) {
                try { onEvent(JSON.parse(data), evName); } catch (_) { /* skip malformed event */ }
              }
            }
          }
        } catch (err) {
          if (this.stopped) return;
          if (err instanceof ApiError && (err.status === 401 || err.status === 403)) return;
        }
        if (this.stopped) return;
        onDisconnect();
        await sleep(2000);
      }
    }

    stop() {
      this.stopped = true;
      if (this.abort) this.abort.abort();
    }
  }

  const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

  // ---------- App state & rendering ----------

  const demo = new DemoTV();
  let mode = 'connecting';
  let backend = null;
  let lastSeq = -1;
  let prev = null;
  let toastTimer = 0;
  let connectToken = 0;
  let appMode = false;
  let currentTV = null;

  function tvName() { return (currentTV && currentTV.tv && currentTV.tv.name) || ''; }

  function isTVConnected() {
    return !!(currentTV && currentTV.configured && currentTV.paired && currentTV.connected);
  }

  function needsPinTV() {
    return !!(currentTV && (currentTV.needsPin || (currentTV.tv && currentTV.tv.driver === 'samsung_encrypted')));
  }

  // Power and keyboard behaviour depend on the TV driver, which changes when another TV is chosen.
  let capsToken = 0;
  async function refreshCaps() {
    const api = backend;
    if (!api || mode !== 'api') return;
    const token = ++capsToken;
    try {
      const s = await api.state();
      if (token !== capsToken || api !== backend) return;
      updateCaps(Object.assign({}, lastSnap || {}, { caps: s.caps }));
    } catch (_) { /* the next state update brings the capabilities */ }
  }

  function updateAppHeader(snap) {
    if (appMode) {
      refreshCaps();
      if (isTVConnected()) {
        setMode('live', `Connected · ${tvName() || 'TV'}`);
      } else if (currentTV && currentTV.configured) {
        setMode('error', `Not connected · ${tvName() || 'TV'}`);
      } else {
        setMode('', 'No TV selected');
      }
      return;
    }
    setMode('live', `Live · ${(snap && snap.driver) || 'tv'} driver`);
  }

  function setMode(state, text) {
    el.modeLabel.dataset.state = state;
    el.modeLabel.textContent = text;
  }

  function showMessage(title, text, kind) {
    el.noticeTitle.textContent = title;
    el.noticeText.textContent = text;
    el.notice.dataset.kind = kind || '';
    el.notice.hidden = false;
  }

  function hideMessage() { el.notice.hidden = true; }

  function setRemoteEnabled(on) { el.remote.setAttribute('aria-disabled', on ? 'false' : 'true'); }

  function hideToast() {
    clearTimeout(toastTimer);
    for (const node of [el.toast, el.banner]) node.classList.remove('show', 'has-action', 'dismissible', 'error');
  }

  // Errors go to a full-width banner so long messages are never clipped. holdMs keeps a plain toast longer.
  function showToast(text, isError, action, holdMs) {
    hideToast();
    const host = isError ? el.banner : el.toast;
    const box = document.createElement('div');
    box.className = 'toast-box';
    const msg = document.createElement('span');
    msg.className = 'toast-text';
    msg.textContent = text;
    box.appendChild(msg);
    if (action && action.label && typeof action.onClick === 'function') {
      const btn = document.createElement('button');
      btn.type = 'button';
      btn.className = 'toast-link';
      btn.textContent = action.label;
      btn.addEventListener('click', () => {
        hideToast();
        action.onClick();
      });
      box.appendChild(btn);
    }
    if (isError) {
      const close = document.createElement('button');
      close.type = 'button';
      close.className = 'toast-close';
      close.setAttribute('aria-label', 'Dismiss');
      close.textContent = '\u00d7';
      close.addEventListener('click', hideToast);
      box.appendChild(close);
    }
    host.textContent = '';
    host.appendChild(box);
    host.classList.toggle('has-action', !!action);
    host.classList.toggle('dismissible', !!isError);
    host.classList.toggle('error', !!isError);
    host.classList.add('show');
    const readMs = Math.min(20000, 2500 + String(text).length * 70);
    toastTimer = setTimeout(hideToast, isError || action ? Math.max(5500, readMs) : (holdMs || 1300));
  }

  let lastSnap = null;

  function render(snap) {
    lastSnap = snap;
    updateCaps(snap);
    if (!snap.live && appMode) {
      if (tvName() && isTVConnected()) hideMessage();
      else if (tvName()) showMessage(`${tvName()} · Not connected`, (currentTV && currentTV.lastError) || 'Tap the gear icon to pair or run diagnostics.', 'error');
      else showMessage('No TV selected', 'Tap the gear icon to find your TV.');
      return;
    }
    hideMessage();
  }

  function apply(snap, initial) {
    if (!initial && snap.seq <= lastSeq) return;
    lastSeq = snap.seq;
    render(snap);
    if (snap.app && !initial) showToast(snap.label || snap.app);
    if (snap.key && !initial) {
      let label = snap.label || KEY_LABELS[snap.key] || snap.key;
      if (snap.state && !snap.state.power && snap.key !== 'KEY_POWER') label += ' · TV is off';
      if (snap.key === 'KEY_POWER') {
        if (snap.note) { showToast(snap.note, false, null, 7000); return; }
        if (snap.state) label = snap.state.power ? 'Power on' : 'Power off';
        else if (powerOffOnly()) label = 'Power-off sent';
      }
      showToast(label);
    }
  }

  // ---------- TV capabilities, Turn off TV confirm ----------

  const POWER_CONFIRM_MS = 3000;
  let powerArmTimer = 0;

  function caps() { return (lastSnap && lastSnap.caps) || {}; }
  function powerOffOnly() { return !!caps().powerOffOnly; }

  function disarmPower() {
    clearTimeout(powerArmTimer);
    powerArmTimer = 0;
    el.powerBtn.classList.remove('confirming');
    el.powerLabel.textContent = 'Turn off TV';
  }

  // Turning the TV off from the phone is a one-way street on Orsay TVs, so it needs a second tap.
  function confirmPower() {
    if (powerArmTimer) { disarmPower(); return true; }
    el.powerBtn.classList.add('confirming');
    el.powerLabel.textContent = 'Tap again to turn off';
    powerArmTimer = setTimeout(disarmPower, POWER_CONFIRM_MS);
    return false;
  }

  function updateCaps(snap) {
    lastSnap = snap;
    el.powerBtn.setAttribute('aria-label', 'Turn off TV');
    el.powerBtn.title = 'Turn off TV (P, press twice)';
    if (!powerArmTimer) el.powerLabel.textContent = 'Turn off TV';
  }

  // ---------- Connection management ----------

  function startDemo() {
    teardown();
    mode = 'demo';
    lastSeq = -1;
    prev = null;
    setMode('demo', 'Demo · built-in TV');
    setRemoteEnabled(true);
    apply(demo.snapshot(), true);
  }

  function teardown() {
    connectToken++;
    if (backend) backend.stop();
    backend = null;
  }

  async function connect(base) {
    teardown();
    const token = connectToken;
    mode = 'api';
    lastSeq = -1;
    prev = null;
    const api = new ApiBackend(base);
    backend = api;
    setMode('', 'Connecting…');

    for (;;) {
      try {
        const snap = await api.state();
        if (token !== connectToken) return;
        const setup = await api.tvInfo(true).catch(() => null);
        if (token !== connectToken) return;
        if (setup && typeof setup.configured === 'boolean') {
          appMode = true;
          currentTV = setup;
          document.body.classList.add('in-app');
        }
        apply(snap, true);
        updateAppHeader(snap);
        setRemoteEnabled(true);
        if (appMode && !currentTV.configured) openTvSheet(true);
        else if (appMode && !isTVConnected()) openTvSheet(true, needsPinTV() ? 'pin' : 'pair');
        if (appMode) initAppFeatures();
        api.stream((ev, name) => (name === 'timer' ? onTimerEvent(ev) : apply(ev, false)), async () => {
          if (token !== connectToken) return;
          setMode('error', 'Reconnecting…');
          try {
            const s = await api.state();
            if (appMode) {
              const info = await api.tvInfo(true).catch(() => null);
              if (info && typeof info.configured === 'boolean') currentTV = info;
            }
            if (token === connectToken) { apply(s, true); updateAppHeader(s); if (appMode) refreshTimer(); }
          } catch (_) { /* next stream attempt retries */ }
        });
        return;
      } catch (err) {
        if (token !== connectToken) return;
        setRemoteEnabled(false);
        if (err.status === 401 || err.status === 403) {
          setMode('error', err.status === 403 ? 'Access denied' : 'Not authorized');
          showMessage(err.status === 403 ? 'Access denied' : 'Sign-in required', err.message, 'error');
          return;
        }
        setMode('error', 'API unavailable');
        showMessage('Cannot connect to the TV server', `${err.message} Retrying… Open Settings to change the API URL or switch to the demo TV.`, 'error');
        await sleep(5000);
        if (token !== connectToken) return;
      }
    }
  }

  async function probeSameOrigin() {
    const ctrl = new AbortController();
    const timer = setTimeout(() => ctrl.abort(), 3000);
    try {
      const res = await fetch('api/state', {
        cache: 'no-store',
        signal: ctrl.signal,
        headers: authHeaders(),
      });
      if (!(res.headers.get('content-type') || '').includes('application/json')) return false;
      const body = await res.json();
      return (res.ok && typeof body.driver === 'string') || ((res.status === 401 || res.status === 403) && typeof body.error === 'string');
    } catch (_) {
      return false;
    } finally {
      clearTimeout(timer);
    }
  }

  function configuredApi() {
    try { return localStorage.getItem(STORAGE_API) || ''; } catch (_) { return ''; }
  }

  function saveApi(value) {
    try {
      if (value) localStorage.setItem(STORAGE_API, value);
      else localStorage.removeItem(STORAGE_API);
    } catch (_) { /* storage may be unavailable */ }
  }

  async function start() {
    const params = new URLSearchParams(location.search);
    if (params.has('api')) saveApi((params.get('api') || '').trim());
    // The Android app always serves its own API; a slow first response must not fall back to the demo.
    if (document.body.classList.contains('in-app')) return connect('');
    const api = configuredApi();
    if (api) return connect(api);
    const staticHost = location.protocol === 'file:' || /\.github\.io$/i.test(location.hostname);
    if (!staticHost && await probeSameOrigin()) return connect('');
    startDemo();
  }

  // ---------- Key presses ----------

  async function press(key, button) {
    if (el.remote.getAttribute('aria-disabled') === 'true') return;
    if (key === 'KEY_POWER' && !confirmPower()) { haptic(); return; }
    if (key === 'KEY_POWER') disarmPower();
    haptic();
    if (mode === 'demo') {
      apply(demo.press(key), false);
      return;
    }
    if (mode !== 'api' || !backend) return;
    const api = backend;
    if (button) button.classList.add('pending');
    try {
      apply(await api.press(key), false);
    } catch (err) {
      if (api !== backend) return;
      if (appMode && currentTV) {
        if (!currentTV.configured) {
          showToast(err.message || 'Choose a TV first', true);
          openTvSheet(true);
        } else {
          currentTV.connected = false;
          currentTV.paired = false;
          currentTV.lastError = err.message || '';
          updateAppHeader(lastSnap || {});
          if (lastSnap) render(lastSnap);
          showToast(err.message || 'TV did not accept the command', true, {
            label: 'Re-pair',
            onClick: () => openTvSheet(false, needsPinTV() ? 'pin' : 'pair'),
          });
        }
      } else {
        showToast(err.message || 'Request failed', true);
      }
    } finally {
      if (button) button.classList.remove('pending');
    }
  }

  // One launch per app/video: ignore repeats while one is in flight and for a moment after it.
  const LAUNCH_GUARD_MS = 1500;
  let lastLaunch = { sig: '', at: 0, busy: false };

  async function launchApp(slug, video, button) {
    if (el.remote.getAttribute('aria-disabled') === 'true') return false;
    const sig = `${slug}|${video ? video.id : ''}`;
    const now = Date.now();
    if (lastLaunch.sig === sig && (lastLaunch.busy || now - lastLaunch.at < LAUNCH_GUARD_MS)) return false;
    lastLaunch = { sig, at: now, busy: true };
    try {
      return await doLaunchApp(slug, video, button);
    } finally {
      lastLaunch.busy = false;
      lastLaunch.at = Date.now();
    }
  }

  async function doLaunchApp(slug, video, button) {
    haptic();
    try {
      if (mode === 'demo') {
        apply(demo.launch(slug), false);
        return true;
      }
      if (mode !== 'api' || !backend) return false;
      if (button) button.classList.add('pending');
      apply(await backend.launch(slug, video), false);
      onLaunched(slug, video);
      return true;
    } catch (err) {
      const msg = err.message || 'Request failed';
      showToast(msg, true);
      if (el.searchSheet.open) setSearchStatus(msg, true);
      return false;
    } finally {
      if (button) button.classList.remove('pending');
    }
  }

  function haptic() {
    try {
      if (tg && tg.HapticFeedback) tg.HapticFeedback.impactOccurred('light');
      else if (window.RTVAndroid) window.RTVAndroid.haptic();
    } catch (_) { /* unsupported client */ }
  }

  let repeatTimer = 0;
  let repeatInterval = 0;

  function stopRepeat() {
    clearTimeout(repeatTimer);
    clearInterval(repeatInterval);
  }

  // A tap already acted on pointerdown; some WebViews still deliver a click with detail 0.
  let lastPointerAt = 0;
  window.addEventListener('pointerup', () => { lastPointerAt = Date.now(); }, true);

  function onRemotePointerDown(e) {
    lastPointerAt = Date.now();
    const appBtn = e.target.closest('[data-app]');
    if (appBtn && e.button <= 0) {
      e.preventDefault();
      appBtn.classList.add('pressed');
      setTimeout(() => appBtn.classList.remove('pressed'), 140);
      launchApp(appBtn.dataset.app, null, appBtn);
      return;
    }
    const btn = e.target.closest('[data-key]');
    if (!btn || e.button > 0) return;
    e.preventDefault();
    btn.classList.add('pressed');
    const key = btn.dataset.key;
    press(key, btn);
    stopRepeat();
    if (REPEATABLE.has(key)) {
      repeatTimer = setTimeout(() => {
        repeatInterval = setInterval(() => press(key, null), 160);
      }, 450);
    }
    const release = () => {
      btn.classList.remove('pressed');
      stopRepeat();
      window.removeEventListener('pointerup', release);
      window.removeEventListener('pointercancel', release);
    };
    window.addEventListener('pointerup', release);
    window.addEventListener('pointercancel', release);
  }
  el.remote.addEventListener('pointerdown', onRemotePointerDown);
  el.moreSheet.addEventListener('pointerdown', onRemotePointerDown);

  // Keyboard activation of a focused button (pointer presses are handled above).
  function onRemoteClick(e) {
    if (e.detail !== 0 || Date.now() - lastPointerAt < 1000) return;
    const appBtn = e.target.closest('[data-app]');
    if (appBtn) launchApp(appBtn.dataset.app, null, appBtn);
    const btn = e.target.closest('[data-key]');
    if (btn) press(btn.dataset.key, btn);
  }
  el.remote.addEventListener('click', onRemoteClick);
  el.moreSheet.addEventListener('click', onRemoteClick);

  el.remote.addEventListener('contextmenu', (e) => e.preventDefault());

  const KEYMAP = {
    ArrowUp: 'KEY_UP', ArrowDown: 'KEY_DOWN', ArrowLeft: 'KEY_LEFT', ArrowRight: 'KEY_RIGHT',
    Enter: 'KEY_ENTER', Backspace: 'KEY_RETURN', Escape: 'KEY_RETURN',
    '+': 'KEY_VOLUP', '=': 'KEY_VOLUP', '-': 'KEY_VOLDOWN', _: 'KEY_VOLDOWN',
    m: 'KEY_MUTE', p: 'KEY_POWER', a: 'KEY_CONTENTS',
  };

  document.addEventListener('keydown', (e) => {
    if (anySheetOpen() || e.ctrlKey || e.metaKey || e.altKey) return;
    const tag = (e.target && e.target.tagName) || '';
    if (tag === 'INPUT' || tag === 'TEXTAREA') return;
    const k = e.key.length === 1 ? e.key.toLowerCase() : e.key;
    if (k === '/') { e.preventDefault(); openSearch(); return; }
    if (k === 'k') { e.preventDefault(); openKeyboard(); return; }
    if (k === 'y') { e.preventDefault(); if (e.repeat) return; launchApp('youtube', null, el.remote.querySelector('[data-app="youtube"]')); return; }
    const key = KEYMAP[k];
    if (!key) return;
    if (k === 'Enter' && document.activeElement && document.activeElement.matches('[data-key], [data-app]')) return;
    e.preventDefault();
    const btn = key === 'KEY_CONTENTS' ? el.hubBtn : el.remote.querySelector(`[data-key="${key}"]`);
    if (btn) {
      btn.classList.add('pressed');
      setTimeout(() => btn.classList.remove('pressed'), 120);
    }
    press(key === 'KEY_CONTENTS' ? hubKey : key, btn);
  });

  // ---------- YouTube search ----------

  function setSearchStatus(text, isError) {
    el.searchStatus.textContent = text;
    el.searchStatus.classList.toggle('error', !!isError);
  }

  function openSearch() {
    if (el.remote.getAttribute('aria-disabled') === 'true') return;
    const demoMode = mode === 'demo';
    el.searchInput.disabled = demoMode;
    el.searchSubmit.disabled = demoMode;
    if (demoMode) {
      el.searchResults.replaceChildren();
      setSearchStatus('Search runs on the rtv server. Connect one in Settings (⚙ → API base URL). The demo TV can still open the YouTube app.');
    } else if (!el.searchResults.children.length) {
      setSearchStatus('Find a video and tap it to play on the TV.');
    }
    renderSearchTimerLabel();
    el.searchSheet.showModal();
    if (!demoMode) {
      el.searchInput.focus();
      el.searchInput.select();
    }
  }

  function renderResults(results) {
    el.searchResults.replaceChildren(...results.filter((v) => v && VIDEO_ID.test(v.id)).map((v) => {
      const li = document.createElement('li');
      const btn = document.createElement('button');
      btn.type = 'button';
      btn.className = 'search-result';
      const thumb = document.createElement('div');
      thumb.className = 'search-thumb';
      const img = document.createElement('img');
      img.loading = 'lazy';
      img.alt = '';
      img.src = `https://i.ytimg.com/vi/${v.id}/mqdefault.jpg`;
      thumb.append(img);
      if (v.duration) {
        const d = document.createElement('span');
        d.className = 'search-duration';
        d.textContent = v.duration;
        thumb.append(d);
      }
      const meta = document.createElement('div');
      meta.className = 'search-meta';
      const title = document.createElement('div');
      title.className = 'search-title';
      title.textContent = v.title;
      const channel = document.createElement('div');
      channel.className = 'search-channel';
      channel.textContent = v.channel || '';
      meta.append(title, channel);
      btn.append(thumb, meta);
      btn.addEventListener('click', async () => {
        if (btn.classList.contains('pending')) return;
        btn.classList.add('pending');
        const ok = await launchApp('youtube', { id: v.id, title: v.title, channel: v.channel, thumbnail: v.thumbnail, duration: v.duration }, null);
        btn.classList.remove('pending');
        if (ok) {
          el.searchResults.querySelectorAll('.playing').forEach((n) => n.classList.remove('playing'));
          btn.classList.add('playing');
          el.searchSheet.close();
        }
      });
      li.append(btn);
      return li;
    }));
  }

  let searchToken = 0;
  el.searchForm.addEventListener('submit', async (e) => {
    e.preventDefault();
    const query = el.searchInput.value.trim();
    if (!query || mode !== 'api' || !backend) return;
    const token = ++searchToken;
    el.searchSubmit.disabled = true;
    setSearchStatus('Searching…');
    try {
      const results = await backend.search(query);
      if (token !== searchToken) return;
      renderResults(results);
      setSearchStatus(results.length ? `${results.length} results — tap a video to play it on the TV.` : 'Nothing found.');
    } catch (err) {
      if (token === searchToken) setSearchStatus(err.message || 'Search failed.', true);
    } finally {
      if (token === searchToken) el.searchSubmit.disabled = false;
    }
  });

  $('searchBtn').addEventListener('click', openSearch);
  $('closeSearchBtn').addEventListener('click', () => el.searchSheet.close());
  el.searchSheet.addEventListener('click', (e) => { if (e.target === el.searchSheet) el.searchSheet.close(); });

  // ---------- Keyboard: type on the TV with the phone's keyboard ----------

  const KB_HINTS = {
    supported: 'Open a search box on the TV, then type here. Send puts the whole text into the TV\'s field.',
    experimental: 'Experimental on this TV: Samsung\'s 2014\u20132015 protocol has no documented text input, so the TV may ignore it. If nothing shows up in the TV\'s field after Send, this TV cannot be typed on from the phone.',
    unsupported: 'This TV doesn\'t accept text from the phone.',
  };
  const KB_LIVE_MS = 280;
  const kb = { pending: null, busy: false, liveTimer: 0 };

  function kbSupport() {
    const t = caps().text;
    return t === 'supported' || t === 'experimental' ? t : 'unsupported';
  }

  function setKbStatus(text, isError) {
    el.kbStatus.textContent = text;
    el.kbStatus.classList.toggle('error', !!isError);
  }

  function openKeyboard() {
    if (el.remote.getAttribute('aria-disabled') === 'true') return;
    const support = kbSupport();
    const usable = support !== 'unsupported';
    el.kbHint.textContent = KB_HINTS[support];
    el.kbHint.classList.toggle('kb-warn', support !== 'supported');
    for (const node of [el.kbInput, el.kbSend, el.kbBackspace, el.kbClear, el.kbEnter, el.kbLive]) node.disabled = !usable;
    el.kbLive.parentNode.classList.toggle('disabled', !usable);
    setKbStatus('');
    el.kbSheet.showModal();
    if (usable) el.kbInput.focus();
  }

  async function sendTextOnce(job) {
    if (mode === 'demo') { demo.text = job.text; return; }
    if (mode !== 'api' || !backend) throw new Error('Not connected to a TV server.');
    await backend.sendText(job.text, job.commit);
  }

  // Live typing coalesces: only the newest text is sent while a request is in flight.
  async function kbPush(text, commit) {
    kb.pending = { text, commit: commit || !!(kb.pending && kb.pending.commit) };
    if (kb.busy) return;
    kb.busy = true;
    while (kb.pending) {
      const job = kb.pending;
      kb.pending = null;
      try {
        await sendTextOnce(job);
        setKbStatus(job.commit ? 'Sent to the TV.' : 'Typed on the TV.');
      } catch (err) {
        setKbStatus(err.message || 'Could not send the text.', true);
      }
    }
    kb.busy = false;
  }

  el.kbForm.addEventListener('submit', (e) => {
    e.preventDefault();
    clearTimeout(kb.liveTimer);
    haptic();
    kbPush(el.kbInput.value, true);
  });

  el.kbInput.addEventListener('input', () => {
    if (!el.kbLive.checked) return;
    clearTimeout(kb.liveTimer);
    kb.liveTimer = setTimeout(() => kbPush(el.kbInput.value, false), KB_LIVE_MS);
  });

  el.kbBackspace.addEventListener('click', () => {
    clearTimeout(kb.liveTimer);
    el.kbInput.value = Array.from(el.kbInput.value).slice(0, -1).join('');
    kbPush(el.kbInput.value, false);
    el.kbInput.focus();
  });

  el.kbClear.addEventListener('click', () => {
    clearTimeout(kb.liveTimer);
    el.kbInput.value = '';
    kbPush('', false);
    el.kbInput.focus();
  });

  el.kbEnter.addEventListener('click', async () => {
    try {
      if (mode === 'api' && backend) apply(await backend.press('KEY_ENTER'), false);
      else if (mode === 'demo') apply(demo.press('KEY_ENTER'), false);
      setKbStatus('Enter pressed on the TV.');
    } catch (err) {
      setKbStatus(err.message || 'Could not press Enter.', true);
    }
  });

  $('keyboardBtn').addEventListener('click', openKeyboard);
  $('closeKeyboardBtn').addEventListener('click', () => el.kbSheet.close());
  el.kbSheet.addEventListener('click', (e) => { if (e.target === el.kbSheet) el.kbSheet.close(); });

  // ---------- Android bridge (all optional) ----------

  function bridge(fn, ...args) {
    try {
      const b = window.RTVAndroid;
      if (b && b[fn]) return b[fn](...args);
    } catch (_) { /* the bridge is best effort */ }
    return undefined;
  }
  function hasBridge(fn) { return !!(window.RTVAndroid && window.RTVAndroid[fn]); }

  const tzMinutes = () => -new Date().getTimezoneOffset();

  function fmtDuration(sec) {
    const m = Math.round(sec / 60);
    if (sec > 0 && m < 1) return 'under 1 min';
    if (m < 60) return `${m} min`;
    const h = Math.floor(m / 60);
    const r = m % 60;
    return r ? `${h} h ${String(r).padStart(2, '0')} min` : `${h} h`;
  }

  function fmtAgo(ms) {
    const sec = Math.max(0, Math.round((Date.now() - ms) / 1000));
    if (sec < 90) return 'just now';
    if (sec < 3600) return `${Math.round(sec / 60)} min ago`;
    if (sec < 86400) return `${fmtDuration(sec)} ago`;
    return `${Math.round(sec / 86400)} d ago`;
  }

  function anySheetOpen() {
    return [el.settings, el.searchSheet, el.kbSheet, el.tvSheet, el.moreSheet, el.historySheet, el.timerSheet].some((d) => d.open);
  }

  // ---------- Smart Hub key ----------

  let hubKey = 'KEY_CONTENTS';

  function applyHubKey(key) {
    if (SMART_HUB_KEYS.indexOf(key) < 0) return;
    hubKey = key;
    el.hubBtn.dataset.key = key;
    for (const b of document.querySelectorAll('[data-hubkey]')) b.classList.toggle('on', b.dataset.hubkey === key);
  }

  function chooseHubKey(key) {
    applyHubKey(key);
    try { localStorage.setItem(STORAGE_HUB, key); } catch (_) { /* storage may be unavailable */ }
    if (appMode && backend) backend.json('POST', 'api/settings', { smartHubKey: key }).catch(() => {});
    showToast(`Smart Hub button now sends ${key.replace('KEY_', '')}`);
  }

  try { applyHubKey(localStorage.getItem(STORAGE_HUB) || 'KEY_CONTENTS'); } catch (_) { applyHubKey('KEY_CONTENTS'); }
  $('hubKeySeg').addEventListener('click', (e) => {
    const b = e.target.closest('[data-hubkey]');
    if (b) chooseHubKey(b.dataset.hubkey);
  });

  // ---------- Viewing timer ----------

  const TIMER_PRESETS = [15, 30, 45, 60];
  const SLEEP_PRESETS = [15, 30, 60, 90];
  let timerDefault = 0;
  try { timerDefault = Math.max(0, Math.min(720, Number(localStorage.getItem(STORAGE_TIMER)) || 0)); } catch (_) { timerDefault = 0; }
  let timerState = null;
  let timerSkew = 0;
  let timerClockTimer = 0;
  let timerCustomTarget = null;

  const timerEls = {
    card: $('timerCard'), idle: $('timerIdle'), run: $('timerRun'), chips: $('timerChips'), hint: $('timerHint'),
    start: $('timerStartBtn'), clock: $('timerClock'), bar: $('timerBar'), runTitle: $('timerRunTitle'), runMode: $('timerRunMode'),
    cancel: $('timerCancelBtn'), plus: $('timerPlusBtn'), searchChips: $('searchTimerChips'), searchLabel: $('searchTimerLabel'),
    form: $('timerForm'), minutes: $('timerMinutes'), sleepChips: $('sleepChips'),
  };

  function timerActive() { return !!(timerState && timerState.active); }

  function setTimerDefault(minutes) {
    timerDefault = minutes;
    try { localStorage.setItem(STORAGE_TIMER, String(minutes)); } catch (_) { /* storage may be unavailable */ }
    renderTimerChips();
    renderTimer();
  }

  function makeChip(label, on, onClick) {
    const b = document.createElement('button');
    b.type = 'button';
    b.className = `chip${on ? ' on' : ''}`;
    b.textContent = label;
    b.addEventListener('click', onClick);
    return b;
  }

  function fillTimerChips(host) {
    const custom = timerDefault > 0 && TIMER_PRESETS.indexOf(timerDefault) < 0;
    const nodes = [makeChip('Off', timerDefault === 0, () => setTimerDefault(0))];
    for (const m of TIMER_PRESETS) nodes.push(makeChip(String(m), timerDefault === m, () => setTimerDefault(m)));
    nodes.push(makeChip(custom ? `${timerDefault}` : '…', custom, () => openCustomTimer(null)));
    host.replaceChildren(...nodes);
  }

  function renderTimerChips() {
    fillTimerChips(timerEls.chips);
    fillTimerChips(timerEls.searchChips);
    const sleep = SLEEP_PRESETS.map((m) => makeChip(String(m), false, () => startTimer(m, 'sleep', 'Sleep timer')));
    sleep.push(makeChip('…', false, () => openCustomTimer('sleep')));
    timerEls.sleepChips.replaceChildren(...sleep);
  }

  function openCustomTimer(mode) {
    timerCustomTarget = mode;
    timerEls.minutes.value = String(timerDefault > 0 && TIMER_PRESETS.indexOf(timerDefault) < 0 ? timerDefault : 25);
    el.timerSheet.showModal();
    timerEls.minutes.focus();
    timerEls.minutes.select();
  }

  timerEls.form.addEventListener('submit', (e) => {
    e.preventDefault();
    const m = Math.round(Number(timerEls.minutes.value));
    el.timerSheet.close();
    if (!(m >= 1 && m <= 720)) { showToast('Enter 1 to 720 minutes', true); return; }
    if (timerCustomTarget === 'sleep') startTimer(m, 'sleep', 'Sleep timer');
    else setTimerDefault(m);
  });
  $('timerCustomCancel').addEventListener('click', () => el.timerSheet.close());

  function remainingMs() {
    if (!timerActive()) return 0;
    return Math.max(0, timerState.endsAtMs - (Date.now() + timerSkew));
  }

  function fmtClock(ms) {
    const total = Math.ceil(ms / 1000);
    const h = Math.floor(total / 3600);
    const m = Math.floor((total % 3600) / 60);
    const sec = total % 60;
    const mm = String(m).padStart(2, '0');
    const ss = String(sec).padStart(2, '0');
    return h > 0 ? `${h}:${mm}:${ss}` : `${mm}:${ss}`;
  }

  function renderTimer() {
    const active = timerActive();
    timerEls.idle.hidden = active;
    timerEls.run.hidden = !active;
    timerEls.card.classList.toggle('warn', active && !!timerState.warned);
    if (!active) {
      timerEls.hint.textContent = timerDefault > 0 ? `${timerDefault} min on the next video` : 'Off';
      timerEls.start.hidden = timerDefault <= 0;
      timerEls.start.textContent = `Start ${timerDefault} min timer now`;
    }
    renderSearchTimerLabel();
    if (!active) return;
    const left = remainingMs();
    timerEls.clock.textContent = fmtClock(left);
    const total = Math.max(1, timerState.endsAtMs - timerState.startedAtMs);
    timerEls.bar.style.width = `${Math.max(0, Math.min(100, (left / total) * 100))}%`;
    const sleepMode = timerState.mode === 'sleep';
    timerEls.runTitle.textContent = timerState.firing ? 'Stopping the TV…' : (sleepMode ? 'Sleep timer' : 'Time left');
    if (sleepMode) timerEls.runMode.textContent = 'turns the TV off';
    else timerEls.runMode.textContent = timerState.powerOff ? 'stops video, TV off' : 'stops the video';
    timerEls.cancel.disabled = !!timerState.firing;
    timerEls.plus.disabled = !!timerState.firing;
  }

  function renderSearchTimerLabel() {
    if (timerActive()) timerEls.searchLabel.textContent = `Timer running`;
    else timerEls.searchLabel.textContent = 'Timer';
    timerEls.searchChips.hidden = timerActive();
  }

  function setTimerState(st) {
    timerState = st && typeof st.active === 'boolean' ? st : null;
    if (timerState && timerState.nowMs) timerSkew = timerState.nowMs - Date.now();
    renderTimer();
    clearInterval(timerClockTimer);
    timerClockTimer = 0;
    if (timerActive()) timerClockTimer = setInterval(renderTimer, 1000);
  }

  function tellAndroidTimer(st) {
    if (st && st.active) bridge('timerStarted', Math.round(st.endsAtMs), Math.round(st.warnAtMs || 0), st.title || 'Viewing timer');
  }

  async function refreshTimer() {
    if (!appMode || !backend) return;
    try {
      const st = await backend.getJSON('api/timer');
      setTimerState(st);
      tellAndroidTimer(st);
    } catch (_) { /* the next event brings the state */ }
  }

  window.rtvTimerChanged = async () => {
    if (!appMode || !backend) return;
    try { setTimerState(await backend.getJSON('api/timer')); } catch (_) { /* the next event brings the state */ }
  };

  async function startTimer(minutes, mode, title) {
    if (!appMode || !backend) return false;
    try {
      const st = await backend.json('POST', 'api/timer', { minutes, mode, title: title || '' });
      setTimerState(st);
      tellAndroidTimer(st);
      showToast(mode === 'sleep' ? `TV turns off in ${minutes} min` : `Timer started: ${minutes} min`);
      return true;
    } catch (err) {
      showToast(err.message || 'Could not start the timer', true);
      return false;
    }
  }

  async function cancelTimer() {
    if (!backend) return;
    try {
      setTimerState(await backend.json('DELETE', 'api/timer'));
      bridge('timerCancelled');
      showToast('Timer cancelled');
    } catch (err) { showToast(err.message || 'Could not cancel the timer', true); }
  }

  async function extendTimer() {
    if (!backend) return;
    try {
      const st = await backend.json('POST', 'api/timer/extend', { minutes: 5 });
      setTimerState(st);
      tellAndroidTimer(st);
      showToast('+5 min');
    } catch (err) { showToast(err.message || 'Could not extend the timer', true); }
  }

  function onTimerEvent(ev) {
    if (!ev || !ev.state) return;
    setTimerState(ev.state);
    if (ev.kind === 'warning') showToast('1 minute left on the timer', false, null, 6000);
    if (ev.kind === 'end') {
      const last = ev.state.last || {};
      if (last.error) showToast(`Time is up, but the TV did not accept everything: ${last.error}`, true);
      else showToast(`Time is up — playback stopped${last.powerNote ? `. ${last.powerNote}` : ''}`, false, null, 8000);
    }
  }

  // A running timer keeps running when the next video is picked; otherwise the chosen length starts with the video.
  function onLaunched(slug, video) {
    if (!appMode || slug !== 'youtube' || timerDefault <= 0 || timerActive()) return;
    startTimer(timerDefault, 'stop', video ? video.title : 'YouTube');
  }

  timerEls.cancel.addEventListener('click', cancelTimer);
  timerEls.plus.addEventListener('click', extendTimer);
  timerEls.start.addEventListener('click', () => startTimer(timerDefault, 'stop', 'YouTube'));
  renderTimerChips();
  renderTimer();

  // ---------- Settings kept by the backend, bridge sync ----------

  async function initAppFeatures() {
    refreshTimer();
    try {
      const st = await backend.getJSON('api/settings');
      if (SMART_HUB_KEYS.indexOf(st.smartHubKey) >= 0) applyHubKey(st.smartHubKey);
      $('timerPowerOff').checked = st.timerPowerOff !== false;
      $('keepAlive').checked = !!st.keepAlive;
      if (st.keepAlive) bridge('keepAlive', true);
    } catch (_) { /* defaults stay */ }
  }

  $('timerPowerOff').addEventListener('change', (e) => {
    if (backend) backend.json('POST', 'api/settings', { timerPowerOff: e.target.checked }).catch(() => {});
  });
  $('keepAlive').addEventListener('change', (e) => {
    bridge('keepAlive', e.target.checked);
    if (backend) backend.json('POST', 'api/settings', { keepAlive: e.target.checked }).catch(() => {});
  });

  // ---------- More ----------

  let moreToken = 0;

  async function loadApps(token) {
    const status = $('appsStatus');
    const list = $('appList');
    list.replaceChildren();
    status.hidden = false;
    status.textContent = 'Looking for apps on your TV…';
    try {
      const body = await backend.getJSON('api/apps');
      if (token !== moreToken) return;
      const apps = Array.isArray(body.apps) ? body.apps : [];
      if (!apps.length) { status.textContent = 'No other apps answered. Only apps the TV announces over the network show up here.'; return; }
      status.hidden = true;
      list.replaceChildren(...apps.map((a) => {
        const b = document.createElement('button');
        b.type = 'button';
        b.className = 'rbtn';
        b.textContent = a.label;
        b.addEventListener('click', async () => {
          b.classList.add('pending');
          const ok = await launchApp(a.slug, null, null);
          b.classList.remove('pending');
          if (ok) el.moreSheet.close();
        });
        return b;
      }));
    } catch (err) {
      if (token === moreToken) status.textContent = err.message || 'Could not look for apps.';
    }
  }

  function usageLines(u) {
    const last = u.lastYoutubeLaunchAt ? `Last YouTube launch from this app: <b>${fmtAgo(u.lastYoutubeLaunchAt)}</b>` : 'No YouTube launch from this app yet';
    return `TV on today: <b>${fmtDuration(u.todayMinutes * 60) === 'under 1 min' ? '0 min' : fmtDuration(u.todayMinutes * 60)}</b> · this week: <b>${u.weekMinutes ? fmtDuration(u.weekMinutes * 60) : '0 min'}</b><br>${last}`;
  }

  async function loadUsage(target, withNote) {
    try {
      const u = await backend.getJSON(`api/usage?tz=${tzMinutes()}`);
      target.innerHTML = usageLines(u) + (withNote ? `<div class="usage-note"></div>` : '');
      if (withNote) target.querySelector('.usage-note').textContent = u.note || '';
    } catch (_) { target.textContent = 'Viewing time is not available.'; }
  }

  function openMore() {
    if (el.remote.getAttribute('aria-disabled') === 'true') return;
    const token = ++moreToken;
    $('mirrorBtn').hidden = !hasBridge('openScreenMirroring');
    $('keepAliveRow').hidden = !hasBridge('keepAlive');
    el.moreSheet.showModal();
    if (appMode && backend) {
      loadApps(token);
      loadUsage($('moreUsage'), false);
      pollCast(true);
    }
  }

  $('moreBtn').addEventListener('click', openMore);
  $('closeMoreBtn').addEventListener('click', () => el.moreSheet.close());
  el.moreSheet.addEventListener('click', (e) => { if (e.target === el.moreSheet) el.moreSheet.close(); });
  el.moreSheet.addEventListener('close', () => { moreToken++; clearTimeout(castTimer); castTimer = 0; });
  $('mirrorBtn').addEventListener('click', () => bridge('openScreenMirroring'));

  // ---------- Send photo / video (DLNA) ----------

  let castTimer = 0;
  const castEls = { panel: $('castPanel'), name: $('castName'), pos: $('castPos'), status: $('castStatus') };

  function setCastStatus(text, isError) {
    castEls.status.textContent = text;
    castEls.status.classList.toggle('error', !!isError);
  }

  function fmtPos(sec) {
    const m = Math.floor(sec / 60);
    return `${m}:${String(sec % 60).padStart(2, '0')}`;
  }

  async function pollCast(once) {
    clearTimeout(castTimer);
    castTimer = 0;
    if (!el.moreSheet.open || !backend) return;
    try {
      const st = await backend.getJSON('api/dlna/status');
      castEls.panel.hidden = !st.casting;
      if (st.casting) {
        castEls.name.textContent = `Now casting: ${st.cast.name}`;
        const p = st.position || {};
        const state = { PLAYING: 'Playing', PAUSED_PLAYBACK: 'Paused', STOPPED: 'Stopped', TRANSITIONING: 'Loading…', NO_MEDIA_PRESENT: 'No media' }[p.state] || p.state || '';
        castEls.pos.textContent = [state, p.durationSec ? `${fmtPos(p.positionSec || 0)} / ${fmtPos(p.durationSec)}` : ''].filter(Boolean).join(' · ');
        castTimer = setTimeout(() => pollCast(false), 3000);
        castEls.panel.dataset.pos = String(p.positionSec || 0);
      }
    } catch (_) { /* status is optional */ }
    void once;
  }

  async function castFileByName(name) {
    if (!backend) return;
    setCastStatus(`Sending “${name}” to the TV…`);
    try {
      const r = await backend.json('POST', 'api/dlna/cast', { name });
      setCastStatus(r.hint || 'Sent. If the TV stays black, see the note above.');
      pollCast(false);
    } catch (err) {
      setCastStatus(err.message || 'The TV did not take the file.', true);
    }
  }

  window.rtvMediaPicked = (info) => {
    if (info && info.error) { setCastStatus(String(info.error), true); return; }
    if (!info || !info.name) return;
    castFileByName(String(info.name));
  };

  $('castPickBtn').addEventListener('click', () => {
    if (hasBridge('pickMedia')) bridge('pickMedia');
    else $('castFile').click();
  });
  $('castFile').addEventListener('change', async (e) => {
    const file = e.target.files && e.target.files[0];
    e.target.value = '';
    if (!file || !backend) return;
    setCastStatus(`Uploading “${file.name}”…`);
    try {
      await backend.request(`api/dlna/upload?name=${encodeURIComponent(file.name)}`, { method: 'POST', body: file }, false);
      await castFileByName(file.name);
    } catch (err) { setCastStatus(err.message || 'Upload failed.', true); }
  });

  async function castControl(action, body) {
    try {
      await backend.json('POST', `api/dlna/${action}`, body || {});
      setCastStatus('');
    } catch (err) { setCastStatus(err.message || 'The TV did not accept that.', true); }
    pollCast(false);
  }
  $('castPause').addEventListener('click', () => castControl('pause'));
  $('castPlay').addEventListener('click', () => castControl('play'));
  $('castStop').addEventListener('click', () => castControl('stop'));
  $('castBack').addEventListener('click', () => castControl('seek', { seconds: Math.max(0, Number(castEls.panel.dataset.pos || 0) - 10) }));
  $('castFwd').addEventListener('click', () => castControl('seek', { seconds: Number(castEls.panel.dataset.pos || 0) + 10 }));

  // ---------- History ----------

  const ENDED_BY = {
    'next-launch': 'until the next launch', 'tv-off': 'until the TV went off', length: 'up to the video length',
    timer: 'until the timer stopped it', now: 'still counting',
  };
  let historyClearTimer = 0;

  function dayLabel(key) {
    const todayKey = new Date(Date.now() + tzMinutes() * 60000).toISOString().slice(0, 10);
    const yesterdayKey = new Date(Date.now() + tzMinutes() * 60000 - 86400000).toISOString().slice(0, 10);
    if (key === todayKey) return 'Today';
    if (key === yesterdayKey) return 'Yesterday';
    return new Date(`${key}T00:00:00Z`).toLocaleDateString('en-GB', { weekday: 'short', day: 'numeric', month: 'short', timeZone: 'UTC' });
  }

  function renderHistory(rep) {
    $('historyNote').textContent = rep.note || '';
    const list = $('historyList');
    if (!rep.entries.length) {
      list.innerHTML = '';
      const empty = document.createElement('div');
      empty.className = 'history-empty';
      empty.textContent = 'Nothing yet. Videos you start from this app will show up here.';
      list.appendChild(empty);
      return;
    }
    const nodes = [];
    const dayOf = (ms) => new Date(ms + tzMinutes() * 60000).toISOString().slice(0, 10);
    const totals = {};
    for (const d of rep.days) totals[d.day] = d;
    let current = '';
    for (const v of rep.entries) {
      const key = dayOf(v.startedAtMs);
      if (key !== current) {
        current = key;
        const t = totals[key];
        const head = document.createElement('div');
        head.className = 'history-day';
        const l = document.createElement('div');
        l.textContent = dayLabel(key);
        const r = document.createElement('span');
        r.textContent = t ? `≈ ${fmtDuration(t.totalSec)} · ${t.videos} video${t.videos === 1 ? '' : 's'}` : '';
        head.append(l, r);
        nodes.push(head);
      }
      const row = document.createElement('div');
      row.className = 'history-item';
      const thumb = document.createElement('div');
      thumb.className = 'search-thumb';
      if (VIDEO_ID.test(v.videoId)) {
        const img = document.createElement('img');
        img.alt = '';
        img.loading = 'lazy';
        img.src = `https://i.ytimg.com/vi/${v.videoId}/mqdefault.jpg`;
        thumb.appendChild(img);
      }
      const meta = document.createElement('div');
      const title = document.createElement('div');
      title.className = 'history-title';
      title.textContent = v.title || v.videoId;
      const sub = document.createElement('div');
      sub.className = 'history-sub';
      const time = new Date(v.startedAtMs).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' });
      sub.textContent = [v.channel, time, `≈ ${fmtDuration(v.watchedSec)} watched (${ENDED_BY[v.endedBy] || v.endedBy})`].filter(Boolean).join(' · ');
      meta.append(title, sub);
      row.append(thumb, meta);
      nodes.push(row);
    }
    list.replaceChildren(...nodes);
  }

  async function openHistory() {
    if (!backend) return;
    if (el.moreSheet.open) el.moreSheet.close();
    el.historySheet.showModal();
    $('historyList').textContent = 'Loading…';
    loadUsage($('historyUsage'), true);
    try {
      renderHistory(await backend.getJSON(`api/history?tz=${tzMinutes()}`));
    } catch (err) { $('historyList').textContent = err.message || 'Could not load the history.'; }
  }

  $('historyBtn').addEventListener('click', openHistory);
  $('historyRefreshBtn').addEventListener('click', openHistory);
  $('closeHistoryBtn').addEventListener('click', () => el.historySheet.close());
  el.historySheet.addEventListener('click', (e) => { if (e.target === el.historySheet) el.historySheet.close(); });
  $('historyClearBtn').addEventListener('click', async (e) => {
    const btn = e.currentTarget;
    if (!historyClearTimer) {
      btn.textContent = 'Tap again to clear';
      historyClearTimer = setTimeout(() => { historyClearTimer = 0; btn.textContent = 'Clear history'; }, 3000);
      return;
    }
    clearTimeout(historyClearTimer);
    historyClearTimer = 0;
    btn.textContent = 'Clear history';
    try {
      renderHistory(await backend.json('DELETE', `api/history?tz=${tzMinutes()}`));
    } catch (err) { showToast(err.message || 'Could not clear the history', true); }
  });

  // ---------- Android app: find, choose and pair the TV ----------

  const TV_ICON = '<svg viewBox="0 0 24 24" width="22" height="22" aria-hidden="true"><path fill="currentColor" d="M21 3H3a2 2 0 0 0-2 2v12a2 2 0 0 0 2 2h5v2h8v-2h5a2 2 0 0 0 2-2V5a2 2 0 0 0-2-2Zm0 14H3V5h18v12Z"/></svg>';
  let tvSheetRequired = false;
  let discoverToken = 0;
  let pairToken = 0;

  function setTvStatus(text, isError, busy) {
    el.tvStatus.textContent = text;
    el.tvStatus.classList.toggle('error', !!isError);
    el.tvStatus.classList.toggle('busy', !!busy);
  }

  function showTvStep(step) {
    el.tvStepFind.hidden = step !== 'find';
    el.tvStepPair.hidden = step !== 'pair';
    el.tvStepPin.hidden = step !== 'pin';
    el.tvStepDiag.hidden = step !== 'diag';
    el.tvSheet.classList.toggle('is-diag', step === 'diag');
    if (el.pinCancelBtn) el.pinCancelBtn.hidden = tvSheetRequired;
  }

  function openTvSheet(required, startMode) {
    if (!backend) return;
    tvSheetRequired = !!required;
    el.closeTvBtn.hidden = tvSheetRequired;
    if (!el.tvSheet.open) el.tvSheet.showModal();
    if (startMode === 'pin') {
      startPinStep(false);
      return;
    }
    if (startMode === 'pair' || startMode === true) {
      pairTV();
      return;
    }
    showTvStep('find');
    if (!el.tvList.children.length) discoverTVs();
  }

  function closeTvSheet() {
    tvSheetRequired = false;
    if (el.tvSheet.open) el.tvSheet.close();
  }

  function renderTVs(devices) {
    const current = currentTV && currentTV.tv ? currentTV.tv.ip : '';
    el.tvList.replaceChildren(...devices.map((d) => {
      const li = document.createElement('li');
      const btn = document.createElement('button');
      btn.type = 'button';
      btn.className = `tv-item${d.ip === current ? ' current' : ''}`;
      const icon = document.createElement('span');
      icon.className = 'tv-item-icon';
      icon.innerHTML = TV_ICON;
      const meta = document.createElement('span');
      meta.className = 'tv-item-meta';
      const name = document.createElement('div');
      name.className = 'tv-item-name';
      name.textContent = d.name || 'Samsung TV';
      const sub = document.createElement('div');
      sub.className = 'tv-item-sub';
      sub.textContent = [d.model, d.ip].filter(Boolean).join(' · ');
      meta.append(name, sub);
      btn.append(icon, meta);
      if (d.ip === current) {
        const badge = document.createElement('span');
        badge.className = 'tv-item-badge';
        badge.textContent = 'Current';
        btn.append(badge);
      }
      btn.addEventListener('click', () => chooseTV(d.ip, btn));
      li.append(btn);
      return li;
    }));
  }

  async function discoverTVs() {
    if (!backend) return;
    const token = ++discoverToken;
    el.tvRescanBtn.disabled = true;
    setTvStatus('Searching your Wi-Fi for TVs…', false, true);
    try {
      const devices = await backend.discover();
      if (token !== discoverToken) return;
      renderTVs(devices);
      setTvStatus(devices.length
        ? `Found ${devices.length} TV${devices.length > 1 ? 's' : ''}. Tap yours.`
        : 'No TV found. Check that the TV is on and on this Wi-Fi, or enter its IP below.', !devices.length);
    } catch (err) {
      if (token === discoverToken) setTvStatus(err.message || 'Search failed.', true);
    } finally {
      if (token === discoverToken) el.tvRescanBtn.disabled = false;
    }
  }

  async function chooseTV(ip, button, driver) {
    if (!backend || !ip) return;
    discoverToken++;
    el.tvRescanBtn.disabled = false;
    if (button) button.classList.add('pending');
    setTvStatus(`Connecting to ${ip}…`, false, true);
    try {
      currentTV = await backend.selectTV(ip, driver);
      updateAppHeader(lastSnap || {});
      if (lastSnap) render(lastSnap);
      if (needsPinTV()) {
        await startPinStep(false);
      } else {
        await pairTV();
      }
    } catch (err) {
      setTvStatus(err.message || 'Cannot connect to this TV.', true);
    } finally {
      if (button) button.classList.remove('pending');
    }
  }

  const PAIR_FAIL_TITLES = {
    unauthorized: 'Access denied on the TV',
    timeout: 'Pairing timed out',
    silent: 'No answer from the TV',
    unsupported: 'This TV is not supported',
    tls: 'Secure connection failed',
    refused: 'Cannot reach the TV',
    unreachable: 'Cannot reach the TV',
  };
  let pairDiagTimer = 0;

  async function pairTV() {
    const token = ++pairToken;
    clearTimeout(pairDiagTimer);
    showTvStep('pair');
    el.pairRetryBtn.hidden = true;
    el.pairDiagBtn.hidden = true;
    el.pairTitle.textContent = 'Press Allow on the TV';
    el.pairText.innerHTML = 'Waiting for approval on the TV. Choose <b>Allow</b> on the TV screen with the TV\'s own remote. You only need to do this once.';
    pairDiagTimer = setTimeout(() => {
      if (token !== pairToken) return;
      el.pairText.innerHTML = 'Still waiting for the TV. Choose <b>Allow</b> on the TV screen with the TV\'s own remote, or tap <b>Diagnostics</b> to see why.';
      el.pairDiagBtn.hidden = false;
    }, 15000);
    try {
      currentTV = await backend.pair();
      clearTimeout(pairDiagTimer);
      if (token !== pairToken) return;
      el.pairDiagBtn.hidden = true;
      el.pairTitle.textContent = 'Allowed';
      el.pairText.textContent = `This phone now controls ${tvName() || 'your TV'}.`;
      updateAppHeader(lastSnap || {});
      if (lastSnap) render(lastSnap);
      await sleep(900);
      if (token !== pairToken) return;
      closeTvSheet();
      showToast(`Connected to ${tvName() || 'your TV'}`);
    } catch (err) {
      clearTimeout(pairDiagTimer);
      if (token !== pairToken) return;
      if (currentTV) { currentTV.connected = false; currentTV.paired = false; currentTV.lastError = err.message || ''; }
      updateAppHeader(lastSnap || {});
      if (lastSnap) render(lastSnap);
      el.pairTitle.textContent = PAIR_FAIL_TITLES[err.kind] || 'Not paired yet';
      el.pairText.textContent = err.message || 'The TV did not answer.';
      el.pairRetryBtn.hidden = err.kind === 'unsupported';
      el.pairDiagBtn.hidden = false;
    }
  }

  let pinToken = 0;

  function setPinStatus(text, isError) {
    el.pinStatus.textContent = text;
    el.pinStatus.classList.toggle('error', !!isError);
  }

  async function startPinStep(force) {
    if (!backend) return;
    const token = ++pinToken;
    pairToken++;
    clearTimeout(pairDiagTimer);
    showTvStep('pin');
    el.pinInput.value = '';
    el.pinSubmitBtn.disabled = false;
    el.pinShowBtn.disabled = true;
    setPinStatus('Asking the TV to display the PIN…', false);
    try {
      await backend.pinStart(!!force);
      if (token !== pinToken) return;
      setPinStatus('Enter the 4-digit PIN shown on your TV.', false);
      el.pinInput.focus();
    } catch (err) {
      if (token !== pinToken) return;
      setPinStatus(err.message || 'TV is not responding. Check the TV is on, tap Show PIN again, or try legacy mode.', true);
    } finally {
      if (token === pinToken) el.pinShowBtn.disabled = false;
    }
  }

  el.pinInput.addEventListener('input', () => {
    const cleaned = el.pinInput.value.replace(/[^0-9]/g, '').slice(0, 4);
    if (el.pinInput.value !== cleaned) el.pinInput.value = cleaned;
  });

  el.pinForm.addEventListener('submit', async (e) => {
    e.preventDefault();
    if (!backend) return;
    const pin = el.pinInput.value.replace(/[^0-9]/g, '');
    if (pin.length !== 4) {
      setPinStatus('Enter all 4 digits shown on your TV.', true);
      el.pinInput.focus();
      return;
    }
    const token = ++pinToken;
    el.pinSubmitBtn.disabled = true;
    el.pinShowBtn.disabled = true;
    setPinStatus('Pairing with TV…', false);
    try {
      currentTV = await backend.pinSubmit(pin);
      if (token !== pinToken) return;
      updateAppHeader(lastSnap || {});
      if (lastSnap) render(lastSnap);
      setPinStatus('Paired!', false);
      await sleep(500);
      if (token !== pinToken) return;
      closeTvSheet();
      showToast(`Connected to ${tvName() || 'your TV'}`);
    } catch (err) {
      if (token !== pinToken) return;
      if (currentTV) { currentTV.connected = false; currentTV.paired = false; currentTV.lastError = err.message || ''; }
      updateAppHeader(lastSnap || {});
      if (lastSnap) render(lastSnap);
      setPinStatus(err.message || 'Pairing failed. Check the PIN and try again.', true);
      el.pinInput.focus();
      el.pinInput.select();
    } finally {
      if (token === pinToken) {
        el.pinSubmitBtn.disabled = false;
        el.pinShowBtn.disabled = false;
      }
    }
  });

  el.pinShowBtn.addEventListener('click', () => startPinStep(true));
  el.pinLegacyBtn.addEventListener('click', async () => {
    if (!backend || !currentTV || !currentTV.tv) return;
    const ip = currentTV.tv.ip;
    el.pinLegacyBtn.disabled = true;
    setPinStatus(`Trying legacy mode (port 55000) on ${ip}…`, false);
    try {
      currentTV = await backend.selectTV(ip, 'samsung_legacy');
      updateAppHeader(lastSnap || {});
      if (lastSnap) render(lastSnap);
      await pairTV();
    } catch (err) {
      setPinStatus(err.message || 'Legacy mode is not available on this TV.', true);
    } finally {
      el.pinLegacyBtn.disabled = false;
    }
  });
  el.pinBackBtn.addEventListener('click', () => {
    pinToken++;
    showTvStep('find');
    setTvStatus('');
    if (!el.tvList.children.length) discoverTVs();
  });
  el.pinDiagBtn.addEventListener('click', () => {
    runDiagnostics('pin', currentTV && currentTV.tv ? currentTV.tv.ip : '');
  });
  el.pinCancelBtn.addEventListener('click', closeTvSheet);

  // ---------- Diagnostics: one screenshot for the developer ----------

  let diagReturnStep = 'find';
  let diagIp = '';
  let diagRun = 0;
  let diagReport = '';
  let copyLabelTimer = 0;

  function copyText(text) {
    if (navigator.clipboard && navigator.clipboard.writeText && window.isSecureContext) {
      return navigator.clipboard.writeText(text).then(() => true, () => copyTextFallback(text));
    }
    return Promise.resolve(copyTextFallback(text));
  }

  function copyTextFallback(text) {
    const area = document.createElement('textarea');
    area.value = text;
    area.setAttribute('readonly', '');
    area.style.position = 'fixed';
    area.style.top = '0';
    area.style.left = '0';
    area.style.opacity = '0';
    document.body.appendChild(area);
    area.focus();
    area.select();
    area.setSelectionRange(0, text.length);
    let ok = false;
    try { ok = document.execCommand('copy'); } catch (_) { ok = false; }
    document.body.removeChild(area);
    return ok;
  }

  async function runDiagnostics(fromStep, ip) {
    if (!backend) return;
    if (fromStep) diagReturnStep = fromStep;
    if (typeof ip === 'string') diagIp = ip;
    const run = ++diagRun;
    pairToken++;
    clearTimeout(pairDiagTimer);
    showTvStep('diag');
    diagReport = '';
    el.diagCopyBtn.disabled = true;
    el.diagRunBtn.disabled = true;
    el.diagText.classList.add('busy');
    el.diagIntro.textContent = 'Checking the TV: ports, its REST info and the remote channel. This takes about 15 seconds. If the TV shows an Allow prompt, choose Allow.';
    el.diagText.textContent = 'Working…';
    try {
      const report = await backend.diagnose(diagIp);
      if (run !== diagRun) return;
      diagReport = report.text || '';
      el.diagText.textContent = diagReport;
      el.diagIntro.textContent = 'Send a screenshot of this page (scroll for the rest) with the TV model and year, or tap Copy.';
      el.diagCopyBtn.disabled = !diagReport;
    } catch (err) {
      if (run !== diagRun) return;
      el.diagText.textContent = err.message || 'Diagnostics failed.';
      el.diagIntro.textContent = 'Diagnostics could not run.';
    } finally {
      if (run === diagRun) {
        el.diagText.classList.remove('busy');
        el.diagRunBtn.disabled = false;
      }
    }
  }

  function findStepDiagIp() {
    const typed = el.tvIpInput.value.trim();
    if (typed) return typed;
    if (currentTV && currentTV.tv) return currentTV.tv.ip;
    const first = el.tvList.querySelector('.tv-item-sub');
    if (first) {
      const parts = first.textContent.split(' · ');
      return parts[parts.length - 1];
    }
    return '';
  }

  el.tvDiagBtn.addEventListener('click', () => {
    const ip = findStepDiagIp();
    if (!ip) {
      setTvStatus('Enter the TV\'s IP address first, then tap Diagnostics.', true);
      return;
    }
    runDiagnostics('find', ip);
  });
  el.pairDiagBtn.addEventListener('click', () => {
    runDiagnostics('pair', currentTV && currentTV.tv ? currentTV.tv.ip : '');
  });
  el.diagRunBtn.addEventListener('click', () => runDiagnostics());
  el.diagBackBtn.addEventListener('click', () => {
    diagRun++;
    if (diagReturnStep === 'pin') {
      showTvStep('pin');
    } else if (diagReturnStep === 'pair') {
      showTvStep('pair');
      if (el.pairTitle.textContent === 'Press Allow on the TV' || el.pairTitle.textContent === 'Look at your TV') {
        el.pairTitle.textContent = 'Pairing paused';
        el.pairText.textContent = 'Tap Try again to ask the TV to show its Allow prompt.';
      }
      el.pairRetryBtn.hidden = el.pairTitle.textContent === 'This TV is not supported';
    } else {
      showTvStep('find');
    }
  });
  el.diagCopyBtn.addEventListener('click', async () => {
    if (!diagReport) return;
    const ok = await copyText(diagReport);
    el.diagCopyBtn.textContent = ok ? 'Copied' : 'Select and copy by hand';
    clearTimeout(copyLabelTimer);
    copyLabelTimer = setTimeout(() => { el.diagCopyBtn.textContent = 'Copy'; }, 2500);
  });

  el.tvRescanBtn.addEventListener('click', discoverTVs);
  el.tvManualForm.addEventListener('submit', (e) => {
    e.preventDefault();
    const ip = el.tvIpInput.value.trim();
    if (!/^[0-9a-fA-F.:]+$/.test(ip)) {
      setTvStatus('Enter an IP address like 192.168.1.20.', true);
      return;
    }
    chooseTV(ip, null);
  });
  el.pairRetryBtn.addEventListener('click', pairTV);
  $('pairBackBtn').addEventListener('click', () => {
    pairToken++;
    showTvStep('find');
    setTvStatus('');
    if (!el.tvList.children.length) discoverTVs();
  });
  el.closeTvBtn.addEventListener('click', closeTvSheet);
  el.tvSheet.addEventListener('cancel', (e) => { if (tvSheetRequired) e.preventDefault(); });
  el.tvSheet.addEventListener('click', (e) => { if (e.target === el.tvSheet && !tvSheetRequired) closeTvSheet(); });

  // Hooks for the Android app: hardware volume keys and the system Back button.
  window.rtvPress = (key) => {
    if (anySheetOpen()) return false;
    const btn = el.remote.querySelector(`[data-key="${key}"]`);
    if (btn) {
      btn.classList.add('pressed');
      setTimeout(() => btn.classList.remove('pressed'), 120);
    }
    press(key, btn);
    return true;
  };
  window.rtvBack = () => {
    for (const sheet of [el.timerSheet, el.historySheet, el.moreSheet, el.kbSheet, el.searchSheet]) {
      if (sheet.open) { sheet.close(); return true; }
    }
    if (el.tvSheet.open && !tvSheetRequired) { closeTvSheet(); return true; }
    if (el.settings.open) { el.settings.close(); return true; }
    return false;
  };

  // ---------- Settings ----------

  $('settingsBtn').addEventListener('click', () => {
    if (appMode) {
      openTvSheet(false);
      return;
    }
    el.apiInput.value = configuredApi();
    el.settingsStatus.textContent = mode === 'demo'
      ? 'Currently using the built-in demo TV.'
      : `Currently connected to ${backend && backend.base ? backend.base : 'this server'}.`;
    el.settingsStatus.classList.remove('error');
    el.settings.showModal();
  });

  $('cancelSettingsBtn').addEventListener('click', () => el.settings.close());

  $('resetDemoBtn').addEventListener('click', () => {
    demo.reset();
    if (mode === 'demo') startDemo();
    el.settingsStatus.classList.remove('error');
    el.settingsStatus.textContent = 'Demo TV has been reset.';
  });

  el.settingsForm.addEventListener('submit', (e) => {
    const value = el.apiInput.value.trim().replace(/\/+$/, '');
    if (value) {
      let u;
      try { u = new URL(value); } catch (_) { u = null; }
      const insecure = u && u.protocol === 'http:' && location.protocol === 'https:' && !/^(localhost|127\.0\.0\.1)$/.test(u.hostname);
      if (!u || !/^https?:$/.test(u.protocol) || insecure) {
        e.preventDefault();
        el.settingsStatus.classList.add('error');
        el.settingsStatus.textContent = insecure
          ? 'This page is served over HTTPS, so the API must use https:// too.'
          : 'Enter a valid http(s) URL, or leave the field empty for the demo TV.';
        return;
      }
    }
    saveApi(value);
    if (value) connect(value);
    else startDemo();
  });

  // ---------- Telegram Mini App integration ----------

  if (tg) {
    try {
      tg.ready();
      tg.expand();
      if (initData) document.body.classList.add('in-telegram');
      if (tg.setHeaderColor) tg.setHeaderColor('#0b0e14');
      if (tg.setBackgroundColor) tg.setBackgroundColor('#0b0e14');
      if (tg.disableVerticalSwipes) tg.disableVerticalSwipes();
    } catch (_) { /* older Telegram clients */ }
  }

  start();
})();
