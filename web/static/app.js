'use strict';

// Motion preferences are stored locally for each signed-in profile.
(() => {
    const features = [["progress", "Прогресс на кнопке", "Upload progress"], ["uploads", "Окно загрузки", "Upload panel"], ["folders", "Раскрытие папок", "Folder tree"], ["delete", "Перемещение в корзину", "Move to trash"], ["gallery", "Фотогалерея", "Gallery"]];
    const heading = ["Эффекты файлов", "File effects"];
    const levels = ["full", "soft", "off"];
    const root = document.documentElement;
    const reduced = matchMedia("(prefers-reduced-motion: reduce)");
    let key = "", allowed = true, intensity = "full";
    let skipped = new Set();
    let temporary = false;
    function read() {
        intensity = "full";
        skipped.clear();
        temporary = false;
        try {
            const stored = key && JSON.parse(localStorage.getItem(key) || "null");
            if (stored && levels.includes(stored.intensity))
                intensity = stored.intensity;
            if (Array.isArray(stored?.off)) {
                for (const [name] of features)
                    if (stored.off.includes(name))
                        skipped.add(name);
            }
        }
        catch {
            temporary = true;
        }
    }
    function level() {
        return !allowed || reduced.matches ? "off" : intensity;
    }
    const enabled = (name) => level() !== "off" && !skipped.has(name);
    function apply() {
        root.dataset.motionLevel = level();
        root.dataset.motionOff = features.filter(([name]) => !enabled(name)).map(([name]) => name).join(" ");
        window.dispatchEvent(new Event("mango:motion-change"));
    }
    function save() {
        temporary = !key;
        try {
            if (key)
                localStorage.setItem(key, JSON.stringify({ intensity, off: [...skipped] }));
        }
        catch {
            temporary = true;
        }
        apply();
    }
    window.mangoMotion = {
        enabled,
        get level() { return level(); },
        sync(owner, active = allowed) {
            const next = owner == null ? "" : "mango.ui.cloud.v1." + owner;
            if (key === next && allowed === active)
                return;
            if (key !== next) {
                key = next;
                read();
            }
            allowed = active;
            apply();
        },
        master(active) {
            if (allowed !== active) {
                allowed = active;
                apply();
            }
        }
    };
    window.addEventListener("storage", event => {
        if (key && (event.key === key || event.key === null)) {
            read();
            apply();
        }
    });
    reduced.addEventListener("change", apply);
    apply();
    function el(tag, label = "") {
        const node = document.createElement(tag);
        node.textContent = label;
        return node;
    }
    class MotionOptions extends HTMLElement {
        refresh = () => { };
        connectedCallback() {
            const en = this.lang === "en";
            const text = (ru, english) => en ? english : ru;
            const box = el("details");
            box.open = this.hasAttribute("open");
            const summary = el("summary");
            const current = el("small");
            summary.append(el("strong", heading[en ? 1 : 0]), current);
            const modes = el("div");
            modes.className = "mx-modes";
            modes.setAttribute("role", "group");
            modes.setAttribute("aria-label", text("Движение", "Motion"));
            const buttons = levels.map((value, i) => {
                const b = el("button", [text("Полное", "Full"), text("Плавное", "Subtle"), text("Выкл.", "Off")][i]);
                b.type = "button";
                b.onclick = () => {
                    intensity = value;
                    save();
                    if (level() !== "off" && typeof b.animate === "function") {
                        const soft = level() === "soft";
                        b.animate([{ opacity: .72, transform: soft ? "none" : "scale(.93)" }, { opacity: 1, transform: "none" }], { duration: soft ? 130 : 300, easing: "cubic-bezier(.2,.8,.25,1)" });
                    }
                };
                modes.append(b);
                return b;
            });
            const list = el("div");
            list.className = "mx-choices";
            const switches = features.map(([name, ru, english]) => {
                const label = el("label");
                const toggle = el("input");
                toggle.type = "checkbox";
                toggle.setAttribute("role", "switch");
                toggle.dataset.effect = name;
                toggle.onchange = () => {
                    if (toggle.checked)
                        skipped.delete(name);
                    else
                        skipped.add(name);
                    save();
                };
                label.append(el("span", text(ru, english)), toggle);
                list.append(label);
                return toggle;
            });
            const hint = el("small");
            hint.setAttribute("role", "status");
            box.append(summary, modes, list, hint);
            this.replaceChildren(box);
            this.refresh = () => {
                buttons.forEach((b, i) => b.setAttribute("aria-pressed", String(levels[i] === intensity)));
                switches.forEach((s, i) => { s.checked = !skipped.has(features[i][0]); });
                current.textContent = level() === "off" ? text("Выкл.", "Off") : (features.length - skipped.size) + " / " + features.length;
                const warning = reduced.matches ? text("В системе включено уменьшение движения. ", "Reduced motion is on. ")
                    : !allowed ? text("Общая анимация отключена. ", "Animations are paused. ") : "";
                hint.textContent = warning + (temporary ? text("Выбор действует до закрытия страницы.", "Settings apply to this tab only.")
                    : text("Выбор сохраняется в этом браузере для вашего профиля.", "Saved for your profile in this browser."));
            };
            window.addEventListener("mango:motion-change", this.refresh);
            this.refresh();
        }
        disconnectedCallback() {
            window.removeEventListener("mango:motion-change", this.refresh);
        }
    }
    if (!customElements.get("mango-motion-options"))
        customElements.define("mango-motion-options", MotionOptions);
})();


/* CloudBox — веб-интерфейс: каркас, файлы, общий доступ, загрузка. Остальные разделы — views.js. */

// ---------- утилиты ----------
const $ = (s, el = document) => el.querySelector(s);

function h(tag, attrs, ...kids) {
  const el = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs || {})) {
    if (v == null || v === false) continue;
    if (k === 'class') el.className = v;
    else if (k.startsWith('on')) el.addEventListener(k.slice(2), v);
    else if (k === 'html') el.innerHTML = v; // только для своих статических строк или санитизированного HTML
    else if (v === true) el.setAttribute(k, '');
    else el.setAttribute(k, v);
  }
  for (const kid of kids.flat(Infinity)) {
    if (kid == null || kid === false) continue;
    el.append(kid instanceof Node ? kid : document.createTextNode(String(kid)));
  }
  return el;
}

class ApiError extends Error { constructor(msg, status, data) { super(msg); this.status = status; this.data = data; } }

async function api(method, url, body, extra = {}) {
  const opt = { method, headers: { ...(extra.headers || {}) }, credentials: 'same-origin' };
  if (body !== undefined) {
    if (body instanceof Blob || typeof body === 'string') { opt.body = body; }
    else { opt.headers['Content-Type'] = 'application/json'; opt.body = JSON.stringify(body); }
  }
  const res = await fetch(url, opt);
  let data = null;
  try { data = await res.json(); } catch (_) {}
  if (!res.ok) {
    if (res.status === 401 && state.me && !url.startsWith('/api/auth')) { location.reload(); }
    throw new ApiError((data && data.error) || `Ошибка ${res.status}`, res.status, data);
  }
  return data;
}

function fmtSize(b) {
  if (b == null) return '';
  const u = ['Б', 'КБ', 'МБ', 'ГБ', 'ТБ'];
  let i = 0;
  while (b >= 1024 && i < u.length - 1) { b /= 1024; i++; }
  return (i === 0 ? b : b.toFixed(b < 10 ? 1 : 0)) + ' ' + u[i];
}

function fmtDate(s) {
  if (!s) return '';
  const d = new Date(s), now = new Date();
  if (d.toDateString() === now.toDateString()) return 'сегодня, ' + d.toLocaleTimeString('ru-RU', { hour: '2-digit', minute: '2-digit' });
  return d.toLocaleDateString('ru-RU', { day: 'numeric', month: 'short', year: d.getFullYear() === now.getFullYear() ? undefined : 'numeric' })
    + ', ' + d.toLocaleTimeString('ru-RU', { hour: '2-digit', minute: '2-digit' });
}

const extOf = n => (n.name.split('.').pop() || '').toLowerCase();

function iconFor(n) {
  if (n.is_dir) return n.e2e ? '🔒' : '📁';
  const m = n.mime || '';
  const ext = extOf(n);
  if (m.startsWith('image/')) return '🖼️';
  if (m.startsWith('video/')) return '🎬';
  if (m.startsWith('audio/')) return '🎵';
  if (m === 'application/pdf') return '📕';
  if (['zip', 'rar', '7z', 'tar', 'gz', 'xz', 'bz2'].includes(ext)) return '🗜️';
  if (['doc', 'docx', 'odt', 'rtf'].includes(ext)) return '📝';
  if (['xls', 'xlsx', 'ods', 'csv'].includes(ext)) return '📊';
  if (['ppt', 'pptx', 'odp'].includes(ext)) return '📽️';
  if (['md', 'markdown'].includes(ext)) return '🗒️';
  if (['js', 'ts', 'go', 'py', 'c', 'cpp', 'h', 'rs', 'java', 'json', 'yml', 'yaml', 'sh', 'html', 'css', 'sql', 'ino'].includes(ext)) return '💻';
  return '📄';
}

const isImage = n => /^image\/(png|jpe?g|gif|webp|bmp|avif)$/.test(n.mime || '');
const isVideo = n => (n.mime || '').startsWith('video/');
const isAudio = n => (n.mime || '').startsWith('audio/');
const isPDF = n => n.mime === 'application/pdf';
const isText = n => (n.mime || '').startsWith('text/') || /\.(md|markdown|json|ya?ml|go|py|js|ts|sh|ino|c|h|cpp|rs|sql|conf|ini|log|toml|env|csv)$/i.test(n.name);
const isMarkdown = n => /\.(md|markdown)$/i.test(n.name);
const canPreview = n => !n.is_dir && (isImage(n) || isVideo(n) || isAudio(n) || isPDF(n) || (isText(n) && n.size < 2 * 1024 * 1024));
const hasThumb = n => !n.is_dir && (isImage(n) || (isVideo(n) && state.usage?.thumbs?.video) || (isPDF(n) && state.usage?.thumbs?.pdf));
const canOffice = n => !n.is_dir && (state.usage?.office_exts || []).includes(extOf(n));
const writable = n => n.can_write !== false;

function toast(msg, err) {
  if ([...$('#toasts').children].some(t => t.textContent === msg && t.classList.contains('err') === !!err)) return;
  const t = h('div', { class: 'toast' + (err ? ' err' : '') }, msg);
  $('#toasts').append(t);
  setTimeout(() => t.remove(), err ? 5000 : 2600);
}
function errorMessage(e) {
  const message = e?.message || String(e);
  return e instanceof TypeError && /fetch|network|load failed/i.test(message)
    ? 'Не удалось связаться с сервером. Проверьте подключение и повторите попытку.' : message;
}
const report = e => toast(errorMessage(e), true);

async function copyText(text) {
  try { await navigator.clipboard.writeText(text); toast('Скопировано'); }
  catch (_) { prompt('Скопируйте вручную:', text); }
}

// ---------- модальные окна ----------
function modal({ title, body, buttons = [], wide = false, full = false, onClose }) {
  const close = () => { ov.remove(); document.removeEventListener('keydown', onKey); onClose && onClose(); };
  const onKey = e => { if (e.key === 'Escape' && !document.querySelector('.ctx')) close(); };
  const footer = h('footer', null, buttons.map(b => h('button', {
    class: 'btn' + (b.primary ? ' primary' : '') + (b.danger ? ' danger' : ''),
    onclick: async ev => {
      ev.target.disabled = true;
      try { if ((await (b.onClick ? b.onClick() : true)) !== false) close(); }
      catch (e) { report(e); }
      finally { ev.target.disabled = false; }
    },
  }, b.label)));
  const m = h('div', { class: 'modal' + (wide ? ' wide' : '') + (full ? ' full' : '') },
    h('header', null, h('span', null, title), h('button', { class: 'icon-btn', onclick: close, title: 'Закрыть' }, '×')),
    h('div', { class: 'body' }, body), buttons.length ? footer : null);
  const ov = h('div', { class: 'overlay', onmousedown: e => { if (e.target === ov) close(); } }, m);
  document.body.append(ov);
  document.addEventListener('keydown', onKey);
  setTimeout(() => { const i = m.querySelector('input[type=text],input[type=password],textarea'); if (i && !i.readOnly) { i.focus(); } }, 30);
  return { close, el: m };
}

function askText(title, label, value = '', okLabel = 'OK', type = 'text') {
  return new Promise(resolve => {
    let done = false;
    const inp = h('input', { type, value });
    const finish = v => { done = true; resolve(v); };
    const m = modal({
      title, body: [h('label', null, label), inp],
      buttons: [{ label: 'Отмена' }, { label: okLabel, primary: true, onClick: () => finish(inp.value.trim()) }],
      onClose: () => { if (!done) resolve(null); },
    });
    inp.addEventListener('keydown', e => { if (e.key === 'Enter') { finish(inp.value.trim()); m.close(); } });
    setTimeout(() => { const dot = value.lastIndexOf('.'); if (dot > 0) inp.setSelectionRange(0, dot); else inp.select(); }, 40);
  });
}

function confirmDialog(title, text, okLabel = 'Удалить', danger = true, cancelLabel = 'Отмена') {
  return new Promise(resolve => {
    let done = false;
    modal({
      title, body: h('p', {style:'white-space:pre-wrap;overflow-wrap:anywhere'}, text),
      buttons: [{ label: cancelLabel }, { label: okLabel, primary: !danger, danger, onClick: () => { done = true; resolve(true); } }],
      onClose: () => { if (!done) resolve(false); },
    });
  });
}

let ctxEl = null;
function contextMenu(x, y, items) {
  closeCtx();
  ctxEl = h('div', { class: 'ctx' }, items.filter(Boolean).map(it => it === '-' ? h('hr') : h('button', {
    class: it.danger ? 'danger' : '', onclick: () => { closeCtx(); it.onClick(); },
  }, h('span', null, it.icon || ''), it.label)));
  document.body.append(ctxEl);
  const r = ctxEl.getBoundingClientRect();
  ctxEl.style.left = Math.max(8, Math.min(x, innerWidth - r.width - 8)) + 'px';
  ctxEl.style.top = Math.max(8, Math.min(y, innerHeight - r.height - 8)) + 'px';
}
function closeCtx() { if (ctxEl) { ctxEl.remove(); ctxEl = null; } }
document.addEventListener('mousedown', e => { if (ctxEl && !ctxEl.contains(e.target)) closeCtx(); });
document.addEventListener('scroll', e => { if (!ctxEl?.contains(e.target)) closeCtx(); }, true);

// ---------- состояние ----------
const state = {
  me: null, usage: null, status: null,
  view: 'files', parent: null, items: [], crumbs: [], canWrite: true, sharedBy: null,
  selected: new Set(), sort: { key: 'name', dir: 1 },
};

