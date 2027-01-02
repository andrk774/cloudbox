// Lazy modules share the authenticated shell's h, modal, api, state and toast.
// The generated files are only uploaded after a separate explicit action.
const MiB = 1024 * 1024;
const hint = text => h('p', {class:'hint'}, text);
const button = (label, onclick, primary = false) =>
  h('button', {type:'button', class:'btn' + (primary ? ' primary' : ''), onclick}, label);
const row = (...children) => h('div', {class:'ft-row'}, ...children);

function panel(title) {
  const body = h('div', {class:'file-tools'});
  const status = h('p', {role:'status'}, 'Открываем…');
  const abort = new AbortController();
  const owner = state.me?.id;
  const box = modal({title, wide:true, body:[body, status], onClose:() => abort.abort()});
  function active() {
    if (abort.signal.aborted || !owner || state.me?.id !== owner) throw Error('Аккаунт изменился');
  }
  let busy = false;
  async function run(work, text = 'Обрабатываем…') {
    if (busy) return;
    busy = true;
    status.textContent = text;
    body.inert = true;
    try { active(); await work(); }
    catch (err) { status.textContent = err.message || 'Проверьте формат файла'; }
    finally { body.inert = false; busy = false; }
  }
  return {body, status, run, active, owner, close:box.close, signal:abort.signal};
}

function download(blob, name) {
  const url = URL.createObjectURL(blob);
  const a = h('a', {href:url, download:name});
  a.click();
  setTimeout(() => URL.revokeObjectURL(url), 30000);
}

async function pinned(item) {
  const n = item.version_id ? item : await api('GET', '/api/files/' + item.id);
  if (n.is_dir || n.e2e || !n.version_id || !Number.isSafeInteger(n.size) || n.size < 1)
    throw Error('Для операции нужен обычный файл с доступной версией');
  return {...n, url:'/api/files/' + n.id + '/content?version=' + encodeURIComponent(n.version_id)};
}

async function original(file, signal) {
  const reply = await fetch(file.url, {signal, cache:'no-store'});
  if (reply.status !== 200 || Number(reply.headers.get('Content-Length')) !== file.size) {
    await reply.body?.cancel();
    throw Error('Размер файла изменился или потерян доступ. Обновите список');
  }
  const blob = await reply.blob();
  if (blob.size !== file.size) throw Error('Не удалось загрузить файл целиком');
  return blob;
}

// Never write into an inherited/shared folder, never overwrite an older file.
function output(ui, blob, name, allowShare = false) {
  ui.active();
  const result = h('div', null, h('strong', null, name + ' · ' + fmtSize(blob.size)),
    hint('При сохранении новая копия появится в корне «Моих файлов». Оригинал останется без изменений.'));
  const save = button('Сохранить копию в CloudBox', () => ui.run(async () => {
    const account = await api('GET', '/api/me');
    ui.active();
    if (account.user?.id !== ui.owner) throw Error('Сменился аккаунт. Откройте файл заново');
    const params = new URLSearchParams({name, conflict:'rename'});
    const copy = await api('POST', '/api/files/upload?' + params, blob);
    ui.active();
    save.remove();
    ui.status.textContent = 'Копия сохранена в «Моих файлах» · ' + copy.name;
    if (allowShare) result.append(button('Поделиться копией', () => {
      ui.close();
      shareDialog(copy);
    }, true));
    refreshUsage();
    if (state.view === 'files' && !state.parent) route();
  }, 'Сохраняем копию…'), true);
  result.append(row(button('Скачать копию', () => download(blob, name)), save));
  ui.body.append(result);
  ui.status.textContent = 'Копия готова';
  return result;
}

