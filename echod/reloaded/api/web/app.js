// The configuration page of techo-reloaded. No framework, no outside resources: everything comes
// from the device. Text from outside (openHAB labels, the configuration) is only ever set with
// textContent or as a property, never parsed as HTML.
'use strict';

  // ---- language -------------------------------------------------------------------------------
  // The German text is the key; lang.js has the others' texts (nothing for German). {0}, {1} … are
  // filled with the arguments that follow.
  const texts = (window.LANG && window.LANG.texts) || {};
  function t(s) {
    const args = arguments;
    const text = Object.prototype.hasOwnProperty.call(texts, s) ? texts[s] : s;
    return text.replace(/\{(\d)\}/g, function (m, i) { return args[Number(i) + 1] === undefined ? m : String(args[Number(i) + 1]); });
  }
  // decimal writes a number with the language's decimal sign.
  function decimal(v) { return String(v).replace('.', (window.LANG && window.LANG.decimal) || ','); }

(function () {
  // ---- small helpers ------------------------------------------------------------------------

  function $(id) { return document.getElementById(id); }

  // el makes an element: props.cls, props.text, props.attrs (plain attributes), props.on (events),
  // props.prop (DOM properties such as value or checked); kids are elements or strings.
  function el(tag, props, kids) {
    const e = document.createElement(tag);
    props = props || {};
    if (props.cls) e.className = props.cls;
    if (props.text !== undefined) e.textContent = props.text;
    const attrs = props.attrs || {};
    Object.keys(attrs).forEach(function (k) {
      if (attrs[k] !== undefined && attrs[k] !== null && attrs[k] !== false) e.setAttribute(k, attrs[k] === true ? '' : String(attrs[k]));
    });
    const prop = props.prop || {};
    Object.keys(prop).forEach(function (k) { e[k] = prop[k]; });
    const on = props.on || {};
    Object.keys(on).forEach(function (k) { e.addEventListener(k, on[k]); });
    (kids || []).forEach(function (k) {
      if (k === null || k === undefined || k === false) return;
      e.appendChild(typeof k === 'string' ? document.createTextNode(k) : k);
    });
    return e;
  }

  function clear(node) { while (node.firstChild) node.removeChild(node.firstChild); }
  function show(node, on) { node.hidden = !on; }
  function copy(v) { return JSON.parse(JSON.stringify(v)); }

  function getPath(obj, path) {
    return path.split('.').reduce(function (o, k) { return o === null || o === undefined ? undefined : o[k]; }, obj);
  }
  function setPath(obj, path, v) {
    const ks = path.split('.');
    let o = obj;
    for (let i = 0; i < ks.length - 1; i++) {
      if (o[ks[i]] === null || typeof o[ks[i]] !== 'object') o[ks[i]] = {};
      o = o[ks[i]];
    }
    o[ks[ks.length - 1]] = v;
  }

  // fold makes a search key: lower case, umlauts as their two-letter spelling.
  function fold(s) {
    return String(s || '').toLowerCase().replace(/ä/g, 'ae').replace(/ö/g, 'oe').replace(/ü/g, 'ue').replace(/ß/g, 'ss');
  }

  // parseDur reads a Go duration ("20s", "1m30s", "1h0m0s", "500ms") as whole seconds.
  function parseDur(s) {
    if (typeof s !== 'string') return 0;
    let total = 0;
    const re = /([0-9.]+)(ms|h|m|s)/g;
    let m;
    while ((m = re.exec(s)) !== null) {
      const n = parseFloat(m[1]);
      total += m[2] === 'h' ? n * 3600 : m[2] === 'm' ? n * 60 : m[2] === 's' ? n : n / 1000;
    }
    return Math.round(total);
  }

  // origin is scheme, host and port of an address (default port filled in), or '' if it is none.
  function origin(s) {
    try {
      const u = new URL(String(s || '').trim());
      const port = u.port || (u.protocol === 'http:' ? '80' : u.protocol === 'https:' ? '443' : '');
      return u.protocol + '//' + u.hostname.toLowerCase() + ':' + port;
    } catch (e) {
      return '';
    }
  }

  // ---- talking to the device ----------------------------------------------------------------

  const state = {
    csrf: '',
    cfg: null, // the configuration as last read (secrets empty)
    rev: '',
    secrets: {},
    items: null, // [{name,label,type,writable}] or null when openHAB could not be read
    switches: null, // the Switch items, for the cameras' trigger chooser; null: not read
    itemsByName: {},
    icons: [],
    iconCode: {},
    models: [],
    tiles: [], power: [], radio: [], phrases: [], cameras: [], voice: [],
    origURL: '',
    origMAURL: '',
    origCamHost: {},
    dirty: false,
    busy: false,
    restarting: false,
    reloadAfterLogin: false,
  };

  // call sends a request to the page's own server. Every request but GET carries the CSRF token.
  // The answer is {status, data}; status 0 means the device did not answer.
  async function call(method, path, body) {
    const opt = { method: method, credentials: 'same-origin', cache: 'no-store', headers: {} };
    if (method !== 'GET') opt.headers['X-CSRF-Token'] = state.csrf;
    if (body !== undefined) {
      opt.headers['Content-Type'] = 'application/json';
      opt.body = JSON.stringify(body);
    }
    let r;
    try {
      r = await fetch(path, opt);
    } catch (e) {
      return { status: 0, data: null };
    }
    let data = null;
    try { data = await r.json(); } catch (e) { data = null; }
    return { status: r.status, data: data };
  }

  function errText(r, fallback) {
    if (r.status === 0) return t('Der Show antwortet nicht – ist er eingeschaltet und im WLAN?');
    if (r.status === 429) return t('Zu viele Anfragen – bitte einen Moment warten und es dann noch einmal versuchen.');
    return (r.data && r.data.error) || (fallback ? t(fallback) : '');
  }

  // ---- notices --------------------------------------------------------------------------------

  function notice(text, kind) {
    const n = $('notice');
    n.className = 'banner' + (kind ? ' ' + kind : '');
    n.textContent = text;
    show(n, !!text);
  }

  function saveState(text, kind) {
    const s = $('save-state');
    s.className = 'save-state' + (kind ? ' ' + kind : '');
    s.textContent = text;
  }

  function setDirty(on) {
    state.dirty = on;
    if (state.restarting) return;
    if (on) saveState(t('Ungespeicherte Änderungen'), 'dirty');
    else saveState(t('Alles gespeichert'), '');
  }

  // ---- login ----------------------------------------------------------------------------------

  let tokenMode = false;

  // showLogin shows the login card. A logged-out page asks nothing by itself: every refused
  // request counts against the device's limit of failed attempts.
  function showLogin(msg) {
    if (!$('help').hidden) closeHelp();
    show($('login'), true);
    const er = $('login-error');
    er.textContent = msg || '';
    show(er, !!msg);
    if (!state.cfg) {
      show($('settings'), false);
      show($('savebar'), false);
      show($('logout'), false);
    }
    $('login').scrollIntoView({ block: 'start' });
    (tokenMode ? $('login-token') : $('login-code')).focus();
  }

  $('login-mode').addEventListener('click', function () {
    tokenMode = !tokenMode;
    show($('login-code-field'), !tokenMode);
    show($('login-token-field'), tokenMode);
    $('login-mode').textContent = tokenMode ? t('Mit Code vom Gerät anmelden') : t('Mit API-Token anmelden');
    (tokenMode ? $('login-token') : $('login-code')).focus();
  });

  $('login-form').addEventListener('submit', async function (ev) {
    ev.preventDefault();
    const btn = $('login-submit');
    if (btn.disabled) return;
    const body = tokenMode ? { token: $('login-token').value.trim() } : { code: $('login-code').value.replace(/\s+/g, '') };
    if (!(body.token || body.code)) {
      showLogin(tokenMode ? t('Bitte den API-Token eingeben.') : t('Bitte den sechsstelligen Code vom Gerät eingeben.'));
      return;
    }
    btn.disabled = true;
    const r = await call('POST', '/web/login', body);
    btn.disabled = false;
    $('login-token').value = '';
    if (r.status === 200 && r.data && r.data.csrf) {
      state.csrf = r.data.csrf;
      $('login-code').value = '';
      show($('login'), false);
      if (state.cfg && state.reloadAfterLogin) {
        state.reloadAfterLogin = false;
        await loadConfig();
      } else if (state.cfg) {
        notice(t('Wieder angemeldet – bitte noch einmal „Speichern“ drücken.'), 'good');
      } else {
        await enter();
      }
      return;
    }
    if (r.status === 401) showLogin(t('Der Code stimmt nicht oder ist abgelaufen. Ein Code gilt 5 Minuten und nur einmal – am Gerät das Zahnrad erneut öffnen, dann erscheint ein neuer.'));
    else showLogin(errText(r, 'Anmelden hat nicht geklappt.'));
  });

  $('logout').addEventListener('click', async function () {
    if (state.dirty && !window.confirm(t('Es gibt ungespeicherte Änderungen. Trotzdem abmelden?'))) return;
    await call('POST', '/web/logout');
    document.body.classList.remove('logged-in');
    state.cfg = null;
    state.csrf = '';
    hideToken();
    setDirty(false);
    notice('');
    showLogin('');
  });

  // ---- loading --------------------------------------------------------------------------------

  async function start() {
    const r = await call('GET', '/web/session');
    if (r.status === 200 && r.data && r.data.csrf) {
      state.csrf = r.data.csrf;
      await enter();
      return;
    }
    if (r.status === 401) showLogin('');
    else showLogin(errText(r, 'Die Seite konnte nicht geladen werden.'));
  }

  async function enter() {
    show($('login'), false);
    show($('logout'), true);
    document.body.classList.add('logged-in');
    saveState(t('Lädt …'), '');
    const results = await Promise.all([call('GET', '/web/icons'), call('GET', '/web/models')]);
    if (results[0].status === 200 && Array.isArray(results[0].data)) {
      state.icons = results[0].data;
      state.iconCode = {};
      state.icons.forEach(function (ic) { state.iconCode[ic.name] = ic.code; });
    }
    if (results[1].status === 200 && Array.isArray(results[1].data)) state.models = results[1].data;
    const ok = await loadConfig();
    if (!ok) return;
    show($('settings'), true);
    show($('savebar'), true);
    loadItems(); // in the background: openHAB may be slow
    loadShare();
    loadTranslation();
    loadUpdate();
  }

  // loadConfig reads the configuration and fills the form. It reports whether that worked.
  async function loadConfig() {
    const r = await call('GET', '/web/config');
    if (r.status === 401) { state.cfg = null; showLogin(t('Bitte anmelden.')); return false; }
    if (r.status !== 200 || !r.data || !r.data.config) {
      notice(errText(r, 'Die Einstellungen konnten nicht gelesen werden.'), 'bad');
      saveState('', '');
      return false;
    }
    state.cfg = r.data.config;
    state.rev = r.data.revision || '';
    state.secrets = r.data.secrets || {};
    state.answer = r.data;
    show($('stale'), false);
    clearErrors();
    renderAll(r.data);
    setDirty(false);
    return true;
  }

  async function loadItems() {
    $('items-state').textContent = t('openHAB-Items werden geladen …');
    const r = await call('GET', '/web/items');
    if (r.status === 200 && Array.isArray(r.data)) {
      state.items = r.data;
      state.itemsByName = {};
      r.data.forEach(function (it) { state.itemsByName[it.name] = it; });
      $('items-state').textContent = t('{0} Items in openHAB.', r.data.length);
      show($('manual-add'), false);
      const dl = $('item-names');
      clear(dl);
      const tl = $('text-items');
      clear(tl);
      r.data.forEach(function (it) {
        const o = { prop: { value: it.name, label: it.label || it.name } };
        dl.appendChild(el('option', o));
        if (it.type === 'String') tl.appendChild(el('option', o));
      });
    } else {
      state.items = null;
      $('items-state').textContent = errText(r, 'openHAB ist gerade nicht erreichbar.') + ' ' + t('Item-Namen lassen sich trotzdem von Hand eintragen.');
      show($('manual-add'), true);
    }
    const sw = state.items ? await call('GET', '/web/items?type=Switch') : null;
    state.switches = sw && sw.status === 200 && Array.isArray(sw.data) ? sw.data : null;
    renderTiles();
    renderItemResults();
    renderVoice();
    renderCameras();
  }

  // ---- simple fields ----------------------------------------------------------------------------

  function simpleFields() {
    return Array.prototype.slice.call($('settings').querySelectorAll('[data-kind]'));
  }

  function ensureOption(sel, value, text) {
    for (let i = 0; i < sel.options.length; i++) if (sel.options[i].value === value) return;
    sel.appendChild(el('option', { text: text, prop: { value: value } }));
  }

  // The wake sensitivity: fixed steps, or an own value from the slider. The select always holds the
  // value to save; "Eigener Wert" carries the slider's.
  let cutoffShown = 0.85; // the value last in force, where the slider starts ("Normal" is 0.85)

  function setOwnCutoff(n) {
    $('wake-cutoff-own').value = String(n);
    $('wake-cutoff-own-out').textContent = decimal(n);
    $('wake-cutoff-range').value = String(n);
    cutoffShown = n;
  }

  function setCutoff(v) {
    const sel = $('wake-cutoff'), own = $('wake-cutoff-own');
    const fixed = Array.prototype.find.call(sel.options, function (o) { return o !== own && Number(o.value) === v; });
    if (!fixed) setOwnCutoff(v);
    else if (v > 0) cutoffShown = v;
    else cutoffShown = 0.85;
    (fixed || own).selected = true;
    show($('wake-cutoff-own-field'), !fixed);
  }

  $('wake-cutoff').addEventListener('change', function () {
    const own = $('wake-cutoff-own').selected;
    if (own) setOwnCutoff(cutoffShown);
    else cutoffShown = Number($('wake-cutoff').value) || 0.85;
    show($('wake-cutoff-own-field'), own);
  });
  $('wake-cutoff-range').addEventListener('input', function () { setOwnCutoff(Number($('wake-cutoff-range').value)); });

  const amazonModel = 'vendor_alexa'; // our own "Alexa" and the unit's own Amazon engine together

  function prettyModel(id) {
    if (id === amazonModel) return t('Alexa – zusammen mit Amazons Erkennung (hört mehr)');
    return String(id).split(/[_-]+/).map(function (w) { return w ? w.charAt(0).toUpperCase() + w.slice(1) : w; }).join(' ');
  }

  // renderWakeEngine shows what Amazon's engine does (st: its state, only while it is the saved choice).
  function renderWakeEngine(st) {
    const amazon = $('wake-model').value === amazonModel;
    show($('wake-amazon-hint'), amazon);
    const line = $('wake-engine-state');
    line.className = 'status-line';
    const text = {
      starting: t('Amazons Erkennung startet noch. So lange hört die übliche allein zu.'),
      running: t('Beide Erkennungen laufen.'),
      failed: t('Amazons Erkennung lässt sich nicht starten. Die übliche hört allein zu.')
    }[st] || '';
    if (st === 'running') line.classList.add('ok');
    if (st === 'failed') line.classList.add('bad');
    line.textContent = text;
    show(line, amazon && text !== '');
  }
  $('wake-model').addEventListener('change', function () { renderWakeEngine(state.wakeEngine); });

  function renderSimple(cfg) {
    const wm = $('wake-model');
    clear(wm);
    state.models.forEach(function (m) { wm.appendChild(el('option', { text: prettyModel(m), prop: { value: m } })); });
    const cur = getPath(cfg, 'wake.model');
    if (cur) ensureOption(wm, cur, t('{0} (nicht installiert)', prettyModel(cur)));

    simpleFields().forEach(function (f) {
      const path = f.getAttribute('data-field');
      const kind = f.getAttribute('data-kind');
      const v = getPath(cfg, path);
      switch (kind) {
        case 'bool':
          f.checked = !!v;
          break;
        case 'int':
          if (f.tagName === 'SELECT') ensureOption(f, String(v), String(v));
          f.value = v === undefined || v === null ? '' : String(v);
          break;
        case 'float':
          setCutoff(Number(v) || 0);
          break;
        case 'dur':
          f.value = String(parseDur(v));
          break;
        case 'list':
          f.value = (v || []).join(', ');
          break;
        case 'coord':
          f.value = v === undefined || v === null ? '' : decimal(v);
          break;
        default:
          if (f.tagName === 'SELECT' && v) ensureOption(f, String(v), String(v));
          f.value = v === undefined || v === null ? '' : String(v);
      }
      updateOutput(f);
    });
  }

  function updateOutput(f) {
    const path = f.getAttribute('data-field');
    const out = $('settings').querySelector('output[data-for="' + path + '"]');
    if (out) out.textContent = f.value + (out.getAttribute('data-unit') || '');
  }

  // readSimple writes the simple fields into cfg and adds an error for each that cannot be read.
  function readSimple(cfg, errors) {
    simpleFields().forEach(function (f) {
      const path = f.getAttribute('data-field');
      const kind = f.getAttribute('data-kind');
      const raw = typeof f.value === 'string' ? f.value.trim() : f.value;
      switch (kind) {
        case 'bool':
          setPath(cfg, path, f.checked);
          break;
        case 'int': {
          const n = Number(raw);
          if (raw === '' || !Number.isInteger(n)) errors.push({ field: path, text: t('Bitte eine ganze Zahl eingeben.') });
          else setPath(cfg, path, n);
          break;
        }
        case 'float': {
          const n = Number(raw);
          if (raw === '' || !isFinite(n)) errors.push({ field: path, text: t('Bitte eine Zahl eingeben.') });
          else setPath(cfg, path, n);
          break;
        }
        case 'dur': {
          const n = Number(raw);
          if (raw === '' || !Number.isInteger(n) || n < 1) errors.push({ field: path, text: t('Bitte eine ganze Zahl von Sekunden eingeben (mindestens 1).') });
          else setPath(cfg, path, n + 's');
          break;
        }
        case 'list':
          setPath(cfg, path, raw.split(/[\s,;]+/).filter(function (p) { return p !== ''; }));
          break;
        case 'coord': {
          if (raw === '') { setPath(cfg, path, null); break; }
          const n = Number(raw.replace(',', '.'));
          if (!isFinite(n)) errors.push({ field: path, text: t('Bitte eine Zahl eingeben, z. B. 52,52.') });
          else setPath(cfg, path, n);
          break;
        }
        case 'time':
          if (!/^\d\d:\d\d$/.test(raw)) errors.push({ field: path, text: t('Bitte eine Uhrzeit eingeben.') });
          else setPath(cfg, path, raw);
          break;
        default:
          setPath(cfg, path, raw);
      }
    });
  }

  // ---- secrets ------------------------------------------------------------------------------------

  function renderSecrets() {
    $('settings').querySelectorAll('[data-secret-state]').forEach(function (s) {
      const set = !!state.secrets[s.getAttribute('data-secret-state')];
      s.textContent = set ? t('gesetzt ✓') : t('nicht gesetzt');
      s.classList.toggle('ok', set);
    });
    $('settings').querySelectorAll('input[data-secret]').forEach(function (i) {
      i.value = '';
      i.placeholder = state.secrets[i.getAttribute('data-secret')] ? t('leer lassen = behalten') : t('eintragen');
    });
    checkOpenHABAddress();
    checkMAAddress();
  }

  // checkOpenHABAddress asks for the token again when the address now names another server: the
  // device does not send the stored token to a new server.
  function checkOpenHABAddress() {
    const again = !!state.secrets['openhab.token'] && origin($('openhab-url').value) !== origin(state.origURL);
    const tokenInput = $('settings').querySelector('input[data-secret="openhab.token"]');
    show($('openhab-token-again'), again && tokenInput.value === '');
    tokenInput.closest('.field').classList.toggle('needs-again', again && tokenInput.value === '');
    return again;
  }
  $('openhab-url').addEventListener('input', checkOpenHABAddress);
  $('settings').querySelector('input[data-secret="openhab.token"]').addEventListener('input', checkOpenHABAddress);

  // checkMAAddress asks for the Music Assistant token again when the address now names another
  // server: the device does not send the stored token to a new server.
  function checkMAAddress() {
    const again = !!state.secrets['music_assistant.token'] && $('ma-url').value.trim() !== '' && origin($('ma-url').value) !== origin(state.origMAURL);
    show($('ma-token-again'), again && $('ma-token').value === '');
    $('ma-token').closest('.field').classList.toggle('needs-again', again && $('ma-token').value === '');
    return again;
  }
  $('ma-url').addEventListener('input', checkMAAddress);
  $('ma-token').addEventListener('input', checkMAAddress);

  // checkTimeTreeEmail asks for the TimeTree password again when the e-mail now names another
  // account: the device does not keep the stored password for a new e-mail.
  function checkTimeTreeEmail() {
    const email = $('timetree-email').value.trim();
    const again = !!state.secrets['timetree.password'] && email !== '' && email !== state.origTTEmail;
    show($('timetree-password-again'), again && $('timetree-password').value === '');
    $('timetree-password').closest('.field').classList.toggle('needs-again', again && $('timetree-password').value === '');
    return again;
  }
  $('timetree-email').addEventListener('input', checkTimeTreeEmail);
  $('timetree-password').addEventListener('input', checkTimeTreeEmail);

  function readSecrets(cfg, errors) {
    $('settings').querySelectorAll('input[data-secret]').forEach(function (i) {
      if (i.value !== '') setPath(cfg, i.getAttribute('data-secret'), i.value);
    });
    if (checkOpenHABAddress() && !getPath(cfg, 'openhab.token')) {
      errors.push({ field: 'openhab.token', text: t('Die openHAB-Adresse zeigt auf einen anderen Server – bitte den Token erneut eingeben.') });
    }
    if (checkMAAddress() && !getPath(cfg, 'music_assistant.token')) {
      errors.push({ field: 'music_assistant.token', text: t('Bei einer neuen Adresse den Token bitte neu eingeben.') });
    }
    if (checkTimeTreeEmail() && !getPath(cfg, 'timetree.password') && getPath(cfg, 'timetree.enabled')) {
      errors.push({ field: 'timetree.password', text: t('Bei einer neuen E-Mail-Adresse das Passwort bitte neu eingeben.') });
    }
  }

  // ---- list entries -------------------------------------------------------------------------------

  // entryButtons are ↑, ↓ and ✕ of entry i in list; after a change the list is drawn again.
  function entryButtons(list, i, redraw, name) {
    return [
      el('button', { cls: 'icon-btn', text: '↑', attrs: { type: 'button', title: t('Nach oben'), 'aria-label': t('{0} nach oben', name) }, prop: { disabled: i === 0 },
        on: { click: function () { move(list, i, i - 1); redraw(); setDirty(true); } } }),
      el('button', { cls: 'icon-btn', text: '↓', attrs: { type: 'button', title: t('Nach unten'), 'aria-label': t('{0} nach unten', name) }, prop: { disabled: i === list.length - 1 },
        on: { click: function () { move(list, i, i + 1); redraw(); setDirty(true); } } }),
      el('button', { cls: 'icon-btn danger', text: '✕', attrs: { type: 'button', title: t('Entfernen'), 'aria-label': t('{0} entfernen', name) },
        on: { click: function () { list.splice(i, 1); redraw(); setDirty(true); } } }),
    ];
  }

  function move(list, from, to) {
    if (to < 0 || to >= list.length || from === to) return;
    const x = list.splice(from, 1)[0];
    list.splice(to, 0, x);
  }

  function textField(label, value, field, onInput, opts) {
    opts = opts || {};
    const input = el('input', {
      attrs: { type: opts.type || 'text', 'data-field': field, list: opts.list, placeholder: opts.placeholder, maxlength: opts.maxlength, spellcheck: 'false', inputmode: opts.inputmode },
      prop: { value: value || '' },
      on: { input: function () { onInput(input.value); } },
    });
    return el('label', { cls: 'field' }, [el('span', { cls: 'label', text: label }), input]);
  }

  function selectField(label, value, field, options, onChange) {
    const sel = el('select', { attrs: { 'data-field': field }, on: { change: function () { onChange(sel.value); } } },
      options.map(function (o) { return el('option', { text: o[1], prop: { value: o[0] } }); }));
    if (!options.some(function (o) { return o[0] === value; })) sel.appendChild(el('option', { text: value, prop: { value: value } }));
    sel.value = value;
    return el('label', { cls: 'field' }, [el('span', { cls: 'label', text: label }), sel]);
  }

  function glyph(name) {
    const code = state.iconCode[name];
    return el('i', { cls: 'glyph', text: code ? String.fromCodePoint(code) : '', attrs: { 'aria-hidden': 'true' } });
  }

  // iconField is the icon of an entry: a button that opens the offered icons, "automatisch" first.
  function iconField(value, field, onPick) {
    const wrap = el('div', { cls: 'field' });
    const btn = el('button', { cls: 'icon-pick', attrs: { type: 'button', 'data-field': field } });
    const grid = el('div', { cls: 'icon-grid', attrs: { role: 'listbox', 'aria-label': t('Symbol wählen') } });
    grid.hidden = true;
    function label(v) {
      clear(btn);
      btn.appendChild(glyph(v));
      btn.appendChild(el('span', { text: v ? v : t('automatisch') }));
    }
    function pick(v) {
      value = v;
      onPick(v);
      label(v);
      grid.hidden = true;
      Array.prototype.forEach.call(grid.children, function (b) { b.classList.toggle('chosen', b.getAttribute('data-icon') === v); });
      setDirty(true);
    }
    // The icons are made when the picker first opens: 40 tiles × 60 icons would be a lot of buttons.
    function fill() {
      grid.appendChild(el('button', { text: 'auto', cls: value ? '' : 'chosen', attrs: { type: 'button', title: t('automatisch'), 'data-icon': '', 'aria-label': t('automatisch') },
        on: { click: function () { pick(''); } } }));
      state.icons.forEach(function (ic) {
        grid.appendChild(el('button', { cls: ic.name === value ? 'chosen' : '', attrs: { type: 'button', title: ic.name, 'data-icon': ic.name, 'aria-label': ic.name },
          on: { click: function () { pick(ic.name); } } }, [glyph(ic.name)]));
      });
    }
    btn.addEventListener('click', function () {
      if (!grid.firstChild) fill();
      grid.hidden = !grid.hidden;
    });
    label(value);
    wrap.appendChild(el('span', { cls: 'label', text: t('Symbol') }));
    wrap.appendChild(btn);
    wrap.appendChild(grid);
    return wrap;
  }

  // ---- tiles ----------------------------------------------------------------------------------------

  const kinds = [
    ['', t('automatisch')], ['switch', t('Schalter')], ['dimmer', t('Dimmer')], ['rollershutter', t('Rollladen')], ['number', t('Zahl')],
    ['setpoint', t('Sollwert')], ['contact', t('Kontakt')], ['string', t('Text')], ['scene', t('Szene')],
  ];
  const maxTiles = 40;
  // The entry being dragged: its place and the list it is in (-1, null: none).
  let dragFrom = -1;
  let dragList = null;

  function renderTiles() {
    const ol = $('tiles');
    clear(ol);
    state.tiles.forEach(function (tile, i) {
      const it = state.itemsByName[tile.item];
      const title = tile.label || (it && it.label) || tile.item;
      const li = el('li', { cls: 'entry', attrs: { 'data-field': 'panel.tiles[' + i + ']', 'data-index': i } });
      const handle = dragHandle();
      const sub = tile.item + (state.items && !it ? ' · ' + t('nicht in openHAB gefunden') : '');
      li.appendChild(el('div', { cls: 'entry-head' }, [handle, glyph(tile.icon),
        el('span', { cls: 'name', attrs: { 'data-field': 'panel.tiles[' + i + '].item' } }, [title, el('small', { text: sub })])]
        .concat(entryButtons(state.tiles, i, renderTiles, title))));
      li.appendChild(el('div', { cls: 'grid2' }, [
        textField(t('Name'), tile.label, 'panel.tiles[' + i + '].label', function (v) { tile.label = v; },
          { placeholder: (it && it.label) || t('wie in openHAB'), maxlength: 60 }),
        selectField(t('Art'), tile.kind || '', 'panel.tiles[' + i + '].kind', kinds, function (v) { tile.kind = v; setDirty(true); }),
      ]));
      li.appendChild(iconField(tile.icon || '', 'panel.tiles[' + i + '].icon', function (v) { tile.icon = v; renderTileHead(li, tile); }));
      ol.appendChild(li);
    });
    sortable(ol, state.tiles, renderTiles);
    show($('tiles-empty'), state.tiles.length === 0);
    renderItemResults();
  }

  function renderTileHead(li, tile) {
    const old = li.querySelector('.entry-head .glyph');
    if (old) old.replaceWith(glyph(tile.icon));
  }

  // dragHandle is the grip ☰ an entry is dragged by (see sortable).
  function dragHandle() {
    return el('span', { cls: 'handle', text: '☰', attrs: { title: t('Ziehen zum Verschieben'), 'aria-hidden': 'true' } });
  }

  // sortable lets the entries of ol (one li per element of list, in order) be dragged by their grip
  // to another place in list; after a move the list is drawn again with redraw. An entry is draggable
  // only while the grip is held, so its fields can still be selected.
  function sortable(ol, list, redraw) {
    Array.prototype.forEach.call(ol.children, function (li, i) {
      const handle = li.querySelector('.handle');
      if (!handle) return;
      handle.addEventListener('mousedown', function () { li.draggable = true; });
      handle.addEventListener('mouseup', function () { li.draggable = false; });
      li.addEventListener('dragstart', function (ev) {
        dragFrom = i;
        dragList = list;
        li.classList.add('dragging');
        ev.dataTransfer.effectAllowed = 'move';
        ev.dataTransfer.setData('text/plain', String(i));
      });
      li.addEventListener('dragend', function () { li.draggable = false; li.classList.remove('dragging'); dropMarks(ol); dragFrom = -1; dragList = null; });
      li.addEventListener('dragover', function (ev) {
        if (dragFrom < 0 || dragList !== list) return;
        ev.preventDefault();
        dropMarks(ol);
        li.classList.add(dropsBefore(ol, li, ev) ? 'drop-before' : 'drop-after');
      });
      li.addEventListener('drop', function (ev) {
        if (dragFrom < 0 || dragList !== list) return;
        ev.preventDefault();
        let to = dropsBefore(ol, li, ev) ? i : i + 1;
        if (dragFrom < to) to--;
        const from = dragFrom;
        dragFrom = -1;
        dragList = null;
        if (from !== to) { move(list, from, to); setDirty(true); }
        redraw();
      });
    });
  }

  // dropsBefore reports whether a drop at the pointer goes before li: by the left and right half when
  // the entries of ol stand side by side (wide screens), else by the upper and lower half.
  function dropsBefore(ol, li, ev) {
    const r = li.getBoundingClientRect();
    const cols = window.getComputedStyle(ol).gridTemplateColumns || 'none';
    if (cols !== 'none' && cols.trim().split(/\s+/).length > 1) return ev.clientX < r.left + r.width / 2;
    return ev.clientY < r.top + r.height / 2;
  }

  function dropMarks(ol) {
    ol.querySelectorAll('.drop-before, .drop-after').forEach(function (e) { e.classList.remove('drop-before', 'drop-after'); });
  }

  function addTile(name) {
    name = String(name || '').trim();
    if (!name) return;
    if (state.tiles.length >= maxTiles) { notice(t('Höchstens 40 Kacheln sind möglich.'), 'bad'); return; }
    state.tiles.push({ item: name, label: '', icon: '', kind: '' });
    renderTiles();
    setDirty(true);
    const last = $('tiles').lastElementChild;
    if (last) last.scrollIntoView({ block: 'nearest' });
  }

  function matches(it, q) {
    return fold(it.name).indexOf(q) >= 0 || fold(it.label).indexOf(q) >= 0;
  }

  function renderItemResults() {
    const ul = $('item-results');
    clear(ul);
    const q = fold($('item-search').value.trim());
    if (!q || !state.items) return;
    const found = state.items.filter(function (it) { return matches(it, q); });
    const onPanel = {};
    state.tiles.forEach(function (t) { onPanel[t.item] = true; });
    found.slice(0, 30).forEach(function (it) {
      ul.appendChild(el('li', {}, [
        el('span', { cls: 'what' }, [el('b', { text: it.label || it.name }), el('small', { text: it.name + ' · ' + it.type + (onPanel[it.name] ? ' · ' + t('schon im Bedienfeld') : '') })]),
        el('button', { cls: 'btn small', text: '+ Kachel', attrs: { type: 'button' }, prop: { disabled: state.tiles.length >= maxTiles },
          on: { click: function () { addTile(it.name); } } }),
      ]));
    });
    if (found.length > 30) ul.appendChild(el('li', { cls: 'more', text: t('… und {0} weitere – genauer suchen.', found.length - 30) }));
    if (found.length === 0) ul.appendChild(el('li', { cls: 'more', text: t('Kein Item gefunden.') }));
  }

  $('item-search').addEventListener('input', renderItemResults);
  $('manual-add-btn').addEventListener('click', function () { addTile($('manual-item').value); $('manual-item').value = ''; });

  // ---- power pills ----------------------------------------------------------------------------------

  function renderPower() {
    const ol = $('power');
    clear(ol);
    state.power.forEach(function (p, i) {
      const name = p.label || p.item || t('Strom-Anzeige {0}', i + 1);
      const li = el('li', { cls: 'entry', attrs: { 'data-field': 'panel.power[' + i + ']' } });
      li.appendChild(el('div', { cls: 'entry-head' }, [glyph(p.icon), el('span', { cls: 'name', text: name })].concat(entryButtons(state.power, i, renderPower, name))));
      li.appendChild(el('div', { cls: 'grid2' }, [
        textField(t('Item'), p.item, 'panel.power[' + i + '].item', function (v) { p.item = v; }, { list: 'item-names', placeholder: t('z. B. Solar_Leistung') }),
        textField(t('Name'), p.label, 'panel.power[' + i + '].label', function (v) { p.label = v; }, { placeholder: t('z. B. Solar'), maxlength: 30 }),
      ]));
      li.appendChild(iconField(p.icon || '', 'panel.power[' + i + '].icon', function (v) {
        p.icon = v;
        const g = li.querySelector('.entry-head .glyph');
        if (g) g.replaceWith(glyph(v));
      }));
      ol.appendChild(li);
    });
    $('power-add').disabled = state.power.length >= 3;
  }
  $('power-add').addEventListener('click', function () {
    if (state.power.length >= 3) return;
    state.power.push({ item: '', label: '', icon: '' });
    renderPower();
    setDirty(true);
  });

  // ---- radio, phrases -----------------------------------------------------------------------------

  // initials stand for a station without a logo: the first letters of the first two words, or the
  // first two letters of a single word, in capitals ("SWR3" → "SW", "89.0 RTL" → "8R"); "?" for none.
  function initials(name) {
    const words = String(name || '').trim().split(/\s+/).filter(Boolean);
    if (words.length === 0) return '?';
    const s = words.length > 1 ? Array.from(words[0])[0] + Array.from(words[1])[0] : Array.from(words[0]).slice(0, 2).join('');
    return s.toUpperCase();
  }

  // logoEl is a station's logo, px square (36 or 40), fetched through the Show (never from the internet
  // by the browser); without an address, or when the Show has none, a glass box with the initials.
  function logoEl(url, name, px) {
    const box = el('span', { cls: 'logo px' + px, attrs: { 'aria-hidden': 'true' } });
    function letters() {
      clear(box);
      box.classList.add('none');
      box.textContent = initials(name);
    }
    url = String(url || '').trim();
    if (!url) {
      letters();
      return box;
    }
    const img = el('img', { attrs: { alt: '', width: px, height: px, decoding: 'async' } });
    img.addEventListener('error', letters);
    img.src = '/web/radio/logo?u=' + encodeURIComponent(url);
    box.appendChild(img);
    return box;
  }

  function isFavorite(url) {
    url = String(url || '').trim();
    return state.radio.some(function (s) { return String(s.url || '').trim() === url; });
  }

  function addStation(name, url, logo) {
    state.radio.push({ name: name, url: url, logo: logo || '' });
    renderRadio();
    setDirty(true);
    const last = $('radio').lastElementChild;
    if (last) last.scrollIntoView({ block: 'nearest' });
  }

  function renderRadio() {
    const ol = $('radio');
    clear(ol);
    state.radio.forEach(function (st, i) {
      const name = st.name || t('Sender {0}', i + 1);
      const li = el('li', { cls: 'entry station', attrs: { 'data-field': 'radio.favorites[' + i + ']', 'data-index': i } });
      const title = el('b', { text: name });
      let logo = logoEl(st.logo, name, 40);
      li.appendChild(el('div', { cls: 'entry-head' }, [dragHandle(), el('span', { cls: 'num', text: String(i + 1) }), logo,
        el('span', { cls: 'name' }, [title, el('small', { text: i < 6 ? t('Taste {0}', i + 1) : t('nur per Sprache') })])]
        .concat(entryButtons(state.radio, i, renderRadio, name))));
      const logoField = textField(t('Logo-Adresse'), st.logo, 'radio.favorites[' + i + '].logo', function (v) { st.logo = v; }, { type: 'url', placeholder: 'leer: Anfangsbuchstaben' });
      // The logo is asked for again only when the field is left, not at every key.
      logoField.querySelector('input').addEventListener('change', function () {
        const fresh = logoEl(st.logo, st.name || name, 40);
        logo.replaceWith(fresh);
        logo = fresh;
      });
      li.appendChild(el('details', { cls: 'advanced edit' }, [
        el('summary', { text: t('Bearbeiten') }),
        textField(t('Name'), st.name, 'radio.favorites[' + i + '].name', function (v) { st.name = v; title.textContent = v || t('Sender {0}', i + 1); }, { maxlength: 60 }),
        textField(t('Stream-Adresse'), st.url, 'radio.favorites[' + i + '].url', function (v) { st.url = v; }, { type: 'url' }),
        logoField,
      ]));
      ol.appendChild(li);
    });
    sortable(ol, state.radio, renderRadio);
    show($('radio-empty'), state.radio.length === 0);
    renderRadioResults();
  }

  // ---- station search: Radio-Browser through the Show ----------------------------------------------

  // radioFind is the search as the owner types: the hits of the last answer (null: nothing to show),
  // or a line of text instead (no hits, an error); seq numbers the inputs, so only the answer to the
  // last one is shown; abort stops the request still running, timer the one about to start.
  const radioFind = { hits: null, line: '', seq: 0, abort: null, timer: 0 };

  function radioInput() {
    clearTimeout(radioFind.timer);
    if (radioFind.abort) radioFind.abort.abort();
    radioFind.abort = null;
    const seq = ++radioFind.seq;
    const q = $('radio-search').value.trim();
    radioFind.hits = null;
    radioFind.line = '';
    if (Array.from(q).length < 2) {
      renderRadioResults();
      return;
    }
    radioFind.timer = setTimeout(function () { searchRadio(q, seq); }, 300);
  }

  async function searchRadio(q, seq) {
    const ctl = new AbortController();
    radioFind.abort = ctl;
    let status = 0;
    let data = null;
    try {
      const r = await fetch('/web/radio/search?q=' + encodeURIComponent(q), { credentials: 'same-origin', cache: 'no-store', signal: ctl.signal });
      status = r.status;
      try { data = await r.json(); } catch (e) { data = null; }
    } catch (e) {
      status = 0;
    }
    if (seq !== radioFind.seq || ctl.signal.aborted) return;
    radioFind.abort = null;
    if (status === 200 && data && Array.isArray(data.hits)) {
      radioFind.hits = data.hits;
      radioFind.line = data.hits.length ? '' : t('Kein Sender gefunden.');
    } else {
      radioFind.hits = [];
      radioFind.line = status === 0 ? errText({ status: 0 }) : (data && data.error) || errText({ status: status, data: data }, 'Die Suche hat nicht geklappt.');
    }
    renderRadioResults();
  }

  // hitLine is "Land · Musikrichtung · FORMAT Bitrate kbit/s", without the parts Radio-Browser left empty.
  function hitLine(h) {
    const codec = String(h.codec || '').trim().toUpperCase();
    const rate = Number(h.bitrate) > 0 ? h.bitrate + ' kbit/s' : '';
    return [String(h.country || '').trim(), String(h.tags || '').trim(), [codec, rate].filter(Boolean).join(' ')]
      .filter(Boolean).join(' · ');
  }

  // renderRadioResults draws the hits; all their text is Radio-Browser's and set only as text.
  function renderRadioResults() {
    const ul = $('radio-results');
    clear(ul);
    (radioFind.hits || []).forEach(function (h) {
      const name = String(h.name || '').trim();
      const url = String(h.url || '').trim();
      const known = isFavorite(url);
      ul.appendChild(el('li', {}, [
        logoEl(h.logo, name, 36),
        el('span', { cls: 'what' }, [el('b', { text: name }), el('small', { text: hitLine(h) })]),
        el('button', { cls: 'btn small', text: known ? t('Schon Favorit') : t('Hinzufügen'), attrs: { type: 'button', 'aria-label': t(known ? 'Schon Favorit: {0}' : 'Hinzufügen: {0}', name) }, prop: { disabled: known || !url },
          on: { click: function () { addStation(name, url, String(h.logo || '').trim()); } } }),
      ]));
    });
    if (radioFind.line) ul.appendChild(el('li', { cls: 'more', text: radioFind.line }));
  }

  $('radio-search').addEventListener('input', radioInput);
  $('radio-search').addEventListener('keydown', function (ev) {
    if (ev.key === 'Escape') {
      ev.preventDefault();
      $('radio-search').value = '';
      radioInput();
    } else if (ev.key === 'Enter') {
      ev.preventDefault();
    }
  });

  $('radio-manual-add').addEventListener('click', function () {
    const n = $('radio-manual-name');
    const u = $('radio-manual-url');
    const name = n.value.trim();
    const url = u.value.trim();
    n.classList.toggle('invalid', !name);
    u.classList.toggle('invalid', !url);
    if (!name) { n.focus(); return; }
    if (!url) { u.focus(); return; }
    n.value = '';
    u.value = '';
    addStation(name, url, '');
  });
  ['radio-manual-name', 'radio-manual-url'].forEach(function (id) {
    $(id).addEventListener('input', function () { $(id).classList.remove('invalid'); });
  });

  function renderPhrases() {
    const ol = $('phrases');
    clear(ol);
    state.phrases.forEach(function (p, i) {
      const input = el('input', { attrs: { type: 'text', 'data-field': 'announce.phrases[' + i + ']', maxlength: 200 }, prop: { value: p },
        on: { input: function () { state.phrases[i] = input.value; } } });
      ol.appendChild(el('li', { cls: 'entry' }, [el('div', { cls: 'row' }, [input].concat(entryButtons(state.phrases, i, renderPhrases, t('Satz {0}', i + 1)).slice(2)))]));
    });
  }
  $('phrase-add').addEventListener('click', function () {
    state.phrases.push('');
    renderPhrases();
    setDirty(true);
    const inputs = $('phrases').querySelectorAll('input');
    if (inputs.length) inputs[inputs.length - 1].focus();
  });

  // ---- cameras --------------------------------------------------------------------------------------

  function renderCameras() {
    const ol = $('cameras');
    clear(ol);
    state.cameras.forEach(function (c, i) {
      const base = 'cameras.' + c.name;
      const secret = base + '.password';
      const set = !!state.secrets[secret];
      const li = el('li', { cls: 'entry', attrs: { 'data-field': base } });
      const remove = el('button', { cls: 'icon-btn danger', text: '✕', attrs: { type: 'button', title: t('Kamera entfernen'), 'aria-label': t('Kamera {0} entfernen', c.name) },
        on: { click: function () {
          if (!window.confirm(t('Kamera „{0}“ entfernen? Das gespeicherte Passwort der Kamera wird beim Speichern gelöscht.', c.name))) return;
          state.cameras.splice(i, 1);
          renderCameras();
          setDirty(true);
        } } });
      li.appendChild(el('div', { cls: 'entry-head' }, [el('span', { cls: 'name', text: c.name }), remove]));
      const again = el('span', { cls: 'hint warn-text', text: t('Die Adresse wurde geändert – bitte das Passwort hier erneut eingeben.') });
      const pw = el('input', { attrs: { type: 'password', 'data-field': secret, autocomplete: 'new-password', spellcheck: 'false',
        placeholder: set ? t('leer lassen = behalten') : t('eintragen') }, prop: { value: c.password || '' } });
      const pwField = el('label', { cls: 'field secret' }, [
        el('span', { cls: 'label' }, [t('Passwort') + ' ', el('span', { cls: 'state' + (set ? ' ok' : ''), text: set ? t('gesetzt ✓') : t('nicht gesetzt') })]), pw, again]);
      function checkHost() {
        const need = set && c.host.trim().toLowerCase() !== (state.origCamHost[c.name] || '').trim().toLowerCase() && pw.value === '';
        again.hidden = !need;
        pwField.classList.toggle('needs-again', need);
      }
      pw.addEventListener('input', function () { c.password = pw.value; checkHost(); });
      li.appendChild(el('div', { cls: 'grid2' }, [
        textField(t('Adresse (nur Rechnername oder IP)'), c.host, base + '.host', function (v) { c.host = v; checkHost(); }),
        textField(t('Benutzer'), c.user, base + '.user', function (v) { c.user = v; }),
      ]));
      li.appendChild(pwField);
      li.appendChild(el('div', { cls: 'grid2' }, [
        selectField(t('Bild'), c.stream || 'main', base + '.stream', [['main', t('Hauptstream (scharf)')], ['sub', t('Unterstream (schneller)')]], function (v) { c.stream = v; setDirty(true); }),
        textField(t('Anzeigedauer in Sekunden'), String(c.seconds), base + '.view_seconds', function (v) { c.seconds = v; }, { type: 'number', inputmode: 'numeric' }),
      ]));
      li.appendChild(triggerField(c, base + '.trigger_item'));
      checkHost();
      ol.appendChild(li);
    });
  }

  // triggerField chooses a camera's optional trigger item among openHAB's Switch items (search by
  // name or label), or none. Without openHAB a name can be taken over as typed.
  function triggerField(c, field) {
    const current = el('div', { cls: 'chips' });
    const search = el('input', { attrs: { type: 'search', placeholder: t('Schalter suchen: Name oder Bezeichnung'), spellcheck: 'false', 'aria-label': t('Auslöse-Item für {0} suchen', c.name) } });
    const results = el('ul', { cls: 'list results' });
    function pick(name) {
      c.trigger = name;
      search.value = '';
      drawCurrent();
      drawResults();
      setDirty(true);
    }
    function drawCurrent() {
      clear(current);
      if (!c.trigger) {
        current.appendChild(el('span', { cls: 'hint', text: t('Keins – die Kamera erscheint nur, wenn openHAB sie über die Schnittstelle zeigt.') }));
        return;
      }
      const it = state.itemsByName[c.trigger];
      current.appendChild(el('span', { cls: 'chip' }, [
        el('span', { text: it && it.label ? it.label + ' · ' + c.trigger : c.trigger }),
        el('button', { text: '✕', attrs: { type: 'button', title: t('Keins'), 'aria-label': t('Auslöse-Item entfernen (keins)') }, on: { click: function () { pick(''); } } }),
      ]));
    }
    function drawResults() {
      clear(results);
      const q = fold(search.value.trim());
      if (!q) return;
      if (!state.switches) {
        const typed = search.value.trim();
        results.appendChild(el('li', {}, [
          el('span', { cls: 'what' }, [el('b', { text: t('openHAB nicht erreichbar') }), el('small', { text: t('Den Item-Namen genau so übernehmen? Geprüft wird er, sobald openHAB erreichbar ist.') })]),
          el('button', { cls: 'btn small', text: t('Übernehmen'), attrs: { type: 'button' }, prop: { disabled: !/^[A-Za-z_][A-Za-z0-9_]*$/.test(typed) },
            on: { click: function () { pick(typed); } } }),
        ]));
        return;
      }
      const found = state.switches.filter(function (it) { return matches(it, q); });
      found.slice(0, 30).forEach(function (it) {
        results.appendChild(el('li', {}, [
          el('span', { cls: 'what' }, [el('b', { text: it.label || it.name }), el('small', { text: it.name + ' · ' + it.type })]),
          el('button', { cls: 'btn small', text: it.name === c.trigger ? t('Gewählt') : t('Wählen'), attrs: { type: 'button' }, prop: { disabled: it.name === c.trigger },
            on: { click: function () { pick(it.name); } } }),
        ]));
      });
      if (found.length > 30) results.appendChild(el('li', { cls: 'more', text: t('… und {0} weitere – genauer suchen.', found.length - 30) }));
      if (found.length === 0) results.appendChild(el('li', { cls: 'more', text: t('Kein Schalter gefunden.') }));
    }
    search.addEventListener('input', drawResults);
    drawCurrent();
    return el('div', { cls: 'field', attrs: { 'data-field': field } }, [
      el('span', { cls: 'label', text: t('Auslöse-Item (optional)') }),
      current,
      search,
      results,
      el('span', { cls: 'hint', text: t('Nur Schalter (Switch). Der Show liest das Item nur und schaltet es nie selbst.') }),
    ]);
  }

  $('camera-add').addEventListener('click', function () {
    const name = $('camera-new-name').value.trim();
    const er = $('camera-add-error');
    let msg = '';
    if (!/^[a-z0-9_-]{1,40}$/.test(name)) msg = t('Bitte einen Namen aus Kleinbuchstaben, Ziffern, - und _ eingeben, z. B. haustuer.');
    else if (state.cameras.some(function (c) { return c.name === name; })) msg = t('Eine Kamera mit diesem Namen gibt es schon.');
    er.textContent = msg;
    er.hidden = !msg;
    if (msg) return;
    state.cameras.push({ name: name, host: '', user: '', password: '', stream: 'main', seconds: '60', trigger: '' });
    $('camera-new-name').value = '';
    renderCameras();
    setDirty(true);
  });

  // ---- voice items ----------------------------------------------------------------------------------

  function renderVoice() {
    const box = $('voice-chosen');
    clear(box);
    if (state.voice.length === 0) box.appendChild(el('span', { cls: 'hint', text: t('Keine Auswahl – die Sprache darf alle Items, die openHAB freigibt.') }));
    state.voice.forEach(function (name, i) {
      const it = state.itemsByName[name];
      box.appendChild(el('span', { cls: 'chip' }, [
        el('span', { text: it && it.label ? it.label : name }),
        el('button', { text: '✕', attrs: { type: 'button', title: t('Entfernen'), 'aria-label': t('{0} entfernen', name) },
          on: { click: function () { state.voice.splice(i, 1); renderVoice(); setDirty(true); } } }),
      ]));
    });
    renderVoiceResults();
  }

  function renderVoiceResults() {
    const ul = $('voice-results');
    clear(ul);
    const q = fold($('voice-search').value.trim());
    if (!q) return;
    if (!state.items) {
      ul.appendChild(el('li', {}, [
        el('span', { cls: 'what' }, [el('b', { text: t('openHAB nicht erreichbar') }), el('small', { text: t('Den Item-Namen genau so übernehmen?') })]),
        el('button', { cls: 'btn small', text: t('Übernehmen'), attrs: { type: 'button' }, on: { click: function () { toggleVoice($('voice-search').value.trim()); } } }),
      ]));
      return;
    }
    const found = state.items.filter(function (it) { return matches(it, q); });
    found.slice(0, 30).forEach(function (it) {
      const chosen = state.voice.indexOf(it.name) >= 0;
      ul.appendChild(el('li', {}, [
        el('span', { cls: 'what' }, [el('b', { text: it.label || it.name }), el('small', { text: it.name + ' · ' + it.type })]),
        el('button', { cls: 'btn small', text: chosen ? t('Entfernen') : t('Freigeben'), attrs: { type: 'button', 'aria-pressed': chosen ? 'true' : 'false' },
          on: { click: function () { toggleVoice(it.name); } } }),
      ]));
    });
    if (found.length > 30) ul.appendChild(el('li', { cls: 'more', text: t('… und {0} weitere – genauer suchen.', found.length - 30) }));
    if (found.length === 0) ul.appendChild(el('li', { cls: 'more', text: t('Kein Item gefunden.') }));
  }

  function toggleVoice(name) {
    if (!/^[A-Za-z_][A-Za-z0-9_]*$/.test(name)) return;
    const i = state.voice.indexOf(name);
    if (i >= 0) state.voice.splice(i, 1);
    else state.voice.push(name);
    renderVoice();
    setDirty(true);
  }
  $('voice-search').addEventListener('input', renderVoiceResults);

  // ---- Music Assistant, AirPlay ---------------------------------------------------------------------

  // renderAirPlay shows the receiver's state (st may be missing) and offers the classic mode only
  // where the Show has it (a mode set before stays shown).
  function renderAirPlay(st) {
    const mode = $('airplay-mode');
    const classic = Array.prototype.filter.call(mode.options, function (o) { return o.value === 'classic'; })[0];
    const ok = !st || st.classic_available || mode.value === 'classic';
    if (classic) classic.disabled = !ok;
    show($('airplay-mode-hint'), !!st && !ok);
    const line = $('airplay-state');
    line.className = 'status-line';
    if (!st) { show(line, false); return; }
    let text;
    if (!st.enabled) text = t('AirPlay ist aus.');
    else if (st.running) { text = t(st.mode === 'classic' ? 'AirPlay läuft (klassisch).' : 'AirPlay läuft (AirPlay 2).'); line.classList.add('ok'); }
    else { text = st.error || t('AirPlay läuft gerade nicht.'); line.classList.add('bad'); }
    line.textContent = text;
    show(line, true);
  }

  // hhmm is the local time of an RFC 3339 time as HH:MM ("" if it is none).
  function hhmm(s) {
    const d = s ? new Date(s) : null;
    if (!d || isNaN(d.getTime())) return '';
    return ('0' + d.getHours()).slice(-2) + ':' + ('0' + d.getMinutes()).slice(-2);
  }

  // renderNearest lists the other devices found when the page was loaded.
  function renderNearest(found) {
    const line = $('nearest-found');
    line.className = 'status-line';
    if (!$('nearest-discover').checked) { show(line, false); return; }
    const names = (found || []).map(function (p) { return p.name + ' (' + p.address + ')'; });
    line.textContent = names.length ? t('Gefunden: {0}', names.join(', ')) : t('Bisher kein anderes Gerät gefunden.');
    if (names.length) line.classList.add('ok');
    show(line, true);
  }

  // renderTimeTree shows the TimeTree link's state (st is read when the page loads; it may be missing).
  function renderTimeTree(st) {
    const line = $('timetree-status');
    line.className = 'status-line';
    if (!st) { show(line, false); return; }
    const at = hhmm(st.synced);
    let text;
    if (!st.available) text = t('aus');
    else if (st.error) { text = st.error + (at ? ' – ' + t('Stand {0}', at) : ''); line.classList.add('bad'); }
    else if (!st.connected) text = t('wartet auf ersten Abgleich') + (at ? ' – ' + t('Stand {0}', at) : '');
    else {
      text = at ? t('verbunden, {0} Kalender, zuletzt abgeglichen {1}', st.calendars, at) : t('verbunden, {0} Kalender', st.calendars);
      line.classList.add('ok');
    }
    line.textContent = text;
    show(line, true);
  }

  // The connection test: the form's address, token and player (empty ones stand for the saved ones).
  $('ma-test').addEventListener('click', async function () {
    const out = $('ma-test-result');
    const btn = $('ma-test');
    btn.disabled = true;
    out.className = 'test-result';
    out.textContent = t('Teste …');
    show(out, true);
    const r = await call('POST', '/web/ma/test', { url: $('ma-url').value.trim(), token: $('ma-token').value, player: $('ma-player').value.trim() });
    btn.disabled = false;
    if (r.status === 200 && r.data && r.data.sentence) {
      out.textContent = r.data.sentence;
      out.classList.add(r.data.ok ? (r.data.player_found ? 'good' : 'warn') : 'bad');
    } else if (r.status === 401) {
      show(out, false);
      showLogin(t('Die Anmeldung ist abgelaufen. Deine Eingaben bleiben erhalten.'));
    } else {
      out.textContent = r.status === 404 ? t('Der Verbindungstest ist auf diesem Gerät nicht verfügbar.') : errText(r, 'Der Test hat nicht geklappt.');
      out.classList.add('bad');
    }
  });

  // ---- Music Assistant's groups ------------------------------------------------------------------------
  // They live in Music Assistant, not in this device's settings: every change is sent at once.

  const maG = { speakers: [], groups: [], edit: null, busy: false }; // edit: the group being changed (id "" is a new one)

  function maNote(text, cls) {
    const n = $('ma-groups-note');
    n.className = 'test-result' + (cls ? ' ' + cls : '');
    n.textContent = text;
    show(n, text !== '');
  }

  // maTake takes an answer of the group routes; false: an error, which is shown.
  function maTake(r, what) {
    if (r.status === 200 && r.data && Array.isArray(r.data.groups) && Array.isArray(r.data.speakers)) {
      maG.speakers = r.data.speakers;
      maG.groups = r.data.groups;
      return true;
    }
    if (r.status === 401) {
      maNote('');
      showLogin(t('Die Anmeldung ist abgelaufen. Deine Eingaben bleiben erhalten.'));
    } else {
      maNote(errText(r, what), r.status === 404 ? 'warn' : 'bad');
    }
    return false;
  }

  async function loadGroups() {
    if (maG.busy) return;
    maG.busy = true;
    maNote(t('Lädt …'));
    const r = await call('GET', '/web/ma/groups');
    maG.busy = false;
    maG.edit = null;
    if (maTake(r, t('Die Gruppen konnten nicht geladen werden.'))) maNote('');
    else { maG.speakers = []; maG.groups = []; }
    renderGroups();
  }

  async function changeGroup(body, done) {
    if (maG.busy) return;
    maG.busy = true;
    renderGroups();
    maNote(t('Wird geändert …'));
    const r = await call('POST', '/web/ma/group', body);
    maG.busy = false;
    if (maTake(r, t('Die Änderung hat nicht geklappt.'))) {
      maG.edit = null;
      maNote(done, 'good');
    }
    renderGroups();
  }

  function maSpeaker(id) { return maG.speakers.find(function (s) { return s.id === id; }); }

  // maFits: the speaker plays in step with all chosen ones. One that is off tells nothing.
  function maFits(s, members) {
    return members.every(function (id) {
      const o = maSpeaker(id);
      return id === s.id || !o || !o.available || !s.available || s.fits.indexOf(id) >= 0 || o.fits.indexOf(s.id) >= 0;
    });
  }

  function groupForm(g) {
    const save = el('button', { cls: 'btn primary', text: g.id ? t('Übernehmen') : t('Anlegen'), attrs: { type: 'button' }, on: { click: function () {
      const name = g.name.trim();
      if (!name) { maNote(t('Bitte einen Namen eingeben.'), 'bad'); return; }
      changeGroup({ action: g.id ? 'change' : 'create', id: g.id, name: name, members: g.members }, g.id ? t('Die Gruppe ist geändert.') : t('Die Gruppe ist angelegt.'));
    } } });
    const boxes = [];
    function refresh() {
      boxes.forEach(function (b) {
        b.input.disabled = maG.busy || (!b.input.checked && !maFits(b.s, g.members));
        b.row.classList.toggle('off', b.input.disabled);
      });
      save.disabled = maG.busy || g.members.length < 2;
    }
    maG.speakers.forEach(function (s) {
      const input = el('input', { cls: 'switch', attrs: { type: 'checkbox', 'data-local': true }, prop: { checked: g.members.indexOf(s.id) >= 0 }, on: { change: function () {
        g.members = input.checked ? g.members.concat([s.id]) : g.members.filter(function (id) { return id !== s.id; });
        refresh();
      } } });
      const row = el('label', { cls: 'switch-row' }, [el('span', { cls: 'label', text: s.available ? s.name : t('{0} (nicht erreichbar)', s.name) }), input]);
      boxes.push({ s: s, input: input, row: row });
    });
    const name = el('input', { attrs: { type: 'text', maxlength: 40, spellcheck: 'false', placeholder: t('z. B. Erdgeschoss'), 'data-local': true }, prop: { value: g.name },
      on: { input: function () { g.name = name.value; } } });
    refresh();
    return el('li', { cls: 'entry ma-edit' }, [
      el('label', { cls: 'field' }, [el('span', { cls: 'label', text: t('Name der Gruppe') }), name]),
      el('div', {}, boxes.map(function (b) { return b.row; })),
      el('p', { cls: 'hint', text: t('Mindestens zwei. Ausgegraute Lautsprecher können mit den gewählten nicht im Takt spielen.') }),
      el('div', { cls: 'row' }, [save, el('button', { cls: 'btn', text: t('Abbrechen'), attrs: { type: 'button' }, prop: { disabled: maG.busy }, on: { click: function () { maG.edit = null; maNote(''); renderGroups(); } } })]),
    ]);
  }

  function groupEntry(g) {
    const names = g.members.map(function (id) { const s = maSpeaker(id); return s ? s.name : 'unbekannt'; });
    return el('li', { cls: 'entry' }, [
      el('div', { cls: 'entry-head' }, [el('span', { cls: 'name' }, [el('span', { text: g.playing ? t('{0} – spielt gerade', g.name) : g.name }), el('small', { text: names.join(', ') || t('keine Lautsprecher') })])]),
      el('div', { cls: 'row' }, [
        el('button', { cls: 'btn small', text: t('Ändern'), attrs: { type: 'button', 'aria-label': t('{0} ändern', g.name) }, prop: { disabled: maG.busy }, on: { click: function () {
          maG.edit = { id: g.id, name: g.name, members: g.members.slice() };
          maNote('');
          renderGroups();
        } } }),
        el('button', { cls: 'btn small', text: t('Löschen'), attrs: { type: 'button', 'aria-label': t('{0} löschen', g.name) }, prop: { disabled: maG.busy }, on: { click: function () {
          if (!window.confirm(t('Die Gruppe „{0}“ in Music Assistant löschen? Die Lautsprecher selbst bleiben.', g.name))) return;
          changeGroup({ action: 'remove', id: g.id }, t('Die Gruppe ist gelöscht.'));
        } } }),
      ]),
    ]);
  }

  function renderGroups() {
    const ul = $('ma-groups');
    clear(ul);
    maG.groups.forEach(function (g) { ul.appendChild(maG.edit && maG.edit.id === g.id ? groupForm(maG.edit) : groupEntry(g)); });
    if (maG.edit && !maG.edit.id) ul.appendChild(groupForm(maG.edit));
    show($('ma-group-new'), !maG.edit && maG.speakers.length > 1);
    $('ma-group-new').disabled = $('ma-groups-reload').disabled = maG.busy;
  }

  $('ma-group-new').addEventListener('click', function () { maG.edit = { id: '', name: '', members: [] }; maNote(''); renderGroups(); });
  $('ma-groups-reload').addEventListener('click', loadGroups);
  $('card-ma-groups').addEventListener('toggle', function () { if ($('card-ma-groups').open) loadGroups(); });

  // ---- whole form -----------------------------------------------------------------------------------

  function renderAll(answer) {
    const cfg = state.cfg;
    renderLanguages(answer.languages);
    const panel = cfg.panel || {};
    state.tiles = copy(panel.tiles || []);
    state.power = copy(panel.power || []);
    state.radio = copy((cfg.radio && cfg.radio.favorites) || []);
    state.phrases = copy((cfg.announce && cfg.announce.phrases) || []);
    state.voice = copy((cfg.openhab && cfg.openhab.voice_items) || []);
    state.origURL = (cfg.openhab && cfg.openhab.url) || '';
    state.origMAURL = (cfg.music_assistant && cfg.music_assistant.url) || '';
    state.origTTEmail = (cfg.timetree && cfg.timetree.email) || '';
    state.origCamHost = {};
    state.cameras = Object.keys(cfg.cameras || {}).sort().map(function (name) {
      const c = cfg.cameras[name];
      state.origCamHost[name] = c.host || '';
      return { name: name, host: c.host || '', user: c.user || '', password: '', stream: c.stream || 'main', seconds: String(parseDur(c.view_seconds) || 60), trigger: c.trigger_item || '' };
    });
    renderSimple(cfg);
    renderSecrets();
    renderTiles();
    renderPower();
    renderRadio();
    renderPhrases();
    renderCameras();
    renderVoice();
    renderAirPlay(answer.airplay);
    state.wakeEngine = answer.wake_engine || '';
    renderWakeEngine(state.wakeEngine);
    renderTimeTree(answer.timetree_status);
    renderNearest(answer.nearest_found);
    checkTimeTreeEmail();
    show($('ma-test-result'), false);
    renderFallback(answer.fallback);
    renderTECHO5(answer.techo5, answer.techo5_tested);
    renderSetup(cfg);
  }

  // renderSetup asks for what a Show not set up yet still needs: the openHAB address (and token) and
  // the Gemini key. Without them the daemon asks neither (and answers that it is not set up).
  function renderSetup(cfg) {
    const missing = [];
    setupCard = '';
    if (!(cfg.openhab && cfg.openhab.url)) { missing.push(t('unter „openHAB“ die Adresse mit Token')); setupCard = 'card-openhab'; }
    if (!state.secrets['gemini.api_key']) { missing.push(t('unter „Gemini“ den Schlüssel')); setupCard = setupCard || 'card-gemini'; }
    $('setup-text').textContent = missing.length
      ? t('Trage {0} ein und speichere – der Show startet dann neu.', missing.join(t(' und ')))
      : '';
    show($('setup-note'), missing.length > 0);
    show($('setup-share'), missing.length === 2 && !sharing);
  }
  let setupCard = '';
  $('setup-open').addEventListener('click', function () { goTo(setupCard || 'card-openhab'); });

  // renderTECHO5 notes a TECHO5 version that is known but not one reloaded was tested on; an
  // unreadable version (empty) shows nothing.
  function renderTECHO5(inst, tested) {
    const v = inst && inst.version ? inst.version : '';
    const unsupported = v !== '' && !inst.supported;
    $('techo5-text').textContent = unsupported
      ? t('TECHO5 {0} ist mit dieser Version nicht getestet. Getestet: {1}.', v, (tested || []).join(', '))
      : '';
    show($('techo5-note'), unsupported);
  }

  // fallbackParts splits the supervisor's record ("<RFC3339 time> <reason>") into when and why; a
  // record without a readable time is all reason.
  function fallbackParts(raw, now) {
    const text = (raw || '').trim();
    const m = /^(\d{4}-\d\d-\d\dT\S+)\s+([\s\S]*)$/.exec(text);
    if (!m) return { when: '', why: text };
    const at = new Date(m[1]);
    if (isNaN(at.getTime())) return { when: '', why: text };
    const two = function (n) { return (n < 10 ? '0' : '') + n; };
    const clock = two(at.getHours()) + ':' + two(at.getMinutes());
    const day = function (d) { return new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime(); };
    const days = Math.round((day(now) - day(at)) / 86400000);
    let when;
    if (days === 0) when = t('heute {0}', clock);
    else if (days === 1) when = t('gestern {0}', clock);
    else {
      when = two(at.getDate()) + '.' + two(at.getMonth() + 1) + '.';
      if (at.getFullYear() !== now.getFullYear()) when += at.getFullYear();
      when += ' ' + clock;
    }
    return { when: when, why: m[2].trim() };
  }

  function renderFallback(raw) {
    const p = fallbackParts(raw, new Date());
    $('fallback-when').textContent = p.when ? t('Wann: {0} Uhr', p.when) : '';
    $('fallback-text').textContent = p.why;
    show($('fallback'), p.why !== '');
  }

  $('fallback-read').addEventListener('click', async function () {
    const btn = $('fallback-read');
    btn.disabled = true;
    const r = await call('POST', '/web/fallback/clear');
    btn.disabled = false;
    if (r.status === 200) { show($('fallback'), false); return; }
    if (r.status === 401) { showLogin(t('Die Anmeldung ist abgelaufen.')); return; }
    notice(errText(r, 'Der Hinweis konnte nicht gelöscht werden.'), 'bad');
  });

  // buildConfig is the configuration as the form now has it, and the fields it cannot read.
  function buildConfig() {
    const cfg = copy(state.cfg);
    const errors = [];
    readSimple(cfg, errors);
    readSecrets(cfg, errors);
    cfg.panel = cfg.panel || {};
    cfg.panel.tiles = state.tiles.map(function (t) { return { item: t.item.trim(), label: (t.label || '').trim(), icon: t.icon || '', kind: t.kind || '' }; });
    cfg.panel.power = state.power.map(function (p) { return { item: (p.item || '').trim(), label: (p.label || '').trim(), icon: p.icon || '' }; });
    cfg.radio = cfg.radio || {};
    cfg.radio.favorites = state.radio.map(function (s) { return { name: (s.name || '').trim(), url: (s.url || '').trim(), logo: (s.logo || '').trim() }; });
    cfg.announce = cfg.announce || {};
    cfg.announce.phrases = state.phrases.map(function (p) { return p.trim(); }).filter(function (p) { return p !== ''; });
    cfg.openhab = cfg.openhab || {};
    cfg.openhab.voice_items = state.voice.slice();
    const cams = {};
    state.cameras.forEach(function (c) {
      const n = Number(String(c.seconds).trim());
      if (!Number.isInteger(n) || n < 1) errors.push({ field: 'cameras.' + c.name + '.view_seconds', text: t('Bitte eine ganze Zahl von Sekunden eingeben (mindestens 1).') });
      const pwNeeded = state.secrets['cameras.' + c.name + '.password'] && c.password === '' &&
        c.host.trim().toLowerCase() !== (state.origCamHost[c.name] || '').trim().toLowerCase();
      if (pwNeeded) errors.push({ field: 'cameras.' + c.name + '.password', text: t('Die Adresse der Kamera wurde geändert – bitte das Passwort erneut eingeben.') });
      cams[c.name] = { host: c.host.trim(), user: c.user.trim(), password: c.password, stream: c.stream || 'main', view_seconds: (Number.isInteger(n) && n > 0 ? n : 60) + 's', trigger_item: c.trigger || '' };
    });
    cfg.cameras = cams;
    return { cfg: cfg, errors: errors };
  }

  // ---- errors ---------------------------------------------------------------------------------------

  function clearErrors() {
    document.querySelectorAll('.field-error').forEach(function (e) { e.remove(); });
    document.querySelectorAll('.invalid').forEach(function (e) { e.classList.remove('invalid'); });
    document.querySelectorAll('details.has-error').forEach(function (e) { e.classList.remove('has-error'); });
  }

  // findField is the element of a field path, or of the nearest enclosing path that has one
  // (panel.tiles[3].icon → panel.tiles[3] → panel.tiles).
  function findField(path) {
    const all = $('settings').querySelectorAll('[data-field]');
    let p = path;
    while (p) {
      for (let i = 0; i < all.length; i++) if (all[i].getAttribute('data-field') === p) return all[i];
      const cut = Math.max(p.lastIndexOf('.'), p.lastIndexOf('['));
      p = cut > 0 ? p.slice(0, cut) : '';
    }
    return null;
  }

  function showErrors(errors) {
    let first = null;
    errors.forEach(function (er) {
      const f = findField(er.field || '');
      if (!f) {
        notice(t('Nicht gespeichert: {0} (Feld {1})', er.text, er.field), 'bad');
        return;
      }
      f.classList.add('invalid');
      const holder = f.closest('.field') || f.closest('.entry') || f;
      if (holder !== f) holder.classList.add('invalid');
      const msg = el('span', { cls: 'field-error', text: er.text, attrs: { role: 'alert' } });
      if (holder.tagName === 'OL' || holder.tagName === 'DIV' && holder.classList.contains('chips')) holder.parentNode.insertBefore(msg, holder.nextSibling);
      else holder.appendChild(msg);
      for (let d = f.closest('details'); d; d = d.parentElement && d.parentElement.closest('details')) { d.open = true; d.classList.add('has-error'); }
      if (!first) first = f;
    });
    if (first) {
      first.scrollIntoView({ block: 'center', behavior: 'smooth' });
      if (typeof first.focus === 'function' && /^(INPUT|SELECT|BUTTON)$/.test(first.tagName)) first.focus({ preventScroll: true });
    }
  }

  // ---- saving ---------------------------------------------------------------------------------------

  // Fields that are not settings: typing in them changes nothing to save.
  const notSettings = { 'item-search': true, 'voice-search': true, 'manual-item': true, 'camera-new-name': true, 'radio-search': true, 'radio-manual-name': true, 'radio-manual-url': true, 'share-join-code': true, 'backup-file': true };

  $('settings').addEventListener('input', function (ev) {
    if (notSettings[ev.target.id] || ev.target.hasAttribute('data-local')) return;
    if (ev.target.getAttribute('data-kind')) updateOutput(ev.target);
    setDirty(true);
  });
  $('settings').addEventListener('change', function (ev) {
    if (notSettings[ev.target.id] || ev.target.hasAttribute('data-local')) return;
    setDirty(true);
  });
  $('settings').addEventListener('submit', function (ev) { ev.preventDefault(); });

  window.addEventListener('beforeunload', function (ev) {
    if (state.dirty && state.cfg) {
      ev.preventDefault();
      ev.returnValue = '';
    }
  });

  $('save').addEventListener('click', save);

  async function save() {
    if (state.busy || state.restarting || !state.cfg) return;
    clearErrors();
    notice('');
    const built = buildConfig();
    if (built.errors.length) {
      showErrors(built.errors);
      saveState(t('Nicht gespeichert – bitte die rot markierten Felder prüfen.'), 'bad');
      return;
    }
    state.busy = true;
    $('save').disabled = true;
    saveState(t('Speichert …'), '');
    const r = await call('PUT', '/web/config', { config: built.cfg, clear: [], revision: state.rev });
    state.busy = false;
    $('save').disabled = false;
    if (r.status === 200 && r.data) {
      state.rev = r.data.revision || state.rev;
      const restart = r.data.restart || [];
      state.dirty = false;
      if (restart.length) {
        beginRestart(state.rev);
      } else {
        await loadConfig();
        saveState(t('Gespeichert – wirkt sofort.'), 'good');
      }
      return;
    }
    if (r.status === 400 && r.data && r.data.field) {
      showErrors([{ field: r.data.field, text: r.data.error || t('Ungültige Eingabe.') }]);
      saveState(t('Nicht gespeichert – bitte das rot markierte Feld prüfen.'), 'bad');
      return;
    }
    if (r.status === 409) { showStale(r.data && r.data.error); saveState(t('Nicht gespeichert.'), 'bad'); return; }
    if (r.status === 401) { saveState(t('Nicht gespeichert – bitte erneut anmelden.'), 'bad'); showLogin(t('Die Anmeldung ist abgelaufen. Deine Eingaben bleiben erhalten.')); return; }
    saveState(t('Nicht gespeichert.'), 'bad');
    notice(errText(r, 'Speichern hat nicht geklappt.'), 'bad');
  }

  // showStale tells that the configuration changed meanwhile (on the device or in another window).
  // Nothing is overwritten: the owner decides to load the current state.
  function showStale(msg) {
    $('stale-text').textContent = msg || t('Die Einstellungen wurden inzwischen geändert. Nichts wurde gespeichert – bitte die Seite neu laden.');
    show($('stale'), true);
    $('stale').scrollIntoView({ block: 'start', behavior: 'smooth' });
  }
  $('stale-reload').addEventListener('click', async function () {
    const ok = await loadConfig();
    if (ok) saveState(t('Neu geladen – Änderungen bitte erneut eintragen.'), '');
  });

  // ---- restart --------------------------------------------------------------------------------------

  const restartText = t('Wird übernommen – der Show startet neu (ca. 15 s), Musik stoppt.');
  const pollEvery = 2000;
  const pollLimit = 120000; // the daemon's own stop is bounded at 15 s, a start takes longer

  function sleep(ms) { return new Promise(function (res) { setTimeout(res, ms); }); }

  // beginRestart waits for the device to come back: /web/session every 2 s until it answers, then
  // the configuration, until its revision is no longer the one saved (the old program may still
  // answer for a moment before it stops). A 401 stops asking: a logged-out page does not poll.
  // With maybe the change may not need a restart: then it goes on when none came within half a minute.
  async function beginRestart(savedRev, maybe) {
    state.restarting = true;
    const language = document.documentElement.lang;
    $('save').disabled = true;
    saveState(restartText, 'dirty');
    $('overlay-text').textContent = restartText;
    show($('overlay-spinner'), true);
    show($('overlay-reload'), false);
    show($('overlay'), true);
    const t0 = Date.now();
    let done = false;
    while (Date.now() - t0 < pollLimit) {
      await sleep(pollEvery);
      const r = await call('GET', '/web/session');
      if (r.status === 401) {
        endRestart();
        state.reloadAfterLogin = true;
        showLogin(t('Der Show ist neu gestartet – bitte erneut anmelden.'));
        return;
      }
      if (r.status !== 200) continue;
      const c = await call('GET', '/web/config');
      if (c.status === 200 && c.data && c.data.revision && (c.data.revision !== savedRev || (maybe && Date.now() - t0 > 30000))) {
        done = true;
        break;
      }
    }
    if (!done) {
      state.restarting = false;
      const msg = t('Der Show braucht länger als erwartet. Bitte die Seite in ein paar Minuten neu laden.');
      saveState(msg, 'dirty');
      $('overlay-text').textContent = msg;
      show($('overlay-spinner'), false);
      show($('overlay-reload'), true);
      return;
    }
    endRestart();
    await loadConfig();
    if ((state.cfg && state.cfg.language || 'de') !== language) { window.location.reload(); return; }
    loadShare();
    loadTranslation();
    saveState(t('Gespeichert – der Show ist neu gestartet.'), 'good');
  }

  function endRestart() {
    state.restarting = false;
    $('save').disabled = false;
    show($('overlay'), false);
  }
  $('overlay-reload').addEventListener('click', function () { window.location.reload(); });

  // ---- API token ------------------------------------------------------------------------------------

  $('token-new').addEventListener('click', async function () {
    if (state.restarting) return;
    if (state.dirty) {
      notice(t('Bitte zuerst die übrigen Änderungen speichern (oder die Seite neu laden) – dann den neuen Token erzeugen.'), 'bad');
      return;
    }
    if (!window.confirm(t('Einen neuen API-Token erzeugen? openHAB braucht danach den neuen Token, andere angemeldete Browser werden abgemeldet, und der Show startet neu.'))) return;
    const btn = $('token-new');
    btn.disabled = true;
    const r = await call('POST', '/web/api-token', { revision: state.rev });
    btn.disabled = false;
    if (r.status === 200 && r.data && r.data.token) {
      $('token-value').textContent = r.data.token;
      show($('token-box'), true);
      show($('token-copied'), false);
      $('token-copy').focus();
      state.secrets['api.token'] = true;
      renderSecrets();
      if (r.data.revision) state.rev = r.data.revision;
      // The token dialog lies over the restart's: the token stays readable until it is closed.
      if ((r.data.restart || []).length) beginRestart(state.rev);
      return;
    }
    if (r.status === 409) { showStale(r.data && r.data.error); return; }
    if (r.status === 401) { showLogin(t('Die Anmeldung ist abgelaufen.')); return; }
    notice(errText(r, 'Der neue Token konnte nicht erzeugt werden.'), 'bad');
  });

  // copyText copies the text of node and says in note whether that worked.
  async function copyText(node, note, failText) {
    const text = node.textContent;
    let ok = false;
    if (navigator.clipboard && window.isSecureContext) {
      try { await navigator.clipboard.writeText(text); ok = true; } catch (e) { ok = false; }
    }
    if (!ok) {
      // Over plain http the clipboard API is off: select the text and copy the selection.
      const range = document.createRange();
      range.selectNodeContents(node);
      const sel = window.getSelection();
      sel.removeAllRanges();
      sel.addRange(range);
      try { ok = document.execCommand('copy'); } catch (e) { ok = false; }
    }
    note.textContent = ok ? t('Kopiert.') : failText;
    show(note, true);
  }

  $('token-copy').addEventListener('click', function () {
    copyText($('token-value'), $('token-copied'), t('Bitte den markierten Token von Hand kopieren.'));
  });

  function hideToken() {
    $('token-value').textContent = '';
    show($('token-box'), false);
  }
  $('token-done').addEventListener('click', hideToken);

  // ---- help ---------------------------------------------------------------------------------------------
  // The help pages are Markdown files of the device (/help/*.md), drawn here by a small renderer for a
  // subset: headings, paragraphs, lists, bold, italic, inline code, tables, a quote, and links to other
  // help pages. Everything is set as text; nothing in a help file is ever parsed as HTML, and a link
  // that is not to a help page stays plain text.

  const helpTitles = { bedienung: t('Bedienung'), einstellungen: t('Einstellungen'), musik: t('Musik'), betrieb: t('Betrieb & Notweg') };
  const helpCache = {};
  let helpPage = '';
  let helpReturn = null; // what was shown before the help, to go back to

  // helpSlug is the anchor of a heading: lower case, umlauts spelled out, anything else a dash.
  function helpSlug(s) {
    return fold(s).replace(/[^a-z0-9]+/g, '-').replace(/^-+|-+$/g, '');
  }

  // heading is a heading's title and anchor. In a translation the device adds the German heading's
  // anchor as "{#anchor}", so links and "?" lead to the same place in every language.
  function heading(s) {
    const m = /^(.*?)\s*\{#([a-z0-9-]+)\}\s*$/.exec(s);
    return m ? { title: m[1], anchor: m[2] } : { title: s, anchor: helpSlug(s) };
  }

  function helpText(page) {
    if (!helpCache[page]) {
      helpCache[page] = fetch('/help/' + page + '.md', { credentials: 'same-origin', cache: 'no-cache' })
        .then(function (r) { if (!r.ok) throw new Error('status ' + r.status); return r.text(); })
        .catch(function (e) { delete helpCache[page]; throw e; });
    }
    return helpCache[page];
  }

  // helpLink is a link of a help page: to another help page (and maybe one of its headings) a button,
  // anything else its text alone.
  function helpLink(text, target, page) {
    const m = /^(?:([a-z]+)\.md)?(?:#([a-z0-9-]+))?$/.exec(target);
    if (!m || (!m[1] && !m[2]) || (m[1] && !helpTitles[m[1]])) return el('span', { text: text });
    const to = m[1] || page;
    const anchor = m[2] || '';
    return el('button', { cls: 'link', text: text, attrs: { type: 'button' }, on: { click: function () { openHelp(to, anchor); } } });
  }

  // inline adds text with **bold**, *italic*, `code` and [links](target) to parent.
  function inline(text, parent, page) {
    let buf = '';
    function flush() { if (buf) { parent.appendChild(document.createTextNode(buf)); buf = ''; } }
    let i = 0;
    while (i < text.length) {
      const c = text.charAt(i);
      if (c === '`') {
        const j = text.indexOf('`', i + 1);
        if (j > i) { flush(); parent.appendChild(el('code', { text: text.slice(i + 1, j) })); i = j + 1; continue; }
      } else if (c === '*' && text.charAt(i + 1) === '*') {
        const j = text.indexOf('**', i + 2);
        if (j > i + 2) { flush(); const b = el('strong'); inline(text.slice(i + 2, j), b, page); parent.appendChild(b); i = j + 2; continue; }
      } else if (c === '*' && text.charAt(i + 1) !== ' ') {
        const j = text.indexOf('*', i + 1);
        if (j > i + 1) { flush(); const em = el('em'); inline(text.slice(i + 1, j), em, page); parent.appendChild(em); i = j + 1; continue; }
      } else if (c === '[') {
        const m = /^\[([^\]]+)\]\(([^)\s]*)\)/.exec(text.slice(i));
        if (m) { flush(); parent.appendChild(helpLink(m[1], m[2], page)); i += m[0].length; continue; }
      }
      buf += c;
      i++;
    }
    flush();
  }

  function cells(line) {
    return line.trim().replace(/^\|/, '').replace(/\|$/, '').split('|').map(function (c) { return c.trim(); });
  }

  // renderMarkdown draws the lines of a help page into a fragment. Headings get the id
  // help-<slug>, so links can lead to them; down levels by one (a page's # is the view's h2). Inline
  // boxes (noIds true) draw them without ids: the help view has them already, ids are unique.
  function renderMarkdown(lines, page, noIds) {
    const out = document.createDocumentFragment();
    let i = 0;
    while (i < lines.length) {
      const line = lines[i];
      if (/^\s*$/.test(line)) { i++; continue; }
      let m = /^(#{1,4})\s+(.*)$/.exec(line);
      if (m) {
        const hd = heading(m[2]);
        const h = el('h' + Math.min(m[1].length + 1, 5), noIds ? {} : { attrs: { id: 'help-' + hd.anchor } });
        inline(hd.title, h, page);
        out.appendChild(h);
        i++;
        continue;
      }
      if (/^```/.test(line)) {
        const code = [];
        i++;
        while (i < lines.length && !/^```/.test(lines[i])) code.push(lines[i++]);
        i++;
        out.appendChild(el('pre', {}, [el('code', { text: code.join('\n') })]));
        continue;
      }
      if (/^\s*\|/.test(line) && i + 1 < lines.length && /^\s*\|?\s*:?-{3,}/.test(lines[i + 1])) {
        const table = el('table');
        const head = el('tr');
        cells(line).forEach(function (c) { const th = el('th'); inline(c, th, page); head.appendChild(th); });
        table.appendChild(el('thead', {}, [head]));
        const body = el('tbody');
        i += 2;
        while (i < lines.length && /^\s*\|/.test(lines[i])) {
          const tr = el('tr');
          cells(lines[i]).forEach(function (c) { const td = el('td'); inline(c, td, page); tr.appendChild(td); });
          body.appendChild(tr);
          i++;
        }
        table.appendChild(body);
        out.appendChild(el('div', { cls: 'table-wrap' }, [table]));
        continue;
      }
      m = /^(\s*)([-*]|\d+\.)\s+(.*)$/.exec(line);
      if (m) {
        const ordered = /\d/.test(m[2]);
        const list = el(ordered ? 'ol' : 'ul');
        while (i < lines.length) {
          const it = /^(\s*)([-*]|\d+\.)\s+(.*)$/.exec(lines[i]);
          if (!it || /\d/.test(it[2]) !== ordered) break;
          let text = it[3];
          i++;
          while (i < lines.length && /^\s{2,}\S/.test(lines[i]) && !/^\s*([-*]|\d+\.)\s+/.test(lines[i])) text += ' ' + lines[i++].trim();
          const li = el('li');
          inline(text, li, page);
          list.appendChild(li);
        }
        out.appendChild(list);
        continue;
      }
      if (/^>\s?/.test(line)) {
        let text = '';
        while (i < lines.length && /^>\s?/.test(lines[i])) text += (text ? ' ' : '') + lines[i++].replace(/^>\s?/, '');
        const q = el('blockquote');
        inline(text, q, page);
        out.appendChild(q);
        continue;
      }
      let text = line.trim();
      i++;
      while (i < lines.length && !/^\s*$/.test(lines[i]) && !/^(#{1,4}\s|```|\s*\||\s*([-*]|\d+\.)\s|>)/.test(lines[i])) text += ' ' + lines[i++].trim();
      const para = el('p');
      inline(text, para, page);
      out.appendChild(para);
    }
    return out;
  }

  function mdLines(text) { return text.replace(/\r\n?/g, '\n').split('\n'); }

  // helpSection is the part of a page under the heading with the anchor, up to the next heading of
  // the same or a higher level: its title and its lines.
  function helpSection(text, anchor) {
    const lines = mdLines(text);
    let start = -1;
    let level = 0;
    let title = '';
    for (let i = 0; i < lines.length; i++) {
      const m = /^(#{1,4})\s+(.*)$/.exec(lines[i]);
      if (!m) continue;
      if (start < 0 && heading(m[2]).anchor === anchor) { start = i + 1; level = m[1].length; title = heading(m[2]).title; continue; }
      if (start >= 0 && m[1].length <= level) return { title: title, lines: lines.slice(start, i) };
    }
    return start < 0 ? null : { title: title, lines: lines.slice(start) };
  }

  function setHelpTab(page) {
    document.querySelectorAll('.help-tab').forEach(function (b) {
      const on = b.getAttribute('data-page') === page;
      b.classList.toggle('active', on);
      b.setAttribute('aria-current', on ? 'page' : 'false');
    });
  }

  // openHelp shows the help page (at the heading with anchor) instead of the settings.
  async function openHelp(page, anchor) {
    if (!helpTitles[page]) return;
    const view = $('help');
    if (view.hidden) {
      helpReturn = { login: !$('login').hidden, settings: !$('settings').hidden, savebar: !$('savebar').hidden, y: window.scrollY };
      show($('login'), false);
      show($('settings'), false);
      show($('savebar'), false);
      show(view, true);
      document.body.classList.add('help-open');
    }
    setHelpTab(page);
    setNav('help');
    const body = $('help-body');
    if (helpPage !== page) {
      clear(body);
      body.appendChild(el('p', { cls: 'hint', text: t('Lädt …') }));
      let text;
      try { text = await helpText(page); } catch (e) {
        clear(body);
        body.appendChild(el('p', { cls: 'error', text: t('Die Hilfe ließ sich nicht laden. Bitte die Seite neu laden.') }));
        helpPage = '';
        return;
      }
      clear(body);
      body.appendChild(renderMarkdown(mdLines(text), page));
      helpPage = page;
    }
    const target = anchor ? document.getElementById('help-' + anchor) : null;
    if (target) target.scrollIntoView({ block: 'start' });
    else view.scrollIntoView({ block: 'start' });
  }

  function closeHelp() {
    const view = $('help');
    if (view.hidden) return;
    show(view, false);
    document.body.classList.remove('help-open');
    const back = helpReturn || { login: !state.cfg, settings: !!state.cfg, savebar: !!state.cfg, y: 0 };
    helpReturn = null;
    show($('login'), back.login);
    show($('settings'), back.settings);
    show($('savebar'), back.savebar);
    window.scrollTo(0, back.y);
    setNav(currentCard);
  }

  $('help-open').addEventListener('click', function () { openHelp(helpPage || 'bedienung', ''); });
  $('help-close').addEventListener('click', closeHelp);
  document.querySelectorAll('.help-tab').forEach(function (b) {
    b.addEventListener('click', function () { openHelp(b.getAttribute('data-page'), ''); });
  });

  // A "?" opens the matching part of the help right there; a second press closes it.
  async function toggleInlineHelp(btn) {
    const ref = btn.getAttribute('data-help').split('#');
    const page = ref[0];
    const anchor = ref[1] || '';
    const details = btn.closest('details');
    const inSummary = !!btn.closest('summary');
    const host = inSummary ? details.querySelector('.body') : btn.parentNode.parentNode;
    const after = inSummary ? null : btn.parentNode;
    const key = page + '#' + anchor;
    const open = host.querySelector('.help-inline[data-for="' + key + '"]');
    if (open) { open.remove(); btn.setAttribute('aria-expanded', 'false'); return; }
    if (details) details.open = true;
    const box = el('div', { cls: 'help-inline', attrs: { 'data-for': key, role: 'note' } });
    const head = el('div', { cls: 'help-inline-head' }, [
      el('strong', { text: t('Hilfe') }),
      el('button', { cls: 'icon-btn small', text: '✕', attrs: { type: 'button', 'aria-label': t('Hilfe schließen') },
        on: { click: function () { box.remove(); btn.setAttribute('aria-expanded', 'false'); } } }),
    ]);
    box.appendChild(head);
    if (after) host.insertBefore(box, after.nextSibling);
    else host.insertBefore(box, host.firstChild);
    btn.setAttribute('aria-expanded', 'true');
    let text;
    try { text = await helpText(page); } catch (e) {
      box.appendChild(el('p', { cls: 'error', text: t('Die Hilfe ließ sich nicht laden.') }));
      return;
    }
    const sec = helpSection(text, anchor);
    if (!sec) { box.appendChild(el('p', { cls: 'error', text: t('Zu diesem Abschnitt gibt es keine Hilfe.') })); return; }
    head.firstChild.textContent = sec.title;
    const md = el('div', { cls: 'md' });
    md.appendChild(renderMarkdown(sec.lines, page, true));
    box.appendChild(md);
    box.appendChild(el('p', { cls: 'help-more' }, [helpLink(t('Ganze Hilfe „{0}“ öffnen', helpTitles[page]), page + '.md#' + anchor, page)]));
  }

  document.querySelectorAll('.help-btn').forEach(function (b) {
    b.setAttribute('aria-expanded', 'false');
    b.addEventListener('click', function (ev) {
      ev.preventDefault(); // inside a summary: no opening or closing of the card
      ev.stopPropagation();
      toggleInlineHelp(b);
    });
  });

  // ---- notifications, shared settings, language, backup, update, report -----------------------------------

  function result(node, text, cls) {
    node.className = 'test-result' + (cls ? ' ' + cls : '');
    node.textContent = text;
    show(node, !!text);
  }

  // expired says so when r is the answer to a page that is no longer logged in.
  function expired(r) {
    if (r.status !== 401 || (r.data && r.data.field)) return false;
    showLogin(t('Die Anmeldung ist abgelaufen. Deine Eingaben bleiben erhalten.'));
    return true;
  }

  let sharing = false;

  function renderShare(st) {
    const line = $('share-state');
    line.className = 'status-line';
    sharing = !!(st && st.on);
    show($('card-share'), !!st);
    if (!st) return;
    if (!st.on) line.textContent = t('Dieses Gerät teilt seine Einstellungen noch nicht.');
    else if (!st.others.length) line.textContent = t('Bereit. Gerade ist kein anderes verbundenes Gerät erreichbar.');
    else {
      line.textContent = t('Verbunden mit {0}, zuletzt abgeglichen {1}', st.others.join(', '), hhmm(st.at));
      line.classList.add('ok');
    }
    show($('share-join-box'), !st.on);
    show($('share-leave'), st.on);
  }

  async function loadShare() {
    const r = await call('GET', '/web/share');
    renderShare(r.status === 200 ? r.data : null);
  }

  $('share-new').addEventListener('click', async function () {
    result($('share-result'), '');
    const r = await call('POST', '/web/share/code');
    if (r.status !== 200 || !r.data) {
      if (r.status !== 401) result($('share-result'), errText(r, 'Es ließ sich kein Code erzeugen.'), 'bad');
      else showLogin(t('Die Anmeldung ist abgelaufen.'));
      return;
    }
    $('share-code').textContent = r.data.code;
    $('share-code-note').textContent = t('Er gilt {0} Minuten und nur einmal. Wer ihn eingibt, bekommt alle geteilten Einstellungen, auch Schlüssel und Passwörter.', r.data.minutes);
    show($('share-code-box'), true);
    loadShare();
  });

  $('share-join').addEventListener('click', async function () {
    const code = $('share-join-code').value.trim();
    if (state.dirty) { result($('share-result'), t('Bitte zuerst speichern oder die Seite neu laden.'), 'bad'); return; }
    if (!code) { result($('share-result'), t('Bitte den Code vom anderen Gerät eingeben.'), 'bad'); return; }
    if (!window.confirm(t('Dieses Gerät mit den anderen verbinden? Es übernimmt deren gemeinsame Einstellungen und startet danach neu.'))) return;
    const btn = $('share-join');
    btn.disabled = true;
    result($('share-result'), t('Verbinde …'));
    const before = state.rev;
    const r = await call('POST', '/web/share/join', { code: code });
    btn.disabled = false;
    if (r.status !== 200) {
      result($('share-result'), errText(r, 'Verbinden hat nicht geklappt.'), 'bad');
      return;
    }
    $('share-join-code').value = '';
    result($('share-result'), t('Verbunden. Die gemeinsamen Einstellungen sind übernommen.'), 'good');
    renderShare(r.data);
    const c = await call('GET', '/web/config');
    if (c.status === 200 && c.data && c.data.revision !== before) beginRestart(c.data.revision, true);
    else loadConfig();
  });

  $('share-leave').addEventListener('click', async function () {
    if (!window.confirm(t('Dieses Gerät trennen? Seine Einstellungen bleiben, wie sie sind, werden aber nicht mehr abgeglichen.'))) return;
    const r = await call('POST', '/web/share/leave');
    if (r.status === 200) { show($('share-code-box'), false); result($('share-result'), ''); renderShare(r.data); }
    else result($('share-result'), errText(r, 'Trennen hat nicht geklappt.'), 'bad');
  });

  $('setup-share').addEventListener('click', function () { goTo('card-share'); $('share-join-code').focus({ preventScroll: true }); });

  // renderLanguages offers every language under its own name.
  function renderLanguages(list) {
    const sel = $('language');
    clear(sel);
    (list || []).forEach(function (l) { sel.appendChild(el('option', { text: l.name, prop: { value: l.code } })); });
  }

  // loadTranslation shows how far Gemini's translation is, again every 10 s while it runs.
  let translationTimer = 0;
  async function loadTranslation() {
    window.clearTimeout(translationTimer);
    const line = $('language-state');
    line.className = 'status-line';
    const r = await call('GET', '/web/translation');
    const j = r.status === 200 ? r.data : null;
    if (j && j.running) {
      line.textContent = t('Gemini übersetzt gerade: {0} von {1}. Danach die Seite neu laden.', j.done, j.total);
      translationTimer = window.setTimeout(loadTranslation, 10000);
    } else if (j && j.error) {
      line.textContent = j.error;
      line.classList.add('bad');
    } else if (j && j.total && j.done === j.total) {
      line.textContent = t('Fertig übersetzt. Die Seite einmal neu laden.');
      line.classList.add('ok');
    } else line.textContent = '';
    show(line, line.textContent !== '');
  }

  // loadUpdate shows the version, how an update of this device stands, and the other devices. While one
  // runs it asks again every 2 s; once this device answers with another version, the page is loaded anew.
  let updateTimer = 0;
  let updateFrom = '';     // the version running when the update began
  let updateLatest = '';
  let updateSilent = 0;    // when the device stopped answering (it restarts)
  async function loadUpdate() {
    window.clearTimeout(updateTimer);
    const r = await call('GET', '/web/update');
    if (r.status === 401 && updateFrom) { state.reloadAfterLogin = true; showLogin(t('Der Show ist neu gestartet – bitte erneut anmelden.')); return; }
    const u = r.status === 200 ? r.data : null;
    if (!u && updateFrom) {
      updateSilent = updateSilent || Date.now();
      if (Date.now() - updateSilent > 180000) {
        updateFrom = '';
        updateLine(t('Der Show braucht länger als erwartet. Bitte die Seite in ein paar Minuten neu laden.'), 'bad');
        return;
      }
      updateLine(t('Das Gerät startet neu …'));
      updateTimer = window.setTimeout(loadUpdate, 2000);
      return;
    }
    updateSilent = 0;
    if (u && updateFrom && (u.current !== updateFrom || !u.state.phase && !u.state.error)) { window.location.reload(); return; }
    renderUpdate(u);
    const house = u && await loadHouse(u);
    if (u && u.state.phase) updateFrom = u.current;
    else updateFrom = '';
    if (updateFrom || house) updateTimer = window.setTimeout(loadUpdate, 2000);
  }

  function updateLine(text, cls) {
    $('update-state').className = 'status-line' + (cls ? ' ' + cls : '');
    $('update-state').textContent = text;
  }

  function progressText(s) {
    if (s.phase === 'load') return s.total ? t('Lädt: {0} von {1} MB', Math.round(s.done / 1e6) || 0, Math.round(s.total / 1e6)) : t('Lädt …');
    if (s.phase === 'check') return t('Prüft die neue Version …');
    return t('Startet neu, sobald nichts spricht …');
  }

  function renderUpdate(u) {
    show($('update-note'), !!(u && u.newer && !u.state.phase));
    show($('update-start'), !!(u && u.can && !u.state.phase));
    show($('update-look'), !(u && u.state.phase));
    show($('update-progress'), !!(u && u.state.phase));
    if (!u) { updateLine(''); return; }
    updateLatest = u.latest;
    if (u.state.phase) {
      $('update-bar').value = u.state.phase === 'load' ? (u.state.total ? 100 * (u.state.done || 0) / u.state.total : 0) : 100;
      updateLine(t('Update auf {0}.', u.state.target) + ' ' + progressText(u.state));
      return;
    }
    if (u.state.error) result($('update-result'), t('Update auf {0}:', u.state.target) + ' ' + u.state.error, 'bad');
    if (u.newer) {
      updateLine(t('Installiert: {0}. Neu: {1}.', u.current, u.latest));
      $('update-text').textContent = t('Version {0} ist da (installiert: {1}).', u.latest, u.current);
    } else if (u.latest) updateLine(t('Installiert: {0}. Neueste veröffentlichte Version: {1}.', u.current, u.latest), u.can ? '' : 'ok');
    else updateLine(t('Installiert: {0}.', u.current));
  }

  // loadHouse shows the devices that share their settings with this one. It reports whether an update of all
  // is under way.
  async function loadHouse(u) {
    const r = await call('GET', '/web/update/house');
    const h = r.status === 200 ? r.data : null;
    const peers = h ? h.peers : [];
    show($('update-peers'), peers.length > 0);
    const list = $('update-peer-list');
    clear(list);
    peers.forEach(function (p) {
      let text = p.name + ': ' + p.version;
      if (p.state.phase) text += ' – ' + progressText(p.state);
      else if (p.state.error) text += ' – ' + p.state.error;
      list.appendChild(el('li', { text: text }));
    });
    const running = !!(h && h.running);
    show($('update-all'), !running && !u.state.phase && peers.some(function (p) { return p.can; }));
    if (running) {
      show($('update-start'), false);
      show($('update-look'), false);
      result($('update-result'), h.name ? t('Gerade ist dran: {0}. Dieses Gerät kommt zuletzt.', h.name) : t('Die Geräte werden nacheinander aktualisiert.'));
    } else if (h && h.error && !u.state.phase && !u.state.error) result($('update-result'), h.error, 'bad');
    return running;
  }

  async function startUpdate(path, body, ask) {
    if (state.restarting) return;
    if (state.dirty) { result($('update-result'), t('Bitte zuerst speichern oder die Seite neu laden.'), 'bad'); return; }
    if (!window.confirm(ask)) return;
    result($('update-result'), '');
    ['update-start', 'update-all', 'update-look'].forEach(function (id) { $(id).disabled = true; });
    const r = await call('POST', path, body);
    ['update-start', 'update-all', 'update-look'].forEach(function (id) { $(id).disabled = false; });
    if (expired(r)) return;
    if (r.status >= 300 || !r.status) { result($('update-result'), errText(r, 'Das Update ließ sich nicht starten.'), 'bad'); return; }
    loadUpdate();
  }
  $('update-start').addEventListener('click', function () {
    startUpdate('/web/update/start', { version: updateLatest },
      t('Version {0} jetzt installieren? Das Gerät startet danach neu, Musik stoppt.', updateLatest));
  });
  $('update-all').addEventListener('click', function () {
    startUpdate('/web/update/all', undefined,
      t('Version {0} jetzt auf allen Geräten installieren? Sie starten nacheinander neu, Musik stoppt.', updateLatest));
  });
  $('update-look').addEventListener('click', async function () {
    $('update-look').disabled = true;
    result($('update-result'), '');
    const r = await call('POST', '/web/update/look');
    $('update-look').disabled = false;
    if (expired(r)) return;
    if (r.status !== 200) { result($('update-result'), errText(r, 'GitHub ist gerade nicht erreichbar. Bitte später noch einmal versuchen.'), 'bad'); return; }
    loadUpdate();
  });
  $('update-open').addEventListener('click', function () { goTo('card-update'); });

  // download hands text to the browser as a file.
  function download(name, text, type) {
    const url = URL.createObjectURL(new Blob([text], { type: type }));
    const a = el('a', { prop: { href: url, download: name } });
    document.body.appendChild(a);
    a.click();
    a.remove();
    window.setTimeout(function () { URL.revokeObjectURL(url); }, 10000);
  }

  function today() {
    const d = new Date();
    return d.getFullYear() + '-' + ('0' + (d.getMonth() + 1)).slice(-2) + '-' + ('0' + d.getDate()).slice(-2);
  }

  $('diagnose-make').addEventListener('click', async function () {
    const btn = $('diagnose-make');
    btn.disabled = true;
    const r = await call('GET', '/web/diagnose');
    btn.disabled = false;
    if (expired(r)) return;
    const ok = r.status === 200 && r.data && r.data.text;
    $('diagnose-text').textContent = ok ? r.data.text : '';
    ['diagnose-text', 'diagnose-copy', 'diagnose-save'].forEach(function (id) { show($(id), !!ok); });
    $('diagnose-note').textContent = ok ? t('Bitte vor dem Weitergeben kurz durchsehen.') : errText(r, 'Der Bericht ließ sich nicht erstellen.');
    show($('diagnose-note'), true);
  });
  $('diagnose-copy').addEventListener('click', function () {
    copyText($('diagnose-text'), $('diagnose-note'), t('Bitte den markierten Bericht von Hand kopieren.'));
  });
  $('diagnose-save').addEventListener('click', function () {
    download('techo-reloaded-' + today() + '.txt', $('diagnose-text').textContent, 'text/plain;charset=utf-8');
  });

  // A backup is the saved configuration as the page knows it: the device never gives out secrets.
  const backupFormat = 'techo-reloaded-settings';
  // What a backup of another device does not change here, and what no backup changes.
  const ownFields = ['airplay.name', 'music_assistant.player', 'nearest.offset'];
  const fixedFields = ['api.listen', 'web.enabled'];

  $('backup-save').addEventListener('click', function () {
    const name = getPath(state.cfg, 'airplay.name') || '';
    download('techo-reloaded-' + (fold(name).replace(/[^a-z0-9]+/g, '-').replace(/^-+|-+$/g, '') || 'device') + '-' + today() + '.json',
      JSON.stringify({ format: backupFormat, version: 1, device: name, created: new Date().toISOString(), config: state.cfg }, null, 2) + '\n', 'application/json');
    result($('backup-result'), state.dirty ? t('Gesichert ist der gespeicherte Stand, ohne die offenen Änderungen.') : t('Sicherung heruntergeladen.'), 'good');
  });

  $('backup-load').addEventListener('click', function () { $('backup-file').click(); });

  // takeOver copies what now also has from old, part by part: unknown entries of a file are left out, a
  // value of another kind too. A map (the cameras) is taken as it is.
  function takeOver(now, old, path) {
    Object.keys(now).forEach(function (k) {
      if (!old || !Object.prototype.hasOwnProperty.call(old, k)) return;
      const p = path ? path + '.' + k : k, v = old[k], cur = now[k];
      if (p === 'cameras') { if (v && typeof v === 'object' && !Array.isArray(v)) now[k] = copy(v); return; }
      if (cur && typeof cur === 'object' && !Array.isArray(cur)) { if (v && typeof v === 'object') takeOver(cur, v, p); return; }
      if (cur !== null && v !== null && (typeof cur !== typeof v || Array.isArray(cur) !== Array.isArray(v))) return;
      now[k] = copy(v);
    });
  }

  $('backup-file').addEventListener('change', async function () {
    const input = $('backup-file');
    const file = input.files && input.files[0];
    if (!file) return;
    let b = null;
    try { b = file.size < 1000000 ? JSON.parse(await file.text()) : null; } catch (e) { b = null; }
    input.value = '';
    if (!b || b.format !== backupFormat || !b.config || typeof b.config !== 'object') {
      result($('backup-result'), t('Das ist keine Sicherung von techo-reloaded.'), 'bad');
      return;
    }
    if (state.dirty && !window.confirm(t('Es gibt ungespeicherte Änderungen. Sie gehen beim Laden der Sicherung verloren. Fortfahren?'))) return;
    const saved = state.cfg;
    const next = copy(saved);
    takeOver(next, b.config, '');
    const other = (b.device || '') !== (getPath(saved, 'airplay.name') || '');
    fixedFields.concat(other ? ownFields : []).forEach(function (p) { setPath(next, p, getPath(saved, p)); });
    state.cfg = next;
    clearErrors();
    try { renderAll(state.answer); } catch (e) {
      state.cfg = saved;
      renderAll(state.answer);
      setDirty(false);
      result($('backup-result'), t('Die Sicherung ist beschädigt. Es wurde nichts geändert.'), 'bad');
      return;
    }
    // Where an address differs from the saved one, its token or password is asked for again.
    state.origURL = getPath(saved, 'openhab.url') || '';
    state.origMAURL = getPath(saved, 'music_assistant.url') || '';
    state.origTTEmail = getPath(saved, 'timetree.email') || '';
    state.origCamHost = {};
    Object.keys(saved.cameras || {}).forEach(function (n) { state.origCamHost[n] = saved.cameras[n].host || ''; });
    checkOpenHABAddress();
    checkMAAddress();
    checkTimeTreeEmail();
    setDirty(true);
    result($('backup-result'), (other ? t('Geladen, von „{0}“. Name, Player-Kennung und Vorrang dieses Geräts bleiben.', b.device || '?') : t('Geladen.')) + ' ' +
      t('Noch ist nichts gespeichert: bitte durchsehen und „Speichern“ drücken. Neue Schlüssel und Passwörter trägst du von Hand ein.'), 'good');
  });

  // ---- navigation -----------------------------------------------------------------------------------------
  // The sidebar (a menu on phones) leads to a section: it opens the card and scrolls to it. While the
  // page scrolls, the section in view is marked.

  let currentCard = '';

  function setNav(id) {
    document.querySelectorAll('.nav-link').forEach(function (b) {
      const on = b.getAttribute('data-target') === id;
      b.classList.toggle('active', on);
      if (on) b.setAttribute('aria-current', 'true');
      else b.removeAttribute('aria-current');
      if (on) {
        // Keep the marked entry in view in a sidebar longer than the window (without moving the page).
        const nav = $('sidenav'), r = b.getBoundingClientRect(), n = nav.getBoundingClientRect();
        if (r.top < n.top) nav.scrollTop -= n.top - r.top + 40;
        else if (r.bottom > n.bottom) nav.scrollTop += r.bottom - n.bottom + 40;
      }
    });
  }

  function closeNavMenu() {
    $('nav-list').classList.remove('open');
    $('nav-toggle').setAttribute('aria-expanded', 'false');
  }

  function goTo(id) {
    closeNavMenu();
    if (id === 'help') { openHelp(helpPage || 'bedienung', ''); return; }
    closeHelp();
    const card = $(id);
    if (!card || $('settings').hidden) return;
    card.open = true;
    currentCard = id;
    setNav(id);
    card.scrollIntoView({ block: 'start', behavior: 'smooth' });
  }

  document.querySelectorAll('.nav-link').forEach(function (b) {
    b.addEventListener('click', function () { goTo(b.getAttribute('data-target')); });
  });
  $('nav-toggle').addEventListener('click', function () {
    const open = !$('nav-list').classList.contains('open');
    $('nav-list').classList.toggle('open', open);
    $('nav-toggle').setAttribute('aria-expanded', open ? 'true' : 'false');
  });

  if ('IntersectionObserver' in window) {
    const seen = new IntersectionObserver(function (entries) {
      if (!$('help').hidden) return;
      entries.forEach(function (en) {
        if (en.isIntersecting) { currentCard = en.target.id; setNav(currentCard); }
      });
    }, { rootMargin: '-15% 0px -75% 0px' });
    document.querySelectorAll('#settings > details.card').forEach(function (c) { seen.observe(c); });
  }

  start();
})();