// Only a user-selected public URL may leave CloudBox. No session credentials,
// filenames, recipient data, link passwords or arbitrary return addresses.
const chatShare = (() => {
  const key = 'cloudbox.chatShare.v1';
  const ttl = 30 * 60 * 1000;
  const targets = {
    socialnet: { name: 'SocialNet', origin: 'https://social.mangoecosystem.ru' },
    messenger: { name: 'Mango Messenger', origin: 'https://messenger.mangoecosystem.ru' },
  };
  const hash = /^#\/chat-share\/(socialnet|messenger)\/([a-f0-9]{32})$/.exec(location.hash);
  let request = null;
  if (location.hash.startsWith('#/chat-share/')) {
    history.replaceState(null, '', location.pathname);
    if (hash) request = { target: hash[1], nonce: hash[2], until: Date.now() + ttl };
    try {
      if (request) sessionStorage.setItem(key, JSON.stringify(request));
      else sessionStorage.removeItem(key);
    } catch {}
  } else {
    try { request = JSON.parse(sessionStorage.getItem(key)); } catch {}
  }

  function valid() {
    return request && (request.target === 'socialnet' || request.target === 'messenger') &&
      typeof request.nonce === 'string' && /^[a-f0-9]{32}$/.test(request.nonce) &&
      Number.isSafeInteger(request.until) && request.until > Date.now() && request.until <= Date.now() + ttl;
  }
  const target = valid() ? targets[request.target] : null;
  let pending = false, expiryTimer;
  function finish() {
    request = null;
    clearTimeout(expiryTimer);
    try { sessionStorage.removeItem(key); } catch {}
    document.body.classList.remove('chat-share-mode');
    document.querySelectorAll('.chat-share-banner,.chat-share-action,.chat-share-hint').forEach(el => el.remove());
  }
  if (target) {
    document.body.classList.add('chat-share-mode');
    expiryTimer = setTimeout(() => {
      finish();
      toast('Время выбора истекло. Откройте CloudBox заново из нужного чата.', true);
    }, request.until - Date.now());
  } else if (request) finish();

  function banner() {
    if (!valid()) return null;
    const close = 'Выйти из режима выбора для чата';
    return h('section', { class: 'chat-share-banner', 'aria-label': 'Выбор для чата' },
      h('div', null,
        h('strong', null, 'Черновик в ' + target.name),
        h('div', null, 'Нажмите 🔗 у файла или папки, затем «Вставить в чат». Можно загрузить новый файл.')),
      h('a', { class: 'btn', href: '#/shares' }, 'Мои ссылки'),
      h('button', { class: 'icon-btn', title: close, 'aria-label': close, onclick: finish }, '×'));
  }
  function activeLink(sh) {
    return typeof sh.url === 'string' && /^https:\/\/cloud\.mangoecosystem\.ru\/s\/[A-Za-z0-9_-]{16,128}$/.test(sh.url) &&
      (sh.expires_at == null || Date.parse(sh.expires_at) > Date.now());
  }
  function deliver(url) {
    const { nonce } = request;
    if (request.target === 'socialnet') {
      // COOP isolates the SocialNet window. Its same-origin return page
      // passes the fragment to the original tab over a private channel.
      finish();
      location.replace(target.origin + '/?cloudbox=return#' + nonce + '/' + url.split('/').pop());
      return;
    }
    const chat = window.opener;
    if (!chat || chat.closed) return Promise.resolve(false);
    return new Promise(resolve => {
      const done = ok => {
        clearTimeout(timer);
        removeEventListener('message', receive);
        resolve(ok);
      };
      const receive = event => {
        if (event.source !== chat || event.origin !== target.origin || !valid() ||
            event.data?.type !== 'mango.cloudbox.accept.v1' || event.data.nonce !== nonce) return;
        done(true);
        finish();
        window.close();
      };
      const timer = setTimeout(() => done(false), 3500);
      addEventListener('message', receive);
      try { chat.postMessage({ type: 'mango.cloudbox.share.v1', nonce, url }, target.origin); }
      catch { done(false); }
    });
  }
  function action(sh) {
    if (!valid() || !activeLink(sh)) return null;
    const status = h('span', { class: 'hint', role: 'status' });
    const insert = async () => {
      if (pending || !valid()) return;
      pending = button.disabled = true;
      status.textContent = 'Проверяем ссылку…';
      try {
        const links = await api('GET', '/api/shares?node=' + encodeURIComponent(sh.node_id));
        if (!valid() || !button.isConnected) return;
        if (!links.some(link => link.id === sh.id && link.url === sh.url && activeLink(link))) {
          status.textContent = 'Ссылка больше не действует. Обновите список.';
          return;
        }
        status.textContent = 'Возвращаемся в чат…';
        if (await deliver(sh.url) === false) {
          status.textContent = 'Чат не подтвердил вставку. Проверьте черновик. Если ссылки нет, нажмите «Копировать» и вставьте её вручную.';
        }
      } catch (e) { status.textContent = errorMessage(e); }
      finally { pending = button.disabled = false; }
    };
    const button = h('button', { type: 'button', class: 'btn primary', onclick: insert,
      title: 'Добавить ссылку в черновик ' + target.name }, 'Вставить в чат');
    return h('div', { class: 'chat-share-action' }, button, status);
  }
  function hint() {
    return valid() ? h('p', { class: 'chat-share-hint' },
      'В черновик ' + target.name + ' попадёт только ссылка. Пароль передайте отдельно. Отправку вы подтвердите в чате.') : null;
  }
  return { valid, finish, banner, hint, action };
})();

// ---------- вход ----------
async function boot() {
  registerSW();
  let st;
  try { st = await api('GET', '/api/auth/status'); } catch (e) { document.body.textContent = 'Сервер недоступен: ' + e.message; return; }
  state.status = st;
  if (location.hash.startsWith('#/recovery?')) { renderRecovery(); return; }
  if (st.logged_in) { await loadMe(); renderApp(); } else renderAuth(st);
}

async function loadMe() {
  const d = await api('GET', '/api/me');
  state.me = d.user; state.usage = d; window.mangoMotion.sync(d.user.id);
}

function renderAuth(st) {
  const afterLogin = /^#\/file-id\/[0-9a-f-]{36}$/i.test(location.hash) ? '/' + location.hash : '/';
  const returnQuery = afterLogin === '/' ? '' : '?return_to=' + encodeURIComponent(afterLogin);
  let mode = 'login';
  let ticket = null;
  const root = $('#root');
  const urlErr = new URLSearchParams(location.hash.split('?')[1] || '').get('error');
  const draw = () => {
    const err = h('div', { class: 'error' }, urlErr && mode === 'login' && !ticket ? urlErr : '');
    if (ticket) {
      const code = h('input', { type: 'text', inputmode: 'numeric', autocomplete: 'one-time-code', placeholder: '123456 или код восстановления' });
      const submit = async e => {
        e.preventDefault(); err.textContent = '';
        try { await api('POST', '/api/auth/totp', { ticket, code: code.value.trim() }); history.replaceState(null, '', afterLogin); await loadMe(); renderApp(); }
        catch (ex) { err.textContent = ex.message; if (ex.status === 401) { ticket = null; setTimeout(draw, 1500); } }
      };
      root.replaceChildren(h('div', { class: 'auth' }, h('form', { class: 'auth-card', onsubmit: submit },
        h('div', { class: 'logo' }, h('div', { class: 'logo-mark' }, '☁'), 'CloudBox'),
        h('h1', null, 'Подтверждение входа'),
        h('div', { class: 'hint' }, 'Введите 6-значный код из приложения-аутентификатора или один из кодов восстановления.'),
        h('label', null, 'Код'), code,
        h('button', { class: 'btn primary', type: 'submit' }, 'Подтвердить'), err,
        h('div', { class: 'auth-switch' }, h('a', { href: '#', onclick: e => { e.preventDefault(); ticket = null; draw(); } }, 'Назад')))));
      code.focus();
      return;
    }
    const user = h('input', { type: 'text', autocomplete: 'username', autocapitalize: 'off' });
    const pass = h('input', { type: 'password', autocomplete: mode === 'login' ? 'current-password' : 'new-password' });
    const submit = async e => {
      e.preventDefault(); err.textContent = '';
      try {
        const r = await api('POST', mode === 'login' ? '/api/auth/login' : '/api/auth/register', { username: user.value.trim(), password: pass.value });
        if (r.totp_required) { ticket = r.ticket; draw(); return; }
        history.replaceState(null, '', afterLogin);
        await loadMe(); renderApp();
      } catch (ex) { err.textContent = ex.message; }
    };
    const pwForm = st.password_login ? [
      h('label', null, 'Имя пользователя'), user,
      h('label', null, 'Пароль'), pass,
      h('button', { class: 'btn primary', type: 'submit' }, mode === 'login' ? 'Войти' : 'Создать учётную запись'),
    ] : [];
    root.replaceChildren(h('div', { class: 'auth' }, h('form', { class: 'auth-card', onsubmit: submit },
      h('div', { class: 'logo' }, h('div', { class: 'logo-mark' }, '☁'), 'CloudBox'),
      h('h1', null, mode === 'login' ? 'Вход' : 'Регистрация'),
      st.first_user ? h('div', { class: 'hint' }, 'Первый запуск. Администратор создаётся владельцем сервера через команду cloudbox useradd -admin.') : null,
      pwForm,
      st.mango_id && mode === 'login' ? h('a', { class: 'btn primary', style: 'width:100%;justify-content:center;margin-top:10px;padding:10px;background:#ffa000;color:#171717', href: '/api/auth/oidc/mango/start' + returnQuery }, 'Войти с Mango ID') : null,
      st.oidc && mode === 'login' ? h('a', { class: 'btn' + (st.password_login ? '' : ' primary'), style: 'width:100%;justify-content:center;margin-top:10px;padding:10px', href: '/api/auth/oidc/start' + returnQuery }, '🔐 ' + st.oidc_name) : null,
      err,
      st.password_recovery && mode === 'login' ? h('button', { type: 'button', class: 'btn', onclick: () => renderRecovery(true) }, 'Забыли пароль?') : null,
      st.registration_open ? h('div', { class: 'auth-switch' },
        mode === 'login' ? 'Нет аккаунта? ' : 'Уже есть аккаунт? ',
        h('a', { href: '#', onclick: e => { e.preventDefault(); mode = mode === 'login' ? 'register' : 'login'; draw(); } },
          mode === 'login' ? 'Зарегистрироваться' : 'Войти')) : null,
    )));
    if (st.password_login) user.focus();
  };
  draw();
}

// ---------- каркас ----------
function renderRecovery(forgot = false) {
  const params = new URLSearchParams(location.hash.split('?')[1] || '');
  const token = params.get('token'), purpose = params.get('purpose');
  // Keep the token only in memory after opening the link.
  history.replaceState(null, '', location.pathname + '#/recovery');
  const user = h('input', { autocomplete: 'username', required: true });
  const pass = h('input', { type: 'password', autocomplete: 'new-password', minlength: 8, maxlength: 1024, required: true });
  const again = h('input', { type: 'password', autocomplete: 'new-password', required: true });
  const message = h('p', { role: 'status' });
  const button = h('button', { class: 'btn primary', type: 'submit' }, forgot ? 'Отправить письмо' : purpose === 'verify' ? 'Подтвердить email' : 'Сохранить пароль');
  const form = h('form', { class: 'auth-card', onsubmit: async e => {
    e.preventDefault(); button.disabled = true; message.textContent = '';
    try {
      if (forgot) {
        await api('POST', '/api/auth/forgot', { username: user.value.trim() });
        message.textContent = 'Если у аккаунта есть подтверждённый email, на него придёт ссылка. Проверьте также папку «Спам».';
      } else {
        if (purpose === 'reset' && pass.value !== again.value) throw new Error('Пароли не совпадают');
        await api('POST', '/api/auth/recovery', { token, purpose, password: pass.value });
        pass.value = ''; again.value = '';
        message.textContent = purpose === 'verify' ? 'Email подтверждён.' : 'Пароль изменён. Войдите заново. Пароли приложений отозваны — создайте новые в настройках.';
      }
      button.remove();
    } catch (ex) { message.textContent = ex.message; button.disabled = false; }
  } }, h('h1', null, forgot ? 'Восстановление пароля' : purpose === 'verify' ? 'Подтверждение email' : 'Новый пароль'),
    forgot ? [h('label', null, 'Имя пользователя'), user] : purpose === 'reset' ? [
      h('label', null, 'Новый пароль'), pass, h('label', null, 'Повторите пароль'), again,
      h('p', { class: 'hint' }, 'Двухфакторная защита останется включённой. Восстановление пароля аккаунта не восстанавливает ключи E2E-папок.')
    ] : null, button, message, h('a', { href: '/', onclick: e => { e.preventDefault(); history.replaceState(null, '', location.pathname); boot(); } }, 'Вернуться ко входу'));
  $('#root').replaceChildren(h('div', { class: 'auth' }, form));
}

addEventListener('hashchange', () => {
  if (location.hash.startsWith('#/recovery?')) renderRecovery();
});

let els = {};

const NAV = [
  ['files', '📁', 'Все файлы'], ['recent', '🕘', 'Недавние'], ['favorites', '⭐', 'Избранное'], ['shared', '👥', 'Доступно мне'],
  ['talk', '💬', 'Чат'], ['mail', '✉️', 'Почта'], ['gallery', '🖼️', 'Галерея'], ['notes', '🗒️', 'Заметки'], ['calendar', '📅', 'Календарь'], ['contacts', '📇', 'Контакты'],
  ['shares', '🔗', 'Мои ссылки'], ['activity', '📜', 'Журнал'], ['trash', '🗑️', 'Корзина'], ['settings', '⚙️', 'Настройки'], ['help', '❔', 'Помощь'],
];

// Native links keep navigation, opening in a new tab and keyboard activation.
// Each disclosure fetches only its own directory. Never list encrypted contents.
function folderTree(home) {
  let current, path = new Set();
  const refresh = new WeakMap();
  const root = h('div', { class: 'folder-tree' });
  home.before(root);
  const branch = (folder, link) => {
    const id = folder?.id || null;
    const label = folder?.name || 'Дерево папок';
    const row = h('div', { class: 'tree-row' }, link);
    const item = h(folder ? 'li' : 'div', null, row);
    if (folder?.e2e) return item;
    const children = h('ul', { hidden: true, 'aria-label': label });
    item.append(children);
    const toggle = h('button', { type: 'button', class: 'tree-toggle', onclick: () => expand(children.hidden) },
      h('span', { 'aria-hidden': 'true' }));
    row.append(toggle);
    let ticket = 0;
    function expand(open) {
      toggle.setAttribute('aria-expanded', String(open));
      toggle.title = (open ? 'Свернуть' : 'Развернуть') + ' · ' + label;
      toggle.setAttribute('aria-label', toggle.title);
      children.hidden = !open;
      if (open) populate();
      else { ticket++; children.replaceChildren(); }
    }
    async function populate() {
      const request = ++ticket;
      const message = h('li', { class: 'tree-note', role: 'status' }, 'Загрузка…');
      children.replaceChildren(message);
      try {
        const nodes = current?.id === id ? current.items :
          (await api('GET', '/api/files' + (id ? '?parent=' + encodeURIComponent(id) : ''))).items;
        if (request !== ticket || !item.isConnected) return;
        const dirs = nodes.filter(n => n.is_dir).sort((a, b) => a.name.localeCompare(b.name, 'ru', { numeric: true }));
        if (!dirs.length) { message.textContent = 'Нет вложенных папок'; return; }
        children.replaceChildren(...dirs.map(n => {
          const href = (n.e2e ? '#/e2e/' : '#/files/') + encodeURIComponent(n.id);
          const a = h('a', { href, title: n.name, 'data-folder': n.id, 'aria-current': current?.id === n.id ? 'page' : null },
            h('span', { class: 'tree-name' }, n.name), n.e2e && h('span', { 'aria-label': 'Зашифровано' }, '🔒'));
          if (current?.id === n.id) home.removeAttribute('aria-current');
          return branch(n, a);
        }));
      } catch {
        if (request === ticket) message.replaceChildren(h('button', { type: 'button', class: 'btn', onclick: populate }, 'Повторить'));
      }
    }
    expand(false);
    refresh.set(link, () => {
      if (!current) expand(false);
      else if (folder || !children.hidden) expand(true);
    });
    if (path.has(id)) expand(true);
    return item;
  };
  root.append(branch(null, home));
  root.addEventListener('keydown', e => {
    const row = e.target.closest('.tree-row');
    if (!row || e.altKey || e.ctrlKey || e.metaKey) return;
    const toggle = $('button', row), expanded = toggle?.getAttribute('aria-expanded') === 'true';
    const links = [...root.querySelectorAll('.tree-row a')];
    const i = links.indexOf($('a', row));
    if (e.key === 'ArrowDown') links[i + 1]?.focus();
    else if (e.key === 'ArrowUp') links[i - 1]?.focus();
    else if (e.key === 'ArrowRight' && expanded) row.nextElementSibling.querySelector('a')?.focus();
    else if (e.key === 'ArrowLeft' && !expanded) row.closest('ul')?.previousElementSibling.querySelector('a').focus();
    else if (e.key === 'ArrowLeft' || e.key === 'ArrowRight') toggle?.click();
    else return;
    e.preventDefault();
  });
  return (id, data) => {
    current = data && !data.shared_by ? { id, items: data.items } : null;
    path = new Set(current ? data.breadcrumbs.map(c => c.id) : []);
    const selected = current && [...root.querySelectorAll('[data-folder]')].find(a => a.dataset.folder === id);
    if (selected) {
      home.removeAttribute('aria-current');
      selected.setAttribute('aria-current', 'page');
    }
    // Reuse expanded ancestors while navigating. A deep link may need the full path.
    refresh.get(selected || home)?.();
  };
}