function archiveName(path) {
  const name = path.split(/[\\/]/).pop().replace(/[\x00-\x1f\x7f<>:"|?*\u202a-\u202e\u2066-\u2069]/g, '_')
    .replace(/^[. ]+|[. ]+$/g, '');
  if (!name || /^(con|prn|aux|nul|com\d|lpt\d)(\.|$)/i.test(name)) return 'file.bin';
  return name;
}

// zip.js invokes this reader once for each required byte range. A server which
// ignores Range must not trigger a fallback download of the whole archive.
export function zip(item) {
  const ui = panel('Файлы в ZIP');
  ui.run(async () => {
    const {Reader, ZipReader} = await import('./vendor/zip-reader.js');
    const file = await pinned(item);
    let budget = 8 * MiB;
    class Ranges extends Reader {
      constructor() { super(); this.size = file.size; }
      async readUint8Array(offset, length) {
        if (!Number.isSafeInteger(offset) || !Number.isSafeInteger(length) || offset < 0 || length < 0 ||
            offset + length > this.size || (budget -= length) < 0) throw Error('ZIP повреждён или каталог слишком большой');
        if (length === 0) return new Uint8Array();
        const range = offset + '-' + (offset + length - 1);
        const response = await fetch(file.url, {signal:ui.signal, cache:'no-store', headers:{Range:'bytes=' + range}});
        if (response.status !== 206 || response.headers.get('Content-Range') !== 'bytes ' + range + '/' + this.size ||
            Number(response.headers.get('Content-Length')) !== length) {
          await response.body?.cancel();
          throw Error('Частичная загрузка недоступна. Весь архив скачивать не будем');
        }
        const bytes = new Uint8Array(await response.arrayBuffer());
        if (bytes.length !== length) throw Error('Неполный ответ сервера');
        return bytes;
      }
    }
    const archive = new ZipReader(new Ranges(), {useWebWorkers:false, useWebAssembly:false, signal:ui.signal});
    ui.signal.addEventListener('abort', () => archive.close().catch(() => {}));
    const files = [];
    let count = 0;
    for await (const entry of archive.getEntriesGenerator()) {
      if (++count > 5000) throw Error('В архиве больше 5000 записей');
      if (!entry.directory) files.push(entry);
    }
    const list = h('div');
    async function extract(entry) {
      const chunks = [];
      let size = 0;
      budget = 36 * MiB;
      const sink = new WritableStream({write(chunk) {
        size += chunk.length;
        if (size > entry.uncompressedSize || size > 32 * MiB) throw Error('Превышен размер файла');
        chunks.push(chunk);
      }});
      await entry.getData(sink, {checkSignature:true, checkOverlappingEntry:true, signal:ui.signal});
      if (size !== entry.uncompressedSize) throw Error('Файл повреждён');
      ui.active();
      const name = archiveName(entry.filename);
      download(new Blob(chunks, {type:'application/octet-stream'}), name);
      ui.status.textContent = 'Скачивание началось · ' + name;
    }
    const filter = h('input', {type:'search', placeholder:'Найти в архиве', 'aria-label':'Найти в архиве'});
    function draw() {
      const matches = files.filter(e => e.filename.toLowerCase().includes(filter.value.toLowerCase()));
      list.replaceChildren(...matches.slice(0,100).map(entry => {
        const unavailable = entry.encrypted || entry.uncompressedSize > 32 * MiB || entry.compressedSize > 32 * MiB;
        return row(h('span', {class:'grow', dir:'auto'}, entry.filename + ' · ' + fmtSize(entry.uncompressedSize)),
          unavailable ? hint(entry.encrypted ? 'С паролем' : 'Больше 32 МиБ') :
            button('Скачать файл', () => ui.run(() => extract(entry), 'Извлекаем файл…')));
      }));
      ui.status.textContent = 'Найдено файлов · ' + matches.length + (matches.length > 100 ? ' · Показаны первые 100, уточните поиск' : '');
    }
    filter.oninput = draw;
    ui.body.append(hint('Скачайте нужный файл до 32 МиБ. Открывайте файлы только из доверенных архивов.'), filter, list);
    draw();
  }, 'Читаем каталог ZIP…');
}

export function pages(value, count) {
  if (!value.trim()) return Array.from({length:count}, (_, i) => i);
  const indices = [];
  for (const part of value.split(',')) {
    const m = /^(\d+)(?:\s*-\s*(\d+))?$/.exec(part.trim());
    if (!m || +m[1] < 1 || +(m[2] || m[1]) < +m[1] || +(m[2] || m[1]) > count)
      throw Error('Проверьте номера страниц. Пример для четырёх страниц — 1, 3-4');
    for (let n = +m[1]; n <= +(m[2] || m[1]); n++) {
      if (indices.length >= 200) throw Error('Максимум 200 страниц');
      indices.push(n - 1);
    }
  }
  return indices;
}

export function assemble(items) {
  const ui = panel('Собрать PDF');
  ui.run(async () => {
    if (items.length > 12) throw Error('Выберите до 12 документов');
    const {PDFDocument, degrees} = await import('./vendor/pdf-lib-1.17.1.min.js');
    const sources = [], list = h('div');
    let bytes = 0, pageCount = 0, result;
    for (const item of items) {
      const file = await pinned(item);
      if ((bytes += file.size) > 32 * MiB) throw Error('Общий размер PDF больше 32 МиБ');
      const blob = await original(file, ui.signal);
      const doc = await PDFDocument.load(await blob.arrayBuffer(), {updateMetadata:false})
        .catch(() => {throw Error('Не удалось открыть PDF. Проверьте файл и снимите пароль');});
      const count = doc.getPageCount();
      if (!count || (pageCount += count) > 500) throw Error('Выберите документы с общим числом страниц от 1 до 500');
      const range = h('input', {type:'text', maxlength:400, placeholder:'Все · например 1, 3-4', 'aria-label':'Страницы · ' + file.name});
      const turn = h('select', {'aria-label':'Поворот · ' + file.name},
        [0,90,180,270].map(deg => h('option',{value:deg},deg ? '+' + deg + '°' : 'Без поворота')));
      sources.push({doc, count, range, turn, name:file.name});
    }
    const reset = () => {result?.remove(); ui.status.textContent = '';};
    function draw() {
      reset();
      list.replaceChildren(...sources.map((s, i) => {
        function move(to) { sources.splice(i,1); sources.splice(to,0,s); draw(); }
        return h('div', {class:'ft-doc'}, row(h('strong', {class:'grow'}, s.name + ' · стр. ' + s.count),
          i ? button('Выше', () => move(i-1)) : null, i+1 < sources.length ? button('Ниже', () => move(i+1)) : null),
          row(h('label', null, 'Страницы ', s.range), h('label',null,'Поворот ', s.turn)));
      }));
    }
    list.oninput = list.onchange = reset;
    draw();
    ui.body.append(hint('По умолчанию берём все страницы по порядку. До 200 страниц в результате. Электронные подписи, формы и закладки могут не сохраниться.'), list,
      button('Создать PDF', () => ui.run(async () => {
        result?.remove();
        const out = await PDFDocument.create();
        for (const s of sources) {
          const indices = pages(s.range.value, s.count);
          if (out.getPageCount() + indices.length > 200) throw Error('Максимум 200 страниц');
          const copied = await out.copyPages(s.doc, indices);
          for (const page of copied) {
            page.setRotation(degrees((page.getRotation().angle + Number(s.turn.value)) % 360));
            out.addPage(page);
          }
        }
        const blob = new Blob([await out.save()], {type:'application/pdf'});
        if (blob.size > 40 * MiB) throw Error('Результат больше 40 МиБ. Выберите меньше страниц');
        result = output(ui, blob, 'Сборка.pdf');
      }), true));
  }, 'Читаем PDF в браузере…');
}

// Reject APP1 (EXIF or XMP), APP13 (IPTC) and comments if a browser or
// library ever chooses to return the source JPEG instead of re-encoding.
function cleanJPEG(data) {
  if (data[0] !== 255 || data[1] !== 216) return false;
  let at = 2;
  while (at + 4 < data.length) {
    if (data[at++] !== 255) return false;
    const marker = data[at++];
    if (marker === 218) return true;
    if ([225,237,254].includes(marker)) return false;
    const size = data[at] * 256 + data[at+1];
    if (size < 2) return false;
    at += size;
  }
  return false;
}

export function privatePhoto(item) {
  const ui = panel('Копия фото без EXIF');
  ui.run(async () => {
    const file = await pinned(item);
    if (!/^image\/(jpeg|png|webp)$/.test(file.mime) || file.size > 20 * MiB) throw Error('Выберите JPEG, PNG или WebP до 20 МиБ');
    const {default:compress} = await import('./vendor/image-compression.js');
    const src = await original(file, ui.signal);
    const photo = new File([src], file.name, {type:file.mime});
    // The browser decoder applies orientation. Skip a second parser on malformed EXIF.
    const jpeg = await compress(photo, {useWebWorker:false, exifOrientation:1, preserveExif:false, fileType:'image/jpeg',
      maxWidthOrHeight:4096, initialQuality:0.93, maxIteration:2, signal:ui.signal});
    if (!cleanJPEG(new Uint8Array(await jpeg.arrayBuffer()))) throw Error('Не удалось подтвердить удаление EXIF. Копия не сохранена');
    ui.active();
    const url = URL.createObjectURL(jpeg);
    ui.signal.addEventListener('abort', () => URL.revokeObjectURL(url));
    ui.body.append(h('img',{src:url, class:'ft-preview', alt:'Предпросмотр копии'}),
      hint('JPEG без EXIF, включая GPS и данные камеры. Длинная сторона до 4096 пикселей. Проверьте видимые сведения на самом снимке. Публичная ссылка не создаётся автоматически.'));
    output(ui, jpeg, 'Фото без EXIF.jpg', true);
  }, 'Создаём JPEG в браузере…');
}

export function pairs(items = []) {
  const ui = panel('Похожие фото');
  const start = button('Найти похожие пары', () => ui.run(async () => {
    const res = await fetch('/api/similar-photos', {method:'POST', signal:ui.signal,
      headers:{'Content-Type':'application/json'}, body:JSON.stringify({ids:items.map(f => f.id)})});
    const result = await res.json();
    if (!res.ok) throw Error(result.error || 'Поиск недоступен');
    ui.active();
    const card = f => h('a', {class:'ft-picture', target:'_blank', rel:'noopener',
      href:'/api/files/' + f.id + '/content?inline=1'}, h('img',{loading:'lazy', alt:'', src:'/api/files/' + f.id + '/thumb?s=128'}),
      h('span',null,f.name), h('small', null, fmtSize(f.size)));
    ui.body.replaceChildren(hint('Проверено снимков · ' + result.checked + ' · Пропущено · ' + result.skipped),
      ...result.pairs.map(p => h('div',{class:'ft-pair'},card(p.A),card(p.B))));
    ui.status.textContent = result.checked < 2 ? 'Для сравнения нужно хотя бы два доступных снимка' :
      result.more ? 'Показаны 30 самых близких пар' : result.pairs.length ?
      'Сходство приблизительное. Откройте оригиналы и проверьте совпадение.' : 'Похожих пар среди проверенных фото нет';
  }, 'Сравниваем миниатюры…'), true);
  ui.body.append(hint(items.length ? 'Выбрано снимков · ' + items.length :
    'Сравним до 60 недавно изменённых снимков. Чтобы проверить другие, выделите их в списке файлов.'),
    hint('Только ваши JPEG, PNG и WebP до 20 МиБ. Корзина, E2E и точные копии исключены. Ничего не удаляется.'), start);
  ui.status.textContent = '';
}

export function compare(item, from, to) {
  if (from === to) throw Error('Выберите разные версии');
  const ui = panel('Сравнение сканов PDF');
  const page = h('input', {type:'number', value:1, min:1, max:500, 'aria-label':'Номер страницы'});
  const stage = h('div');
  async function raster(version, number) {
    const params = new URLSearchParams({version, page:number});
    const response = await fetch('/api/files/' + item.id + '/scan-page?' + params, {signal:ui.signal, cache:'no-store'});
    if (!response.ok) throw Error((await response.json()).error || 'Не удалось открыть страницу');
    const image = await createImageBitmap(await response.blob());
    const canvas = h('canvas', {width:image.width, height:image.height});
    canvas.getContext('2d').drawImage(image,0,0);
    image.close();
    return canvas;
  }
  const show = () => ui.run(async () => {
    stage.replaceChildren();
    if (!page.value || !page.validity.valid) throw Error('Введите номер страницы от 1 до 500');
    const {default:pixelmatch} = await import('./vendor/pixelmatch.js');
    const a = await raster(from,page.value), b = await raster(to,page.value);
    ui.active();
    const width = Math.max(a.width,b.width), height = Math.max(a.height,b.height);
    const pixels = canvas => {
      const ctx = h('canvas',{width,height}).getContext('2d');
      ctx.fillStyle = '#fff';
      ctx.fillRect(0,0,width,height);
      ctx.drawImage(canvas,0,0);
      return ctx.getImageData(0,0,width,height).data;
    };
    const diff = h('canvas',{width,height, 'aria-label':'Отличия на странице'});
    const out = new ImageData(width,height);
    const delta = pixelmatch(pixels(a), pixels(b), out.data, width,height, {threshold:0.09, alpha:0.28, diffColor:[220,0,55]});
    diff.getContext('2d').putImageData(out,0,0);
    const picture = h('div', {class:'ft-page'},diff);
    const choose = (label, image) => button(label, e => {
      picture.replaceChildren(image);
      for (const el of controls.querySelectorAll('button')) el.setAttribute('aria-pressed', String(el === e.currentTarget));
    });
    const controls = row(choose('Отличия',diff),choose('Было',a),choose('Стало',b));
    controls.firstChild.setAttribute('aria-pressed','true');
    stage.append(controls,picture);
    const changed = a.width !== b.width || a.height !== b.height;
    ui.status.textContent = (changed ? 'Пропорции страниц различаются. ' : '') +
      (delta ? 'Красным отмечены различия на странице ' + page.value : 'На странице ' + page.value + ' видимых различий не найдено');
  }, 'Сравниваем страницу…');
  page.oninput = () => {stage.replaceChildren(); ui.status.textContent = '';};
  ui.body.append(hint('Сравниваем одинаковый номер страницы в двух версиях до 20 МиБ. Сдвиг скана может подсветить весь текст. Сверяйте подписи по оригиналам.'),
    row(h('label',null,'Страница ',page), button('Сравнить страницу',show,true)), stage);
  show();
}
