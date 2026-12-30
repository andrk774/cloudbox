'use strict';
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
const isDocumentPreview = n => !n.is_dir && !n.e2e && n.size <= 32*1024*1024 && /\.(docx|xlsx|pptx|odt|odp|ods|fb2|epub|zip)$/i.test(n.name);
async function documentPreview(n) {
  const data = await api('GET','/api/files/'+n.id+'/preview');
  const label = extOf(n)==='zip' ? 'Содержимое архива' : 'Текстовый просмотр';
  return h('pre',null,h('strong',null,label + (data.partial?' · фрагмент':'')+'\n\n'),data.text);
}
const canPreview = n => !n.is_dir && !n.e2e && (isDocumentPreview(n) || isImage(n) || isVideo(n) || isAudio(n) || isPDF(n) || (isText(n) && n.size < 2 * 1024 * 1024));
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
  // A completed async action can close its parent while a second prompt is open.
  // Only the top dialog owns focus, and only the last close releases the page.
  const stack = modal.stack ??= [];
  const root = document.querySelector('#root, body > main');
  const parent = stack.at(-1);
  const entry = { previous:document.activeElement, rootInert:parent?.rootInert ?? root?.inert };
  const close = () => {
    const index = stack.indexOf(entry);
    if (index < 0) return;
    const child = stack[index+1];
    stack.splice(index,1);
    ov.remove();
    document.removeEventListener('keydown', onKey);
    if (child) child.previous = entry.previous;
    else {
      const top = stack.at(-1);
      if (top) top.overlay.inert = false;
      else if (root) root.inert = entry.rootInert;
      if (entry.previous?.isConnected && !entry.previous.disabled) entry.previous.focus({preventScroll:true});
      else top?.dialog.focus({preventScroll:true});
    }
    onClose?.();
  };
  const onKey = e => {
    if (ov.inert || e.defaultPrevented || document.querySelector('.ctx, dialog[open]')) return;
    if (e.key === 'Escape') { e.preventDefault(); close(); }
    if (e.key !== 'Tab') return;
    const targets = window.mangoTabOrder ? window.mangoTabOrder(m) : [...m.querySelectorAll('a[href],button,input,textarea,select,[tabindex],[contenteditable]')]
      .filter(el => el.tabIndex >= 0 && !el.matches(':disabled') && el.getClientRects().length);
    const first = targets[0] || m, last = targets.at(-1) || m;
    if (!targets.includes(document.activeElement) || document.activeElement === (e.shiftKey ? first : last)) {
      e.preventDefault(); (e.shiftKey ? last : first).focus();
    }
  };
  const footer = h('footer', null, buttons.map(b => h('button', {
    class: 'btn' + (b.primary ? ' primary' : '') + (b.danger ? ' danger' : ''),
    onclick: async ev => {
      ev.target.disabled = true;
      try { if ((await (b.onClick ? b.onClick() : true)) !== false) close(); }
      catch (e) { report(e); }
      finally { ev.target.disabled = false; }
    },
  }, b.label)));
  const m = h('div', { role:'dialog', 'aria-modal':'true', 'aria-label':title, tabindex:'-1', class: 'modal' + (wide ? ' wide' : '') + (full ? ' full' : '') },
    h('header', null, h('span', null, title), h('button', { class: 'icon-btn', onclick: close, title: 'Закрыть', 'aria-label':'Закрыть' }, '×')),
    h('div', { class: 'body' }, body), buttons.length ? footer : null);
  const ov = h('div', { class: 'overlay mu-modal', onclick: e => { if (e.target === ov) close(); } }, m);
  entry.overlay=ov;
  entry.dialog=m;
  if (parent) parent.overlay.inert=true;
  else if (root) root.inert=true;
  stack.push(entry);
  document.body.append(ov);
  m.focus({preventScroll:true});
  document.addEventListener('keydown', onKey);
  setTimeout(() => { const i = m.querySelector('input[type=text],input[type=password],textarea'); if (i && !i.readOnly && document.activeElement === m) { i.focus(); } }, 30);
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