function renderApp() {
  const navItem = (id, ico, label) => h('a', { href: '#/' + id, 'data-view': id }, h('span', { class: 'ico' }, ico), label);
  els.quota = h('div', { class: 'quota' });
  els.tags = h('div', { class: 'nav-tags' });
  els.nav = h('nav', { class: 'nav' }, NAV.map(n => navItem(...n)), state.me.is_admin ? navItem('admin', '🛠️', 'Администрирование') : null);
  els.crumbs = h('div', { class: 'crumbs' });
  els.search = h('input', { type: 'search', class: 'search', placeholder: 'Найти файл или текст в документе…', 'aria-label': 'Поиск файлов' });
  els.scope = h('select', {class:'search-scope','aria-label':'Область поиска'},
    h('option',{value:'mine'},'Мои файлы'), h('option',{value:'shared'},'Доступные мне'));
  const runSearch = () => {
    const query = els.search.value.trim();
    const hash = query ? '#/search/' + encodeURIComponent(query) + (els.scope.value==='shared'?'?scope=shared':'') :
      (els.scope.value === 'shared' ? '#/shared' : '#/files');
    if (hash === location.hash) route();
    else location.hash = hash;
  };
  els.search.addEventListener('keydown', e => { if (e.key === 'Enter') runSearch(); });
  els.scope.onchange = () => { if (els.search.value.trim()) runSearch(); else els.search.focus(); };
  els.fileInput = h('input', { type: 'file', multiple: true, class: 'hidden', onchange: e => { uploadFiles([...e.target.files].map(f => ({ file: f, path: '' }))); e.target.value = ''; } });
  els.dirInput = h('input', { type: 'file', webkitdirectory: true, class: 'hidden', onchange: e => {
    uploadFiles([...e.target.files].map(f => ({ file: f, path: f.webkitRelativePath.split('/').slice(0, -1).join('/') }))); e.target.value = '';
  } });
  els.actions = h('div', { class: 'actions' },
    h('button', { class: 'btn', onclick: newMenu, title: 'Создать' }, '＋', h('span', { class: 'lbl' }, 'Создать')),
    h('button', { class: 'btn', onclick: () => els.dirInput.click(), title: 'Загрузить папку' }, '📂', h('span', { class: 'lbl' }, 'Папку')),
    uploadButton(),
    els.fileInput, els.dirInput);
  els.bellCount = h('span', { class: 'bell-count hidden' });
  els.bell = h('button', { class: 'icon-btn bell', title: 'Уведомления', onclick: e => openNotifications(e.currentTarget) }, '🔔', els.bellCount);
  els.content = h('div', { class: 'content' });
  els.app = h('div', { class: 'app' },
    h('aside', { class: 'sidebar' },
      h('a', { class: 'logo', href: '#/files', 'aria-label': 'CloudBox — все файлы' }, h('div', { class: 'logo-mark' }, '☁'), 'CloudBox'),
      els.nav, els.tags, h('div', { class: 'spacer' }), els.quota,
      h('div', { class: 'userbox' }, h('span', null, '👤 ', state.me.username),
        h('button', { class: 'icon-btn', title: 'Выйти', onclick: logout }, '⎋'))),
    h('main', { class: 'main' },
      h('div', { class: 'topbar' },
        h('button', { class: 'icon-btn menu-toggle', 'aria-label': 'Открыть меню', onclick: () => els.app.classList.toggle('menu-open') }, '☰'),
        els.crumbs, h('div',{class:'file-search'},els.scope,els.search), els.actions, els.bell),
      chatShare.banner(), els.content));
  $('#root').replaceChildren(els.app);
  els.syncTree = folderTree($('[data-view="files"]', els.nav));
  els.nav.addEventListener('click', e => { if (e.target.closest('a')) els.app.classList.remove('menu-open'); });
  setupDrop();
  setupKeys();
  renderQuota();
  renderUnread(state.usage.unread);
  loadSidebarTags();
  setInterval(pollNotifications, 60000);
  addEventListener('hashchange', route);
  route();
  receiveSharedFiles();
  Talk.start();
  Talk.setUnread(state.usage.talk_unread);
}

async function duplicateReport(offset=0) {
  const en=document.documentElement.lang==='en';
  const tr=(ru,english)=>en?english:ru;
  try {
    const {items,more}=await api('GET','/api/duplicates?offset='+offset);
    const body=h('div',null,h('p',null,tr('Сравниваются текущие версии ваших непустых файлов без сквозного шифрования. Ничего не удаляется.','Checks your current, nonempty files without end-to-end encryption. Nothing is deleted.')));
    const m=modal({title:tr('Одинаковые файлы','Duplicate files'),body});
    if(!items.length)body.append(h('p',null,tr('Совпадений нет','No matches')));
    let group;
    for(const f of items){
      if(group!==f.group){
        group=f.group;
        body.append(h('h3',null,tr('Группа ','Group ')+group+' · '+f.copies+' × '+fmtSize(f.size)));
      }
      body.append(h('p',null,h('a',{href:'#/file/'+f.id,onclick:m.close},f.name)));
    }
    const page=(label,n)=>h('button',{class:'btn',onclick:()=>{m.close();duplicateReport(n)}},label);
    if(offset)body.append(page(tr('Назад','Previous'),offset-100));
    if(more)body.append(page(tr('Далее','Next'),offset+100));
  } catch(e){report(e)}
}

function renderQuota() {
  const u = state.usage; if (!u) return;
  const pct = u.quota_bytes > 0 ? Math.min(100, u.used_bytes / u.quota_bytes * 100) : 0;
  els.quota.replaceChildren(...[
    h('button',{class:'btn',onclick:()=>duplicateReport()},document.documentElement.lang==='en'?'Find duplicates':'Найти копии'),
    h('button', {class:'btn', onclick:() => runFileTool('pairs')}, 'Похожие фото'),
    h('div', null, 'Занято ', fmtSize(u.used_bytes), u.quota_bytes > 0 ? ' из ' + fmtSize(u.quota_bytes) : ''),
    u.quota_bytes > 0 ? h('div', { class: 'bar' + (pct > 90 ? ' warn' : '') }, h('div', { style: `width:${pct}%` })) : null].filter(Boolean));
}

async function refreshUsage() { try { const d = await api('GET', '/api/me'); state.usage = d; renderQuota(); renderUnread(d.unread); } catch (_) {} }

async function logout() {
  window.mangoMotion.sync();
  chatShare.finish();
  const result = await api('POST', '/api/auth/oidc/logout').catch(() => null);
  if (result?.logout_url) { location.assign(result.logout_url); return; }
  location.hash = ''; location.reload();
}

async function loadSidebarTags() {
  try {
    const tags = await api('GET', '/api/tags');
    els.tags.replaceChildren(...(tags.length ? [h('div', { class: 'nav-title' }, 'Теги')] : []),
      ...tags.map(t => h('a', { href: '#/tag/' + t.id, 'data-view': 'tag-' + t.id }, h('span', { class: 'dot', style: `background:${t.color}` }), t.name,
        t.count ? h('span', { class: 'cnt' }, t.count) : null)));
  } catch (_) {}
}

