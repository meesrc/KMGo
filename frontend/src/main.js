import './style.css';
import {Clipboard, Events} from '@wailsio/runtime';
import {LANGS, applyStatic, getLang, isLang, setLang, t} from './i18n.js';
import {ClearLogs, GetConfig, GetLogs, GetState, SaveConfig, SetAutoStart, SetCloseToTray, SetHotkeys, SetLanguage, SetNeighbor, SetSync, Start, Stop} from '../bindings/KMGo/app.js';

const $ = (id) => document.getElementById(id);
const EDGES = ['left', 'right', 'top', 'bottom'];

let cfg = null;
let state = null;
let busy = false;

// A failed call rejects with an Error whose message is the text from Go.
const errText = (e) => (e && e.message) || String(e);

function showError(msg) {
    $('error').textContent = msg || '';
    $('error').hidden = !msg;
}

let toastTimer = 0;
function toast(msg) {
    $('toast').textContent = msg;
    $('toast').hidden = false;
    clearTimeout(toastTimer);
    toastTimer = setTimeout(() => { $('toast').hidden = true; }, 1400);
}

async function copy(text) {
    if (!text) return;
    try {
        await Clipboard.SetText(text);
        toast(t('copied', text));
    } catch (e) {
        showError(errText(e));
    }
}

function renderAddrs() {
    const box = $('addrs');
    const sig = state.addrs.join(',');
    if (box.dataset.sig === sig) return;
    box.dataset.sig = sig;
    if (!state.addrs.length) {
        const s = document.createElement('span');
        s.className = 'none';
        s.textContent = t('noNetwork');
        box.replaceChildren(s);
        return;
    }
    box.replaceChildren(...state.addrs.map((a) => {
        const b = document.createElement('button');
        b.type = 'button';
        b.className = 'chip';
        b.textContent = a;
        b.addEventListener('click', () => copy(a));
        return b;
    }));
}

// ---- hotkeys

const CODE_NAMES = {
    Enter: 'Enter', Backspace: 'Backspace', Tab: 'Tab', Space: 'Space', Minus: '-', Equal: '=',
    BracketLeft: '[', BracketRight: ']', Backslash: '\\', Semicolon: ';', Quote: "'", Backquote: '`',
    Comma: ',', Period: '.', Slash: '/', CapsLock: 'CapsLock', PrintScreen: 'PrintScreen',
    ScrollLock: 'ScrollLock', Pause: 'Pause', Insert: 'Insert', Home: 'Home', PageUp: 'PageUp',
    Delete: 'Delete', End: 'End', PageDown: 'PageDown', ArrowRight: 'Right', ArrowLeft: 'Left',
    ArrowDown: 'Down', ArrowUp: 'Up',
};

function keyName(code) {
    let m;
    if ((m = /^Key([A-Z])$/.exec(code))) return m[1];
    if ((m = /^Digit([0-9])$/.exec(code))) return m[1];
    if ((m = /^F([1-9]|1[0-2])$/.exec(code))) return 'F' + m[1];
    return CODE_NAMES[code] || '';
}

let recording = null; // action whose hotkey is being recorded

function renderHotkeys() {
    const keys = cfg.hotkeys || {};
    for (const b of document.querySelectorAll('.hkbtn')) {
        const action = b.dataset.hotkey;
        const combo = keys[action] || '';
        b.classList.toggle('recording', recording === action);
        b.classList.toggle('unset', !combo && recording !== action);
        if (recording === action) {
            b.textContent = t('pressHotkey');
        } else if (!combo) {
            b.textContent = t('unset');
        } else {
            b.replaceChildren(...combo.split('+').map((k) => {
                const e = document.createElement('kbd');
                e.textContent = k;
                return e;
            }));
        }
    }
    for (const b of document.querySelectorAll('.hkclear')) {
        b.hidden = !keys[b.dataset.clear] || recording === b.dataset.clear;
    }
}

async function saveHotkey(action, combo) {
    const next = {...(cfg.hotkeys || {}), [action]: combo};
    try {
        showError('');
        await SetHotkeys(next);
        cfg = {...cfg, hotkeys: next};
    } catch (e) {
        showError(errText(e));
    }
    renderHotkeys();
}