// ---------- вход ----------
// The fragment contains only a short-lived request ID, never the desktop proof.
const pairKey = 'cloudbox:pending-qr';
function scannedPair() {
  const match = /^#\/qr-login\/([\w-]{32})$/.exec(location.hash);
  if (match) {
    history.replaceState(null, '', location.pathname);
    try { sessionStorage.setItem(pairKey, JSON.stringify({id:match[1], until:Date.now()+120000})); } catch {}
    return match[1];
  }
  try {
    const saved = JSON.parse(sessionStorage.getItem(pairKey));
    if (saved && saved.until > Date.now() && /^[\w-]{32}$/.test(saved.id)) return saved.id;
    sessionStorage.removeItem(pairKey);
  } catch {}
  return null;
}
let pendingPair = scannedPair();
const pairAPI = (action, data) => api('POST','/api/auth/qr/'+action,data);
function clearPair() {
  pendingPair = null;
  try { sessionStorage.removeItem(pairKey); } catch {}
}
async function signedIn() {
  if (pendingPair) { await showPairApproval(pendingPair); return; }
  try {
    const item=JSON.parse(sessionStorage.getItem('cb.pendingFile'));
    sessionStorage.removeItem('cb.pendingFile');
    if ((!location.hash || location.hash==='#/files') && item && item.until>Date.now() &&
        typeof item.path==='string' && /^\/#\/file-id\/[0-9a-f-]{36}$/i.test(item.path))
      history.replaceState(null,'',item.path);
  } catch {}
  await loadMe();
  renderApp();
}

async function showPairApproval(id) {
  const message = h('div',{role:'status',class:'entry-message'},'Проверяем запрос…');
  const back = h('a',{class:'btn',href:'/',onclick:clearPair},'Перейти в CloudBox');
  const form = h('form',{class:'auth-card'},entryHeading('Вход на компьютере'),message,back);
  $('#root').replaceChildren(h('main',{class:'auth cb-entry'},form));
  const done = text => {
    clearPair();
    message.textContent = text;
    form.replaceChildren(entryHeading('Вход на компьютере'),message,back);
  };
  try {
    const {account,device} = await pairAPI('info',{id});
    const code = h('input',{type:'text',inputmode:'numeric',autofocus:false,pattern:'[0-9]{6}',maxlength:6,required:true,autocomplete:'off'});
    const approve = h('button',{type:'submit',class:'btn primary'},'Подтвердить вход');
    const deny = h('button',{type:'button',class:'btn'},'Отклонить');
    const decide = async allow => {
      if (approve.disabled) return;
      approve.disabled = deny.disabled = true;
      try {
        await pairAPI(allow?'approve':'deny',{id,account,code:allow?code.value:''});
        done(allow?'Подтверждено. Завершите вход на компьютере.':'Запрос отклонён.');
      } catch(e) {
        if ([401,403,409,410].includes(e.status)) return done(e.message);
        message.textContent = e.message;
        approve.disabled = deny.disabled = false;
        if (allow) code.select();
      }
    };
    message.textContent = '';
    form.replaceChildren(entryHeading('Вход на компьютере',device+' · '+account),
      h('p',{class:'entry-message'},'Подтверждайте вход только на своём устройстве. Введите шесть цифр под QR-кодом. Не используйте коды из переписки.'),
      entryField(code,'cb-pair-number','Код с экрана компьютера','code','6 цифр'), message, approve, deny);
    form.onsubmit = e => {e.preventDefault();decide(true);};
    deny.onclick = () => decide(false);
  } catch(e) { done(e.message); }
}

function showPairQR(back, register, landing = '/') {
  const title = h('header',{class:'entry-heading'},h('h1',null,'Вход в CloudBox'),
    h('p',null,'Наведите камеру телефона на QR-код'));
  const guide = h('details',{class:'pair-guide'},h('summary',null,'Как войти по QR-коду'),
    h('ol',null,h('li',null,'Откройте ссылку с камеры и войдите в CloudBox на телефоне.'),
      h('li',null,'Введите на телефоне цифры с этого экрана и подтвердите запрос.'),
      h('li',null,'Проверьте имя аккаунта и завершите вход на компьютере.')));
  const status = h('p',{role:'status',class:'entry-message'},'Создаём QR-код…');
  const slot = h('div',{class:'pair-slot'});
  const challenge = h('div',{class:'pair-challenge'});
  const cancel = h('button',{type:'button',class:'btn'},'Войти другим способом');
  const signup = register && h('button',{type:'button',class:'btn'},'Создать аккаунт');
  const card = h('section',{class:'auth-card pair-card'},slot,title,guide,challenge,status,cancel,signup);
  $('#root').replaceChildren(h('main',{class:'auth cb-entry'},card));
  let id, timer, closed = false;
  const stop = () => {
    closed = true;
    clearTimeout(timer);
    window.removeEventListener('pagehide',stop);
    if (id) pairAPI('cancel',{id}).catch(()=>{});
  };
  cancel.onclick = () => {stop();back();};
  if (signup) signup.onclick = () => {stop();register();};
  window.addEventListener('pagehide',stop);
  const retry = text => {
    stop();
    status.textContent = text;
    challenge.replaceChildren();
    const refresh = h('button',{type:'button',class:'pair-refresh',title:'Получить новый код',
      'aria-label':'Получить новый код',onclick:()=>showPairQR(back,register,landing)},entryIcon('refresh'));
    // Keep an expired preview behind the refresh control, never the confirmation number.
    const preview = $('.qr',slot);
    if (preview) {
      preview.setAttribute('aria-hidden','true');
      preview.classList.add('pair-expired');
      slot.append(refresh);
    } else {
      title.replaceChildren(h('h1',null,'Вход в CloudBox'));
      slot.replaceChildren(h('button',{type:'button',class:'btn',onclick:()=>showPairQR(back,register,landing)},'Получить новый код'));
    }
    refresh.focus({preventScroll:true});
  };
  const confirm = account => {
    const finish = h('button',{type:'button',class:'btn primary'},'Войти как '+account);
    slot.replaceChildren();
    guide.remove();
    challenge.replaceChildren(finish);
    status.textContent = 'Телефон подтвердил вход. Проверьте имя аккаунта.';
    finish.onclick = async () => {
      finish.disabled = cancel.disabled = true;
      if (signup) signup.disabled = true;
      clearTimeout(timer);
      try {
        await pairAPI('finish',{id,account});
        id = null;
        stop();
        if (landing === '/') location.replace('/');
        else { history.replaceState(null,'',landing); location.reload(); }
      } catch(e) {cancel.disabled=false; if (signup) signup.disabled=false; retry(e.message);}
    };
  };
  const start = async () => {
    try {
      const result = await pairAPI('start',{});
      id = result.id;
      if (closed || !card.isConnected) return stop();
      const url = location.origin+'/#/qr-login/'+id;
      const until = Date.now()+result.seconds*1000;
      const time = h('span');
      const qr = qrSVG(url,6,'Q');
      qr.append(h('span',{class:'pair-logo','aria-hidden':'true'},entryIcon('cloud')));
      qr.setAttribute('aria-label','QR-код для входа');
      qr.setAttribute('role','img');
      slot.replaceChildren(qr);
      challenge.replaceChildren(h('div',{class:'pair-number'},result.number),
        h('p',null,'Введите цифры на телефоне · ',time));
      status.textContent = '';
      let waiting = true;
      async function poll() {
        if (closed || !card.isConnected) return stop();
        if (Date.now()>=until) return retry('Время истекло.');
        const left = Math.ceil((until-Date.now())/1000);
        time.textContent = Math.floor(left/60)+':'+String(left%60).padStart(2,'0');
        if (waiting) {
          try {
            const data = await pairAPI('poll',{id});
            if (closed) return;
            if (data.status==='denied') return retry('Вход отклонён на телефоне.');
            if (data.status==='approved') {
              waiting = false;
              title.replaceChildren(h('h1',null,'Завершите вход'));
              confirm(data.account);
            } else if (status.textContent) status.textContent = '';
          } catch(e) {
            if (closed) return;
            if (e.status && e.status<500) return retry(e.message);
            status.textContent='Проверяем связь…';
          }
        }
        timer=setTimeout(poll,1500);
      }
      poll();
    } catch(e) {if(!closed)retry(e.message);}
  };
  start();
}

async function boot() {
  registerSW();
  let st;
  try { st = await api('GET', '/api/auth/status'); } catch (e) { document.body.textContent = 'Сервер недоступен: ' + e.message; return; }
  state.status = st;
  if (location.hash.startsWith('#/recovery?')) { renderRecovery(); return; }
  if (st.logged_in) { await signedIn(); } else renderAuth(st);
}

async function loadMe() {
  const d = await api('GET', '/api/me');
  state.me = d.user; state.usage = d;
}

function entryIcon(name) {
  const shapes = {
    folder: 'M2 6a2 2 0 0 1 2-2h6l3 3h7a2 2 0 0 1 2 2v9a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2zM2 10h20',
    paper: 'M6 2h8l5 5v15H5V2zM14 2v6h5M9 12h6M9 16h5',
    share: 'M10 14l4-4M8 10l-3 3a4 4 0 0 0 6 6l3-3M10 8l3-3a4 4 0 0 1 6 6l-3 3',
    refresh: 'M12 3a9 9 0 1 1-8.8 7M16 7l-4-4 4-3',
    qr: 'M2 2h7v7H2zM15 2h7v7h-7zM2 15h7v7H2zM15 15h3v3h4v4M15 20v2M22 15v1',
    cloud: 'M160 344h200a64 64 0 0 0 4-128 96 96 0 0 0-184 24 56 56 0 0 0-20 104z',
    user: 'M16 8a4 4 0 1 1-8 0 4 4 0 1 1 8 0M4 21v-1a6 6 0 0 1 6-6h4a6 6 0 0 1 6 6v1',
    lock: 'M7 10V7a5 5 0 0 1 10 0v3M6 10h12a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H6a2 2 0 0 1-2-2v-8a2 2 0 0 1 2-2Z',
    eye: 'M2 12Q12 -3 22 12Q12 27 2 12ZM15 12a3 3 0 1 1-6 0a3 3 0 1 1 6 0',
    code: 'M12 2l8 3v6c0 5-3 8-8 11-5-3-8-6-8-11V5zM8.5 12l2.5 2.5 4.5-5',
  };
  const svg = document.createElementNS('http://www.w3.org/2000/svg', 'svg');
  svg.setAttribute('viewBox', name === 'cloud' ? '64 64 384 384' : '0 0 24 24');
  svg.setAttribute('aria-hidden', 'true');
  const path = document.createElementNS(svg.namespaceURI, 'path');
  path.setAttribute('d', shapes[name]);
  svg.append(path);
  return svg;
}

function entryHeading(title, subtitle) {
  return h('header', { class: 'entry-heading' },
    h('div', { class: 'entry-logo' }, entryIcon('cloud')),
    h('h1', null, title), subtitle ? h('p', null, subtitle) : null);
}

function entryField(input, id, label, icon, placeholder) {
  input.id = id;
  input.placeholder = placeholder;
  let toggle;
  if (input.type === 'password') {
    const eye = entryIcon('eye');
    toggle = h('button', { type: 'button', class: 'entry-eye', 'aria-controls': id }, eye);
    const reveal = visible => {
      input.type = visible ? 'text' : 'password';
      toggle.title = visible ? 'Скрыть пароль' : 'Показать пароль';
      toggle.setAttribute('aria-label', toggle.title);
      toggle.setAttribute('aria-pressed', String(visible));
    };
    reveal(false);
    toggle.onclick = () => reveal(input.type === 'password');
  }
  return h('div', { class: 'entry-field' }, h('label', { for: id }, label),
    h('div', { class: 'entry-input' }, entryIcon(icon), input, toggle));
}

// The public landing page wraps the existing form. Keep pairing and second-factor flows separate.
function cloudWelcome(form) {
  const art = h('div',{class:'cb-art','aria-hidden':'true',html:`
    <svg viewBox="0 0 500 285" xmlns="http://www.w3.org/2000/svg" fill="none">
      <defs>
        <linearGradient id="cb-sky" x2=".3" y2="1"><stop stop-color="#efffff"/><stop offset=".32" stop-color="#88edff"/><stop offset=".7" stop-color="#2eaaff"/><stop offset="1" stop-color="#1663ed"/></linearGradient>
        <linearGradient id="cb-photo" x2=".4" y2="1"><stop stop-color="#ffb1c6"/><stop offset=".55" stop-color="#ff4f88"/><stop offset="1" stop-color="#dc2060"/></linearGradient>
        <linearGradient id="cb-paper" x2=".6" y2="1"><stop stop-color="#efbdff"/><stop offset=".7" stop-color="#9868fc"/><stop offset="1" stop-color="#6547e5"/></linearGradient>
        <linearGradient id="cb-shine" x2="0" y2="1"><stop stop-color="#fff"/><stop offset="1" stop-color="#fff" stop-opacity=".18"/></linearGradient>
        <radialGradient id="cb-dot" cx=".28" cy=".25" r=".8"><stop stop-color="#fff"/><stop offset=".6" stop-color="#62ebff"/><stop offset="1" stop-color="#1590f3"/></radialGradient>
        <filter id="cb-drop" x="-50%" y="-50%" width="200%" height="210%"><feDropShadow dx="0" dy="15" stdDeviation="12" flood-color="#00115e" flood-opacity=".4"/></filter>
        <path id="cb-cloud" d="M156 224a57 57 0 1 1 6-114 86 86 0 0 1 165-2 58 58 0 1 1 5 116Z"/>
        <path id="cb-star" d="M0-12Q2-2 11 0Q2 1 0 12Q-2 1-11 0Q-2-2 0-12" fill="#e5faff"/>
      </defs>
      <g stroke="#a5e8ff" opacity=".52" stroke-width="1.5">
        <ellipse cx="247" cy="147" rx="230" ry="70" transform="rotate(-13 247 147)"/>
        <ellipse cx="249" cy="149" rx="202" ry="81" transform="rotate(18 249 149)" stroke-dasharray="4 7"/>
      </g>
      <g transform="rotate(-7 245 145)" filter="url(#cb-drop)">
        <use href="#cb-cloud" fill="#1852c8" transform="translate(1 8)"/>
        <use href="#cb-cloud" fill="url(#cb-sky)" stroke="url(#cb-shine)" stroke-width="3"/>
        <path d="M179 101q18-51 72-48M115 158q8-27 36-30" stroke="#fff" opacity=".75" stroke-linecap="round" stroke-width="6"/>
        <path d="M246 182v-79m-33 33 33-33 33 33" stroke="#1866d9" opacity=".4" transform="translate(1 5)" stroke-width="19" stroke-linecap="round" stroke-linejoin="round"/>
        <path d="M246 182v-79m-33 33 33-33 33 33" stroke="white" stroke-width="18" stroke-linecap="round" stroke-linejoin="round"/>
      </g>
      <g transform="translate(342 20) rotate(14 56 56)" filter="url(#cb-drop)">
        <rect y="5" width="113" height="113" rx="34" fill="#bc185f"/>
        <rect width="113" height="113" rx="34" fill="url(#cb-photo)" stroke="url(#cb-shine)" stroke-width="3"/>
        <rect x="26" y="30" width="61" height="53" rx="12" stroke="white" stroke-width="6"/>
        <path d="M30 74l15-15 11 9 13-16 16 14v7q0 8-12 8H43Q29 81 30 74" fill="white"/>
        <circle cx="45" cy="46" r="6" fill="white"/>
      </g>
      <g transform="translate(42 150) rotate(-18 53 53)" filter="url(#cb-drop)">
        <rect y="5" width="104" height="104" rx="31" fill="#5840d9"/>
        <rect width="104" height="104" rx="31" fill="url(#cb-paper)" stroke="url(#cb-shine)" stroke-width="3"/>
        <path d="M36 22h25l16 16v36q0 8-8 8H36q-8 0-8-8V30q0-8 8-8" fill="white"/>
        <path d="M59 22v12q0 6 6 6h12" fill="#d2c0ff"/>
        <path d="M40 50h24M40 61h18" stroke="#946af3" stroke-width="5" stroke-linecap="round"/>
      </g>
      <g fill="url(#cb-dot)"><circle cx="79" cy="84" r="12"/><circle cx="424" cy="210" r="9"/></g>
      <use href="#cb-star" x="136" y="35"/><use href="#cb-star" x="19" y="141"/><use href="#cb-star" x="470" y="150"/><use href="#cb-star" transform="translate(331 255)scale(1.35)"/>
    </svg>`});
  const tile=(icon,title,copy)=>h('article',null,h('span',null,entryIcon(icon)),h('h3',null,title),h('p',null,copy));
  return h('main',{class:'cb-welcome'},
    h('div',{class:'auth cb-entry cb-sky',id:'cloud-start'},
      h('div',{class:'cb-frame'},
        h('nav',{class:'cb-nav','aria-label':'CloudBox'},h('a',{href:'/',class:'cb-brand'},entryIcon('cloud'),'CloudBox'),
          h('a',{href:'#cloud-features'},'Возможности'),h('a',{href:'https://mangoecosystem.ru/#help'},'Помощь')),
        h('div',{class:'cb-layout'},
          h('div',{class:'cb-copy'},h('p',{class:'cb-slogan'},'Ваши файлы',h('span',null,'всегда рядом')),
            h('p',{class:'cb-lead'},'Храните фотографии и документы, делитесь папками и работайте вместе с любого устройства.'),art),
          form))),
    h('div',{class:'cb-frame cb-below',id:'cloud-features'},
      h('h2',null,'Возможности CloudBox'),
      h('div',{class:'cb-tiles'},
        tile('folder','Файлы и папки','Соберите фотографии и документы в одном месте. Находите нужное по названию или тексту.'),
        tile('paper','Документы','Редактируйте документы вместе с коллегами и сравнивайте версии файлов.'),
        tile('share','Общий доступ','Отправьте ссылку на файл или откройте папку для совместной работы.')),
      h('section',{class:'cb-mobile'},h('h2',null,'CloudBox на Android'),
        h('p',null,'Открывайте файлы с телефона и сохраняйте фотографии в облаке.'),
        h('a',{href:'https://mangoecosystem.ru/#android-apps'},'Скачать для Android',h('span',{'aria-hidden':'true'},'→'))),
      h('footer',null,h('a',{href:'#cloud-start'},'CloudBox ↑'),h('a',{href:'https://mangoecosystem.ru/'},'Mango Ecosystem'),
        h('a',{href:'https://mangoecosystem.ru/#help'},'Помощь'))));
}

function renderAuth(st) {
  const afterLogin = /^#\/file-id\/[0-9a-f-]{36}$/i.test(location.hash) ? '/' + location.hash : '/';
  // The host owns OIDC. Keep a same-tab locator, never a URL or account data.
  const rememberFile = () => {
    try {
      if (afterLogin === '/') sessionStorage.removeItem('cb.pendingFile');
      else sessionStorage.setItem('cb.pendingFile',JSON.stringify({path:afterLogin,until:Date.now()+300000}));
    } catch {}
  };
  let mode = 'login';
  let ticket = null;
  const root = $('#root');
  const urlErr = new URLSearchParams(location.hash.split('?')[1] || '').get('error');
  const draw = () => {
    const err = h('div', { class: 'error', role: 'alert' }, urlErr && mode === 'login' && !ticket ? urlErr : '');
    const show = (submit, ...content) => {
      const form = h('form', { class: 'auth-card', onsubmit: async e => {
        e.preventDefault();
        const button = form.querySelector('button[type=submit]');
        if (!button || button.disabled) return;
        err.textContent = '';
        button.disabled = true;
        try { await submit(); }
        finally { button.disabled = false; }
      } }, content);
      root.replaceChildren(!ticket && !pendingPair ? cloudWelcome(form) : h('main', { class: 'auth cb-entry' }, form));
    };
    if (ticket) {
      const code = h('input', { type: 'text', inputmode: 'numeric', autocomplete: 'one-time-code', required: true });
      const submit = async () => {
        try { await api('POST', '/api/auth/totp', { ticket, code: code.value.trim() }); history.replaceState(null, '', afterLogin); await signedIn(); }
        catch (ex) {
          err.textContent = ex.message;
          if (ex.status === 401) {
            ticket = null;
            setTimeout(() => { if (code.isConnected) draw(); }, 1500);
          }
        }
      };
      show(submit, entryHeading('Подтверждение входа', 'Введите 6-значный код из приложения или код восстановления.'),
        entryField(code, 'cb-code', 'Код', 'code', 'Введите код'), err,
        h('button', { class: 'btn primary', type: 'submit' }, 'Подтвердить'),
        h('button', { type: 'button', class: 'btn', onclick: () => { ticket = null; draw(); } }, 'Назад'));
      code.focus({ preventScroll: true });
      return;
    }
    const login = mode === 'login';
    const user = h('input', { type: 'text', autocomplete: 'username', autocapitalize: 'off', spellcheck: 'false', required: true });
    const pass = h('input', { type: 'password', required: true, autocomplete: login ? 'current-password' : 'new-password' });
    const submit = async () => {
      user.value = user.value.trim();
      if (!user.value) { err.textContent = 'Укажите имя пользователя'; user.focus(); return; }
      if (!login && !/^[A-Za-z0-9_.-]{3,32}$/.test(user.value)) {
        err.textContent = 'Введите от 3 до 32 символов. Используйте латинские буквы, цифры, точку, дефис или знак _.';
        user.focus(); return;
      }
      try {
        const r = await api('POST', login ? '/api/auth/login' : '/api/auth/register', { username: user.value, password: pass.value });
        if (r.totp_required) { ticket = r.ticket; draw(); return; }
        history.replaceState(null, '', afterLogin);
        await signedIn();
      } catch (ex) { err.textContent = ex.message; }
    };
    const qr = login && st.qr_login && !pendingPair;
    const providers = login && (qr || st.mango_id || st.oidc);
    show(submit,
      entryHeading(login ? 'Вход в CloudBox' : 'Регистрация в CloudBox', login ? 'Добро пожаловать!' : 'Придумайте имя пользователя и пароль.'),
      pendingPair ? h('p',{class:'entry-message'},'Войдите, чтобы подтвердить запрос с компьютера. ',
        h('button',{class:'entry-forgot',type:'button',onclick:()=>{clearPair();draw();}},'Отменить')) : null,
      st.first_user ? h('div', { class: 'hint' }, 'Первый запуск. Администратор создаётся владельцем сервера через команду cloudbox useradd -admin.') : null,
      st.password_login ? [
        entryField(user, 'cb-login', 'Имя пользователя', 'user', login ? 'Введите логин' : 'Придумайте логин'),
        entryField(pass, 'cb-password', 'Пароль', 'lock', login ? 'Введите пароль' : 'От 8 символов'),
      ] : null,
      st.password_recovery && login ? h('button', { type: 'button', class: 'entry-forgot', onclick: () => renderRecovery(true) }, 'Забыли пароль?') : null,
      err,
      st.password_login ? h('button', { class: 'btn primary', type: 'submit' }, login ? 'Войти' : 'Создать аккаунт') : null,
      st.password_login && st.registration_open ? h('button', { type: 'button', class: 'btn auth-switch',
        onclick: () => { mode = login ? 'register' : 'login'; draw(); } }, login ? 'Создать аккаунт' : 'Вернуться ко входу') : null,
      providers && st.password_login ? h('div', { class: 'entry-divider' }, 'Или войдите через') : null,
      providers ? h('div', { class: 'entry-providers' },
        qr ? h('button', {class:'btn',type:'button',onclick:()=>showPairQR(draw,st.password_login && st.registration_open ? ()=>{mode='register';draw();} : null,afterLogin)},entryIcon('qr'),'QR-код') : null,
        st.mango_id ? h('a', { class: 'btn', href: '/api/auth/oidc/mango/start', onclick: rememberFile, 'aria-label': 'Войти с Mango ID' },
          h('span', { class: 'entry-mango', 'aria-hidden': 'true' }), 'Mango ID') : null,
        st.oidc ? h('a', { class: 'btn', href: '/api/auth/oidc/start', onclick: rememberFile }, entryIcon('lock'), st.oidc_name) : null) : null);
    if (st.password_login && matchMedia('(pointer:fine)').matches) user.focus({ preventScroll: true });
  };
  draw();
}

// ---------- каркас ----------
function renderRecovery(forgot = false) {
  const params = new URLSearchParams(location.hash.split('?')[1] || '');
  const token = params.get('token'), purpose = params.get('purpose');
  // Keep the token only in memory after opening the link.
  history.replaceState(null, '', location.pathname + '#/recovery');
  const user = h('input', { type: 'text', autocomplete: 'username', autocapitalize: 'off', required: true });
  const pass = h('input', { type: 'password', autocomplete: 'new-password', minlength: 8, maxlength: 1024, required: true });
  const again = h('input', { type: 'password', autocomplete: 'new-password', required: true });
  const message = h('p', { class: 'entry-message', role: 'status' });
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
  } }, entryHeading(forgot ? 'Восстановление пароля' : purpose === 'verify' ? 'Подтверждение email' : 'Новый пароль',
    forgot ? 'Укажите имя пользователя, чтобы получить ссылку на почту.' : null),
    forgot ? entryField(user, 'cb-recover-user', 'Имя пользователя', 'user', 'Введите логин') : purpose === 'reset' ? [
      entryField(pass, 'cb-new-password', 'Новый пароль', 'lock', 'От 8 символов'),
      entryField(again, 'cb-confirm-password', 'Повторите пароль', 'lock', 'Повторите пароль'),
      h('p', { class: 'hint' }, 'Двухфакторная защита останется включённой. Восстановление пароля аккаунта не восстанавливает ключи E2E-папок.')
    ] : null, button, message, h('a', { class: 'btn', href: '/', onclick: e => { e.preventDefault(); history.replaceState(null, '', location.pathname); boot(); } }, 'Вернуться ко входу'));
  $('#root').replaceChildren(h('main', { class: 'auth cb-entry' }, form));
}