// ---------- маршрутизация ----------
let routeRevision = 0;
function route() {
  const revision = ++routeRevision;
  Connections.stop();
  if (location.hash.startsWith('#/recovery')) return;
  const [hpath] = location.hash.replace(/^#\/?/, '').split('?');
  const parts = hpath.split('/');
  const view = parts[0] || 'files';
  state.view = view; state.selected.clear();
  if (view !== 'files') els.syncTree(null, null);
  state.sharedBy = null;
  window.CloudWorkspace?.reset();
  const navKey = view === 'tag' ? 'tag-' + parts[1] : view === 'talk-external' ? 'talk' : view;
  for (const a of document.querySelectorAll('.nav a, .nav-tags a')) a.classList.toggle('active', a.dataset.view === navKey);
  els.actions.classList.toggle('hidden', view !== 'files' || !state.canWrite && !!parts[1]);
  if (view !== 'search') els.search.value = '';
  const sharedSearch = view === 'shared' || (view === 'search' && new URLSearchParams(location.hash.split('?')[1] || '').get('scope') === 'shared');
  els.scope.value = sharedSearch ? 'shared' : 'mine';
  els.content.className = 'content';
  // Do not leave the previous screen visible while the new request is pending.
  els.content.replaceChildren(h('div', { class: 'empty', role: 'status' }, 'Загрузка…'));
  setCrumbs([{ label: 'Загрузка…' }]);
  state.items = [];
  if (view !== 'talk' && typeof Talk !== 'undefined') Talk.view = null;
  if (view === 'files') els.actions.classList.add('hidden');
  const run = {
    files: () => viewFiles(parts[1] || null),
    file: () => openFileLink(parts[1]),
    'file-id': () => openPrivateLink(parts[1]),
    recent: viewRecent, favorites: viewFavorites, shared: viewShared,
    tag: () => viewTag(+parts[1]),
    search: () => viewSearch(decodeURIComponent(parts.slice(1).join('/')), sharedSearch),
    talk: () => viewTalk(parts[1] || null), mail: viewMail, e2e: () => viewE2E(parts[1]),
    'talk-external': () => Connections.viewChat(parts[1], parts[2]),
    gallery: viewGallery, notes: () => viewNotes(parts[1]), calendar: viewCalendar, contacts: viewContacts,
    activity: viewActivity, trash: viewTrash, shares: viewShares, settings: viewSettings, admin: viewAdmin,
    receive: () => viewFiles(null), help: () => Connections.help(parts[1]),
  }[view] || (() => viewFiles(null));
  Promise.resolve().then(run).catch(e => {
    if (revision !== routeRevision) return;
    els.content.className = 'content';
    els.syncTree(null, null);
    els.actions.classList.add('hidden');
    setCrumbs([{ label: 'Раздел недоступен' }]);
    els.content.replaceChildren(h('div', { class: 'empty', role: 'alert' },
      h('h2', {}, 'Не удалось загрузить раздел'), h('p', {}, errorMessage(e)),
      h('button', { class: 'btn primary', onclick: route }, 'Повторить')));
  });
}

function setCrumbs(list) {
  const kids = [];
  list.forEach((c, i) => {
    if (i) kids.push(h('span', { class: 'sep' }, '›'));
    const last = i === list.length - 1;
    kids.push(c.href && !last ? h('a', { href: c.href, 'data-drop': c.id === undefined ? null : (c.id || 'root') }, c.label) : h('span', { class: last ? 'cur' : '' }, c.label));
  });
  els.crumbs.replaceChildren(...kids);
  for (const a of els.crumbs.querySelectorAll('a[data-drop]')) attachDropTarget(a, a.dataset.drop === 'root' ? null : a.dataset.drop);
}

// ---------- файлы ----------
async function viewFiles(parentId) {
  const revision = routeRevision;
  state.parent = parentId;
  const d = await api('GET', '/api/files' + (parentId ? '?parent=' + parentId : ''));
  if (revision !== routeRevision || state.view !== 'files' && state.view !== 'receive' || state.parent !== parentId) return;
  els.syncTree(parentId, d);
  state.items = d.items; state.crumbs = d.breadcrumbs; state.canWrite = d.can_write; state.sharedBy = d.shared_by || null;
  if (state.sharedBy) {
    els.scope.value = 'shared';
    const release = watchAccess(async () => {
      try {
        const after = await api('GET','/api/files/'+parentId);
        if (revision===routeRevision && after.can_write!==d.can_write) route();
      } catch {
        if (revision===routeRevision) route();
      }
    });
    Connections.cleanups.push(release);
  }
  els.actions.classList.toggle('hidden', !d.can_write);
  const head = d.shared_by
    ? [{ label: 'Доступно мне', href: '#/shared' }]
    : [{ label: 'Все файлы', href: '#/files', id: null }];
  setCrumbs([...head, ...d.breadcrumbs.map(c => ({ label: c.name, href: '#/files/' + c.id, id: c.id }))]);
  drawList({
    emptyText: d.can_write ? 'Папка пуста. Перетащите сюда файлы или нажмите «Загрузить».' : 'Папка пуста.',
    banner: d.shared_by ? `Папка пользователя ${d.shared_by}` + (d.can_write ? ' — можно изменять' : ' — только просмотр') : null,
  });
}

// A slower request must never replace a newer route, even for two searches.
async function loadFileList(url, options) {
  const revision = routeRevision;
  const items = await api('GET', url);
  if (revision !== routeRevision) return;
  state.items = items;
  drawList(options);
}

function viewRecent() {
  setCrumbs([{ label: 'Недавние' }]);
  return loadFileList('/api/recent', { emptyText: 'Пока ничего нет.', noSort: true, showPath: true });
}

// A hub signal covers revocation and membership changes. A short poll
// covers deadlines, missed signals and sessions on a different replica.
function watchAccess(refresh) {
  const visible = () => { if (!document.hidden) refresh(); };
  const timer = setInterval(visible, 15000);
  window.addEventListener('cloudbox-access-changed', refresh);
  window.addEventListener('focus', visible);
  document.addEventListener('visibilitychange', visible);
  return () => {
    clearInterval(timer);
    window.removeEventListener('cloudbox-access-changed', refresh);
    window.removeEventListener('focus', visible);
    document.removeEventListener('visibilitychange', visible);
  };
}

// Discard older responses on navigation or when a fresh rights check wins.
async function liveFileList(url, opts, refresh = true) {
  const revision = routeRevision;
  let serial = 0;
  const load = async () => {
    const ticket = ++serial;
    try {
      const rows = await api('GET', url);
      if (revision !== routeRevision || ticket !== serial) return;
      state.items = Array.isArray(rows) ? rows : [rows];
      const ids = new Set(state.items.map(n => n.id));
      for (const id of state.selected) if (!ids.has(id)) state.selected.delete(id);
      drawList(opts);
    } catch (e) {
      if (revision !== routeRevision || ticket !== serial) return;
      state.items = [];
      state.selected.clear();
      drawList({emptyText: 'Не удалось проверить доступ. Обновите список.'});
      throw e;
    }
  };
  if (refresh) Connections.cleanups.push(watchAccess(() => load().catch(report)));
  await load();
}

async function viewFavorites() {
  setCrumbs([{label: 'Избранное'}]);
  await liveFileList('/api/favorites', {emptyText:'Выберите «В избранное» в меню файла или папки.'});
}

async function viewShared() {
  setCrumbs([{label: 'Доступно мне'}]);
  await liveFileList('/api/shared-with-me', {emptyText:'С вами пока никто не поделился файлами.',showOwner:true});
}

async function viewTag(id) {
  const revision = routeRevision, tags = await api('GET', '/api/tags');
  if (revision !== routeRevision) return;
  const t = tags.find(x => x.id === id);
  setCrumbs([{label: 'Тег: ' + (t ? t.name : '?')}]);
  await liveFileList(`/api/tags/${id}/files`, {emptyText:'Нет файлов с этим тегом.'});
}

async function viewSearch(q, shared = false) {
  els.search.value = q;
  setCrumbs([{label: 'Поиск «' + q + '»'}]);
  const query = 'q='+encodeURIComponent(q)+(shared?'&scope=shared':'');
  await liveFileList('/api/search?' + query, {emptyText:'Ничего не найдено. Попробуйте другую область поиска или запрос.',
    showPath:!shared, noSort:true}, shared);
}

async function openPrivateLink(id) {
  if (!/^[0-9a-f-]{36}$/i.test(id || '')) throw new Error('Неверная ссылка');
  setCrumbs([{label:'Файл по ссылке'}]);
  const revision = routeRevision;
  await liveFileList('/api/files/' + id, {emptyText:'Доступ к файлу закрыт.'});
  if (revision !== routeRevision) return;
  const n = state.items[0];
  if (n?.is_dir) { location.hash = '#/files/' + n.id; return; }
  if (n && canPreview(n)) preview(n, [n]);
}

async function openFileLink(id) {
  const revision = routeRevision;
  // ссылка из уведомления: открыть папку файла и панель свойств
  try {
    const n = await api('GET', '/api/files/' + id);
    if (revision !== routeRevision) return;
    if(n.owner) { location.hash = '#/file-id/' + n.id; return; }
    history.replaceState(null, '', '#/files/' + (n.parent_id || ''));
    state.view = 'files';
    await viewFiles(n.parent_id || null);
    if (revision === routeRevision) detailsPanel(n, 'comments');
  } catch (e) {
    if (revision !== routeRevision) return;
    report(e);
    location.hash = '#/files';
  }
}

function sortedItems() {
  const { key, dir } = state.sort;
  return [...state.items].sort((a, b) => {
    if (a.is_dir !== b.is_dir) return a.is_dir ? -1 : 1;
    let r = 0;
    if (key === 'size') r = a.size - b.size;
    else if (key === 'date') r = new Date(a.updated_at) - new Date(b.updated_at);
    else r = a.name.localeCompare(b.name, 'ru', { numeric: true, sensitivity: 'base' });
    return r * dir;
  });
}

let lastListOpts = {};
function drawList(opts = lastListOpts) {
  lastListOpts = opts;
  if (window.CloudWorkspace) return CloudWorkspace.draw(opts);
  drawBaseList(opts);
}
function drawBaseList(opts = lastListOpts) {
  const items = opts.noSort ? state.items : sortedItems();
  const kids = [];
  if (opts.banner) kids.push(h('div', { class: 'banner' }, '👥 ', opts.banner));
  if (state.selected.size) {
    const sel = items.filter(n => state.selected.has(n.id));
    const canW = sel.every(writable) && (state.view !== 'files' || state.canWrite);
    kids.push(h('div', { class: 'selbar' },
      h('span', { class: 'count' }, 'Выбрано: ' + sel.length),
      sel.length && sel.every(n => !n.is_dir && !n.e2e && isPDF(n)) ?
        h('button', {class:'btn', onclick:() => runFileTool('assemble', sel)}, 'Собрать PDF') : null,
      sel.length >= 2 && sel.every(canCleanPhoto) ?
        h('button', {class:'btn', onclick:() => runFileTool('pairs', sel)}, 'Похожие фото') : null,
      canW ? h('button', { class: 'btn', onclick: () => moveDialog(sel, false) }, 'Переместить') : null,
      h('button', { class: 'btn', onclick: () => moveDialog(sel, true) }, 'Копировать к себе'),
      canW ? h('button', { class: 'btn danger', onclick: () => trashNodes(sel) }, 'Удалить') : null,
      h('button', { class: 'btn ghost', onclick: () => { state.selected.clear(); drawList(); } }, 'Снять выделение')));
  }
  if (!items.length) {
    kids.push(h('div', { class: 'empty' }, h('div', { class: 'big' }, '☁'), opts.emptyText));
    els.content.replaceChildren(...kids);
    return;
  }
  const th = (key, label, cls) => h('th', {
    class: cls + (opts.noSort ? '' : ' sortable'),
    onclick: opts.noSort ? null : () => { state.sort = { key, dir: state.sort.key === key ? -state.sort.dir : 1 }; drawList(); },
  }, label, !opts.noSort && state.sort.key === key ? (state.sort.dir > 0 ? ' ↑' : ' ↓') : '');
  const allBox = h('input', { type: 'checkbox', checked: items.length && items.every(n => state.selected.has(n.id)),
    onchange: e => { items.forEach(n => e.target.checked ? state.selected.add(n.id) : state.selected.delete(n.id)); drawList(); } });
  kids.push(h('table', { class: 'files' },
    h('thead', null, h('tr', null, h('th', { class: 'c-check' }, allBox), th('name', 'Имя', ''), th('size', 'Размер', 'c-size'), th('date', 'Изменён', 'c-date'), h('th', { class: 'c-act' }))),
    h('tbody', null, items.map(n => fileRow(n, opts, items)))));
  els.content.replaceChildren(...kids);
}

function thumbIcon(n, size = 128) {
  const icon = h('div', { class: 'ficon' + (n.is_dir ? ' dir' : '') }, iconFor(n));
  if (hasThumb(n)) {
    const img = h('img', { loading: 'lazy', alt: '', src: `/api/files/${n.id}/thumb?s=${size}` });
    img.onerror = () => img.replaceWith(iconFor(n));
    icon.replaceChildren(img);
    if (isVideo(n)) icon.append(h('span', { class: 'play' }, '▶'));
  }
  return icon;
}

async function toggleFavorite(n) {
  const revision = routeRevision;
  const favorite = !n.favorite;
  try {
    await api(favorite ? 'PUT' : 'DELETE', `/api/files/${n.id}/favorite`);
    if (revision !== routeRevision) return;
    n.favorite = favorite;
    if (!favorite && state.view === 'favorites') {
      state.selected.delete(n.id);
      state.items = state.items.filter(item => item.id !== n.id);
    }
    drawList();
  } catch (e) { report(e); }
}

function fileRow(n, opts, list) {
  const sub = [];
  if (opts.showPath && n.path) sub.push(n.path);
  if (n.owner) sub.push(n.owner + ' · ' + n.id.slice(0,8) + (n.can_write ? ' · можно изменять' : ' · только просмотр'));
  if (n.snippet) sub.push(n.snippet);
  const name = h('button', { type: 'button', class: 'fname', onclick: e => { e.stopPropagation(); window.CloudWorkspace && !n.is_dir ? CloudWorkspace.open(n) : openNode(n, list); } },
    thumbIcon(n),
    h('div', { style: 'min-width:0' },
      h('div', { class: 'nm', title: n.name }, n.name,
        n.shared ? h('span', { class: 'mini', title: 'Есть общий доступ' }, ' 👥') : null,
        (n.tags || []).map(t => h('span', { class: 'tag', style: `background:${t.color}` }, t.name))),
      sub.map(s => h('div', { class: 'sub' + (n.snippet && s === n.snippet ? ' snippet' : '') }, s))));
  const box = h('input', { type: 'checkbox', 'aria-label': 'Выбрать ' + n.name, checked: state.selected.has(n.id),
    onclick: e => e.stopPropagation(),
    onchange: e => { e.target.checked ? state.selected.add(n.id) : state.selected.delete(n.id); drawList(); } });
  const starLabel = n.favorite ? 'Убрать из избранного' : 'В избранное';
  const star = h('button', { class: 'icon-btn star' + (n.favorite ? ' on' : ''), title: starLabel, 'aria-label': starLabel,
    onclick: e => { e.stopPropagation(); toggleFavorite(n); } }, n.favorite ? '★' : '☆');
  const tr = h('tr', {
    'data-file-id': n.id, class: state.selected.has(n.id) ? 'selected' : '', draggable: writable(n) ? 'true' : null,
    onclick: e => {
      if (e.ctrlKey || e.metaKey) state.selected.has(n.id) ? state.selected.delete(n.id) : state.selected.add(n.id);
      else { state.selected.clear(); state.selected.add(n.id); }
      drawList();
    },
    oncontextmenu: e => { e.preventDefault(); nodeMenu(n, e.clientX, e.clientY, list); },
    ondragstart: e => {
      const ids = state.selected.has(n.id) ? [...state.selected] : [n.id];
      e.dataTransfer.setData('application/x-cloudbox', JSON.stringify(ids));
      e.dataTransfer.effectAllowed = 'move';
    },
  },
  h('td', { class: 'c-check' }, box),
  h('td', null, name),
  h('td', { class: 'c-size' }, n.is_dir ? '—' : fmtSize(n.size)),
  h('td', { class: 'c-date' }, fmtDate(n.updated_at)),
  h('td', { class: 'c-act' }, star,
    h('button', { class: 'icon-btn', title: 'Поделиться', onclick: e => { e.stopPropagation(); shareDialog(n); } }, '🔗'),
    h('button', { class: 'icon-btn', title: 'Ещё', onclick: e => { e.stopPropagation(); const r = e.currentTarget.getBoundingClientRect(); nodeMenu(n, r.left - 180, r.bottom + 4, list); } }, '⋯')));
  if (n.is_dir && !n.e2e && writable(n)) attachDropTarget(tr, n.id); // в E2E-папку — только через её окно, с шифрованием
  return tr;
}

function attachDropTarget(el, folderId) {
  el.addEventListener('dragover', e => {
    if (!e.dataTransfer.types.includes('application/x-cloudbox')) return;
    e.preventDefault(); e.stopPropagation(); el.classList.add('drop-target');
  });
  el.addEventListener('dragleave', () => el.classList.remove('drop-target'));
  el.addEventListener('drop', async e => {
    const raw = e.dataTransfer.getData('application/x-cloudbox');
    el.classList.remove('drop-target');
    if (!raw) return;
    e.preventDefault(); e.stopPropagation();
    const ids = JSON.parse(raw).filter(id => id !== folderId);
    let ok = 0;
    for (const id of ids) {
      try { await api('PATCH', '/api/files/' + id, { parent: folderId }); ok++; } catch (ex) { report(ex); }
    }
    if (ok) toast(`Перемещено: ${ok}`);
    state.selected.clear(); route();
  });
}

function openNode(n, list) {
  if (n.is_dir && n.e2e) { location.hash = '#/e2e/' + n.id; return; }
  if (n.is_dir) { location.hash = '#/files/' + n.id; return; }
  if (n.owner && !writable(n) && canPreview(n)) { preview(n, list.filter(canPreview)); return; }
  if (canOffice(n)) { window.open('/office/' + n.id, '_blank'); return; }
  if (isText(n) && n.size < 2 * 1024 * 1024) { editorDialog(n); return; }
  if (canPreview(n)) preview(n, list.filter(canPreview));
  else location.href = `/api/files/${n.id}/content`;
}

function runFileTool(action, ...args) {
  import('/file-tools.js').then(tools => tools[action](...args)).catch(report);
}

function canCleanPhoto(n) {
  return !n.is_dir && !n.e2e && ['image/jpeg', 'image/png', 'image/webp'].includes(n.mime);
}

function nodeMenu(n, x, y, list) {
  if (n.e2e) { e2eRootMenu(n, x, y); return; } // шаринг, просмотр, теги и т. п. для шифротекста бессмысленны
  const w = writable(n) && (state.view !== 'files' || state.canWrite);
  const items = [];
  if (n.is_dir) items.push({ icon: '📂', label: 'Открыть', onClick: () => openNode(n, list) });
  else {
    if (canOffice(n)) items.push({ icon: '📝', label: 'Открыть в редакторе', onClick: () => window.open('/office/' + n.id, '_blank') });
    if (isText(n) && n.size < 2 * 1024 * 1024) items.push({ icon: '✏️', label: w ? 'Редактировать' : 'Открыть', onClick: () => editorDialog(n) });
    if (canPreview(n)) items.push({ icon: '👁', label: 'Просмотр', onClick: () => preview(n, list.filter(canPreview)) });
    if (extOf(n) === 'zip') items.push({ icon:'🗜️', label:'Скачать файл из ZIP', onClick:() => runFileTool('zip', n) });
    if (isPDF(n)) items.push({ icon:'📄', label:'Собрать PDF', onClick:() => runFileTool('assemble', [n]) });
    if (canCleanPhoto(n)) items.push({ icon:'📷', label:'Копия без EXIF', onClick:() => runFileTool('privatePhoto', n) });
    items.push({ icon: '⬇', label: 'Скачать', onClick: () => { location.href = `/api/files/${n.id}/content`; } });
  }
  if (n.is_dir) items.push({ icon: '🗜️', label: 'Скачать ZIP', onClick: () => { location.href = `/api/files/${n.id}/zip`; } });
  if (state.view !== 'files' && n.parent_id !== undefined && !n.owner) items.push({ icon: '📍', label: 'Показать в папке', onClick: () => { location.hash = '#/files/' + (n.parent_id || ''); } });
  items.push('-',
    { icon: 'ℹ️', label: 'Свойства', onClick: () => detailsPanel(n) },
    { icon: '🔗', label: 'Поделиться', onClick: () => shareDialog(n) },
    { icon: '🏷️', label: 'Теги', onClick: () => detailsPanel(n, 'tags') },
    { icon: '💬', label: 'Комментарии', onClick: () => detailsPanel(n, 'comments') },
    { icon: n.favorite ? '★' : '☆', label: n.favorite ? 'Убрать из избранного' : 'В избранное', onClick: () => toggleFavorite(n) });
  if (w) items.push({ icon: '✏️', label: 'Переименовать', onClick: () => renameNode(n) }, { icon: '➡️', label: 'Переместить', onClick: () => moveDialog([n], false) });
  items.push({ icon: '📋', label: 'Копировать', onClick: () => moveDialog([n], true) });
  if (!n.is_dir) items.push({ icon: '🕓', label: 'Версии', onClick: () => detailsPanel(n, 'versions') });
  if (w) items.push('-', { icon: '🗑️', label: 'Удалить', danger: true, onClick: () => trashNodes([n]) });
  contextMenu(x, y, items);
}

// ---------- действия ----------
function newMenu(e) {
  const r = e.currentTarget.getBoundingClientRect();
  contextMenu(r.left, r.bottom + 4, [
    { icon: '📁', label: 'Папку', onClick: newFolder },
    { icon: '🗒️', label: 'Заметку (Markdown)', onClick: () => newTextFile('Новая заметка.md', '# Новая заметка\n\n') },
    { icon: '📄', label: 'Текстовый файл', onClick: () => newTextFile('Новый файл.txt', '') },
    // E2E-папки — только в своём дереве: ключ владельца не подходит к чужой общей папке
    state.sharedBy ? null : { icon: '🔒', label: 'Зашифрованную папку (E2E)', onClick: () => e2eNewFolder(state.parent) },
  ]);
}

async function newFolder() {
  const name = await askText('Новая папка', 'Название', 'Новая папка', 'Создать');
  if (!name) return;
  try { await api('POST', '/api/files/folder', { parent: state.parent || '', name }); route(); }
  catch (e) { report(e); }
}

async function newTextFile(def, content) {
  const name = await askText('Новый файл', 'Имя файла', def, 'Создать');
  if (!name) return;
  try {
    const q = new URLSearchParams({ name, conflict: 'rename' });
    if (state.parent) q.set('parent', state.parent);
    const n = await api('POST', '/api/files/upload?' + q, new Blob([content], { type: 'text/plain' }));
    route(); editorDialog(n);
  } catch (e) { report(e); }
}

async function renameNode(n) {
  const name = await askText('Переименовать', 'Новое имя', n.name, 'Сохранить');
  if (!name || name === n.name) return;
  try { await api('PATCH', '/api/files/' + n.id, { name }); route(); } catch (e) { report(e); }
}

// Only animate confirmed deletions. Animate a batch together, without delaying
// each server request or touching a different screen after navigation.
async function animateRemoval(container, removed) {
  if (!removed.size || !container.isConnected || !canAnimateFiles('delete') || !container.animate) return;
  const soft = window.mangoMotion?.level === 'soft';
  const animations = [];
  for (const el of container.querySelectorAll('[data-file-id]')) {
    if (!removed.has(el.dataset.fileId)) continue;
    const rect = el.getBoundingClientRect();
    if (rect.bottom <= 0 || rect.top >= innerHeight) continue;
    el.inert = true;
    const effect = el.animate([
      { opacity:1, transform:'none' },
      { opacity:0, transform:soft ? 'none' : 'translateY(6px) scale(.94)' }
    ], { duration:soft ? 110 : 200, easing:'ease-in', fill:'forwards' });
    animations.push(effect.finished);
  }
  await Promise.allSettled(animations);
}

// Tree metadata stays in this tab. The snapshot is advisory; the server still
// authorizes each operation. Never send a deletion for an incomplete preview.
async function reviewTree(node) {
  const {entries} = await api('GET', '/api/sync/tree?root=' + encodeURIComponent(node.id));
  if (!Array.isArray(entries) || entries.some(x => !x?.id || typeof x.is_dir !== 'boolean')) {
    throw new Error('Не удалось получить полный состав папки. Повторите проверку.');
  }
  return entries;
}

async function deletionPlan(nodes) {
  const all = new Map(nodes.map(n => [n.id,n]));
  const nested = new Set();
  for (const node of nodes) {
    if (!node.is_dir) continue;
    for (const item of await reviewTree(node)) {
      all.set(item.id, item);
      nested.add(item.id);
    }
  }
  const rows = Array.from(all.values());
  const files = rows.filter(n=>!n.is_dir);
  return {
    roots: nodes.filter(n=>!nested.has(n.id)),
    summary: 'Файлов с учётом вложений — ' + files.length + '. Папок — ' + (rows.length-files.length) +
        '. Объём файлов — ' + fmtSize(files.reduce((sum,n)=>sum+(n.size||0),0)) + '.',
    versions: JSON.stringify(rows.map(n=>[n.id,n.version_id,n.etag,n.path]).sort((a,b)=>a[0].localeCompare(b[0])))
  };
}

async function confirmRemoval(nodes, text, revision) {
  if (!nodes.some(n=>n.is_dir)) return await confirmDialog('Удалить?',text) && revision===routeRevision ? nodes : [];
  try {
    const plan = await deletionPlan(nodes);
    if (revision !== routeRevision || !await confirmDialog('Переместить в корзину?', text + '\n\n' + plan.summary +
        '\nПубличные ссылки внутри этих папок перестанут работать.', 'Удалить')) return [];
    if (revision !== routeRevision) return [];
    const latest = await deletionPlan(nodes);
    if (latest.versions !== plan.versions) {
      toast('Состав папок изменился. Проверьте удаление ещё раз.', true);
      return [];
    }
    return revision === routeRevision ? plan.roots : [];
  } catch (e) { report(e); return []; }
}

// Look only in destination directories that actually exist. Import paths use
// "/" as a separator. A repeated path in the same batch is also a collision.
async function reviewImport(entries, parent) {
  const pending = new Map(), seen = new Set(), replacements = [];
  function list(folder) {
    if (!pending.has(folder)) pending.set(folder, api('GET',folder ? '/api/files?parent=' + encodeURIComponent(folder) : '/api/files')
      .then(d=>{
        if (!Array.isArray(d?.items)) throw new Error('Не удалось проверить существующие имена.');
        return new Map(d.items.map(n=>[n.name.toLowerCase(),n]));
      }));
    return pending.get(folder);
  }
  for (const {file,path,renameCopy} of entries) {
    if (renameCopy) continue;
    let current = parent || null;
    const names = (path || '').split('/').filter(Boolean);
    for (const name of names) {
      const next = (await list(current)).get(name.toLowerCase());
      if (!next?.is_dir) { current = undefined; break; }
      current = next.id;
    }
    const full = [...names,file.name].join('/');
    const match = current===undefined ? null : (await list(current)).get(file.name.toLowerCase());
    if (seen.has(full.toLowerCase()) || (match && !match.is_dir)) replacements.push(full);
    seen.add(full.toLowerCase());
  }
  const count = entries.length;
  const examples = replacements.slice(0,5).join('\n');
  return await confirmDialog('Проверить загрузку', 'Выбрано файлов — ' + count +
    '. Возможных замен — ' + replacements.length + '.' + (examples ? '\n\n' + examples +
    (replacements.length > 5 ? '\n…' : '') + '\n\nИзменённые файлы могут стать новыми версиями существующих.' : ''),
    'Загрузить',false);
}

async function confirmGrantChange(n, grant, write) {
  let scope = '';
  if (n.is_dir && grant.group_id) {
    const entries = await reviewTree(n);
    const folders = entries.filter(row=>row.is_dir).length;
    scope = '\nВложенных папок — ' + folders + '. Файлов — ' + (entries.length-folders) +
      '. Права группы распространяются на всё это дерево, включая новых участников группы.';
  }
  return confirmDialog('Изменить права?',
    '«' + n.name + '»\n' + Connections.grantLabel({...grant,can_write:write}) + scope +
    '\nДругие разрешения сохранятся.', 'Изменить', false);
}

function confirmRevokeGrant(n, acc, us) {
  const others = [...acc.user_shares,...(acc.inherited || [])].filter(g=>g.id!==us.id);
  const matching = others.filter(g=>us.user_id && us.user_id===g.user_id || us.group_id && us.group_id===g.group_id);
  const possible = others.filter(g=>g.group_id && g.group_id!==us.group_id);
  let note = '«' + n.name + '»\n' + Connections.grantLabel(us);
  if (matching.length) note += '\n\nОстанется через родительские папки:\n' + matching.map(g=>Connections.grantLabel(g)).join('\n');
  if (possible.length) note += '\n\nУчастники этих групп сохранят доступ:\n' + possible.map(g=>Connections.grantLabel(g)).join('\n') +
    '\nЧленство конкретного пользователя не проверено.';
  return confirmDialog('Снять это разрешение?', note + '\n\nДругие разрешения и публичные ссылки останутся активными.', 'Снять разрешение');
}

function nestedAccessReview(n) {
  const output = h('div', {style:'overflow-wrap:anywhere'});
  const status = h('p', {class:'hint',role:'status'});
  let stop = false;
  const cancel = h('button',{class:'btn',hidden:true,onclick:()=>{stop=true;}},'Остановить');
  const inspect = h('button', {class:'btn',onclick:async()=>{
    inspect.disabled = true;
    cancel.hidden = false;
    stop = false;
    output.replaceChildren();
    status.textContent = 'Проверяем папки…';
    const revision = routeRevision;
    try {
      const folders = (await reviewTree(n)).filter(row=>row.is_dir);
      let checked = 0, found = 0;
      for (const folder of folders) {
        if (stop || !inspect.isConnected || revision !== routeRevision) break;
        const data = await api('GET','/api/files/' + encodeURIComponent(folder.id) + '/access');
        if (stop || !inspect.isConnected || revision !== routeRevision) break;
        if (!data.owner || !Array.isArray(data.user_shares)) throw new Error('Проверка доступна владельцу папки.');
        checked++;
        const inherited = data.inherited || [];
        const grants = data.user_shares.filter(g=>!inherited.some(parent=>
          (g.user_id && parent.user_id===g.user_id || g.group_id && parent.group_id===g.group_id) &&
          (!g.can_write || parent.can_write)));
        if (grants.length) {
          found++;
          output.append(h('details',null,h('summary',{style:'cursor:pointer'}, folder.path + ' · ' + grants.length),
            grants.map(g=>h('p',{class:'hint'},Connections.grantLabel(g)))));
        }
        status.textContent = 'Проверено папок — ' + checked + ' из ' + folders.length;
      }
      status.textContent = (checked===folders.length ? 'Проверено' : 'Проверка остановлена. Просмотрено') +
        ' папок — ' + checked + ' из ' + folders.length + '. С дополнительными правами — ' + found +
        '. Сравниваются личные и групповые назначения. Состав групп и ссылки не учитываются.';
    } catch (e) { status.textContent = 'Проверка не завершена. Повторите позже.'; report(e); }
    finally { inspect.disabled = false; cancel.hidden = true; }
  }},'Сравнить права вложенных папок');
  return h('div',{style:'margin:12px 0'},inspect,cancel,status,output);
}

function guestPreview(sh, expired) {
  if (expired || !sh.url) return null;
  let target;
  try { target = new URL(sh.url,location.origin); } catch { return null; }
  if (target.origin!==location.origin || !/^\/s\/[A-Za-z0-9_-]{16,128}$/.test(target.pathname)) return null;
  return h('div', {class:'hint',style:'margin:6px 0'},
    h('a',{href:target.pathname,target:'_blank',rel:'noopener noreferrer'},'Открыть как гость ↗'),
    ' · ' + (sh.upload_only ? 'Только отправка файлов' : sh.allow_upload ? 'Просмотр, скачивание и загрузка' : 'Просмотр и скачивание') +
    (sh.has_password ? '. Пароль может быть уже введён в этом браузере.' : '.'));
}


async function trashNodes(nodes) {
  const revision = routeRevision;
  const text = nodes.length === 1 ? `«${nodes[0].name}» будет перемещён в корзину.` : `Объекты (${nodes.length}) будут перемещены в корзину.`;
  nodes = await confirmRemoval(nodes, text, revision);
  if (!nodes.length || revision !== routeRevision) return;
  const removed = new Set();
  for (const n of nodes) {
    try { await api('DELETE', '/api/files/' + n.id); removed.add(n.id); }
    catch (e) { report(e); }
  }
  if (!removed.size) return;
  if (revision === routeRevision) await animateRemoval(els.content, removed);
  toast('В корзине: ' + removed.size);
  if (revision === routeRevision) route();
  refreshUsage();
}

function moveDialog(nodes, copy) {
  const movingIds = new Set(nodes.filter(n => n.is_dir).map(n => n.id));
  let cur = null, curCrumbs = [];
  const list = h('div', { class: 'picker' });
  const where = h('div', { class: 'hint', style: 'margin-bottom:6px' });
  const load = async id => {
    const d = await api('GET', '/api/files' + (id ? '?parent=' + id : ''));
    cur = id; curCrumbs = d.breadcrumbs;
    where.textContent = 'Куда: /' + curCrumbs.map(c => c.name).join('/');
    const rows = [];
    if (id) rows.push(h('div', { class: 'row', onclick: () => load(curCrumbs.length > 1 ? curCrumbs[curCrumbs.length - 2].id : null).catch(report) }, '⬆', '..'));
    for (const n of d.items.filter(n => n.is_dir)) {
      const dis = movingIds.has(n.id);
      rows.push(h('div', { class: 'row' + (dis ? ' disabled' : ''), onclick: dis ? null : () => load(n.id).catch(report) }, '📁', n.name));
    }
    if (!rows.length) rows.push(h('div', { class: 'row disabled' }, 'Нет вложенных папок'));
    list.replaceChildren(...rows);
  };
  modal({
    title: (copy ? 'Копировать' : 'Переместить') + (nodes.length === 1 ? ` «${nodes[0].name}»` : ` (${nodes.length})`),
    body: [where, list],
    buttons: [{ label: 'Отмена' }, {
      label: copy ? 'Копировать сюда' : 'Переместить сюда', primary: true,
      onClick: async () => {
        const destination = cur;
        // Preview every selected item before moving the first. Cancellation must
        // not leave a partially moved batch or reveal names of group members.
        if (!copy && destination) {
          for (const n of nodes) {
            const review = await api('POST', '/api/shares/' + encodeURIComponent(n.id) + '/move-review', {parent:destination});
            if (!where.isConnected || destination !== cur) return false;
            if (review.restricted || review.new_recipients || review.new_links) {
              const detail = review.restricted
                ? 'Доступ может измениться. Список получателей доступен только владельцу.'
                : 'Новых получателей — ' + review.new_recipients + '. Дополнительных публичных ссылок — ' + review.new_links +
                  '. Число гостей по ссылкам неизвестно.';
              if (!await confirmDialog('Проверить доступ перед переносом',
                  '«' + n.name + '» → ' + curCrumbs.map(c => c.name).join('/') + '\n' + detail,
                  'Переместить', false)) return false;
            }
          }
          if (!where.isConnected || destination !== cur) return false;
        }
        let ok = 0;
        for (const n of nodes) {
          try {
            if (copy) await api('POST', `/api/files/${n.id}/copy`, { parent: destination });
            else await api('PATCH', '/api/files/' + n.id, { parent: destination });
            ok++;
          } catch (e) { report(e); }
        }
        if (ok) toast((copy ? 'Скопировано: ' : 'Перемещено: ') + ok);
        state.selected.clear(); route(); if (copy) refreshUsage();
      },
    }],
  });
  load(state.view === 'files' && !state.sharedBy ? state.parent : null).catch(report);
}

// ---------- общий доступ ----------
function shareDialog(n) {
  const body = h('div');
  const m = modal({ title: 'Поделиться «' + n.name + '»', wide: true, body });
  const load = async () => {
    const acc = await api('GET', `/api/files/${n.id}/access`);
    if (n.e2e && chatShare.valid()) {
      body.replaceChildren(h('p', null, 'Для объектов со сквозным шифрованием публичные ссылки недоступны.'));
      return;
    }
    if (!acc.owner) {
      body.replaceChildren(h('p', null, `Это ${n.is_dir ? 'папка' : 'файл'} пользователя `, h('b', null, acc.owner_name), '. ',
        acc.can_write ? 'У вас есть право изменять.' : 'У вас доступ только на просмотр.'),
        h('p', { class: 'hint' }, 'Делиться дальше может только владелец.'));
      return;
    }
    // --- пользователи и группы
    const q = h('input', { type: 'text', placeholder: 'Имя пользователя или группы…', autocomplete: 'off' });
    const results = h('div', { class: 'picker hidden', style: 'max-height:180px' });
    const rw = h('input', { type: 'checkbox' });
    const until = h('input', {type:'datetime-local','aria-label':'Срок доступа получателя'});
    let timer;
    q.addEventListener('input', () => {
      clearTimeout(timer);
      timer = setTimeout(async () => {
        if (!q.value.trim()) { results.classList.add('hidden'); return; }
        const list = await api('GET', '/api/directory?q=' + encodeURIComponent(q.value.trim()));
        results.classList.toggle('hidden', !list.length);
        results.replaceChildren(...list.map(e => h('div', { class: 'row', onclick: async () => {
          const canWrite = rw.checked;
          const expiry=until.value?new Date(until.value):null;
          if (!until.checkValidity() || (expiry && !(expiry.getTime()>Date.now()))) { toast('Укажите будущую дату окончания.',true);return; }
          const label=Connections.grantLabel({group_id:e.kind==='group'?e.id:null,target_name:e.name,can_write:canWrite,expires_at:expiry});
          if (!await confirmDialog('Открыть доступ?', '«'+n.name+'»\n'+label+
            (e.kind==='group'?'\nПраво получают все участники, включая тех, кто вступит в группу позднее.':'')+
            '\nРазрешение относится к оригиналу. Скачанные копии останутся у получателей. Другие разрешения сохраняются.', 'Открыть доступ', false)) return;
          try {
            await api('POST', '/api/user-shares', { node_id: n.id, [e.kind === 'user' ? 'user_id' : 'group_id']: e.id, can_write: canWrite, expires_at:expiry?.toISOString()||null });
            q.value = ''; results.classList.add('hidden'); toast('Доступ выдан: ' + e.name); load(); drawList();
          } catch (ex) { report(ex); }
        } }, e.kind === 'user' ? '👤' : '👥', e.name, e.kind === 'group' ? h('span', { class: 'badge' }, 'группа') : null)));
      }, 200);
    });
    const userRows = acc.user_shares.map(us => h('div', { class: 'list-row' },
      h('span', null, us.group_id ? '👥' : '👤'), h('div', { class: 'grow' }, us.target_name, us.group_id ? h('span', { class: 'badge' }, 'группа') : null,
        h('div',{class:'sub'},Connections.until(us.expires_at))),
      h('label', { class: 'check', style: 'margin:0' }, h('input', { type: 'checkbox', checked: us.can_write, onchange: async e => {
        const input = e.target;
        const write = input.checked;
        input.disabled = true;
        input.checked = us.can_write;
        try {
          if (!await confirmGrantChange(n, us, write) || !input.isConnected) return;
          await api('PATCH', '/api/user-shares/' + us.id, {can_write:write});
          us.can_write = input.checked = write;
          toast('Права изменены');
        } catch (ex) { report(ex); }
        finally { input.disabled = false; }
      } }), 'изменение'),
      h('button', { class: 'btn danger', onclick: async () => { try { if (!await confirmRevokeGrant(n, acc, us) || !body.isConnected) return; await api('DELETE', '/api/user-shares/' + us.id); load(); drawList(); } catch (e) { report(e); } } }, 'Закрыть доступ')));
    // --- публичные ссылки
    const pw = h('input', { type: 'text', placeholder: 'без пароля', autocomplete: 'off' });
    const exp = h('input', { type: 'datetime-local', 'aria-label':'Срок публичной ссылки' });
    const defaultExpiry = new Date(Date.now() + 7 * 86400000);
    exp.value = new Date(defaultExpiry.getTime() - defaultExpiry.getTimezoneOffset() * 60000).toISOString().slice(0,16);
    exp.required = true;
    const up = h('input', { type: 'checkbox' });
    const direct = [
      !n.e2e ? h('div',{class:'connection-tools'},
        h('button',{class:'btn primary',onclick:()=>copyText(new URL('/#/file-id/' + n.id, location.origin).href)},'Копировать внутреннюю ссылку'),
        n.is_dir ? null : h('button',{class:'btn',onclick:()=>{m.close();Connections.sendFile(n).catch(report);}},'В Mango Messenger')) : null,
      !n.e2e ? h('p',{class:'hint'},'Внутренняя ссылка работает только для тех, у кого уже есть доступ. Её можно переслать без изменения прав.') : null,
      h('h4', { class: 'sect' }, '👥 Пользователи и группы'),
      h('div', { class: 'row-inline' }, h('div', { style: 'flex:1;position:relative' }, q, results),
        h('label', { class: 'check', style: 'margin:0;white-space:nowrap' }, rw, 'может изменять')),
      h('label', null, 'Доступ до (пусто — до отзыва)', until),
      n.is_dir ? nestedAccessReview(n) : null,
      userRows.length ? h('div', null, userRows) : h('p',{class:'hint'}, 'Прямых разрешений нет.'),
      acc.inherited?.length ? h('div', {class:'card'},h('b',null,'Через родительские папки'),
        acc.inherited.map(g=>h('p',{class:'hint'},Connections.grantLabel(g),
          h('a',{href:'#/files/'+g.node_id,onclick:m.close},' Открыть папку'))),
        h('p',{class:'hint'},'Эти права продолжат действовать, если закрыть прямой доступ.')) : null,
    ];
    const picker = chatShare.valid();
    body.replaceChildren(
      ...(picker ? [chatShare.hint()] : direct.filter(Boolean)),
      h('h4', { class: 'sect' }, '🔗 Публичные ссылки'),
      canCleanPhoto(n) ? h('button', {class:'btn', onclick:() => { m.close(); runFileTool('privatePhoto', n); }}, 'Создать копию без EXIF') : null,
      acc.links.length ? h('div', null, acc.links.map(sh => shareRow(sh, load))) : h('div', { class: 'hint' }, 'Ссылок нет.'),
      n.is_dir ? folderLinkReview(n, load) : null,
      h('div', { class: 'card', style: 'padding:12px;margin:8px 0 0;max-width:none' },
        h('div', { class: 'row' },
          h('div', null, h('label', null, 'Пароль'), pw),
          h('div', null, h('label', null, 'Действует до'), exp)),
        n.is_dir ? h('label', { class: 'check', style: 'margin-top:12px' }, up, 'Разрешить гостям загружать файлы в эту папку') : null,
        h('div', { style: 'margin-top:12px' }, h('button', { class: 'btn primary', onclick: async () => {
          try {
            const expiry=exp.value?new Date(exp.value):null;
            if (!exp.value || !exp.checkValidity() || (expiry && !(expiry.getTime()>Date.now()))) {toast('Укажите будущую дату окончания.',true);return;}
            const request={ node_id:n.id,password:pw.value,allow_upload:up.checked,expires_at:expiry?.toISOString()||null };
            const who=request.password?'Все, у кого есть ссылка и пароль':'Любой человек со ссылкой';
            const rights='просмотр и скачивание'+(request.allow_upload?', добавление файлов в папку':'');
            if(!await confirmDialog('Создать публичную ссылку?', '«'+n.name+'»\n'+who+' · '+rights+' · '+Connections.until(expiry)+
              '.\nСсылку можно переслать. После отзыва скачанные копии сохранятся.', 'Создать',false)) return;
            await api('POST', '/api/shares',request);
            await load(); drawList();
          } catch (e) { report(e); }
        } }, 'Создать ссылку'))),
      picker ? h('details', { style: 'margin-top:18px' }, h('summary', null, 'Другие способы доступа'), direct) : null);
  };
  load().catch(e => { report(e); m.close(); });
}

// Public capabilities have independent lifetimes. Never create a second URL as
// a fallback if an atomic change failed or this tab holds an old token.
function linkSettings(sh, reload) {
  if (sh.expires_at && !(Date.parse(sh.expires_at) > Date.now())) {
    return h('strong', { class:'hint' }, 'Срок ссылки истёк');
  }
  const token = sh.token || sh.url.split('/').pop();
  const endpoint = '/api/shares/' + encodeURIComponent(sh.id);
  const editor = h('input', { type:'datetime-local', 'aria-label':'Новый срок ссылки',
    required:true, style:'width:100%;max-width:18rem;min-width:0;box-sizing:border-box' });
  const submit = h('button', { type:'submit', class:'btn primary' }, 'Сохранить срок');
  const form = h('form', { style:'display:flex;flex-wrap:wrap;gap:8px;margin:10px 0', onsubmit:async event => {
    event.preventDefault();
    const date = new Date(editor.value);
    if (!(date.getTime() > Date.now()) || (sh.expires_at && date >= new Date(sh.expires_at))) {
      toast('Выберите будущую дату раньше действующего срока.', true);
      return;
    }
    await update(submit, 'shorten', {token, expires_at:date.toISOString()}, 'Срок изменён. Адрес остался прежним.');
  } }, editor, submit);
  const rotate = h('button', { type:'button', class:'btn', onclick:async () => {
    if (!await confirmDialog('Заменить адрес?', 'Старый адрес и QR-код перестанут работать. Новый адрес сохранит права, пароль и срок действия. Скачанные копии останутся у получателей.', 'Заменить')) return;
    await update(rotate, 'rotate', {token}, 'Адрес заменён. Скопируйте новую ссылку для получателей.');
  } }, 'Заменить адрес');
  async function update(control, action, payload, message) {
    if (control.disabled) return;
    submit.disabled = rotate.disabled = true;
    try {
      await api('POST', endpoint + '/' + action, payload);
      toast(message);
      await reload();
    } catch (error) {
      if (error.status === 404) {
        toast('Ссылка изменилась или больше не действует. Список будет обновлён.', true);
        await reload().catch(report);
      } else report(error);
    } finally { submit.disabled = rotate.disabled = false; }
  }
  return h('details', { style:'margin-top:6px;min-width:0' },
    h('summary', { style:'cursor:pointer' }, sh.expires_at ? 'Срок и замена адреса' : 'Нет срока действия · указать дату'),
    h('p', {class:'hint'}, sh.expires_at ? 'Срок можно только сократить. Время местное.' : 'Укажите дату и местное время закрытия доступа.'),
    form, rotate);
}

function folderLinkReview(n, reload) {
  const endpoint = '/api/shares/' + encodeURIComponent(n.id);
  const review = h('button', { type:'button', class:'btn', style:'max-width:100%;height:auto;white-space:normal',
    onclick:async () => {
      if (review.disabled) return;
      review.disabled = true;
      try {
        const snapshot = await api('GET', endpoint + '/review');
        if (!review.isConnected) return;
        if (!snapshot.count) { toast('В этой папке и внутри неё нет действующих ссылок.'); return; }
        if (!await confirmDialog('Закрыть публичные ссылки?',
          '«' + n.name + '» и всё её содержимое.\nДействующих ссылок и запросов файлов — ' + snapshot.count +
          '.\nПерсональные разрешения, доступ через родительские папки и скачанные копии сохранятся.',
          'Закрыть ссылки')) return;
        const result = await api('POST', endpoint + '/revoke-tree', {version:snapshot.version});
        toast('Закрыто ссылок — ' + result.count);
        await reload();
      } catch (error) {
        report(error);
        if (error.status === 409) await reload().catch(report);
      } finally { review.disabled = false; }
    }
  }, 'Проверить ссылки в папке и вложениях');
  return h('div', {style:'margin:12px 0'}, review);
}

function shareRow(sh, reload) {
  const expired = !!sh.expires_at && !(Date.parse(sh.expires_at) > Date.now());
  const inp = h('input', { type: 'text', readonly: true, value: sh.url });
  const meta = [sh.has_password ? '🔒 с паролем' : 'без пароля',
    sh.expires_at ? 'до ' + fmtDate(sh.expires_at) : 'бессрочно',
    sh.upload_only ? 'только приём' : sh.allow_upload ? 'загрузка разрешена' : null,
    'скачиваний: ' + sh.downloads].filter(Boolean).join(' · ');
  return h('div', { class: 'list-row', style: 'flex-direction:column;align-items:stretch' },
    reload.showName ? h('div', null, (sh.is_dir ? '📁 ' : '📄 ') + sh.node_name) : null,
    h('div', { class: 'linkbox' }, inp,
      h('button', { class: 'btn', disabled:expired, onclick: () => copyText(sh.url) }, 'Копировать'),
      h('button', { class: 'btn', disabled:expired, title: 'QR-код', onclick: () => qrDialog(sh.url) }, '▦'),
      h('button', { class: 'btn danger', onclick: async () => {
        if (!await confirmDialog('Удалить ссылку?', 'Ссылка перестанет работать. Уже скачанные копии и другие разрешения сохранятся.')) return;
        try { await api('DELETE', '/api/shares/' + sh.id); await reload(); } catch (e) { report(e); }
      } }, 'Удалить')),
    h('div', { class: 'sub' }, meta),
    guestPreview(sh, expired),
    linkSettings(sh, reload),
    chatShare.action(sh));
}

function qrSVG(text, cell = 5) {
  const qr = qrcode(0, 'M'); qr.addData(unescape(encodeURIComponent(text))); qr.make();
  const div = h('div', { class: 'qr', html: qr.createSvgTag({ cellSize: cell, margin: 2, scalable: true }) });
  return div;
}

function qrDialog(text) {
  modal({ title: 'QR-код', body: [qrSVG(text, 6), h('div', { class: 'hint', style: 'text-align:center;word-break:break-all' }, text)] });
}

// ---------- панель свойств ----------
async function detailsPanel(n, tab = 'info') {
  if (window.CloudWorkspace) return CloudWorkspace.open(n, tab);
  const aiReady=await api('GET','/api/ai/status').then(x=>x.text).catch(()=>false);
  const tabs = [...(!n.is_dir&&!n.e2e&&aiReady?[['ai','ИИ-пересказ']]:[]), ['info', 'Сведения'], ['tags', 'Теги'], ['comments', 'Комментарии'], ...(n.is_dir ? [] : [['versions', 'Версии']]), ['activity', 'Журнал']];
  const nav = h('div', { class: 'tabs' });
  const pane = h('div', { class: 'tab-pane' });
  const m = modal({ title: n.name, wide: true, body: [nav, pane] });
  const show = async t => {
    tab = t;
    nav.replaceChildren(...tabs.map(([id, label]) => h('button', { class: 'tab' + (id === t ? ' active' : ''), onclick: () => show(id) }, label)));
    pane.replaceChildren(h('div', { class: 'hint' }, 'Загрузка…'));
    try { await ({ info: detInfo, tags: detTags, comments: detComments, versions: detVersions, activity: detActivity, ai: detAI })[t](n, pane, m); }
    catch (e) { pane.replaceChildren(h('div', { class: 'error' }, e.message)); }
  };
  show(tab);
}

async function detInfo(n, pane) {
  const full = await api('GET', '/api/files/' + n.id);
  const rows = [
    ['Тип', full.is_dir ? 'Папка' : (full.mime || '—')],
    !full.is_dir && ['Размер', fmtSize(full.size) + ` (${full.size.toLocaleString('ru-RU')} байт)`],
    full.path && ['Путь', full.path],
    ['Создан', fmtDate(full.created_at)],
    ['Изменён', fmtDate(full.updated_at)],
    full.taken_at && ['Дата съёмки', fmtDate(full.taken_at)],
    ['Права', full.can_write ? 'чтение и изменение' : 'только просмотр'],
  ].filter(Boolean);
  pane.replaceChildren(
    hasThumb(full) ? h('div', { class: 'det-thumb' }, h('img', { src: `/api/files/${full.id}/thumb?s=512`, alt: '' })) : null,
    h('table', { class: 'kv' }, rows.map(([k, v]) => h('tr', null, h('th', null, k), h('td', null, v)))),
    h('div', { class: 'row-inline', style: 'margin-top:14px' },
      !full.is_dir ? h('a', { class: 'btn', href: `/api/files/${full.id}/content` }, '⬇ Скачать') : h('a', { class: 'btn', href: `/api/files/${full.id}/zip` }, '🗜️ ZIP'),
      h('button', { class: 'btn', onclick: () => shareDialog(full) }, '🔗 Поделиться'),
      canOffice(full) ? h('a', { class: 'btn', href: '/office/' + full.id, target: '_blank' }, '📝 Открыть в редакторе') : null));
  appendOCR(full,pane);
}

async function detTags(n, pane) {
  const [all, full] = await Promise.all([api('GET', '/api/tags'), api('GET', '/api/files/' + n.id)]);
  const mine = new Set((full.tags || []).map(t => t.id));
  const save = async () => {
    try { await api('PUT', `/api/files/${n.id}/tags`, { tag_ids: [...mine] }); n.tags = all.filter(t => mine.has(t.id)); drawList(); loadSidebarTags(); }
    catch (e) { report(e); }
  };
  const name = h('input', { type: 'text', placeholder: 'Новый тег' });
  const color = h('input', { type: 'color', value: '#2f6fed' });
  pane.replaceChildren(
    h('div', { class: 'tag-cloud' }, all.length ? all.map(t => h('label', { class: 'tag-pick' },
      h('input', { type: 'checkbox', checked: mine.has(t.id), onchange: e => { e.target.checked ? mine.add(t.id) : mine.delete(t.id); save(); } }),
      h('span', { class: 'tag', style: `background:${t.color}` }, t.name),
      h('button', { class: 'icon-btn', title: 'Удалить тег везде', onclick: async e => {
        e.preventDefault();
        if (!await confirmDialog('Удалить тег?', `Тег «${t.name}» будет снят со всех файлов.`)) return;
        try { await api('DELETE', '/api/tags/' + t.id); loadSidebarTags(); detTags(n, pane); drawList(); } catch (ex) { report(ex); }
      } }, '×'))) : h('div', { class: 'hint' }, 'Тегов пока нет — создайте первый.')),
    h('div', { class: 'row-inline', style: 'margin-top:14px' }, name, color,
      h('button', { class: 'btn primary', onclick: async () => {
        try {
          let t;
          try { t = await api('POST', '/api/tags', { name: name.value, color: color.value }); }
          catch (e) {
            // такой тег уже есть — просто прикрепляем его
            t = e.status === 409 && all.find(x => x.name.toLowerCase() === name.value.trim().toLowerCase());
            if (!t) throw e;
          }
          mine.add(t.id); await save(); detTags(n, pane);
        } catch (e) { report(e); }
      } }, 'Добавить')),
    h('div', { class: 'hint', style: 'margin-top:8px' }, 'Теги личные: другие пользователи их не видят.'));
}

async function detComments(n, pane) {
  const list = await api('GET', `/api/files/${n.id}/comments`);
  const ta = h('textarea', { rows: 3, placeholder: 'Написать комментарий… (Ctrl+Enter — отправить)' });
  const send = async () => {
    if (!ta.value.trim()) return;
    try { await api('POST', `/api/files/${n.id}/comments`, { body: ta.value }); detComments(n, pane); } catch (e) { report(e); }
  };
  ta.addEventListener('keydown', e => { if (e.key === 'Enter' && (e.ctrlKey || e.metaKey)) send(); });
  pane.replaceChildren(
    h('div', { class: 'comments' }, list.length ? list.map(c => h('div', { class: 'comment' },
      h('div', { class: 'c-head' }, h('b', null, c.username), h('span', { class: 'sub' }, ' · ' + fmtDate(c.created_at)),
        c.user_id === state.me.id || !n.owner ? h('button', { class: 'icon-btn', title: 'Удалить', onclick: async () => {
          try { await api('DELETE', '/api/comments/' + c.id); detComments(n, pane); } catch (e) { report(e); }
        } }, '×') : null),
      h('div', { class: 'c-body' }, c.body))) : h('div', { class: 'hint' }, 'Комментариев нет. Их видят все, у кого есть доступ к файлу.')),
    ta, h('div', { style: 'text-align:right;margin-top:8px' }, h('button', { class: 'btn primary', onclick: send }, 'Отправить')));
  setTimeout(() => ta.focus(), 30);
}

function revisionUrl(n, v) {
  return '/api/files/' + encodeURIComponent(n.id) + '/content?version=' + encodeURIComponent(v.id);
}

function revisionTools(n, versions) {
  const pick = h('select',{'aria-label':'Редакция для проверки',style:'max-width:100%'},
    versions.map(v=>h('option',{value:v.id},fmtDate(v.created_at)+' · '+fmtSize(v.size)+' · '+v.sha256.slice(0,8))));
  const status = h('p',{role:'status',class:'hint'});
  const link = h('button',{class:'btn',onclick:()=>{
    const v = versions.find(row=>row.id===pick.value);
    if (v) copyText(new URL(revisionUrl(n,v),location.origin).href);
  }},'Копировать ссылку на версию');
  const verify = h('button',{class:'btn',onclick:async()=>{
    const chosen = versions.find(row=>row.id===pick.value);
    if (!chosen || !crypto.subtle) { status.textContent='Проверка требует защищённого подключения.'; return; }
    const eligible = v=>Number.isSafeInteger(v.size) && v.size>=0 && v.size<=16*1024*1024 && /^[a-f0-9]{64}$/i.test(v.sha256);
    if (!eligible(chosen)) { status.textContent='Нужны SHA-256 и размер до 16 МБ.'; return; }
    // A missing response or access denial is not evidence of corruption.
    async function matches(v) {
      const result = await fetch(revisionUrl(n,v),{credentials:'same-origin',cache:'no-store',redirect:'error'});
      if (result.status!==200 || !result.body) throw new Error('Версия недоступна');
      const reader = result.body.getReader();
      const data = new Uint8Array(v.size);
      let count = 0;
      for (;;) {
        const {value, done} = await reader.read();
        if (done) break;
        if (value.length > data.length-count) { await reader.cancel(); return false; }
        data.set(value,count);
        count += value.length;
      }
      if (count!==v.size) return false;
      const hash = new Uint8Array(await crypto.subtle.digest('SHA-256', data));
      return Array.from(hash,b=>b.toString(16).padStart(2,'0')).join('')===v.sha256.toLowerCase();
    }
    status.textContent='Проверяем размер и SHA-256…';
    pick.disabled=verify.disabled=link.disabled=true;
    let mismatch=false;
    try {
      if (await matches(chosen)) { status.textContent='Размер и SHA-256 совпадают.'; return; }
      mismatch=true;
      const distance=v=>Math.abs(Date.parse(chosen.created_at)-Date.parse(v.created_at));
      const nearby=versions.filter(v=>v!==chosen&&eligible(v)).sort((a,b)=>distance(a)-distance(b)).slice(0,2);
      for (const alternative of nearby) {
        if (!verify.isConnected) return;
        if (await matches(alternative)) {
          status.replaceChildren('Размер или SHA-256 не совпадает. ',
            h('a',{href:revisionUrl(n,alternative)},'Скачать проверенную версию от '+fmtDate(alternative.created_at)));
          return;
        }
      }
      status.textContent='Размер или SHA-256 не совпадает. Среди проверенных редакций замены нет.';
    } catch {
      status.textContent=mismatch?'Размер или SHA-256 не совпадает. Другую редакцию проверить не удалось.':'Проверка недоступна. Проверьте подключение и права.';
    } finally { pick.disabled=verify.disabled=link.disabled=false; }
  }},'Проверить целостность');
  pick.onchange=()=>status.replaceChildren();
  return h('details',{style:'margin:12px 0;overflow-wrap:anywhere'},
    h('summary',{style:'cursor:pointer'},'Проверка и ссылка на редакцию'),pick,
    h('p',{class:'hint'},'Внутренняя ссылка работает только с доступом к файлу, пока эта версия хранится в облаке.'),
    link, h('p',{class:'hint'},'Проверка скачает в память выбранную редакцию и при несовпадении до двух ближайших. До 16 МБ каждая. Это сверка с сохранённым хешем.'),
    verify,status);
}

async function restoreReviewedVersion(n, selected, expected, pane) {
  if (!expected?.id || !selected?.id || !pane.isConnected) return;
  async function restore(from, to) {
    const base = '/api/files/' + encodeURIComponent(n.id);
    const latest = await api('GET',base);
    if (!pane.isConnected || latest.version_id!==from) throw new Error('Файл уже изменён. Обновите версии и сравните правки заново.');
    return api('POST',base+'/versions/'+encodeURIComponent(to)+'/restore',undefined,{headers:{'If-Match':from}});
  }
  try {
    if (!await confirmDialog('Восстановить версию?',n.name+'\nИз версии от '+fmtDate(expected.created_at)+
        ' к редакции от '+fmtDate(selected.created_at)+'. Будет создана новая версия.','Восстановить',false)) return;
    const result=await restore(expected.id,selected.id);
    if (result?.version_id && pane.isConnected && await confirmDialog('Версия восстановлена',
        'Можно сразу вернуть предыдущее содержимое, пока оно хранится в облаке. Новые правки не будут заменены.',
        'Отменить восстановление',false,'Оставить версию')) {
      await restore(result.version_id,expected.id);
      toast('Предыдущее содержимое возвращено.');
    }
    if (pane.isConnected) await detVersions(n,pane);
    route();
  } catch(e) {
    if (e.status===412) toast('Файл изменён. Обновите версии и сравните правки заново.',true);
    else report(e);
    if (pane.isConnected) detVersions(n,pane).catch(report);
  }
}

async function detVersions(n, pane) {
  const vs = await api('GET', `/api/files/${n.id}/versions`);
  const comparison=h('section',{'aria-live':'polite'});
  if(!n.e2e&&vs.length>=2){
    const selectVersion=label=>h('select',{'aria-label':label},vs.map(v=>h('option',{value:v.id},fmtDate(v.created_at)+' · '+v.sha256.slice(0,8))));
    const from=selectVersion('Было'),to=selectVersion('Стало'),out=h('div');
    from.value=vs.find(v=>!v.current).id;to.value=(vs.find(v=>v.current)||vs[0]).id;
    const run=h('button',{class:'btn',type:'button'},'Сравнить текст');
    run.onclick=async()=>{
      if(from.value===to.value){out.textContent='Выберите разные версии';return;}
      run.disabled=from.disabled=to.disabled=true;out.textContent='Сравниваем…';
      try{
        const result=await api('GET',`/api/files/${n.id}/compare?from=${from.value}&to=${to.value}`);
        out.replaceChildren(h('p',null,result.changes.length?'Изменённые строки':'В извлечённом тексте различий нет'));
        if(result.partial)out.append(h('p',{class:'hint'},'Текст мог быть извлечён частично. Сверьте оригиналы.'));
        for(const c of result.changes)out.append(h('p',{style:'white-space:pre-wrap;overflow-wrap:anywhere'},h('strong',null,(c.kind==='removed'?'− Было ':'+ Стало ')+c.line+' · '),c.text));
      }catch(e){out.textContent=e.message;}finally{run.disabled=from.disabled=to.disabled=false;}
    };
    for(const select of [from,to])select.onchange=()=>out.replaceChildren();
    comparison.append(h('h3',null,'Сравнение версий'),h('p',{class:'hint'},'Локальное сравнение текста. Форматирование и подписи сверяйте по оригиналам.'),h('label',null,'Было ',from),h('label',null,'Стало ',to),run,out);
    if (isPDF(n)) comparison.append(h('button', {class:'btn', type:'button',
      onclick:() => runFileTool('compare', n, from.value, to.value)}, 'Сравнить сканы'));
  }
  pane.replaceChildren(comparison,...(!n.e2e && vs.length ? [revisionTools(n,vs)] : []), h('div', { class: 'hint' }, 'При каждой перезаписи файла сохраняется предыдущая версия.'),
    ...vs.map(v => h('div', { class: 'list-row' },
      h('div', { class: 'grow' }, fmtDate(v.created_at), v.current ? h('span', { class: 'badge cur' }, 'текущая') : null,
        h('div', { class: 'sub' }, fmtSize(v.size) + ' · sha256 ' + v.sha256.slice(0, 12))),
      h('a', { class: 'btn', href: `/api/files/${n.id}/content?version=${v.id}` }, 'Скачать'),
      v.current || !writable(n) ? null : h('button', { class: 'btn', onclick: async () => {
        await restoreReviewedVersion(n,v,vs.find(row=>row.current),pane);
      } }, 'Восстановить'))));
}

const ACTIONS = {
  upload: 'загрузил(а)', mkdir: 'создал(а) папку', rename: 'переименовал(а)', move: 'переместил(а)', copy: 'скопировал(а)',
  trash: 'удалил(а) в корзину', restore: 'восстановил(а)', purge: 'удалил(а) навсегда', edit: 'изменил(а)',
  restore_version: 'восстановил(а) версию', share_link: 'создал(а) ссылку на', share_user: 'поделился(ась)',
  comment: 'прокомментировал(а)', public_download: 'скачано по ссылке:', public_upload: 'гость загрузил',
};

function activityRow(a) {
  return h('div', { class: 'list-row act' },
    h('div', { class: 'grow' },
      h('b', null, a.actor || 'система'), ' ', ACTIONS[a.action] || a.action, ' ',
      a.node_name ? h('span', { class: 'act-node' }, '«' + a.node_name + '»') : null,
      a.details ? h('span', { class: 'sub' }, ' — ' + a.details) : null),
    h('span', { class: 'sub', style: 'white-space:nowrap' }, fmtDate(a.at)));
}

async function detActivity(n, pane) {
  const list = await api('GET', '/api/activity?node=' + n.id);
  pane.replaceChildren(...(list.length ? list.map(activityRow) : [h('div', { class: 'hint' }, 'Событий нет.')]));
}

// ---------- редактор текстов и заметок ----------
async function editorDialog(n, opts = {}) {
  const res = await fetch(`/api/files/${n.id}/content`, { credentials: 'same-origin' });
  if (!res.ok) { report(new Error('Не удалось открыть файл')); return; }
  let text = await res.text();
  let version = n.version_id;
  const canW = writable(n) && !(state.view === 'files' && !state.canWrite);
  const ta = h('textarea', { class: 'editor', spellcheck: isMarkdown(n) ? 'true' : 'false', readonly: !canW });
  ta.value = text;
  const prev = h('div', { class: 'md-preview hidden' });
  const status = h('span', { class: 'sub' }, canW ? 'Ctrl+S — сохранить' : 'Только просмотр');
  let dirty = false;
  ta.addEventListener('input', () => { dirty = true; status.textContent = 'не сохранено'; });
  const save = async () => {
    if (!canW) return;
    try {
      const nn = await api('PUT', `/api/files/${n.id}/content`, new Blob([ta.value], { type: 'text/plain' }), { headers: { 'If-Match': version || '' } });
      version = nn.version_id; n.version_id = nn.version_id; n.size = nn.size; dirty = false;
      status.textContent = 'сохранено в ' + new Date().toLocaleTimeString('ru-RU', { hour: '2-digit', minute: '2-digit' });
      opts.onSave && opts.onSave(nn);
    } catch (e) {
      if (e.status === 412) toast('Файл изменён кем-то ещё. Скопируйте свои правки и откройте файл заново.', true);
      else report(e);
    }
  };
  ta.addEventListener('keydown', e => {
    if ((e.ctrlKey || e.metaKey) && e.key === 's') { e.preventDefault(); save(); }
    if (e.key === 'Tab') { e.preventDefault(); const s = ta.selectionStart; ta.setRangeText('  ', s, ta.selectionEnd, 'end'); }
  });
  const toggle = h('button', { class: 'btn', onclick: () => {
    const on = prev.classList.toggle('hidden');
    ta.classList.toggle('hidden', !on);
    if (!on) prev.innerHTML = renderMarkdown(ta.value);
    toggle.textContent = on ? '👁 Просмотр' : '✏️ Правка';
  } }, '👁 Просмотр');
  const m = modal({
    title: n.name, full: true,
    body: [h('div', { class: 'editor-bar' }, isMarkdown(n) ? toggle : null, status, h('span', { style: 'flex:1' }),
      canW ? h('button', { class: 'btn primary', onclick: save }, 'Сохранить') : null), ta, prev],
    onClose: () => { if (dirty && canW && confirm('Сохранить изменения?')) save(); route(); },
  });
  if (isMarkdown(n) && !canW) toggle.click();
  return m;
}

// ---------- просмотр ----------
function preview(n, list) {
  let idx = Math.max(0, list.findIndex(x => x.id === n.id));
  const stage = h('div', { class: 'stage' });
  const title = h('div', { class: 'nm' });
  const dl = h('a', { class: 'icon-btn', title: 'Скачать' }, '⬇');
  const info = h('button', { class: 'icon-btn', title: 'Свойства', onclick: () => { close(); detailsPanel(list[idx]); } }, 'ℹ️');
  let serial = 0;
  const close = () => {
    ++serial;
    unwatch();
    stage.replaceChildren();
    window.removeEventListener('hashchange', close);
    document.removeEventListener('keydown', onKey);
    ov.remove();
  };
  const checkAccess = async () => {
    const cur = list[idx], ticket = serial;
    try {
      const updated = await api('GET', '/api/files/' + cur.id);
      if (updated.version_id !== cur.version_id) throw new Error('Файл изменился');
    } catch (e) {
      if (serial !== ticket || !ov.isConnected) return;
      close();
      // The active search/list has its own authoritative refresh.
      if (state.view==='files') route();
      report(e);
    }
  };
  const unwatch = watchAccess(checkAccess);
  window.addEventListener('hashchange', close);
  const show = async () => {
    const cur = list[idx], ticket = ++serial;
    if (cur.owner || state.sharedBy) {
      // The preview carousel may still hold a stale neighbouring result.
      title.textContent='';
      dl.removeAttribute('href');
      stage.replaceChildren();
      await checkAccess();
      if (serial!==ticket || !ov.isConnected) return;
    }
    title.textContent = cur.name;
    dl.href = `/api/files/${cur.id}/content`;
    const src = `/api/files/${cur.id}/content?inline=1`;
    if (isImage(cur)) {
      // сначала быстрая миниатюра 1024, потом оригинал
      const img = h('img', { src: `/api/files/${cur.id}/thumb?s=1024`, alt: cur.name });
      img.onerror = () => {
        img.onerror = () => { img.onerror = null; img.replaceWith('Изображение недоступно'); };
        img.src = src;
      };
      const full = new Image(); full.onload = () => { if (list[idx] === cur) img.src = src; }; full.src = src;
      stage.replaceChildren(img);
    } else if (isVideo(cur)) stage.replaceChildren(h('video', { src, controls: true, autoplay: true, playsinline: true }));
    else if (isAudio(cur)) stage.replaceChildren(h('audio', { src, controls: true, autoplay: true }));
    else if (isPDF(cur)) stage.replaceChildren(h('iframe', { src }));
    else {
      stage.replaceChildren(h('div', { style: 'color:#ccc' }, 'Загрузка…'));
      try {
        const response = await fetch(src);
        if (!response.ok) throw new Error('Файл недоступен');
        const t = await response.text();
        if (serial === ticket) stage.replaceChildren(isMarkdown(cur) ? h('div', { class: 'md-preview light', html: renderMarkdown(t) }) : h('pre', null, t));
      } catch (e) { if (serial === ticket) stage.replaceChildren(h('div', null, e.message)); }
    }
  };
  const step = d => { if (list.length > 1) { idx = (idx + d + list.length) % list.length; show(); } };
  const onKey = e => { if (e.key === 'Escape') close(); if (e.key === 'ArrowRight') step(1); if (e.key === 'ArrowLeft') step(-1); };
  let tx = null;
  const ov = h('div', { class: 'preview',
    ontouchstart: e => { tx = e.touches[0].clientX; },
    ontouchend: e => { if (tx != null) { const dx = e.changedTouches[0].clientX - tx; if (Math.abs(dx) > 60) step(dx < 0 ? 1 : -1); tx = null; } } },
    h('header', null, title, info, dl, h('button', { class: 'icon-btn', onclick: close }, '×')),
    stage,
    list.length > 1 ? h('button', { class: 'nav-arrow prev', onclick: () => step(-1) }, '‹') : null,
    list.length > 1 ? h('button', { class: 'nav-arrow next', onclick: () => step(1) }, '›') : null);
  document.body.append(ov);
  document.addEventListener('keydown', onKey);
  show();
}

// ---------- загрузка файлов (с докачкой больших) ----------
const uploads = { queue: [], active: 0, panel: null, list: null, total: 0, done: 0, failed: 0 };

function uploadButton() {
  const ns = 'http://www.w3.org/2000/svg';
  const svg = document.createElementNS(ns, 'svg');
  svg.setAttribute('aria-hidden', 'true');
  const line = document.createElementNS(ns, 'rect');
  for (const [key, value] of Object.entries({ width:'100%', height:'100%', rx:11, pathLength:100, 'stroke-dasharray':100 })) {
    line.setAttribute(key, value);
  }
  svg.append(line);
  els.uploadLine = line;
  els.uploadPercent = h('span', { class:'upload-percent', 'aria-hidden':'true' });
  els.uploadButton = h('button', { class:'btn primary upload-button', type:'button', 'aria-label':'Загрузить файлы',
    onclick: () => els.fileInput.click() }, svg, h('span', { 'aria-hidden':'true' }, '⬆'),
    h('span', { class:'lbl' }, 'Загрузить'), els.uploadPercent);
  return els.uploadButton;
}

function canAnimateFiles(kind) {
  return window.mangoMotion?.enabled?.(kind) !== false && !matchMedia('(prefers-reduced-motion: reduce)').matches && !document.documentElement.classList.contains('mfx-paused');
}

function setUploadFold(fold) {
  uploads.panel.classList.toggle('minimized', fold);
  uploads.list.inert = fold;
  uploads.list.setAttribute('aria-hidden', String(fold));
  uploads.toggle.setAttribute('aria-expanded', String(!fold));
  uploads.toggle.setAttribute('aria-label', fold ? 'Показать загрузки' : 'Свернуть загрузки');
}

function closeUploads() {
  const panel = uploads.panel;
  if (!panel || uploads.done !== uploads.total) return;
  clearTimeout(uploads.timer);
  uploads.panel = uploads.list = uploads.title = uploads.toggle = uploads.close = uploads.meter = null;
  uploads.total = uploads.done = uploads.failed = 0;
  if (panel.contains(document.activeElement)) els.uploadButton.focus();
  panel.inert = true;
  panel.querySelector('.items').removeAttribute('id');
  if (!canAnimateFiles('uploads') || !panel.animate) return panel.remove();
  const soft = window.mangoMotion?.level === 'soft';
  panel.animate([{ opacity:1 }, { opacity:0, transform:soft ? 'none' : 'translateY(16px)' }], { duration:soft ? 95 : 160, easing:'ease-in' })
    .finished.catch(() => {}).then(() => panel.remove());
}

function openUploads() {
  clearTimeout(uploads.timer);
  if (uploads.total === uploads.done) {
    uploads.bytes = uploads.sent = 0;
    if (uploads.panel && !uploads.failed) {
      uploads.list.replaceChildren();
      uploads.total = uploads.done = 0;
    }
  }
  if (!uploads.panel) {
    uploads.list = h('div', { class:'items', id:'upload-items' });
    uploads.title = h('span', { role:'status' });
    uploads.toggle = h('button', { class:'icon-btn', 'aria-controls':'upload-items',
      onclick: () => setUploadFold(!uploads.panel.classList.contains('minimized')) }, '⌃');
    uploads.close = h('button', { class:'icon-btn', 'aria-label':'Закрыть загрузки', onclick: closeUploads }, '×');
    uploads.meter = h('progress', { max:100, 'aria-label':'Передано данных' });
    uploads.panel = h('section', { class:'uploads', 'aria-label':'Загрузки' },
      h('header', null, uploads.title, uploads.toggle, uploads.close), uploads.meter,
      h('div', { class:'upload-body' }, uploads.list));
    document.body.append(uploads.panel);
  }
  setUploadFold(false);
}

function updateUploadMeter() {
  // Count absolute offsets, so resuming or retransmitting a chunk cannot add it twice.
  const running = uploads.done < uploads.total;
  const percent = uploads.bytes ? Math.min(100, Math.floor(100 * uploads.sent / uploads.bytes)) : 0;
  const text = percent + '%';
  uploads.meter.title = fmtSize(uploads.sent) + ' из ' + fmtSize(uploads.bytes);
  if (uploads.bytes) uploads.meter.value = percent;
  else if (running) uploads.meter.removeAttribute('value');
  else uploads.meter.value = uploads.failed ? 0 : 100;
  els.uploadLine.style.strokeDashoffset = String(100 - percent);
  els.uploadPercent.textContent = uploads.bytes ? text : '…';
  els.uploadButton.classList.toggle('in-progress', running);
  els.uploadButton.setAttribute('aria-label', running ? 'Загрузить ещё файлы. Передано ' + (uploads.bytes ? text : '0 Б') : 'Загрузить файлы');
}

async function uploadFiles(entries, parent = state.parent) {
  if (!entries.length) return;
  if (state.view === 'files' && !state.canWrite) { toast('В эту папку нельзя загружать', true); return; }
  if (entries.length >= 5) {
    const revision = routeRevision, actor = state.me?.id;
    try {
      if (!await reviewImport(entries, parent) || revision !== routeRevision || !actor || actor !== state.me?.id) return;
    } catch (error) { report(error); return; }
  }
  openUploads();
  const max = state.usage ? state.usage.max_upload_bytes : 0;
  for (const e of entries) {
    const bar = h('div');
    const pct = h('span', null, '0%');
    const row = h('div', { class: 'up-item' }, h('div', { class: 'nm' }, h('span', null, (e.path ? e.path + '/' : '') + e.file.name), pct), h('div', { class: 'bar' }, bar));
    uploads.list.prepend(row);
    uploads.total++;
    if (max && e.file.size > max) { row.classList.add('fail'); pct.textContent = 'слишком большой'; uploads.done++; uploads.failed++; continue; }
    uploads.bytes += e.file.size;
    uploads.queue.push({ ...e, parent, bar, pct, row, loaded: 0 });
  }
  updateUploadTitle();
  pumpUploads();
}

function updateUploadTitle() {
  updateUploadMeter();
  uploads.close.hidden = uploads.done < uploads.total;
  if (uploads.failed && uploads.done === uploads.total) setUploadFold(false);
  if (uploads.title) uploads.title.textContent = uploads.done < uploads.total
    ? `Обработано: ${uploads.done} из ${uploads.total}${uploads.failed ? ' · ошибок: ' + uploads.failed : ''}`
    : `Загружено: ${uploads.total - uploads.failed}${uploads.failed ? ' · ошибок: ' + uploads.failed : ''}`;
}

function pumpUploads() {
  while (uploads.active < 3 && uploads.queue.length) {
    const job = uploads.queue.shift();
    uploads.active++;
    const big = job.file.size > (state.usage?.chunk_size || 8 << 20) * 2;
    (big ? uploadChunked(job) : uploadOne(job)).catch(e => finishJob(job, false, e.message)).finally(() => {
      uploads.active--; uploads.done++; updateUploadTitle();
      if (!uploads.queue.length && !uploads.active) {
        refreshUsage(); if (state.view === 'files') route();
        if (!uploads.failed) uploads.timer = setTimeout(closeUploads, 4000);
      }
      pumpUploads();
    });
  }
}

function setProgress(job, done, total) {
  if (!total || !Number.isFinite(done)) return;
  const loaded = Math.max(0, Math.min(job.file.size, done));
  uploads.sent += loaded - job.loaded;
  job.loaded = loaded;
  const p = Math.floor(loaded / total * 100);
  job.bar.style.width = p + '%';
  job.pct.textContent = p === 100 ? 'Сохранение…' : p + '%';
  updateUploadMeter();
}
function finishJob(job, ok, msg) {
  if (ok) {
    setProgress(job, job.file.size, job.file.size);
    job.bar.style.width = '100%';
  } else uploads.failed++;
  job.row.classList.add(ok ? 'done' : 'fail');
  job.pct.textContent = ok ? '✓' : msg || 'Ошибка';
}

function uploadOne(job) {
  return new Promise(resolve => {
    const q = new URLSearchParams({ name: job.file.name });
    if (job.parent) q.set('parent', job.parent);
    if (job.path) q.set('path', job.path);
    const xhr = new XMLHttpRequest();
    xhr.open('POST', '/api/files/upload?' + q);
    xhr.setRequestHeader('Content-Type', 'application/octet-stream');
    xhr.upload.onprogress = e => { if (e.lengthComputable) setProgress(job, e.loaded, e.total); };
    xhr.onload = () => {
      if (xhr.status >= 200 && xhr.status < 300) finishJob(job, true);
      else { let m = 'ошибка'; try { m = JSON.parse(xhr.responseText).error; } catch (_) {} finishJob(job, false, m); }
      resolve();
    };
    xhr.onabort = xhr.ontimeout = xhr.onerror = () => { finishJob(job, false, 'сеть'); resolve(); };
    xhr.send(job.file);
  });
}

function putChunk(id, offset, blob, onProgress) {
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest();
    xhr.open('PUT', `/api/uploads/${id}?offset=${offset}`);
    xhr.setRequestHeader('Content-Type', 'application/octet-stream');
    xhr.upload.onprogress = e => { if (e.lengthComputable) onProgress(e.loaded); };
    xhr.onload = () => {
      let d = {}; try { d = JSON.parse(xhr.responseText); } catch (_) {}
      if (xhr.status < 300) resolve(d.received);
      else reject(Object.assign(new Error(d.error || 'ошибка ' + xhr.status), { status: xhr.status, received: d.received }));
    };
    xhr.onerror = () => reject(Object.assign(new Error('сеть'), { status: 0 }));
    xhr.send(blob);
  });
}

