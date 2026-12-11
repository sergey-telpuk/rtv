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
    KEY_POWER: 'Power', KEY_VOLUP: 'Volume +', KEY_VOLDOWN: 'Volume -', KEY_MUTE: 'Mute',
    KEY_CHUP: 'Channel +', KEY_CHDOWN: 'Channel -', KEY_SOURCE: 'Source',
    KEY_UP: 'Up', KEY_DOWN: 'Down', KEY_LEFT: 'Left', KEY_RIGHT: 'Right',
    KEY_ENTER: 'OK', KEY_RETURN: 'Back', KEY_HOME: 'Home', KEY_MENU: 'Menu', KEY_CONTENTS: 'Smart Hub',
  };
  const REPEATABLE = new Set(['KEY_VOLUP', 'KEY_VOLDOWN', 'KEY_CHUP', 'KEY_CHDOWN', 'KEY_UP', 'KEY_DOWN', 'KEY_LEFT', 'KEY_RIGHT']);
  const SOURCES = ['TV', 'HDMI 1', 'HDMI 2', 'USB'];
  const STORAGE_API = 'rtv.apiBase';
  const STORAGE_DEMO = 'rtv.demoState';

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
    tv: $('tv'), modeLabel: $('modeLabel'), remote: $('remote'), toast: $('toast'), banner: $('banner'),
    chNum: $('chNum'), osdChannel: $('osdChannel'), artTitle: $('artTitle'),
    sourceChip: $('sourceChip'), sourceName: $('sourceName'),
    volFill: $('volFill'), volNum: $('volNum'), osdBottom: document.querySelector('.osd-bottom'),
    msg: $('screenMessage'), msgTitle: $('screenMessageTitle'), msgText: $('screenMessageText'),
    settings: $('settings'), settingsForm: $('settingsForm'), apiInput: $('apiInput'),
    settingsStatus: $('settingsStatus'),
    ytThumb: $('ytThumb'), ytTitle: $('ytTitle'),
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
    powerBtn: $('powerBtn'), powerLabel: $('powerLabel'),
    kbSheet: $('keyboardSheet'), kbForm: $('kbForm'), kbInput: $('kbInput'), kbSend: $('kbSend'),
    kbHint: $('kbHint'), kbStatus: $('kbStatus'), kbLive: $('kbLive'),
    kbBackspace: $('kbBackspace'), kbClear: $('kbClear'), kbEnter: $('kbEnter'),
  };
  const APP_NAMES = { youtube: 'YouTube' };
  const VIDEO_ID = /^[A-Za-z0-9_-]{11}$/;
  const APP_CLOSING_KEYS = new Set(['KEY_POWER', 'KEY_RETURN', 'KEY_HOME', 'KEY_CONTENTS', 'KEY_SOURCE', 'KEY_CHUP', 'KEY_CHDOWN']);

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
      this.state = { power: true, volume: 20, muted: false, channel: 1, sourceIdx: 0, app: '', video: null };
      if (persist) this.save();
    }

    save() {
      try { localStorage.setItem(STORAGE_DEMO, JSON.stringify(this.state)); } catch (_) { /* storage may be unavailable */ }
    }

    snapshot(key) {
      const s = this.state;
      const snap = {
        driver: 'demo', live: true, seq: this.seq, caps: { text: 'supported', powerOffOnly: false },
        state: {
          power: s.power, volume: s.volume, muted: s.muted, channel: s.channel, source: SOURCES[s.sourceIdx],
          app: s.app || '', video: s.video || null,
        },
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
        case 'KEY_CHUP': s.channel++; break;
        case 'KEY_CHDOWN': s.channel = Math.max(1, s.channel - 1); break;
        case 'KEY_SOURCE': s.sourceIdx = (s.sourceIdx + 1) % SOURCES.length; break;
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
      return this.request('api/app', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(Object.assign({ app }, video ? { videoId: video.id, title: video.title } : {})),
      });
    }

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
              const data = chunk.split('\n').filter((l) => l.startsWith('data:')).map((l) => l.slice(5).trim()).join('\n');
              if (data) {
                try { onEvent(JSON.parse(data)); } catch (_) { /* skip malformed event */ }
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

  function showMessage(title, text) {
    el.msgTitle.textContent = title;
    el.msgText.textContent = text;
    el.msg.hidden = false;
  }

  function hideMessage() { el.msg.hidden = true; }

  function setRemoteEnabled(on) { el.remote.setAttribute('aria-disabled', on ? 'false' : 'true'); }

  function hideToast() {
    clearTimeout(toastTimer);
    for (const node of [el.toast, el.banner]) node.classList.remove('show', 'has-action', 'dismissible', 'error');
  }

  // Errors go to a full-width banner outside the small TV screen so long messages are never clipped.
  function showToast(text, isError, action) {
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
    toastTimer = setTimeout(hideToast, isError || action ? Math.max(5500, readMs) : 1300);
  }

  function retrigger(node, cls) {
    node.classList.remove(cls);
    void node.offsetWidth;
    node.classList.add(cls);
  }

  let lastSnap = null;

  function render(snap) {
    lastSnap = snap;
    updateCaps(snap);
    const s = snap.state;
    if (!snap.live || !s) {
      el.tv.dataset.power = 'on';
      el.tv.dataset.muted = 'false';
      el.tv.dataset.source = 'tv';
      if (appMode) {
        if (tvName() && isTVConnected()) {
          showMessage(tvName(), 'The TV does not report its state, so this picture stays still. Buttons go straight to your TV and show up here.');
        } else if (tvName()) {
          showMessage(`${tvName()} · Not connected`, (currentTV && currentTV.lastError) || 'Tap the gear icon to pair or run diagnostics.');
        } else {
          showMessage('No TV selected', 'Tap the gear icon to find your TV.');
        }
      } else {
        showMessage(`Connected to ${snap.driver} TV`, 'Live state is only available with the mock driver. Key presses are sent to your TV and shown here as notifications.');
      }
      return;
    }
    hideMessage();
    el.tv.dataset.power = s.power ? 'on' : 'off';
    el.tv.dataset.muted = String(!!s.muted);
    el.tv.dataset.source = s.source === 'TV' ? 'tv' : 'external';
    el.tv.style.setProperty('--hue', String((s.channel * 47 + 200) % 360));
    el.chNum.textContent = String(s.channel);
    el.artTitle.textContent = `Channel ${s.channel}`;
    el.sourceChip.textContent = s.source;
    el.sourceName.textContent = s.source;
    const video = s.app && s.video && VIDEO_ID.test(s.video.id) ? s.video : null;
    el.tv.dataset.app = s.app === 'YouTube' ? 'youtube' : '';
    el.tv.dataset.video = String(!!video);
    if (video) {
      el.ytTitle.textContent = video.title || video.id;
      el.ytThumb.style.backgroundImage = `url("https://i.ytimg.com/vi/${video.id}/hqdefault.jpg")`;
    }
    el.volFill.style.width = `${Math.max(0, Math.min(100, s.volume))}%`;
    el.volNum.textContent = String(s.volume);

    if (prev && s.power) {
      if (prev.channel !== s.channel) retrigger(el.osdChannel, 'bump');
      if (prev.volume !== s.volume) {
        retrigger(el.osdBottom, 'flash');
        setTimeout(() => el.osdBottom.classList.remove('flash'), 600);
      }
    }
    prev = Object.assign({}, s);
  }

  function apply(snap, initial) {
    if (!initial && snap.seq <= lastSeq) return;
    lastSeq = snap.seq;
    render(snap);
    if (snap.app && !initial) showToast(snap.label || snap.app);
    if (snap.key && !initial) {
      let label = snap.label || KEY_LABELS[snap.key] || snap.key;
      if (snap.state && !snap.state.power && snap.key !== 'KEY_POWER') label += ' · TV is off';
      if (snap.key === 'KEY_POWER' && snap.state) label = snap.state.power ? 'Power on' : 'Power off';
      else if (snap.key === 'KEY_POWER' && powerOffOnly()) label = 'Turning the TV off';
      showToast(label);
    }
  }

  // ---------- TV capabilities, Power confirm ----------

  const POWER_CONFIRM_MS = 3000;
  let powerArmTimer = 0;

  function caps() { return (lastSnap && lastSnap.caps) || {}; }
  function powerOffOnly() { return !!caps().powerOffOnly; }

  function disarmPower() {
    clearTimeout(powerArmTimer);
    powerArmTimer = 0;
    el.powerBtn.classList.remove('confirming');
    el.powerLabel.textContent = powerOffOnly() ? 'Turn off TV' : 'Power';
  }

  // TVs that cannot be switched on again over the network need a second tap before they are turned off.
  function confirmPower() {
    if (!powerOffOnly()) return true;
    if (powerArmTimer) { disarmPower(); return true; }
    el.powerBtn.classList.add('confirming');
    el.powerLabel.textContent = 'Tap again to turn off';
    powerArmTimer = setTimeout(disarmPower, POWER_CONFIRM_MS);
    return false;
  }

  function updateCaps(snap) {
    lastSnap = snap;
    const off = powerOffOnly();
    el.powerBtn.setAttribute('aria-label', off ? 'Turn off TV' : 'Power');
    el.powerBtn.title = off ? 'Turn off TV (P, press twice)' : 'Power (P)';
    if (!powerArmTimer) el.powerLabel.textContent = off ? 'Turn off TV' : 'Power';
    if (!off && powerArmTimer) disarmPower();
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
        api.stream((ev) => apply(ev, false), async () => {
          if (token !== connectToken) return;
          setMode('error', 'Reconnecting…');
          try {
            const s = await api.state();
            if (appMode) {
              const info = await api.tvInfo(true).catch(() => null);
              if (info && typeof info.configured === 'boolean') currentTV = info;
            }
            if (token === connectToken) { apply(s, true); updateAppHeader(s); }
          } catch (_) { /* next stream attempt retries */ }
        });
        return;
      } catch (err) {
        if (token !== connectToken) return;
        el.tv.dataset.power = 'off';
        setRemoteEnabled(false);
        if (err.status === 401 || err.status === 403) {
          setMode('error', err.status === 403 ? 'Access denied' : 'Not authorized');
          showMessage(err.status === 403 ? 'Access denied' : 'Sign-in required', err.message);
          return;
        }
        setMode('error', 'API unavailable');
        showMessage('Cannot connect to the TV server', `${err.message} Retrying… Open Settings to change the API URL or switch to the demo TV.`);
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

  el.remote.addEventListener('pointerdown', (e) => {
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
  });

  // Keyboard activation of a focused button (pointer presses are handled above).
  el.remote.addEventListener('click', (e) => {
    if (e.detail !== 0 || Date.now() - lastPointerAt < 1000) return;
    const appBtn = e.target.closest('[data-app]');
    if (appBtn) launchApp(appBtn.dataset.app, null, appBtn);
    const btn = e.target.closest('[data-key]');
    if (btn) press(btn.dataset.key, btn);
  });

  el.remote.addEventListener('contextmenu', (e) => e.preventDefault());

  const KEYMAP = {
    ArrowUp: 'KEY_UP', ArrowDown: 'KEY_DOWN', ArrowLeft: 'KEY_LEFT', ArrowRight: 'KEY_RIGHT',
    Enter: 'KEY_ENTER', Backspace: 'KEY_RETURN', Escape: 'KEY_RETURN',
    '+': 'KEY_VOLUP', '=': 'KEY_VOLUP', '-': 'KEY_VOLDOWN', _: 'KEY_VOLDOWN',
    PageUp: 'KEY_CHUP', PageDown: 'KEY_CHDOWN',
    m: 'KEY_MUTE', p: 'KEY_POWER', s: 'KEY_SOURCE', h: 'KEY_HOME', a: 'KEY_CONTENTS', Tab: 'KEY_MENU',
  };

  document.addEventListener('keydown', (e) => {
    if (el.settings.open || el.searchSheet.open || el.kbSheet.open || el.tvSheet.open || e.ctrlKey || e.metaKey || e.altKey) return;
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
    const btn = el.remote.querySelector(`[data-key="${key}"]`);
    if (btn) {
      btn.classList.add('pressed');
      setTimeout(() => btn.classList.remove('pressed'), 120);
    }
    press(key, btn);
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
        const ok = await launchApp('youtube', { id: v.id, title: v.title }, null);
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
    if (el.tvSheet.open || el.searchSheet.open) return false;
    const btn = el.remote.querySelector(`[data-key="${key}"]`);
    if (btn) {
      btn.classList.add('pressed');
      setTimeout(() => btn.classList.remove('pressed'), 120);
    }
    press(key, btn);
    return true;
  };
  window.rtvBack = () => {
    if (el.searchSheet.open) { el.searchSheet.close(); return true; }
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

  // Keep focused/scrolled-to remote buttons clear of the sticky TV.
  const tvWrap = document.querySelector('.tv-wrap');
  const syncScrollPadding = () => {
    document.documentElement.style.scrollPaddingTop = `${tvWrap.offsetHeight + 8}px`;
  };
  syncScrollPadding();
  if (window.ResizeObserver) new ResizeObserver(syncScrollPadding).observe(tvWrap);
  const syncStuck = () => tvWrap.classList.toggle('stuck', window.scrollY > 0 && tvWrap.getBoundingClientRect().top <= 0);
  window.addEventListener('scroll', syncStuck, { passive: true });
  syncStuck();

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