addEventListener('hashchange', () => {
  if (location.hash.startsWith('#/qr-login/')) { location.reload(); return; }
  if (location.hash.startsWith('#/recovery?')) renderRecovery();
});

let els = {};

const NAV_GROUPS = [
  ['Библиотека', [
    ['files','Все файлы','M3 19V5h7l3 3h8v11z M3 11h18'],
    ['knowledge','Поиск по документам','M4 4h12v6 M4 4v16h6 M8 8h4 M8 12h2 M19 15a4 4 0 1 0-8 0 4 4 0 1 0 8 0 M18 18l4 4'],
    ['reviews','Согласование','M5 3h14v18H5z M8 12l3 3 5-6'],
    ['family','Семейное облако','M3 6h7l2 2h9v12H3z M9 14l2 2 4-4'],
    ['recent','Недавние','M3 12a9 9 0 1 0 18 0 9 9 0 1 0-18 0 M12 7v5l4 2'],
    ['favorites','Избранное','M12 3l3 6 6.5 1-4.8 4.6 1.2 6.4-5.9-3.1L6.1 21l1.2-6.4L2.5 10 9 9z'],
    ['shared','Доступно мне','M2 20v-2a5 5 0 0 1 5-5h3a5 5 0 0 1 5 5v2 M5 7a3.5 3.5 0 1 0 7 0 3.5 3.5 0 1 0-7 0 M16 4a3.5 3.5 0 0 1 0 7 M17 14q5 0 5 6'],
    ['gallery','Галерея','M3 4h18v16H3z M4 17l5-5 4 4 3-3 5 5 M15 9a1 1 0 1 0 2 0 1 1 0 1 0-2 0']
  ]],
  ['Рабочее пространство', [
    ['talk','Чат','M3 18V6q0-2 2-2h14q2 0 2 2v9q0 2-2 2H9l-6 4z M8 9h8m-8 4h4'],
    ['mail','Почта','M2 5h20v14H2z M3 6l9 7 9-7'],
    ['notes','Заметки','M4 3h16v12l-6 6H4z M14 21v-6h6 M8 8h8m-8 4h4'],
    ['calendar','Календарь','M3 5h18v16H3z M3 10h18M8 3v4m8-4v4 M8 15h2m4 0h2'],
    ['contacts','Контакты','M5 3h15v18H5z M3 8h3m-3 8h3 M10 10a2.5 2.5 0 1 0 5 0 2.5 2.5 0 1 0-5 0 M9 17q3.5-5 7 0']
  ]],
  ['Управление', [
    ['shares','Мои ссылки','M10 13a5 5 0 0 1 0-7l2-2a5 5 0 1 1 7 7l-2 2 M14 11a5 5 0 0 1 0 7l-2 2a5 5 0 1 1-7-7l2-2'],
    ['activity','Журнал','M3 19h18 M3 13h4l3-9 4 12 3-7 2 4h2'],
    ['trash','Корзина','M3 6h18 M9 6V3h6v3 M5 6l1 15h12l1-15 M10 10v7m4-7v7'],
    ['settings','Настройки','M3 7h8m5 0h5M3 17h4m5 0h9 M11 7a2.5 2.5 0 1 0 5 0 2.5 2.5 0 1 0-5 0 M7 17a2.5 2.5 0 1 0 5 0 2.5 2.5 0 1 0-5 0'],
    ['help','Помощь','M9 9a3 3 0 1 1 5 2l-2 2v1 M12 17v1 M12 2a10 10 0 1 0 .01 0'],
    ['admin','Администрирование','M12 3l8 3v6q0 6-8 10-8-4-8-10V6z M8 12l3 3 5-6']
  ]]
];

function navLink([id,label,path]) {
  const ns='http://www.w3.org/2000/svg';
  const svg=document.createElementNS(ns,'svg');
  svg.setAttribute('viewBox','0 0 24 24');
  svg.setAttribute('aria-hidden','true');
  const line=document.createElementNS(ns,'path');
  line.setAttribute('d',path);
  svg.append(line);
  return h('a',{href:'#/'+id,'data-view':id},svg,h('span',null,label));
}

function renderApp() {
  els.duplicateNotice = null;
  els.quota = h('div', { class: 'quota' });
  els.tags = h('div', { class: 'nav-tags' });
  els.nav = h('nav', {class:'nav','aria-label':'Разделы'}, NAV_GROUPS.map(([title,links])=>
    h('div',{class:'nav-group',role:'group','aria-label':title},
      h('div',{class:'nav-title','aria-hidden':'true'},title),
      links.filter(([id])=>id!=='admin'||state.me.is_admin).map(navLink))));
  els.crumbs = h('div', { class: 'crumbs' });
  els.search = h('input', { type: 'search', class: 'search', placeholder: 'Имя, тег или текст в файле…', 'aria-label': 'Поиск файлов' });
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
    h('button', { class: 'btn primary', onclick: () => els.fileInput.click() }, '⬆', h('span', { class: 'lbl' }, 'Загрузить')),
    els.fileInput, els.dirInput);
  els.bellCount = h('span', { class: 'bell-count hidden' });
  els.bell = h('button', { class: 'icon-btn bell', title: 'Уведомления', onclick: e => openNotifications(e.currentTarget) }, '🔔', els.bellCount);
  els.nav.prepend(h('a',{class:'mu-skip',href:'#cloud-main',onclick:e=>{e.preventDefault();$('#cloud-main').focus();}},'К содержимому'));
  els.content = h('div', { class: 'content' });
  els.app = h('div', { class: 'app' },
    h('aside', { class: 'sidebar' },
      h('a', { class: 'logo', href: '#/files', 'aria-label': 'CloudBox — все файлы' }, h('div', { class: 'logo-mark' }, '☁'), 'CloudBox'),
      els.nav, els.tags, h('div', { class: 'spacer' }),
      h('button',{type:'button',class:'mfx-launch','data-mfx-open':'yes'},'Анимации'), els.quota,
      h('div', { class: 'userbox' }, h('span', null, '👤 ', state.me.username),
        h('button', { class: 'icon-btn', title: 'Выйти', onclick: logout }, '⎋'))),
    h('main', { class: 'main', tabindex:'-1', id:'cloud-main' },
      h('div', { class: 'topbar' },
        h('button', { class: 'icon-btn menu-toggle', 'aria-label': 'Открыть меню', onclick: () => els.app.classList.toggle('menu-open') }, '☰'),
        els.crumbs, h('div',{class:'file-search'},els.scope,els.search), els.actions, els.bell),
      els.content));
  $('#root').replaceChildren(els.app);
  els.nav.addEventListener('click', () => els.app.classList.remove('menu-open'));
  setupDrop();
  setupKeys();
  renderQuota();
  startDuplicateSummary();
  renderUnread(state.usage.unread);
  loadSidebarTags();
  setInterval(pollNotifications, 60000);
  addEventListener('hashchange', route);
  route();
  receiveSharedFiles();
  Talk.start();
  // Access events belong to the sharing process, never join its call rooms.
  if (Talk.started && window.EventSource && !els.accessEvents) {
    const stream=els.accessEvents=new EventSource('/api/access/events');
    let connected=false;
    const refresh=()=>window.dispatchEvent(new Event('cloudbox-access-changed'));
    stream.addEventListener('access_changed',refresh);
    stream.onopen=()=>{if(connected)refresh();connected=true;};
  }
  Talk.setUnread(state.usage.talk_unread);
}