// Большие файлы — частями по 8 МБ. Сессия запоминается в localStorage: после обновления страницы
// и повторного выбора того же файла загрузка продолжится с места обрыва.
async function uploadChunked(job) {
  const f = job.file;
  const key = 'cb-up:' + [job.parent || '', job.path || '', f.name, f.size, f.lastModified].join('|');
  let id = null, offset = 0;
  try { id = localStorage.getItem(key); } catch (_) {}
  try {
    if (id) {
      try { const s = await api('GET', '/api/uploads/' + id); offset = s.received; setProgress(job, offset, f.size); job.pct.textContent = 'продолжаю…'; }
      catch (_) { id = null; }
    }
    if (!id) {
      const s = await api('POST', '/api/uploads', { parent: job.parent || '', name: f.name, path: job.path || '', size: f.size });
      id = s.id; offset = 0;
      try { localStorage.setItem(key, id); } catch (_) {}
    }
    const chunk = state.usage?.chunk_size || 8 << 20;
    let retries = 0;
    while (offset < f.size) {
      const end = Math.min(offset + chunk, f.size);
      try {
        offset = await putChunk(id, offset, f.slice(offset, end), loaded => setProgress(job, offset + loaded, f.size));
        retries = 0;
      } catch (e) {
        if (e.received != null) { offset = e.received; }
        if (++retries > 20 || (e.status >= 400 && e.status < 500 && e.status !== 409 && e.status !== 400)) throw e;
        job.pct.textContent = 'повтор через ' + Math.min(30, retries * 2) + ' с…';
        await new Promise(r => setTimeout(r, Math.min(30, retries * 2) * 1000));
        try { offset = (await api('GET', '/api/uploads/' + id)).received; } catch (_) {}
      }
      setProgress(job, offset, f.size);
    }
    await api('POST', `/api/uploads/${id}/complete`);
    try { localStorage.removeItem(key); } catch (_) {}
    finishJob(job, true);
  } catch (e) {
    finishJob(job, false, e.message);
  }
}