function onRecordKey(e) {
    if (!recording) return;
    e.preventDefault();
    e.stopPropagation();
    if (e.code === 'Escape') {
        recording = null;
        renderHotkeys();
        return;
    }
    const key = keyName(e.code);
    if (!key) return; // a modifier on its own, or a key that can't be bound
    const parts = [];
    if (e.ctrlKey) parts.push('Ctrl');
    if (e.altKey) parts.push('Alt');
    if (e.shiftKey) parts.push('Shift');
    if (e.metaKey) parts.push('Win');
    parts.push(key);
    const action = recording;
    recording = null;
    // Drop the focus: releasing Space on a focused button would click it
    // and start recording again.
    if (document.activeElement) document.activeElement.blur();
    saveHotkey(action, parts.join('+'));
}

function readForm() {
    const server = cfg.mode === 'server';
    return {
        ...cfg,
        name: $('name').value.trim(),
        port: parseInt($('port').value, 10) || 0,
        password: (server ? $('passwordS') : $('passwordC')).value,
        serverAddr: $('serverAddr').value.trim(),
        syncText: $('syncText').checked,
        syncFiles: $('syncFiles').checked,
    };
}

function fillForm() {
    $('name').value = cfg.name;
    $('port').value = cfg.port;
    $('passwordS').value = cfg.password;
    $('passwordC').value = cfg.password;
    $('serverAddr').value = cfg.serverAddr;
    $('syncText').checked = !!cfg.syncText;
    $('syncFiles').checked = !!cfg.syncFiles;
    $('closeToTray').checked = !!cfg.closeToTray;
}

function statusText() {
    if (!state.running) return [t('stStopped'), ''];
    if (state.server) {
        const n = state.server.clients.length;
        const lock = state.server.locked ? t('stLocked') : '';
        if (state.server.active) return [t('stControlling', lock, state.server.active), 'active'];
        if (lock) return [t('stLockedLocal'), 'warn still'];
        return [n ? t('stClients', n) : t('stWaiting'), 'on'];
    }
    if (state.client) {
        if (state.client.status !== 'connected') return [t('stConnecting'), 'warn'];
        if (state.client.active) return [t('stControlledBy', state.client.server), 'active'];
        return [t('stConnected', state.client.server), 'on'];
    }
    return [t('stRunning'), 'on'];
}

function renderLayout() {
    const neighbors = (state.server ? state.server.neighbors : cfg.neighbors) || {};
    const online = state.server ? state.server.clients.map((c) => c.name) : [];
    for (const sel of document.querySelectorAll('.layout select')) {
        const edge = sel.dataset.edge;
        const current = neighbors[edge] || '';
        const names = [...new Set([...online, ...(current ? [current] : [])])];
        const options = [['', t('none')], ...names.map((n) => [n, online.includes(n) ? n : t('offline', n)])];
        // Rebuild only when something changed so an open dropdown isn't reset.
        const sig = JSON.stringify([options, current]);
        if (sel.dataset.sig !== sig) {
            sel.dataset.sig = sig;
            sel.replaceChildren(...options.map(([value, label]) => {
                const o = document.createElement('option');
                o.value = value;
                o.textContent = label;
                return o;
            }));
            sel.value = current;
        }
        sel.classList.toggle('set', !!current);
    }
    $('me').classList.toggle('remote', !!(state.server && state.server.active));
}

function render() {
    if (!cfg || !state) return;
    const server = cfg.mode === 'server';
    const running = state.running;

    for (const b of document.querySelectorAll('#mode button')) {
        b.classList.toggle('selected', b.dataset.mode === cfg.mode);
        b.disabled = running;
    }
    $('serverFields').hidden = !server;
    $('portLabel').textContent = t(server ? 'portListen' : 'portServer');
    $('syncRows').hidden = !server;
    $('clientFields').hidden = server;
    $('layoutCard').hidden = !server;
    $('hotkeyCard').hidden = !server;
    renderHotkeys();
    for (const id of ['name', 'port', 'passwordS', 'passwordC', 'serverAddr']) $(id).disabled = running;

    $('unsupported').hidden = state.supported;
    $('autoStart').checked = !!state.autoStart;
    $('trayLabel').hidden = !state.tray;
    $('toggle').textContent = t(running ? 'stop' : 'start');
    $('toggle').classList.toggle('danger', running);
    $('toggle').disabled = busy || (!running && !state.supported);

    const [text, cls] = statusText();
    $('status').textContent = text;
    $('status').className = 'pill ' + cls;

    renderAddrs();
    if (state.client && state.client.status !== 'connected' && state.client.error) {
        showError(t('connectFailed', state.client.error));
    } else if (state.client) {
        showError('');
    }
    renderLayout();
}