async function duplicateReport(offset=0,gallery=false) {
  const en=document.documentElement.lang==='en';
  const tr=(ru,english)=>en?english:ru;
  try {
    const {items,more}=await api('GET','/api/duplicates?offset='+offset+(gallery?'&gallery=1':''));
    const body=h('div',null,h('p',null,tr('Сравниваются текущие версии ваших непустых файлов без сквозного шифрования. Лишнюю копию можно перенести в корзину после подтверждения.','Checks your current, nonempty files without end-to-end encryption. Review and confirm before moving a copy to the trash.')));
    const m=modal({title:tr('Одинаковые файлы','Duplicate files'),body});
    if(!items.length)body.append(h('p',null,tr('Совпадений нет','No matches')));
    let group;
    for(const f of items){
      if(group!==f.group){
        group=f.group;
        body.append(h('h3',null,tr('Группа ','Group ')+group+' · '+f.copies+' × '+fmtSize(f.size)));
      }
      body.append(gallery ? h('button',{class:'g-duplicate',onclick:()=>{
        m.close();preview(f,items.filter(n=>n.group===f.group))
      }},hasThumb(f) ? h('img',{src:'/api/files/'+f.id+'/thumb?s=128',alt:'',loading:'lazy'}):iconFor(f),f.name)
        : h('p',null,h('a',{href:'#/file/'+f.id,onclick:m.close},f.name)));
      const keep=items.find(x=>x.group===f.group&&x.id!==f.id);
      if(keep&&f.version&&keep.version)body.append(h('button',{class:'btn',onclick:async()=>{
        const choice=x=>({id:x.id,name:x.name,version:x.version});
        const describe=x=>x.name+' · '+x.version.slice(0,8);
        const label=tr('В корзину','Move to trash');
        if(!await confirmDialog(label+'?',describe(f)+' → '+tr('корзина. Останется ','trash. Keep ')+describe(keep)+'. '+tr('История версий и доступ могут отличаться.','Version history and sharing may differ.'),label))return;
        try{
          await api('POST','/api/duplicates/trash',{drop:choice(f),keep:choice(keep),confirm:true});
          m.close();toast(tr('Копия в корзине','Copy moved to trash'));route();duplicateReport(0,gallery);
        }catch(e){report(e);}
      }},tr('В корзину','Move to trash')+' · '+f.version.slice(0,8)));
    }
    const page=(label,n)=>h('button',{class:'btn',onclick:()=>{m.close();duplicateReport(n,gallery)}},label);
    if(offset)body.append(page(tr('Назад','Previous'),offset-100));
    if(more)body.append(page(tr('Далее','Next'),offset+100));
  } catch(e){report(e)}
}

let duplicateRefresh;
function startDuplicateSummary() {
  clearInterval(duplicateRefresh);
  const owner = state.me.id, quota = els.quota;
  let pending = false;
  async function refresh() {
    if (pending || document.hidden || !quota.isConnected || owner !== state.me?.id) return;
    pending = true;
    try {
      const data = await api('GET','/api/duplicates/summary');
      if (quota !== els.quota || owner !== state.me?.id) return;
      els.duplicateNotice = null;
      if (data.ready && Number.isSafeInteger(data.extra) && data.extra > 0) {
        const en = document.documentElement.lang === 'en';
        const time = new Date(data.checked_at).toLocaleString(en?'en':'ru',{day:'numeric',month:'short',hour:'2-digit',minute:'2-digit'});
        els.duplicateNotice = h('div', {role:'status'},
          h('strong',null,(en?'Extra copies · ':'Лишние копии · ')+data.extra),
          h('div',null,(en?'Checked · ':'Проверка · ')+time));
      }
      renderQuota();
    } catch (_) {
      if (quota === els.quota && owner === state.me?.id && els.duplicateNotice) {
        els.duplicateNotice = null;
        renderQuota();
      }
    } finally { pending = false; }
  }
  els.duplicateNotice = null;
  refresh();
  duplicateRefresh = setInterval(refresh, 15*60*1000);
}

function renderQuota() {
  const u = state.usage; if (!u) return;
  const pct = u.quota_bytes > 0 ? Math.min(100, u.used_bytes / u.quota_bytes * 100) : 0;
  els.quota.replaceChildren(...[
    els.duplicateNotice,
    h('button',{class:'btn',onclick:()=>duplicateReport()},document.documentElement.lang==='en'?'Find duplicates':'Найти копии'),
    h('button', {class:'btn', onclick:() => runFileTool('pairs')}, 'Похожие фото'),
    h('div', null, 'Занято ', fmtSize(u.used_bytes), u.quota_bytes > 0 ? ' из ' + fmtSize(u.quota_bytes) : ''),
    u.quota_bytes > 0 ? h('div', { class: 'bar' + (pct > 90 ? ' warn' : '') }, h('div', { style: `width:${pct}%` })) : null].filter(Boolean));
}

async function refreshUsage() { try { const d = await api('GET', '/api/me'); state.usage = d; renderQuota(); renderUnread(d.unread); } catch (_) {} }