function setupDrop() {
  let depth = 0, zone = null;
  const isFiles = e => e.dataTransfer && [...e.dataTransfer.types].includes('Files');
  addEventListener('dragenter', e => {
    if (!isFiles(e) || state.view !== 'files' || !state.canWrite) return;
    depth++;
    if (!zone) { zone = h('div', { class: 'dropzone' }, 'Отпустите, чтобы загрузить сюда'); document.body.append(zone); }
  });
  addEventListener('dragleave', e => { if (!isFiles(e)) return; if (--depth <= 0 && zone) { zone.remove(); zone = null; depth = 0; } });
  addEventListener('dragover', e => { if (isFiles(e) && state.view === 'files') e.preventDefault(); });
  addEventListener('drop', async e => {
    if (!isFiles(e)) return;
    e.preventDefault(); depth = 0; if (zone) { zone.remove(); zone = null; }
    if (state.view !== 'files' || !state.canWrite) return;
    const out = [];
    const items = [...e.dataTransfer.items].map(i => i.webkitGetAsEntry && i.webkitGetAsEntry()).filter(Boolean);
    if (!items.length) { uploadFiles([...e.dataTransfer.files].map(f => ({ file: f, path: '' }))); return; }
    const walk = async (entry, dir) => {
      if (entry.isFile) { out.push({ file: await new Promise((res, rej) => entry.file(res, rej)), path: dir }); return; }
      const reader = entry.createReader();
      const sub = dir ? dir + '/' + entry.name : entry.name;
      let batch;
      do { batch = await new Promise((res, rej) => reader.readEntries(res, rej)); for (const c of batch) await walk(c, sub); } while (batch.length);
    };
    try { for (const it of items) await walk(it, ''); } catch (ex) { report(ex); }
    uploadFiles(out);
  });
}