async function toggle() {
    if (busy) return;
    busy = true;
    showError('');
    render();
    try {
        if (state.running) {
            await Stop();
        } else {
            await SaveConfig(readForm());
            cfg = await GetConfig(); // as stored: empty fields got their defaults
            fillForm();
            await Start();
        }
    } catch (e) {
        showError(errText(e));
    }
    state = await GetState();
    busy = false;
    render();
}

function appendLog(line) {
    const log = $('log');
    log.textContent += line + '\n';
    const lines = log.textContent.split('\n');
    if (lines.length > 300) log.textContent = lines.slice(-300).join('\n');
    log.scrollTop = log.scrollHeight;
}

function initLang() {
    const sel = $('lang');
    sel.replaceChildren(...LANGS.map(([code, label]) => {
        const o = document.createElement('option');
        o.value = code;
        o.textContent = label;
        return o;
    }));
    // The stored choice wins; without one, the system language is stored
    // so the tray menu and the log follow it too.
    if (isLang(cfg.language)) setLang(cfg.language);
    else SetLanguage(getLang()).catch(() => {});
    sel.value = getLang();
    applyStatic();
    sel.addEventListener('change', async () => {
        setLang(sel.value);
        cfg = {...cfg, language: sel.value};
        // Dynamic labels cache their DOM by content; drop those caches.
        delete $('addrs').dataset.sig;
        for (const s of document.querySelectorAll('.layout select')) delete s.dataset.sig;
        render();
        try {
            await SetLanguage(sel.value);
            await loadLogs(); // the earlier lines, now in the new language
        } catch (e) {
            showError(errText(e));
        }
    });
}

async function loadLogs() {
    const lines = await GetLogs();
    $('log').textContent = lines.length ? lines.join('\n') + '\n' : '';
    $('log').scrollTop = $('log').scrollHeight;
}

async function init() {
    cfg = await GetConfig();
    initLang();
    state = await GetState();
    fillForm();

    for (const b of document.querySelectorAll('#mode button')) {
        b.addEventListener('click', () => {
            const password = readForm().password;
            cfg = {...readForm(), mode: b.dataset.mode, password};
            fillForm();
            showError('');
            render();
        });
    }
    for (const sel of document.querySelectorAll('.layout select')) {
        sel.addEventListener('change', async () => {
            try {
                await SetNeighbor(sel.dataset.edge, sel.value);
                // Only the layout: the rest of cfg may hold unsaved edits.
                cfg = {...cfg, neighbors: (await GetConfig()).neighbors};
                state = await GetState();
            } catch (e) {
                showError(errText(e));
            }
            render();
        });
    }
    for (const id of ['syncText', 'syncFiles']) {
        $(id).addEventListener('change', async () => {
            try {
                await SetSync($('syncText').checked, $('syncFiles').checked);
                cfg = {...cfg, syncText: $('syncText').checked, syncFiles: $('syncFiles').checked};
            } catch (e) {
                showError(errText(e));
            }
        });
    }
    $('autoStart').addEventListener('change', async () => {
        try {
            showError('');
            await SetAutoStart($('autoStart').checked);
        } catch (e) {
            showError(errText(e));
        }
        state = await GetState();
        render();
    });
    $('closeToTray').addEventListener('change', async () => {
        try {
            await SetCloseToTray($('closeToTray').checked);
            cfg = {...cfg, closeToTray: $('closeToTray').checked};
        } catch (e) {
            showError(errText(e));
        }
    });
    $('toggle').addEventListener('click', toggle);
    for (const b of document.querySelectorAll('.hkbtn')) {
        b.addEventListener('click', () => {
            recording = recording === b.dataset.hotkey ? null : b.dataset.hotkey;
            renderHotkeys();
        });
        b.addEventListener('blur', () => {
            if (recording === b.dataset.hotkey) {
                recording = null;
                renderHotkeys();
            }
        });
    }
    for (const b of document.querySelectorAll('.hkclear')) {
        b.addEventListener('click', () => saveHotkey(b.dataset.clear, ''));
    }
    window.addEventListener('keydown', onRecordKey, true);
    $('copyPassword').addEventListener('click', () => copy($('passwordS').value));
    $('clearLog').addEventListener('click', () => {
        $('log').textContent = '';
        ClearLogs();
    });

    Events.On('state', (ev) => {
        state = ev.data;
        render();
    });
    Events.On('log', (ev) => appendLog(ev.data));
    // Catch up on what happened before this page loaded (start at login).
    await loadLogs();
    state = await GetState();
    render();
}

init();