async function logout() {
  clearInterval(duplicateRefresh);
  const owner = state.me?.id;
  uploads.signedOut = true;
  if (owner) await Promise.race([
    import('/upload-resume.js').then(m => m.forget(owner)).catch(() => {}),
    new Promise(resolve => setTimeout(resolve, 1200))
  ]);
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
  if (location.hash.startsWith('#/recovery') || location.hash.startsWith('#/qr-login/')) return;
  const [hpath] = location.hash.replace(/^#\/?/, '').split('?');
  const parts = hpath.split('/');
  const view = parts[0] || 'files';
  state.view = view; state.selected.clear();
  state.sharedBy = null;
  window.CloudWorkspace?.reset();
  const navKey = view === 'tag' ? 'tag-' + parts[1] : view === 'talk-external' ? 'talk' : view;
  for (const a of document.querySelectorAll('.nav a, .nav-tags a')) {
    const current = a.dataset.view === navKey;
    a.classList.toggle('active', current);
    if(current) a.setAttribute('aria-current','page');
    else a.removeAttribute('aria-current');
  }
  els.actions.classList.toggle('hidden', view !== 'files' || !state.canWrite && !!parts[1]);
  if (view !== 'search') els.search.value = '';
  const sharedSearch = view === 'shared' || (view === 'search' && new URLSearchParams(location.hash.split('?')[1] || '').get('scope') === 'shared');
  els.scope.value = sharedSearch ? 'shared' : 'mine';
  els.content.className = 'content';
  // Do not leave the previous screen visible while the new request is pending.
  els.content.replaceChildren(h('div', { class: 'empty mu-skeleton', role: 'status' }, 'Загрузка…'));
  setCrumbs([{ label: 'Загрузка…' }]);
  state.items = [];
  if (view !== 'talk' && typeof Talk !== 'undefined') Talk.view = null;
  if (view === 'files') els.actions.classList.add('hidden');
  const run = {
    files: () => viewFiles(parts[1] || null),
    file: () => openFileLink(parts[1]),
    'file-id': () => openPrivateLink(parts[1]),
    review: async()=>{
      const n=await api('GET','/api/files/'+encodeURIComponent(parts[1]));
      if(revision!==routeRevision)return;
      history.replaceState(null,'','#/files');state.view='files';await viewFiles(null);
      if(revision===routeRevision)detailsPanel(n,'versions');
    },
    duplicates: async()=>{
      history.replaceState(null,'','#/files');state.view='files';await viewFiles(null);
      if(revision===routeRevision)duplicateReport();
    },
    reviews:viewReviewQueue, family:viewFamilyFolders, knowledge: viewKnowledge, recent: viewRecent, favorites: viewFavorites, shared: viewShared,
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
function autoTopics(enable){
  if(!state.me?.id||state.view!=='files')return false;
  const key='cb-auto-topics:'+state.me.id;
  try{
    if(enable===true)localStorage.setItem(key,'1');
    if(enable===false)localStorage.removeItem(key);
    return localStorage.getItem(key)==='1';
  }catch{return false}
}
async function viewFiles(parentId) {
  const revision = routeRevision;
  state.parent = parentId;
  const params=new URLSearchParams();
  if(parentId)params.set('parent',parentId);
  if(autoTopics())state.sort={key:'topic',dir:1};
  if(state.sort.key==='topic')params.set('topics','1');
  const d=await api('GET','/api/files'+(params.size?'?'+params:''));
  if (revision !== routeRevision || state.view !== 'files' && state.view !== 'receive' || state.parent !== parentId) return;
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

async function viewReviewQueue(){
  setCrumbs([{label:'Согласование'}]);
  const panel=h('section',{class:'kb-panel'}),list=h('div',{class:'kb-results'});
  const labels={pending:'Ожидает решения',changes:'Нужны правки',approved:'Согласовано'};
  const status=h('p',{role:'status'},'Загружаем…');
  const filter=h('select',{class:'btn','aria-label':'Статус согласования',onchange:draw},
    h('option',{value:''},'Все статусы'),Object.entries(labels).map(([value,label])=>h('option',{value},label)));
  const side=h('select',{class:'btn','aria-label':'Направление',onchange:draw},
    h('option',{value:''},'Все документы'),h('option',{value:'in'},'Ждут моего решения'),h('option',{value:'out'},'Я отправил'));
  const term=h('input',{type:'search',placeholder:'Найти документ',oninput:draw,'aria-label':'Найти документ'});
  const reload=h('button',{class:'btn',onclick:viewReviewQueue},'Обновить');
  panel.append(h('h2',{},'Согласование документов'),
    h('p',{class:'hint'},'Чтобы отправить документ, выдайте доступ участнику. Откройте «Версии» и запросите согласование. Решение относится только к выбранной версии.'),
    h('div',{class:'g-modes'},side,filter,term,reload),status,list);
  els.content.replaceChildren(panel);
  let rows=[],more=false;
  function draw(){
    const q=term.value.toLowerCase().trim();
    const visible=rows.filter(r=>(side.value!=='in'||(!r.sent&&r.state==='pending'))&&(side.value!=='out'||r.sent)&&
      (!filter.value||r.state===filter.value)&&[r.name,r.owner,r.reviewer].some(v=>v.toLowerCase().includes(q)));
    list.replaceChildren();
    status.textContent='Найдено · '+visible.length+(more?' · Показаны первые 200 записей, сначала ожидающие решения.':'');
    for(const r of visible){
      const open=h('button',{type:'button',class:'btn',onclick:async()=>{
        open.disabled=true;
        try{
          const n=await api('GET','/api/files/'+encodeURIComponent(r.id));
          if(!panel.isConnected)return;
          if(n.version_id!==r.version){status.textContent='Версия изменилась. Обновите список.';return}
          await detailsPanel(n,'versions');
        }catch(e){report(e)}finally{open.disabled=false}
      }},!r.sent&&r.state==='pending'?'Рассмотреть':'Открыть версию');
      list.append(h('article',{class:'kb-source'},h('strong',{},r.name),
        h('p',{},labels[r.state]+' · '+(r.sent?'Получатель · '+r.reviewer:'Автор · '+r.owner)+' · '+fmtDate(r.changed)),open));
    }
  }
  const data=await api('GET','/api/document-reviews');
  if(panel.isConnected){rows=data.items;more=data.more;draw()}
}
async function viewFamilyFolders(){
  setCrumbs([{label:'Семейное облако'}]);
  const box=h('section',{class:'kb-panel'}),list=h('div',{class:'kb-results'}),msg=h('p',{role:'status'},'Загружаем…');
  const create=h('button',{class:'btn primary',onclick:async()=>{
    const name=(await askText('Семейная папка','Название','Общий альбом','Создать'))?.trim();
    if(!name||!box.isConnected)return;
    create.disabled=true;
    try{
      const n=await api('POST','/api/files/folder',{parent:'',name:'Семья · '+name});
      if(box.isConnected){await viewFamilyFolders();if(state.view==='family')shareDialog(n)}
    }catch(e){report(e)}finally{create.disabled=false}
  }},'Создать папку');
  box.append(h('h2',{},'Семейное облако'),
    h('p',{class:'hint'},'Здесь собраны корневые папки с названием «Семья · …» и семейные папки, которыми с вами поделились. Новая папка видна только вам, пока вы сами не предоставите доступ.'),
    h('div',{class:'g-modes'},create,h('button',{class:'btn',onclick:viewFamilyFolders},'Обновить')),msg,list);
  els.content.replaceChildren(box);
  const [own,shared]=await Promise.all([api('GET','/api/files'),api('GET','/api/shared-with-me')]);
  if(!box.isConnected)return;
  let count=0;
  for(const [mine,items] of [[true,own.items],[false,shared||[]]]){
    const folders=(items||[]).filter(n=>n.is_dir&&!n.e2e&&n.name.startsWith('Семья · '));
    if(!folders.length)continue;
    count+=folders.length;
    list.append(h('h3',{},mine?'Мои семейные папки':'Со мной поделились'));
    for(const n of folders){
      list.append(h('article',{class:'kb-source'},h('strong',{},n.name.slice('Семья · '.length)),
        h('p',{},mine?'Вы владелец':(n.owner||'Общая папка')+' · '+(n.can_write?'Можно изменять':'Только чтение')),
        h('div',{class:'g-modes'},h('a',{class:'btn',href:'#/files/'+encodeURIComponent(n.id)},'Открыть'),
          h('button',{class:'btn',onclick:()=>shareDialog(n)},mine?'Управление доступом':'Мои права'))));
    }
  }
  msg.textContent=count?'Папок · '+count:'Создайте первую семейную папку, чтобы выбрать участников и их права.';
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
  await liveFileList('/api/access/files/' + id, {emptyText:'Доступ к файлу закрыт.'});
  if (revision !== routeRevision) return;
  const n = state.items[0];
  if (n?.is_dir) { location.hash = '#/files/' + n.id; return; }
  if (n && canPreview(n)) preview(n, [n]);
}

async function openFileLink(id) {
  const revision = routeRevision;
  // ссылка из уведомления: открыть папку файла и панель свойств
  try {
    const n = await api('GET', '/api/access/files/' + id);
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

function fileTopic(n){
  return ({finance:'Финансы',contracts:'Договоры',travel:'Поездки',study:'Учёба',other:'Другие темы'})[n.content_topic]||'Без темы';
}

function sortedItems() {
  const { key, dir } = state.sort;
  return [...state.items].sort((a, b) => {
    if (a.is_dir !== b.is_dir) return a.is_dir ? -1 : 1;
    let r = 0;
    if(key==='topic'&&state.view==='files'&&!a.is_dir){
      return Number(!a.content_topic)-Number(!b.content_topic)||fileTopic(a).localeCompare(fileTopic(b),'ru')||a.name.localeCompare(b.name,'ru',{numeric:true});
    }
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
    onclick: opts.noSort ? null : () => { autoTopics(false); state.sort = { key, dir: state.sort.key === key ? -state.sort.dir : 1 }; drawList(); },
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
  if (state.sort.key==='topic'&&state.view==='files'&&!n.is_dir)sub.push(fileTopic(n));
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
    class: state.selected.has(n.id) ? 'selected' : '', draggable: writable(n) ? 'true' : null,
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
async function importOneDrive(){
  const account=state.me,parent=state.parent,revision=routeRevision;
  try{
    const file=await window.mangoOneDrive('cloudbox');
    if(!file)return;
    if(!account||state.me!==account||state.parent!==parent||revision!==routeRevision||!state.canWrite)
      throw Error('Папка или аккаунт изменились. Выберите файл заново.');
    if(!await confirmDialog('Импорт из OneDrive','Сохранить «'+file.name+'» в текущей папке? При совпадении имён будет создана отдельная копия.','Импортировать',false))return;
    if(state.me!==account||state.parent!==parent||revision!==routeRevision||!state.canWrite)
      throw Error('Папка или аккаунт изменились. Повторите импорт.');
    uploadFiles([{file,path:'',renameCopy:true}],parent);
  }catch(error){toast(error.message,true);}
}

function newMenu(e) {
  const r = e.currentTarget.getBoundingClientRect();
  contextMenu(r.left, r.bottom + 4, [
    { icon: '📁', label: 'Папку', onClick: newFolder },
    {icon:'☁',label:'Импорт из OneDrive',onClick:importOneDrive},
    { icon:'▤',label:'Сканировать в PDF',onClick:()=>import('/paper-tools.js').then(tool=>tool.scan({h,modal})).catch(report) },
    { icon:'✎',label:'Подписать файл',onClick:()=>import('/paper-tools.js').then(tool=>tool.sign({h,modal})).catch(report) },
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

function bulkReview(nodes,action){
 if(nodes.length<5)return true;
 const names=nodes.slice(0,5).map(n=>n.name).join('\n');
 return prompt(action+' · '+nodes.length+' объектов\n'+names+'\nДля подтверждения введите количество объектов')===String(nodes.length);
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
  if(!bulkReview(nodes,'Перемещение в корзину'))return;
  const text = nodes.length === 1 ? `«${nodes[0].name}» будет перемещён в корзину.` : `Объекты (${nodes.length}) будут перемещены в корзину.`;
  nodes = await confirmRemoval(nodes, text, revision);
  if (!nodes.length || revision !== routeRevision) return;
  let ok = 0;
  for (const n of nodes) { try { await api('DELETE', '/api/files/' + n.id); ok++; } catch (e) { report(e); } }
  if (ok) toast(`В корзине: ${ok}`);
  state.selected.clear(); route(); refreshUsage();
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
        if(!copy&&!bulkReview(nodes,'Перемещение в другую папку'))return false;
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
    const inbox=h('input',{type:'checkbox',onchange:()=>{up.disabled=inbox.checked;if(inbox.checked)up.checked=false}});
    body.replaceChildren(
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
      h('h4', { class: 'sect' }, '🔗 Публичные ссылки'),
      canCleanPhoto(n) ? h('button', {class:'btn', onclick:() => { m.close(); runFileTool('privatePhoto', n); }}, 'Создать копию без EXIF') : null,
      acc.links.length ? h('div', null, acc.links.map(sh => shareRow(sh, load))) : h('div', { class: 'hint' }, 'Ссылок нет.'),
      n.is_dir ? folderLinkReview(n, load) : null,
      h('div', { class: 'card', style: 'padding:12px;margin:8px 0 0;max-width:none' },
        h('div', { class: 'row' },
          h('div', null, h('label', null, 'Пароль'), pw),
          h('div', null, h('label', null, 'Действует до'), exp)),
        n.is_dir ? h('label',{class:'check'},inbox,'Запрос файлов · только приём без просмотра папки') : null,
        n.is_dir ? h('label', { class: 'check', style: 'margin-top:12px' }, up, 'Разрешить гостям загружать файлы в эту папку') : null,
        h('div', { style: 'margin-top:12px' }, h('button', { class: 'btn primary', onclick: async () => {
          try {
            const expiry=exp.value?new Date(exp.value):null;
            if (!exp.value || !exp.checkValidity() || (expiry && !(expiry.getTime()>Date.now()))) {toast('Укажите будущую дату окончания.',true);return;}
            const request={ node_id:n.id,password:pw.value,allow_upload:up.checked,upload_only:inbox.checked,expires_at:expiry?.toISOString()||null };
            const who=request.password?'Все, у кого есть ссылка и пароль':'Любой человек со ссылкой';
            const rights=request.upload_only?'только загрузка без просмотра папки':'просмотр и скачивание'+(request.allow_upload?', добавление файлов в папку':'');
            if(!await confirmDialog('Создать публичную ссылку?', '«'+n.name+'»\n'+who+' · '+rights+' · '+Connections.until(expiry)+
              '.\nСсылку можно переслать. После отзыва скачанные копии сохранятся.', 'Создать',false)) return;
            await api('POST', '/api/shares',request);
            await load(); drawList();
          } catch (e) { report(e); }
        } }, 'Создать ссылку'))));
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
    sh.upload_only?'только приём':sh.allow_upload ? 'загрузка разрешена' : null,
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
    linkSettings(sh, reload));
}

function qrSVG(text, cell = 5, level = 'M') {
  const qr = qrcode(0, level); qr.addData(unescape(encodeURIComponent(text))); qr.make();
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

function documentTools(n, versions, pane) {
  const current=versions.find(v=>v.current);
  if(n.e2e||!current)return null;
  const area=h('section',{class:'document-tools'});
  const url='/api/files/'+n.id;
  const download=v=>h('a',{class:'btn',href:url+'/content?version='+v.id},'Скачать для проверки');
  const section=(label,load)=>{
    const content=h('div',{'aria-live':'polite'});
    const details=h('details',{},h('summary',{},label),content);
    const reload=async()=>{
      content.textContent='Загрузка…';
      try{await load(content,reload);}catch(e){content.textContent=e.message;}
    };
    details.ontoggle=()=>{if(details.open)reload();};
    area.append(details);
  };
  const assertVersion=data=>{
    if(data.version!==current.id)throw Error('Версия изменилась. Откройте историю заново.');
  };
  if(!n.owner&&n.size<=32*1024*1024&&(n.mime==='application/pdf'||/\.pdf$/i.test(n.name))){
   const scan=h('button',{class:'btn',onclick:async()=>{
    scan.disabled=true;
    try{
     const res=await api('POST',url+'/reindex-pdf?version='+encodeURIComponent(current.id),{});
     scan.textContent=res.added?'PDF отправлен на индексацию':'Уже в очереди или версия изменилась';
    }catch(err){report(err);scan.disabled=false}
   }},'Повторить распознавание');
   area.append(h('p',{class:'hint'},'Для PDF до 32 МиБ индексируются первые 200 страниц. Распознавание применяется к страницам без текстового слоя.'),scan);
  }
  section('Согласование',async (out,reload)=>{
    const data=await api('GET',url+'/reviews');
    assertVersion(data);
    out.replaceChildren(h('p',{class:'hint'},'Только для текущей версии от '+fmtDate(current.created_at)+'. При замене файла потребуется новое согласование.'),download(current));
    if(!data.reviewers.length)out.append(h('p',{class:'hint'},data.owner?'Чтобы запросить согласование, предоставьте пользователю прямой доступ к этому файлу.':'Запросов для вас нет.'));
    for(const person of data.reviewers){
      const line=h('div',{class:'document-row'},h('strong',{},person.name),
        h('span',{},({pending:'На согласовании',approved:'Согласовано',changes:'Нужны правки'})[person.state]||'Нет запроса'),
        person.changed?h('small',{},fmtDate(person.changed)):null);
      const action=(name,action)=>h('button',{class:'btn',onclick:async()=>{
        if(!await confirmDialog(name+'?',n.name+' · '+fmtDate(current.created_at)+' · '+person.name,name,false))return;
        line.inert=true;
        try{await api('POST',url+'/reviews',{action,share:person.share,version:current.id});await reload();}
        catch(e){report(e);}finally{line.inert=false;}
      }},name);
      if(data.owner&&!person.state)line.append(action('Запросить согласование','request'));
      if(!data.owner&&person.state==='pending')line.append(action('Согласовать','approved'),action('Запросить правки','changes'));
      out.append(line);
    }
  });
  section('Реквизиты документа',async out=>{
    const data=await api('GET',url+'/requisites');
    assertVersion(data);
    out.replaceChildren(h('p',{class:'hint'},data.fields.length?'Распознано по тексту. Перед использованием сверьте значения с оригиналом.':'В тексте не найдены реквизиты.'),download(current));
    for(const item of data.fields)out.append(h('div',{class:'document-row'},h('strong',{},item.label),h('span',{},item.value)));
  });
  if(versions.length>1)section('Версия на дату',out=>{
    const time=h('input',{type:'datetime-local',step:'1','aria-label':'Дата и время версии'});
    const result=h('div',{role:'status'});
    out.replaceChildren(h('p',{class:'hint'},'Последняя сохранённая версия к выбранному времени. Часовой пояс устройства.'),time,result);
    time.oninput=()=>{
      const date=new Date(time.value);
      const selected=versions.filter(v=>new Date(v.created_at)<=date).sort((a,b)=>new Date(b.created_at)-new Date(a.created_at))[0];
      if(!selected){result.textContent='Нет сохранённых версий к этому времени.';return;}
      result.replaceChildren(h('p',{},fmtDate(selected.created_at)+' · '+fmtSize(selected.size)+(selected.current?' · текущая':'')),download(selected));
      if(writable(n)&&!selected.current)result.append(h('button',{class:'btn',onclick:async()=>{
        await restoreReviewedVersion(n,selected,current,pane);
      }},'Восстановить на дату'));
    };
  });
  return area;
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
  pane.replaceChildren(...[documentTools(n,vs,pane),comparison].filter(Boolean),...(!n.e2e && vs.length ? [revisionTools(n,vs)] : []), h('div', { class: 'hint' }, 'При каждой перезаписи файла сохраняется предыдущая версия.'),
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
  const edit = h('button',{class:'icon-btn',title:'Редактировать фото','aria-label':'Редактировать фото',
    onclick:async()=>{
      const cur=list[idx];
      if(!isPDF(cur)){close();editGalleryPhoto(cur).catch(report);return;}
      try{
        const {editPages}=await import('/pdf-pages.js');
        if(!ov.isConnected||list[idx]!==cur)return;
        close();await editPages(cur,{h,modal});
      }catch(e){report(e);}
    }},'✎');
  const similar = h('button',{class:'icon-btn',title:'Найти похожие фото','aria-label':'Найти похожие фото',
    onclick:()=>{const cur=list[idx];close();viewGallery('similar',cur)}},'≈');
  const attach = h('button',{class:'btn primary g-attach',onclick:async()=>{
    attach.disabled = true;
    try { await sendGalleryPhoto(list[idx],attach); }
    catch (e) { report(e); }
    finally { attach.disabled = false; }
  }},'Прикрепить в SocialNet');
  const stop = () => { for (const media of stage.querySelectorAll('video,audio')) { media.pause(); media.removeAttribute('src'); media.load(); } };
  const expand = document.fullscreenEnabled ? h('button', { class: 'icon-btn', title: 'Во весь экран', onclick: async () => {
    try { if (document.fullscreenElement === ov) await document.exitFullscreen(); else await ov.requestFullscreen(); }
    catch (_) { toast('Полноэкранный режим недоступен'); }
  } }, '⛶') : null;
  let serial = 0;
  const close = () => {
    ++serial;
    stop();
    unwatch();
    stage.replaceChildren();
    window.removeEventListener('hashchange', close);
    document.removeEventListener('keydown', onKey);
    ov.remove();
  };
  const checkAccess = async () => {
    const cur = list[idx], ticket = serial;
    try {
      const updated = await api('GET', '/api/access/files/' + cur.id);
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
    stop();
    const cur = list[idx], ticket = ++serial;
    if (cur.owner || state.sharedBy) {
      // The preview carousel may still hold a stale neighbouring result.
      title.textContent='';
      dl.removeAttribute('href');
      stage.replaceChildren();
      await checkAccess();
      if (serial!==ticket || !ov.isConnected) return;
    }
    title.textContent = cur.gps ? cur.name+' · '+cur.gps.lat.toFixed(4)+'°, '+cur.gps.lon.toFixed(4)+'°' : cur.name;
    const photo = state.view==='gallery' && /^image\/(jpeg|png|webp)$/.test(cur.mime);
    attach.classList.toggle('hidden',!photo || !cur.version_id || !socialPicker() || !!cur.e2e);
    attach.textContent=window.opener && !window.opener.closed ? 'Прикрепить в SocialNet' : 'Скачать JPEG для SocialNet';
    edit.title=isPDF(cur)?'Изменить страницы PDF':'Редактировать фото';
    edit.setAttribute('aria-label',edit.title);
    edit.classList.toggle('hidden',socialPicker() || cur.e2e || (!isPDF(cur)&&(!photo||cur.parent_id===undefined)));
    similar.classList.toggle('hidden',!photo);
    dl.href = `/api/files/${cur.id}/content`;
    const src = `/api/files/${cur.id}/content?inline=1`;
    if (isImage(cur) || cur.mime?.startsWith("image/")) {
      // сначала быстрая миниатюра 1024, потом оригинал
      const img = h('img', { src: `/api/files/${cur.id}/thumb?s=1024`, alt: cur.name });
      img.onerror = () => {
        if (img.getAttribute('src') !== src) img.src = src;
        else img.replaceWith(h('p', { style: 'color:white' }, 'Не удалось открыть фото. Скачайте оригинал.'));
      };
      const full = new Image(); full.onload = () => { if (list[idx] === cur) img.src = src; }; full.src = src;
      stage.replaceChildren(img);
    } else if (isVideo(cur)) stage.replaceChildren(h('video', { src, controls: true, autoplay: true, playsinline: true }));
    else if (isAudio(cur)) stage.replaceChildren(h('audio', { src, controls: true, autoplay: true }));
    else if (isPDF(cur)) stage.replaceChildren(h('iframe', { src }));
    else {
      stage.replaceChildren(h('div', { style: 'color:#ccc' }, 'Загрузка…'));
      try {
        let node;
        if (isDocumentPreview(cur)) node=await documentPreview(cur);
        else {
          if (!isText(cur)) throw Error('Предпросмотр этого формата недоступен');
          const response=await fetch(src);
          if (!response.ok) throw Error('Не удалось открыть файл');
          const t=await response.text();
          node=isMarkdown(cur) ? h('div',{class:'md-preview light',html:renderMarkdown(t)}) : h('pre',null,t);
        }
        if (serial===ticket && list[idx]===cur) stage.replaceChildren(node);
      } catch (e) { if (serial===ticket && list[idx]===cur) stage.replaceChildren(h('pre', null, e.message)); }
    }
  };
  const step = d => { if (list.length > 1) { idx = (idx + d + list.length) % list.length; show(); } };
  const onKey = e => { if (e.key === 'Escape') close(); if (e.target.matches('video,audio')) return; if (e.key === 'ArrowRight') step(1); if (e.key === 'ArrowLeft') step(-1); };
  let tx = null;
  const ov = h('div', { class: 'preview',
    ontouchstart: e => { tx = e.target.closest('video,audio') || e.touches.length !== 1 ? null : e.touches[0].clientX; },
    ontouchend: e => { if (tx != null) { const dx = e.changedTouches[0].clientX - tx; if (Math.abs(dx) > 60) step(dx < 0 ? 1 : -1); tx = null; } } },
    h('header', null, title, edit, similar, info, dl, expand, h('button', { class: 'icon-btn', onclick: close }, '×')),
    stage,attach,
    list.length > 1 ? h('button', { class: 'nav-arrow prev', onclick: () => step(-1) }, '‹') : null,
    list.length > 1 ? h('button', { class: 'nav-arrow next', onclick: () => step(1) }, '›') : null);
  document.body.append(ov);
  document.addEventListener('keydown', onKey);
  show();
}

// ---------- загрузка файлов (с докачкой больших) ----------
const uploads = { queue: [], active: 0, panel: null, list: null, total: 0, done: 0, failed: 0 };

async function uploadFiles(entries, parent = state.parent) {
  if (!entries.length) return;
  if (state.view === 'files' && !state.canWrite) { toast('В эту папку нельзя загружать', true); return; }
  if(entries.length>=5&&!bulkReview(entries.map(e=>e.file),'Массовая загрузка. Могут появиться новые версии существующих файлов'))return;
  if (entries.length >= 5) {
    const revision = routeRevision, actor = state.me?.id;
    try {
      if (!await reviewImport(entries, parent) || revision !== routeRevision || !actor || actor !== state.me?.id) return;
    } catch (error) { report(error); return; }
  }
  if (!uploads.panel) {
    uploads.list = h('div', { class: 'items' });
    uploads.title = h('span');
    uploads.panel = h('div', { class: 'uploads' }, h('header', null, uploads.title,
      h('button', { class: 'icon-btn', 'aria-label': 'Свернуть или закрыть загрузки', onclick: () => {
        if (uploads.active || uploads.queue.length) { uploads.panel.classList.toggle('minimized'); return; }
        uploads.panel.remove(); uploads.panel = null; uploads.total = uploads.done = uploads.failed = 0;
      } }, '×')), uploads.list);
    document.body.append(uploads.panel);
  }
  const max = state.usage ? state.usage.max_upload_bytes : 0;
  for (const e of entries) {
    const bar = h('div');
    const pct = h('span', null, '0%');
    const row = h('div', { class: 'up-item' }, h('div', { class: 'nm' }, h('span', null, (e.path ? e.path + '/' : '') + e.file.name), pct), h('div', { class: 'bar' }, bar));
    uploads.list.prepend(row);
    uploads.total++;
    if (max && e.file.size > max) { row.classList.add('fail'); pct.textContent = 'слишком большой'; uploads.done++; uploads.failed++; continue; }
    uploads.queue.push({ ...e, parent, bar, pct, row, owner: state.me?.id });
  }
  updateUploadTitle();
  pumpUploads();
}

function updateUploadTitle() {
  if (uploads.title) uploads.title.textContent = uploads.done < uploads.total
    ? `Обработано: ${uploads.done} из ${uploads.total}${uploads.failed ? ' · ошибок: ' + uploads.failed : ''}`
    : `Загружено: ${uploads.total - uploads.failed}${uploads.failed ? ' · ошибок: ' + uploads.failed : ''}`;
}

function pumpUploads() {
  while (uploads.active < 3 && uploads.queue.length) {
    const job = uploads.queue.shift();
    if (uploads.signedOut || !job.owner || state.me?.id !== job.owner) {
      finishJob(job, false, 'Аккаунт изменился');
      uploads.done++; updateUploadTitle();
      continue;
    }
    uploads.active++;
    const big = !job.renameCopy && job.file.size > (state.usage?.chunk_size || 8 << 20) * 2;
    (big ? uploadChunked(job) : uploadOne(job)).finally(() => {
      uploads.active--; uploads.done++; updateUploadTitle();
      if (!uploads.queue.length && !uploads.active) {
        refreshUsage(); if (state.view === 'files') route();
        const p = uploads.panel;
        if (p && !p.querySelector('.up-item.fail')) setTimeout(() => {
          if (uploads.panel === p && !uploads.active && !uploads.queue.length) { p.remove(); uploads.panel = null; uploads.total = uploads.done = uploads.failed = 0; }
        }, 4000);
      }
      pumpUploads();
    });
  }
}

function setProgress(job, done, total) {
  const p = total ? Math.round(done / total * 100) : 100;
  job.bar.style.width = p + '%'; job.pct.textContent = p + '%';
}
function finishJob(job, ok, msg) {
  if (!ok) uploads.failed++;
  job.row.classList.add(ok ? 'done' : 'fail'); job.bar.style.width = '100%'; job.pct.textContent = ok ? '✓' : msg;
}

function uploadOne(job) {
  return new Promise(resolve => {
    const q = new URLSearchParams({ name: job.file.name });
    if(job.renameCopy)q.set('conflict','rename');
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
    xhr.onerror = () => { finishJob(job, false, 'сеть'); resolve(); };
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
      if (xhr.status >= 200 && xhr.status < 300) resolve(d.received);
      else reject(Object.assign(new Error(d.error || 'ошибка ' + xhr.status), { status: xhr.status, received: d.received }));
    };
    xhr.timeout = 180000;
    xhr.onabort = () => reject(new Error('Загрузка прервана'));
    xhr.ontimeout = xhr.onerror = () => reject(Object.assign(new Error('сеть'), { status: 0 }));
    xhr.send(blob);
  });
}

// Load the resumable transport only when the queue contains a large file.
async function uploadChunked(job) {
  try {
    const {upload} = await import('/upload-session.js');
    await upload({
      file: job.file, parent: job.parent, path: job.path, owner: job.owner,
      current: () => uploads.signedOut ? null : state.me?.id, api, put: putChunk,
      progress: bytes => setProgress(job, bytes, job.file.size),
      status: text => { job.pct.textContent = text; }
    });
    finishJob(job, true);
  } catch (error) {
    finishJob(job, false, error.message);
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

/* Mango effects · SocialNet Web */
;(()=>{
"use strict";
const choices={"heart": "classic spark glow bubbles", "bookmark": "classic spark glow bubbles", "page_loader": "ring bar wave dots", "download": "ring bar wave dots", "carousel": "slide coverflow fade", "cart": "fly pulse", "cursor_style": "glow spark bubbles ribbons", "messages": "lift pop fade", "receipts": "draw glow pop", "notifications": "swing pop glow", "friends": "pop lift glow", "subscriptions": "glow pop lift", "stories": "zoom slide fade", "music": "slide spin fade", "comments": "lift fade pop", "navigation": "glow slide pop", "gifts": "swing lift pop", "coins": "spin pop glow", "search": "scan zoom swing"};
const icons = {
    messages: "M21 3 14 21l-4-7-7-4L21 3Zm0 0L10 14",
    receipts: "m2 12 4 4 9-10m-5 8 3 3 9-10",
    notifications: "M5 10a7 7 0 1 1 14 0q0 4 2 7H3q2-3 2-7Zm5 10q2 2 4 0M12 2v1",
    friends: "M13 7a4 4 0 1 1-8 0 4 4 0 1 1 8 0ZM2 20a7 6 0 0 1 14 0m3-12v6m-3-3h6",
    subscriptions: "M3 5q0-2 2-2h14q2 0 2 2v15l-9-4-9 4ZM8 9l3 3 5-5",
    stories: "M12 2a10 10 0 1 1-9 14M2 12q0-2 1-4m2-3 3-2m2 5 6 4-6 4Z",
    music: "M10 17V6l11-3v12M10 9l11-3M10 17a4 3 0 1 1-8 0 4 3 0 1 1 8 0Zm11-2a4 3 0 1 1-8 0 4 3 0 1 1 8 0Z",
    comments: "M4 20l1-5a8 8 0 0 1-2-5C3 0 21 0 21 10q0 9-12 8ZM8 9h8m-8 4h5",
    navigation: "M3 4h7v6H3Zm11 0h7v6h-7ZM3 14h7v6H3Zm11 0h7v6h-7Z",
    gifts: "M2 8h20v4H2Zm2 4v9h16v-9M12 8v13m0-13C6 8 4 6 5 4s5-3 7 4Zm0 0c6 0 8-2 7-4s-5-3-7 4Z",
    search: "M17 10a7 7 0 1 1-14 0 7 7 0 1 1 14 0Zm-2 5 6 6",
    coins: "M22 12a10 10 0 1 1-20 0 10 10 0 1 1 20 0Zm-10-6 4 6-4 6-4-6Z"
};
const frames = {
    scan: [{ transform: "none" }, { transform: "translate(-16%,6%) rotate(48deg)", offset: .28 },
        { transform: "translate(14%,-8%) rotate(-32deg)", offset: .72 }, { transform: "none" }],
    lift: [{ opacity: .35, transform: "translateY(13px)" }, { transform: "translateY(-1px)", opacity: 1, offset: .78 }, { transform: "none" }],
    slide: [{ opacity: .2, transform: "translateX(18px)" }, { opacity: 1, transform: "none" }],
    fade: [{ opacity: 0 }, { opacity: 1 }],
    zoom: [{ opacity: .4, transform: "scale(.88)" }, { opacity: 1, transform: "none" }],
    pop: [{ transform: "scale(.87)" }, { transform: "scale(1.07)", offset: .55 }, { transform: "none" }],
    swing: [0, -19, 15, -8, 4, 0].map(n => ({ transform: "rotate(" + n + "deg)", transformOrigin: "50% 20%" })),
    glow: [{ filter: "none" }, { filter: "drop-shadow(0 0 5px #00cbbf) brightness(1.25)" }, { filter: "none" }],
    spin: [{ transform: "perspective(450px) rotateY(-90deg)", opacity: .4 }, { transform: "perspective(450px) rotateY(12deg)", offset: .7, opacity: 1 }, { transform: "none" }],
    draw: [{ clipPath: "inset(0 100% 0 0)" }, { clipPath: "inset(0)" }]
};
function paint(ctx, points, now, style) {
    const duration = style === "glow" ? 330 : 510;
    ctx.save();
    ctx.lineCap = "round";
    for (let i = 0; i < points.length; ++i) {
        const p = points[i], prev = points[i - 1];
        const age = Math.min(1, Math.max(0, (now - p.time) / duration));
        const light = (1 - age) ** 1.6;
        const hue = 184 + 100 * age;
        if (style === "bubbles") {
            const x = p.x + Math.sin(p.drift) * age * 14, y = p.y - age * 34;
            const r = (2 + Math.abs(p.drift) * .18) * (.6 + age);
            ctx.globalAlpha = 1 - age;
            ctx.beginPath();
            ctx.arc(x, y, r, 0, Math.PI * 2);
            ctx.lineWidth = 1.25;
            ctx.strokeStyle = `hsl(${hue} 90% 63%)`;
            ctx.fillStyle = "rgba(53,202,255,.17)";
            ctx.fill();
            ctx.stroke();
            ctx.beginPath();
            ctx.arc(x - r * .3, y - r * .4, .85, 0, Math.PI * 2);
            ctx.fillStyle = "white";
            ctx.fill();
        }
        else if (style === "spark") {
            const x = p.x + Math.sin(p.drift) * age * 23, y = p.y + age * (p.drift * 1.6 + age * 10);
            const r = (1 + Math.abs(p.drift) * .25) * (1 - age);
            ctx.globalAlpha = 1 - age;
            ctx.beginPath();
            for (let j = 0; j < 8; j++) {
                const a = j * Math.PI / 4 + age * 1.4;
                const radius = j % 2 ? r * .3 : r;
                ctx.lineTo(x + Math.cos(a) * radius, y + Math.sin(a) * radius);
            }
            ctx.closePath();
            ctx.fillStyle = `hsl(${322 + Math.abs(p.drift) * 4} 100% 68%)`;
            ctx.shadowColor = "#ff438b";
            ctx.shadowBlur = 4;
            ctx.fill();
        }
        else {
            if (prev && Math.hypot(prev.x - p.x, prev.y - p.y) < 160) {
                if (style === "ribbons") {
                    for (let j = 0; j < 3; j++) {
                        const offset = (t) => Math.sin((now - t) * .024 + j * 2.094) * Math.min(10, (now - t) * .07);
                        ctx.beginPath();
                        ctx.moveTo(prev.x, prev.y + offset(prev.time));
                        ctx.lineTo(p.x, p.y + offset(p.time));
                        ctx.strokeStyle = ["#00d8da", "#9373ff", "#ff609c"][j];
                        ctx.globalAlpha = 1 - age;
                        ctx.lineWidth = 1 + light * 1.7;
                        ctx.stroke();
                    }
                }
                else {
                    ctx.beginPath();
                    ctx.moveTo(prev.x, prev.y);
                    ctx.lineTo(p.x, p.y);
                    ctx.strokeStyle = `hsl(${hue} 98% 56%)`;
                    for (const w of [13, 7, 2]) {
                        ctx.globalAlpha = light * (w === 2 ? .95 : w === 7 ? .18 : .07);
                        ctx.lineWidth = w * (.35 + light * .65);
                        ctx.stroke();
                    }
                }
            }
            if (style === "glow" || i === points.length - 1) {
                ctx.globalAlpha = light;
                ctx.fillStyle = `hsl(${hue + 14} 95% 66%)`;
                ctx.beginPath();
                ctx.arc(p.x + Math.sin(p.drift) * age * 13, p.y + p.drift * age, 1.7 * (1 - age), 0, Math.PI * 2);
                ctx.fill();
            }
        }
    }
    ctx.restore();
}
function previewTrail(canvas, style, animate) {
    const context = canvas.getContext("2d");
    if (!context)
        return;
    const ctx = context;
    const duration = style === "glow" ? 330 : 510;
    const start = performance.now();
    let frame = 0;
    function draw(now) {
        const t = animate ? Math.min(1, (now - start) / 950) : 1;
        const points = [];
        for (let i = 0; i < 32; i++) {
            const x = 12 + 248 * i / 31;
            const y = 39 + Math.sin((i / 31) * Math.PI * 2.8 + t * Math.PI * 2) * 13;
            points.push({ x, y, time: now - duration * (31 - i) / 39, drift: Math.sin(i * 73) * 18 });
        }
        ctx.setTransform(2, 0, 0, 2, 0, 0);
        ctx.clearRect(0, 0, 284, 74);
        paint(ctx, points, now, style);
        const { x, y } = points[31];
        ctx.beginPath();
        ctx.moveTo(x, y);
        ctx.lineTo(x + 6, y + 16);
        ctx.lineTo(x + 9, y + 9);
        ctx.lineTo(x + 16, y + 6);
        ctx.closePath();
        ctx.fillStyle = "white";
        ctx.fill();
        ctx.lineWidth = 1.5;
        ctx.strokeStyle = "#131d3c";
        ctx.stroke();
        if (t < 1)
            frame = requestAnimationFrame(draw);
    }
    draw(start);
    return () => cancelAnimationFrame(frame);
}
// A small, bounded trail. No animation loop or canvas while the mouse is idle.
function attachTrail(style) {
    const lifetime = style === "glow" ? 330 : 510;
    const canvas = document.createElement("canvas");
    canvas.className = "sn-cursor-trail";
    canvas.dataset.style = style;
    canvas.setAttribute("aria-hidden", "true");
    const context = canvas.getContext("2d");
    if (!context)
        return () => { };
    const ctx = context;
    let frame = 0;
    let left = 0, top = 0, right = 0, bottom = 0;
    const points = [];
    function stop() {
        cancelAnimationFrame(frame);
        frame = 0;
        points.length = 0;
        if (canvas.isConnected) {
            canvas.remove();
            canvas.width = canvas.height = 0;
        }
    }
    function render(now) {
        while (points.length && now - points[0].time >= lifetime)
            points.shift();
        if (!points.length) {
            stop();
            return;
        }
        ctx.clearRect(left, top, right - left, bottom - top);
        left = innerWidth;
        top = innerHeight;
        right = bottom = 0;
        for (const p of points) {
            left = Math.min(left, p.x - 56);
            top = Math.min(top, p.y - 56);
            right = Math.max(right, p.x + 56);
            bottom = Math.max(bottom, p.y + 56);
        }
        paint(ctx, points, now, style);
        frame = requestAnimationFrame(render);
    }
    function move(event) {
        if (event.pointerType !== "mouse" || event.buttons || document.hidden) {
            stop();
            return;
        }
        if (!frame) {
            const scale = Math.min(devicePixelRatio, 1.5, Math.sqrt(4500000 / (innerWidth * innerHeight)));
            canvas.width = Math.ceil(innerWidth * scale);
            canvas.height = Math.ceil(innerHeight * scale);
            ctx.setTransform(scale, 0, 0, scale, 0, 0);
            ctx.lineCap = "round";
            document.body.appendChild(canvas);
            frame = requestAnimationFrame(render);
        }
        const prev = points[points.length - 1];
        if (style === "bubbles" && prev && Math.hypot(event.clientX - prev.x, event.clientY - prev.y) < 9)
            return;
        if (points.length === 40)
            points.shift();
        points.push({ x: event.clientX, y: event.clientY, time: performance.now(), drift: (Math.random() - .5) * 38 });
    }
    window.addEventListener("pointermove", move, { passive: true });
    window.addEventListener("resize", stop);
    window.addEventListener("blur", stop);
    document.addEventListener("visibilitychange", stop);
    return () => {
        window.removeEventListener("pointermove", move);
        window.removeEventListener("resize", stop);
        window.removeEventListener("blur", stop);
        document.removeEventListener("visibilitychange", stop);
        stop();
    };
}
const titles={page_loader:'Загрузка страниц',download:'Скачивание',navigation:'Разделы меню',search:'Поиск',bookmark:'Избранное',heart:'Лайки',carousel:'Карусель фото',comments:'Комментарии',messages:'Отправка сообщений',stories:'Истории',gifts:'Подарки',notifications:'Уведомления',cursor_style:'След курсора',friends:'Друзья',subscriptions:'Подписки',music:'Музыка',receipts:'Галочки прочтения',coins:'Монеты',cart:'Корзина'};
const label={ring:'Кольцо',bar:'Полоса',wave:'Волна',dots:'Точки',classic:'Прыжок',glow:'Свечение',pop:'Пульс',slide:'Сдвиг',scan:'Следопыт',swing:'Качание',zoom:'Приближение',spark:'Искры',bubbles:'Пузырьки',ribbons:'Ленты',coverflow:'3D-карусель',fade:'Плавная смена',lift:'Подъём',draw:'Прорисовка',spin:'Поворот',fly:'Перелёт',pulse:'Пульс',off:'Без анимации'};
const fallback={page_loader:'M21 12a9 9 0 1 1-9-9',download:'M12 3v12m-5-5 5 5 5-5M4 16v4h16v-4',bookmark:'M5 4h14v17l-7-5-7 5Z',carousel:'M3 4h18v16H3ZM3 16l6-6 5 5 3-3 4 4',cursor_style:'M4 3l16 10-7 1-4 7Z',heart:'M12 20C-9 5 8 0 12 7c4-7 21-2 0 13Z'};
const app="cloud";
const selectors={
 navigation:'nav a,nav button,[data-view],.rail-item,.tab-button,.nav-link,[data-tab],.nav a,.topbar a,.toolbox summary',
 search:'input[type=search],#query,#chat-search,.search input',
 download:'a[download],a[href*="/content"],a[href*="/zip"],a[href*="/download/"],.av-save,[title^="Скачать"],.download',
 notifications:'.bell,[data-tab=notifications]',bookmark:'.star,#chat-favourite,[data-favorite],.favorite-btn',
 stories:'.stories-entry,.story-card',messages:'#composer [type=submit],.talk-compose button.primary,.message-form [type=submit]',
 gifts:'.gift-card,.gift-item,[data-gift]',comments:'.comment,[data-action=comment],.comments button',heart:'.like-btn,[data-like]',
 carousel:'.av-next,.av-prev,.stage img,.gallery img,.photo-main,.gallery-main img'
};
const fields=["navigation", "page_loader", "search", "download", "bookmark", "notifications", "messages", "carousel", "comments", "cursor_style"];
const motion=matchMedia('(prefers-reduced-motion: reduce)');
const pointer=matchMedia('(any-hover:hover) and (any-pointer:fine)');
const key='mango.effects.'+app+'.v1';
const values={enabled:true,cursor_trail:false};
for(const kind of fields)values[kind]=choices[kind].split(' ')[0];
function apply(data){
 if(!data||typeof data!=='object'||Array.isArray(data))return false;
 let changed=false;
 for(const [kind,value] of Object.entries(data)){
  if(['enabled','cursor_trail'].includes(kind)&&typeof value==='boolean'||fields.includes(kind)&&(choices[kind].split(' ').includes(value)||value==='off'&&kind!=='cursor_style')){
   values[kind]=value;changed=true;
  }
 }
 return changed;
}
try{apply(JSON.parse(localStorage.getItem(key)));}catch{}
let detach,previewStop,layer,dialog,notice,form;
const running=new Set();
const node=(name,cls,text)=>{
 const elem=document.createElement(name);if(cls)elem.className=cls;if(text)elem.textContent=text;
 if(name==='button')elem.type='button';return elem;
};
function mode(kind){
 if(!values.enabled||motion.matches||kind==='cursor_style'&&!values.cursor_trail)return 'off';
 return values[kind]||'off';
}
function refresh(){
 detach?.();previewStop?.();running.forEach(a=>a.cancel());layer?.remove();
 document.documentElement.classList.toggle('mfx-paused',!values.enabled||motion.matches);
 detach=mode('cursor_style')!=='off'&&pointer.matches?attachTrail(values.cursor_style):null;
}
function save(data){
 if(!apply(data))return false;
 refresh();
 try{localStorage.setItem(key,JSON.stringify(values));if(notice)notice.textContent='Сохранено на этом устройстве';}
 catch{if(notice)notice.textContent='Изменения действуют до закрытия страницы';}
 return true;
}
function play(el,kind){
 if(!el?.animate||!el.isConnected)return;
 const style=mode(kind);if(style==='off')return;
 if(kind==='page_loader'||kind==='download'){loader(el,kind);return;}
 const special={classic:frames.pop,bubbles:[{translate:'0 0'},{translate:'0 -6px',filter:'drop-shadow(6px -4px 3px #21b5de)'},{translate:'0 0'}],
  spark:[{scale:1},{scale:1.15,filter:'drop-shadow(0 0 6px #fe8741)'},{scale:1}],
  coverflow:[{transform:'perspective(550px) translateX(25%) rotateY(-43deg) scale(.88)'},{transform:'none'}]};
 const sequence=special[style]||frames[style];if(!sequence)return;
 const a=el.animate(sequence,{id:'mango-'+kind,duration:style==='scan'?800:420,easing:'cubic-bezier(.18,.74,.32,1)'});
 running.add(a);a.oncancel=a.onfinish=()=>running.delete(a);
}
function loader(parent,kind){
 const style=mode(kind);if(style==='off')return;
 const root=node('span','mfx-loader mfx-'+style);root.setAttribute('aria-hidden','true');
 for(let i=0;i<5;i++)root.append(node('i'));
 if(parent?.classList.contains('mfx-preview')){parent.replaceChildren(root);return;}
 layer?.remove();const box=node('div','mfx-transient');box.append(root);document.body.append(box);layer=box;setTimeout(()=>box.remove(),940);
}
function glyph(kind){
 const ns='http://www.w3.org/2000/svg',svg=document.createElementNS(ns,'svg'),path=document.createElementNS(ns,'path');
 svg.setAttribute('viewBox','0 0 24 24');svg.setAttribute('aria-hidden','true');path.setAttribute('d',icons[kind]||fallback[kind]||icons.navigation);svg.append(path);return svg;
}
function render(){
 previewStop?.();
 form.replaceChildren();
 const master=node('label','mfx-master'),check=node('input');check.type='checkbox';check.checked=values.enabled;check.setAttribute('role','switch');
 master.append(node('b',null,'Все анимации'),check);form.append(master);
 check.onchange=()=>{save({enabled:check.checked});render();form.querySelector('input').focus();};
 if(!values.enabled){form.append(node('p','','При включении выбранные эффекты вернутся.'));return;}
 if(motion.matches)form.append(node('p','','В системе включено уменьшение движения. Ваш выбор сохранится.'));
 for(const kind of fields){
  const trail=kind==='cursor_style';
  if(trail&&!pointer.matches)continue;
  const row=node('div','mfx-row'),demo=node('button','mfx-preview'),name=node('label',null,titles[kind]),select=node('select');
  demo.setAttribute('aria-label','Посмотреть · '+titles[kind]);
  select.id='mfx-'+kind;name.htmlFor=select.id;
  for(const style of [...choices[kind].split(' '),'off'])select.add(new Option(label[style],style));
  select.value=trail&&!values.cursor_trail?'off':values[kind];
  const canvas=trail?node('canvas'):null;
  if(canvas){canvas.width=568;canvas.height=148;canvas.className='mfx-sample';}
  function preview(replay){
    demo.replaceChildren(glyph(kind));demo.disabled=select.value==='off'||motion.matches;
    if(canvas){previewStop?.();canvas.hidden=demo.disabled;if(!canvas.hidden)previewStop=previewTrail(canvas,values.cursor_style,replay);}
    if(!demo.disabled&&(replay||['download','page_loader'].includes(kind)))play(demo,kind);
  }
  select.onchange=()=>{
   const data=trail?{cursor_trail:select.value!=='off',cursor_style:select.value==='off'?values.cursor_style:select.value}:{[kind]:select.value};
   save(data);preview(true);
  };
  demo.onclick=()=>preview(true);
  row.append(demo,name,select);form.append(row);if(canvas)form.append(canvas);preview(false);
 }
}
function open(){
 if(!dialog){
  dialog=node('dialog','mfx-dialog');dialog.setAttribute('aria-labelledby','mfx-title');
  const head=node('div','mfx-head'),title=node('h2',null,'Анимации'),close=node('button','mfx-close','×');
  title.id='mfx-title';close.setAttribute('aria-label','Закрыть');close.onclick=()=>dialog.close();head.append(title,close);
  form=node('div','mfx-form');notice=node('small','mfx-status','Настройки сохраняются на устройстве');notice.setAttribute('role','status');
  const sync=node('button','mfx-sync','Синхронизация с Mango ID'),fallback=node('details','mfx-copy'),input=node('textarea'),paste=node('button','mfx-sync','Применить');
  input.setAttribute('aria-label','Настройки из Mango ID');input.maxLength=2400;
  paste.onclick=()=>{try{if(!save(JSON.parse(input.value)))throw Error();render();input.value='';fallback.open=false;}catch{notice.textContent='Проверьте скопированные настройки.';}};
  fallback.append(node('summary',null,'Вставить настройки из Mango ID'),input,paste);
  sync.onclick=()=>{
   const challenge=Array.from(crypto.getRandomValues(new Uint8Array(32)),n=>n.toString(16).padStart(2,'0')).join('');
   const selected={...values};
   if(!pointer.matches){delete selected.cursor_style;delete selected.cursor_trail;}
   const payload=encodeURIComponent(JSON.stringify({app,challenge,values:selected}));
   const url='https://mangoecosystem.ru/effects#'+payload;
   if(app==='ide'){const link=node('a','', 'Открыть Mango ID');link.href=url;notice.replaceChildren(link);return;}
   const popup=window.open(url,'_blank');
   notice.textContent=popup?'Подтвердите действие в Mango ID':'Разрешите открытие окна Mango ID';
   if(!popup)return;
   function receive(event){
    if(event.origin!=='https://mangoecosystem.ru'||event.source!==popup||event.data?.type!=='mango-effects'||event.data.challenge!==challenge)return;
    if(event.data.values&&save(event.data.values)){render();notice.textContent='Настройки Mango ID применены';}
    else if(event.data.ok)notice.textContent='Сохранено в Mango ID';
    window.removeEventListener('message',receive);
   }
   window.addEventListener('message',receive);setTimeout(()=>window.removeEventListener('message',receive),180000);
  };
  dialog.append(head,form,sync,notice,fallback);
  dialog.onclose=()=>{previewStop?.();form.replaceChildren();};
  document.body.append(dialog);
 }
 render();dialog.showModal();
}
function start(){
 refresh();if(!document.hidden&&document.readyState!=='complete')loader(null,'page_loader');
 document.addEventListener('click',event=>{
  const el=event.target;if(!el?.closest||el.closest('.mfx-dialog'))return;
  if(el.closest('[data-mfx-open]')){event.preventDefault();open();return;}
  const b=el.closest('button,a');
  if(b&&/^Скачать/.test(b.textContent.trim())&&fields.includes('download')){play(b,'download');return;}
  if(b&&b.textContent.trim()==='Подарки'&&app==='web'){play(b,'gifts');return;}
  for(const kind of fields){
   const target=selectors[kind]&&el.closest(selectors[kind]);
   if(target&&kind!=='search'){play(target,kind);break;}
  }
 },true);
 document.addEventListener('focusin',e=>{if(e.target.matches(selectors.search)&&!e.target.closest('.mfx-dialog'))play(e.target,'search');});
 document.addEventListener('load',e=>{if(e.target.matches?.('.stage img,.av-stage img,.gallery-main img'))play(e.target,'carousel');},true);
 document.addEventListener('submit',e=>{if(e.target.matches('#composer,.talk-compose,.message-form'))play(e.target.querySelector('[type=submit]')||e.target,'messages');},true);
 window.addEventListener('storage',e=>{if(e.key===key){try{if(apply(JSON.parse(e.newValue))){refresh();if(dialog?.open)render();}}catch{}}});
 for(const media of [motion,pointer])media.addEventListener('change',()=>{refresh();if(dialog?.open)render();});
}
window.MangoEffects={open,play,mode};
if(document.readyState==='loading')document.addEventListener('DOMContentLoaded',start,{once:true});else start();

})();