function setupKeys() {
  addEventListener('keydown', e => {
    if (document.querySelector('.overlay, .preview') || /INPUT|TEXTAREA/.test(document.activeElement.tagName)) return;
    const sel = state.items.filter(n => state.selected.has(n.id));
    if (e.key === 'Delete' && sel.length && ['files', 'recent', 'search', 'favorites'].includes(state.view)) trashNodes(sel);
    if (e.key === 'F2' && sel.length === 1) { e.preventDefault(); renameNode(sel[0]); }
    if (e.key === 'i' && sel.length === 1) detailsPanel(sel[0]);
    if ((e.ctrlKey || e.metaKey) && e.key === 'a' && state.view === 'files') { e.preventDefault(); state.items.forEach(n => state.selected.add(n.id)); drawList(); }
    if (e.key === 'Escape' && state.selected.size) { state.selected.clear(); drawList(); }
    if (e.key === '/') { e.preventDefault(); els.search.focus(); }
  });
}

// ---------- уведомления ----------
function renderUnread(n) {
  els.bellCount.textContent = n > 99 ? '99+' : n;
  els.bellCount.classList.toggle('hidden', !n);
}

async function pollNotifications() {
  try { const d = await api('GET', '/api/notifications'); renderUnread(d.unread); } catch (_) {}
}

async function openNotifications(btn) {
  closeCtx();
  const d = await api('GET', '/api/notifications');
  const r = btn.getBoundingClientRect();
  ctxEl = h('div', { class: 'ctx notif' },
    h('div', { class: 'notif-head' }, h('b', null, 'Уведомления'),
      d.items.length ? h('button', { class: 'btn ghost', onclick: async () => { await api('DELETE', '/api/notifications'); closeCtx(); renderUnread(0); } }, 'Очистить') : null),
    d.items.length ? d.items.map(n => h('a', { class: 'notif-item' + (n.read_at ? '' : ' unread'), href: n.link || '#', onclick: () => closeCtx() },
      h('div', { class: 'nt' }, n.title), n.body ? h('div', { class: 'sub' }, n.body) : null, h('div', { class: 'sub' }, fmtDate(n.created_at))))
      : h('div', { class: 'hint', style: 'padding:14px' }, 'Новых уведомлений нет.'));
  document.body.append(ctxEl);
  const w = ctxEl.getBoundingClientRect().width;
  ctxEl.style.left = Math.max(8, Math.min(r.right - w, innerWidth - w - 8)) + 'px';
  ctxEl.style.top = (r.bottom + 6) + 'px';
  if (d.unread) { api('POST', '/api/notifications/read', { ids: [] }).catch(() => {}); renderUnread(0); }
}

// ---------- PWA: установка на телефон и «Поделиться → CloudBox» ----------
function registerSW() {
  if ('serviceWorker' in navigator) navigator.serviceWorker.register('/sw.js', { scope: '/' }).catch(() => {});
}

// Файлы, присланные через системное меню «Поделиться» (Android), service worker кладёт в IndexedDB.
async function receiveSharedFiles() {
  if (!location.hash.startsWith('#/receive') || !('indexedDB' in window)) return;
  const db = await new Promise((res, rej) => { const r = indexedDB.open('cloudbox-share', 1); r.onupgradeneeded = () => r.result.createObjectStore('files'); r.onsuccess = () => res(r.result); r.onerror = () => rej(r.error); });
  const files = await new Promise(res => { const tx = db.transaction('files', 'readonly'); const g = tx.objectStore('files').get('pending'); g.onsuccess = () => res(g.result || []); g.onerror = () => res([]); });
  if (!files.length) { location.hash = '#/files'; return; }
  await new Promise(res => { const tx = db.transaction('files', 'readwrite'); tx.objectStore('files').delete('pending'); tx.oncomplete = res; tx.onerror = res; });
  const folder = 'Загрузки с телефона';
  toast(`Загружаю ${files.length} файл(ов) в «${folder}»`);
  uploadFiles(files.map(f => ({ file: f, path: folder })), null);
  history.replaceState(null, '', '#/files');
}

window.addEventListener('load', boot);
