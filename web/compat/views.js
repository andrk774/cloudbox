'use strict';
/* CloudBox — разделы: корзина, ссылки, галерея, заметки, календарь, контакты, журнал, настройки, администрирование. */

// ---------- корзина ----------
async function viewTrash() {
  setCrumbs([{ label: 'Корзина' }]);
  const d = await api('GET', '/api/trash');
  const head = h('div', { class: 'selbar', style: 'background:transparent;padding:0 0 10px' },
    h('span', { class: 'count hint', style: 'font-weight:400' }, `Объекты удаляются навсегда через ${d.retention_days} дн.`),
    d.items.length ? h('button', { class: 'btn danger', onclick: async () => {
      if (!await confirmDialog('Очистить корзину?', 'Все объекты будут удалены без возможности восстановления.', 'Очистить')) return;
      try { await api('DELETE', '/api/trash'); toast('Корзина очищена'); viewTrash(); refreshUsage(); } catch (e) { report(e); }
    } }, 'Очистить корзину') : null);
  if (!d.items.length) {
    els.content.replaceChildren(h('div', { class: 'empty' }, h('div', { class: 'big' }, '🗑️'), 'Корзина пуста.'));
    return;
  }
  els.content.replaceChildren(head, h('table', { class: 'files' },
    h('thead', null, h('tr', null, h('th', null, 'Имя'), h('th', { class: 'c-size' }, 'Размер'), h('th', { class: 'c-date' }, 'Удалён'), h('th', { class: 'c-act' }))),
    h('tbody', null, d.items.map(n => h('tr', null,
      h('td', null, h('div', { class: 'fname', style: 'cursor:default' }, h('div', { class: 'ficon' + (n.is_dir ? ' dir' : '') }, iconFor(n)),
        h('div', { style: 'min-width:0' }, h('div', { class: 'nm' }, n.name), h('div', { class: 'sub' }, 'было в ' + n.orig_path)))),
      h('td', { class: 'c-size' }, n.is_dir ? '—' : fmtSize(n.size)),
      h('td', { class: 'c-date' }, fmtDate(n.deleted_at)),
      h('td', { class: 'c-act' },
        h('button', { class: 'btn', onclick: async () => { try { await api('POST', `/api/trash/${n.id}/restore`); toast('Восстановлено'); viewTrash(); } catch (e) { report(e); } } }, 'Восстановить'), ' ',
        h('button', { class: 'btn danger', onclick: async () => {
          if (!await confirmDialog('Удалить навсегда?', `«${n.name}» будет удалён без возможности восстановления.`)) return;
          try { await api('DELETE', '/api/trash/' + n.id); viewTrash(); refreshUsage(); } catch (e) { report(e); }
        } }, 'Удалить')))))));
}

// ---------- мои ссылки ----------
async function viewShares() {
  setCrumbs([{ label: 'Мои ссылки' }]);
  const load = async () => {
    const shares = await api('GET', '/api/shares');
    els.content.replaceChildren(shares.length
      ? h('div', { class: 'card', style: 'max-width:900px' }, shares.map(sh => shareRow(sh, load)))
      : h('div', { class: 'empty' }, h('div', { class: 'big' }, '🔗'), 'Публичных ссылок нет. Создайте ссылку через меню файла → «Поделиться».'));
  };
  load.showName = true;
  await load();
}

// ---------- галерея ----------
// Root-level folders are albums. Their access list has no inherited grants.
async function galleryUpload() {
  const data=await api('GET','/api/files');
  const folders=data.items.filter(n=>n.is_dir && !n.e2e);
  const album=h('select',{'aria-label':'Альбом'},h('option',{value:''},'Только я · корень хранилища'),
    h('option',{value:'new'},'Новый личный альбом'),folders.map(n=>h('option',{value:n.id},n.name)));
  const name=h('input',{type:'text',placeholder:'Название альбома',hidden:true});
  const photo=h('input',{type:'file',accept:'image/*,video/*','aria-label':'Фото или видео'});
  const audience=h('p',{class:'hint',role:'status'});
  const send=h('button',{class:'btn primary'},'Добавить в альбом');
  let ticket=0;
  const describe = async id => {
    if (!id || id==='new') return 'Только вы';
    const info=await api('GET','/api/files/'+encodeURIComponent(id)+'/access');
    if (!info.owner) throw new Error('Загрузка доступна только в собственный альбом');
    const people=[...info.user_shares.map(e=>Connections.grantLabel(e)),...(info.inherited||[]).map(e=>Connections.grantLabel(e,true))];
    for(const link of info.links) {
      if(link.upload_only || (link.expires_at && Date.parse(link.expires_at)<=Date.now())) continue;
      people.push('все, у кого есть публичная ссылка'+(link.has_password?' и пароль':'')+' · '+
        (link.allow_upload?'просмотр и загрузка':'просмотр')+' · '+Connections.until(link.expires_at));
    }
    return people.length?'Вы и '+people.join(', '):'Только вы';
  };
  const update=async()=>{
    const current=++ticket;
    name.hidden=album.value!=='new';
    send.disabled=true;
    audience.textContent='Проверяем доступ…';
    try{
      const text=await describe(album.value);
      if (current!==ticket) return;
      audience.textContent=text;
      send.disabled=false;
    }catch(e){if(current===ticket) audience.textContent=e.message;}
  };
  const dialog=modal({title:'Фото и видео',body:h('div',{class:'gallery-upload'},h('label',null,'Альбом',album),name,
    h('strong',null,'Кто увидит файл'),audience,photo,send)});
  album.onchange=update;
  send.onclick=async()=>{
    const file=photo.files[0], id=album.value;
    if (!file || !/^(image|video)\//.test(file.type)) { toast('Выберите фото или видео',true);return; }
    if (id==='new' && !name.value.trim()) { toast('Назовите альбом',true);return; }
    send.disabled=album.disabled=photo.disabled=name.disabled=true;
    try{
      const title=id==='new'?name.value.trim():album.selectedOptions[0].textContent;
      if(!await confirmDialog('Загрузить файл?',file.name+' → '+title+'. Аудитория · '+audience.textContent,'Загрузить',false) || !send.isConnected) return;
      if(await describe(id)!==audience.textContent) {await update();toast('Права изменились. Проверьте аудиторию.',true);return;}
      const parent=id==='new'?(await api('POST','/api/files/folder',{name:title})).id:id;
      const q=new URLSearchParams({name:file.name,conflict:'rename'});
      if(parent) q.set('parent',parent);
      await api('POST','/api/files/upload?'+q,file);
      dialog.close();
      toast('Файл загружен');
      if(state.view==='gallery') route();
    }catch(e){report(e);}
    finally{send.disabled=album.disabled=photo.disabled=name.disabled=false;}
  };
  await update();
}

function galleryTheme(n) {
  if (n.tags?.length) return n.tags[0].name;
  const categories = [
    [/screenshot|screen shot|скрин|снимок экрана/i, 'Снимки экрана'],
    [/отпуск|туризм|путешеств|trip|travel|vacation|пляж|beach/i, 'Путешествия'],
    [/birthday|party|wedding|праздник|свадьб|день рождения|новый год/i, 'Праздники'],
    [/scan|скан|receipt|чек|договор|паспорт|invoice/i, 'Документы'],
    [/семь|family|дети|kids/i, 'Семья'],
    [/котик|кошк|собак|pet[s_-]|puppy|kitten/i, 'Питомцы']
  ];
  return categories.find(([re]) => re.test(n.name))?.[1] || (isVideo(n) ? 'Видео' : 'Другие фото');
}

function galleryMap() {
  const surface = h('div', { class:'g-world', 'aria-label':'Фотографии на карте' });
  const scroll = h('div', { class:'g-map-scroll' }, surface);
  const zoom = h('input', {type:'range', min:1, max:12, step:1, value:1, 'aria-label':'Масштаб карты',
    oninput:()=>{
      const cx = (scroll.scrollLeft+scroll.clientWidth/2)/scroll.scrollWidth;
      const cy = (scroll.scrollTop+scroll.clientHeight/2)/scroll.scrollHeight;
      surface.style.width = zoom.value * 100 + '%';
      scroll.scrollLeft = cx*scroll.scrollWidth-scroll.clientWidth/2;
      scroll.scrollTop = cy*scroll.scrollHeight-scroll.clientHeight/2;
    }});
  const el = h('div', { class:'g-map' }, scroll, h('label',null,'Масштаб',zoom));
  const pictures = [];
  // Merge close pins at each zoom level so every picture remains reachable.
  function draw() {
    const width = surface.clientWidth;
    if (!width) return;
    const clusters = [];
    for (const n of pictures) {
      const {lat,lon} = n.gps;
      const x = (lon+180)/360, y = (90-lat)/360;
      const near = clusters.find(p=>Math.abs(x-p.x)*width<40 && Math.abs(y-p.y)*width<34);
      if (near) near.photos.push(n);
      else clusters.push({x,y,photos:[n]});
    }
    surface.replaceChildren(...clusters.map(({x,y,photos})=>{
      const {lat,lon} = photos[0].gps;
      const label = lat.toFixed(3)+'°, '+lon.toFixed(3)+'° · '+photos.length;
      return h('button',{ class:'g-pin',title:label,'aria-label':label,
        style:'left:clamp(18px,'+x*100+'%,100% - 18px);top:clamp(16px,'+y*100+'%,100% - 16px)',
        onclick:()=>preview(photos[0],photos)},photos.length);
    }));
  }
  const observer = new ResizeObserver(()=>{
    if (!surface.isConnected) observer.disconnect();
    else draw();
  });
  observer.observe(surface);
  return {el,draw,add(n){if(n.gps)pictures.push(n)},clear(){pictures.length=0;surface.replaceChildren()}};
}

let galleryVision;
async function loadGalleryVision(){
 if(galleryVision)return galleryVision;
 const base='/vendor/objects/';
 const load=file=>new Promise((ok,fail)=>{
  const s=document.createElement('script');
  s.src=base+file;s.onload=ok;s.onerror=fail;document.head.append(s);
 });
 galleryVision=(async()=>{
  if(!window.tf)await load('tf.min.js');
  await window.tf.setBackend('cpu');await window.tf.ready();
  if(!window.cocoSsd)await load('coco-ssd.min.js');
  return window.cocoSsd.load({base:'lite_mobilenet_v2',modelUrl:base+'model.json'});
 })();
 try{return await galleryVision}catch(err){galleryVision=null;throw err}
}
function galleryObjects(){
 // Nothing is indexed outside this view. Read only the authorized gallery and thumbnail APIs.
  const categories=['person','bicycle','car','motorcycle','airplane','bus','train','truck','boat','traffic light','fire hydrant','stop sign','parking meter','bench','bird','cat','dog','horse','sheep','cow','elephant','bear','zebra','giraffe','backpack','umbrella','handbag','tie','suitcase','frisbee','skis','snowboard','sports ball','kite','baseball bat','baseball glove','skateboard','surfboard','tennis racket','bottle','wine glass','cup','fork','knife','spoon','bowl','banana','apple','sandwich','orange','broccoli','carrot','hot dog','pizza','donut','cake','chair','couch','potted plant','bed','dining table','toilet','tv','laptop','mouse','remote','keyboard','cell phone','microwave','oven','toaster','sink','refrigerator','book','clock','vase','scissors','teddy bear','hair drier','toothbrush'];
 const ru='Человек|Велосипед|Автомобиль|Мотоцикл|Самолёт|Автобус|Поезд|Грузовик|Лодка|Светофор|Гидрант|Знак «Стоп»|Паркомат|Скамейка|Птица|Кошка|Собака|Лошадь|Овца|Корова|Слон|Медведь|Зебра|Жираф|Рюкзак|Зонт|Сумка|Галстук|Чемодан|Фрисби|Лыжи|Сноуборд|Мяч|Воздушный змей|Бита|Бейсбольная перчатка|Скейтборд|Доска для сёрфинга|Теннисная ракетка|Бутылка|Бокал|Чашка|Вилка|Нож|Ложка|Миска|Банан|Яблоко|Сэндвич|Апельсин|Брокколи|Морковь|Хот-дог|Пицца|Пончик|Торт|Стул|Диван|Комнатное растение|Кровать|Стол|Унитаз|Телевизор|Ноутбук|Мышь|Пульт|Клавиатура|Телефон|Микроволновая печь|Духовка|Тостер|Раковина|Холодильник|Книга|Часы|Ваза|Ножницы|Плюшевый медведь|Фен|Зубная щётка'.split('|');
 const names=new Map(categories.map((k,i)=>[k,ru[i]]));
 const results=[],seen=new Set();
 const panel=h('section',{class:'gallery'});
 const revision=routeRevision;
 let cursor,buffer=[],done=false,busy=false,stop=false,checked=0,failed=0;
 const alive=()=>panel.isConnected&&state.view==='gallery'&&revision===routeRevision;
 const status=h('p',{role:'status'});
 const grid=h('div',{class:'g-grid'});
 const next=h('button',{class:'btn primary',onclick:scan},'Проверить 12 фото');
 const pause=h('button',{class:'btn',hidden:true,onclick:()=>{stop=true;pause.disabled=true}},'Остановить');
 const select=h('select',{class:'btn','aria-label':'Объект на фото',onchange:draw},
  h('option',{value:''},'Все объекты'),[...names.entries()].sort((a,b)=>a[1].localeCompare(b[1],'ru')).map(([value,label])=>h('option',{value},label)));
 const count=h('p',{class:'hint'});
 const controls=h('div',{class:'g-controls'},h('div',{class:'g-modes'},
  h('button',{class:'btn',onclick:()=>viewGallery()},'← В галерею'),select,next,pause));
 panel.append(h('h2',{},'Поиск объектов'),controls,
  h('p',{class:'hint'},'Анализ миниатюр выполняется на устройстве. Первая загрузка модели около 20 МБ. Ответы могут быть неточными. Результаты хранятся до выхода из раздела. ',
    h('a',{href:'/vendor/objects/LICENSE.txt',target:'_blank',rel:'noopener'},'Лицензия')),
  status,count,grid);
 els.content.replaceChildren(panel);els.content.scrollTop=0;
 function draw(){
  const chosen=results.filter(r=>r.labels.some(x=>!select.value||x.class===select.value));
  const items=chosen.map(r=>r.file);
  count.textContent='Проверено фото · '+checked+'   Найдено · '+items.length+(failed?'   Не удалось открыть · '+failed:'');
  grid.replaceChildren();
  for(const {file,labels} of chosen){
   const title=[...new Set(labels.map(x=>names.get(x.class)))].join(', ');
   const tile=h('button',{class:'g-tile',title:file.name+' · '+title,'aria-label':file.name+' · '+title,onclick:()=>preview(file,items)},
    h('img',{src:'/api/files/'+encodeURIComponent(file.id)+'/thumb?s=256',loading:'lazy',alt:''}));
   grid.append(h('div',{class:'g-frame'},tile));
  }
 }
 async function scan(){
  if(busy||!alive())return;
  busy=true;stop=false;next.disabled=true;pause.hidden=false;pause.disabled=false;
  status.textContent='Подготовка модели…';
  try{
   const model=await loadGalleryVision();
   let remaining=12,requests=0;
   while(remaining>0&&!stop&&alive()){
    if(!buffer.length){
     if(done||++requests>3)break;
     const params=cursor?'?'+new URLSearchParams({before:cursor.taken_at||cursor.created_at,before_id:cursor.id}):'';
     const files=await api('GET','/api/gallery'+params)||[];
     if(!alive())return;
     cursor=files.at(-1);
     done=files.length<300;
     buffer=files.filter(n=>!n.e2e&&!n.is_dir&&isImage(n)&&n.id&&!seen.has(n.id));
     if(!buffer.length)continue;
    }
    const file=buffer.shift();
    if(seen.has(file.id))continue;
    seen.add(file.id);remaining--;
    status.textContent='Проверяем фото · '+(checked+failed+1);
    try{
     const img=new Image();
     img.src='/api/files/'+encodeURIComponent(file.id)+'/thumb?s=512';
     await img.decode();
     if(!alive())return;
     const labels=(await model.detect(img,15,0.65)).filter(x=>names.has(x.class)&&x.score>=0.65);
     if(labels.length)results.push({file,labels});
     checked++;
    }catch{failed++}
    if(!alive())return;
    draw();await new Promise(resolve=>setTimeout(resolve,15));
   }
   if(!alive())return;
   next.hidden=done&&!buffer.length;
   next.textContent='Ещё 12 фото';
   status.textContent=next.hidden?'Проверка завершена.':stop?'Проверка приостановлена.':'Можно продолжить проверку.';
  }catch{status.textContent='Не удалось загрузить модель или список фотографий. Повторите попытку.'}
  finally{busy=false;pause.hidden=true;next.disabled=false}
 }
 draw();
}

async function viewGallery(mode = '', value = '') {
  setCrumbs([{ label: 'Галерея' }]);
  els.content.classList.add('gallery-view');
  const wrap = h('div', { class: 'gallery' });
  const more = h('button', { class: 'g-more', onclick: () => load() });
  const summary = h('strong', { role: 'status' });
  const chosen = new Map();
  const groups = new Map();
  const items = [];
  let cursor, done = false, busy = false, failed = false;
  const stamp = n => n.taken_at || n.created_at;
  const day = n => new Date(stamp(n)).toDateString();
  const alive = () => wrap.isConnected && state.view === 'gallery';
  const bytes = () => fmtSize([...chosen.values()].reduce((sum, n) => sum + n.size, 0));
  const reset = h('button', { class: 'btn', onclick: () => { chosen.clear(); update(); } }, 'Отменить выбор');
  const remove = h('button', { class: 'btn danger', onclick: trash }, 'В корзину');
  const book = h('button',{class:'btn',onclick:()=>galleryBook([...chosen.values()],alive)},'Собрать PDF');
  const bar = h('div', { class: 'g-bar', hidden: true }, summary, book, reset, remove);
  const search = h('input',{ type:'search', placeholder:state.usage?.gallery_ocr===false?'Имя файла или тег':'Имя, тег или текст на фото', 'aria-label':'Поиск в галерее',
    maxlength:240, value:mode==='search'?value:'' });
  const modes = [['','По датам'],['themes','Темы'],['events','События'],['memories','В этот день'],['map','Карта']];
  const controls = h('div',{class:'g-controls'},
    h('button',{class:'btn primary',onclick:()=>galleryUpload().catch(report)},'Добавить фото или видео'),
    h('div',{class:'g-modes'},modes.map(([id,label])=>h('button',{
      class:'btn'+(mode===id?' primary':''),'aria-pressed':String(mode===id),onclick:()=>viewGallery(id)
    },label)),h('button',{class:'btn',onclick:galleryObjects},'Объекты на фото'),h('button',{class:'btn',onclick:()=>duplicateReport(0,true)},'Точные копии')),
    h('form',{onsubmit:e=>{e.preventDefault();const q=search.value.trim();viewGallery(q?'search':'',q)}},search,
      h('button',{class:'btn',type:'submit'},'Найти')));
  const shades=['Чёрный','Белый','Серый','Красный','Зелёный','Синий','Жёлтый','Фиолетовый','Голубой'];
  const activeShade=mode==='search'&&shades.find(label=>value==='цвет: '+label);
  const palette=h('select',{class:'btn','aria-label':'Средний цвет снимка',
    onchange:e=>e.target.value?viewGallery('search','цвет: '+e.target.value):viewGallery('')},
    h('option',{value:''},'По цвету'),shades.map(label=>h('option',{value:label},label)));
  palette.value=activeShade||'';
  const show=h('button',{class:'btn','aria-pressed':'false',onclick:()=>{
    const on=show.getAttribute('aria-pressed')!=='true';
    show.setAttribute('aria-pressed',String(on));
    wrap.classList.toggle('gallery-arc',on);
    show.textContent=on?'Плоская сетка':'Объёмная галерея';
  }},'Объёмная галерея');
  controls.append(palette,show);
  const hint = {
    themes:'Сначала учитывается первый тег, затем слова в имени и тип файла. Выбор темы охватывает загруженные на экран файлы.',
    events:'Снимки за день объединены в серии с перерывами до трёх часов. Если даты съёмки нет, используется время загрузки.',
    memories:'В этот день в прошлые годы · '+new Date().toLocaleDateString('ru-RU',{day:'numeric',month:'long'}),
    map:'Метки из EXIF загруженных JPEG. Увеличьте карту, чтобы разделить близкие точки, или нажмите на число, чтобы просмотреть снимки.',
    similar:'По цвету и очертаниям · '+value.name+'. Сходство приблизительное. Исходное фото скрыто.',
    search:activeShade?'Приблизительный поиск по среднему цвету снимка. Новые фото индексируются в фоне.':state.usage?.gallery_ocr===false?'Поиск по имени и тегам. Распознавание текста на сервере недоступно.':'Поиск по имени, тегам и распознанному тексту. Новые снимки индексируются в фоне.'
  }[mode];
  const empty = {map:'Нет снимков с геометками',memories:'Нет снимков за этот день в прошлые годы',
    similar:'Похожие снимки не найдены. Новые фото индексируются в фоне.',search:'Совпадений нет'}[mode];
  if (socialPicker()) controls.prepend(h('p',{class:'g-picker'},window.opener && !window.opener.closed ?
    'Выберите фото JPEG, PNG или WebP. Кнопка «Прикрепить в SocialNet» отправит в редактор одну копию JPEG без геометок.' :
    'Откройте фото и скачайте копию JPEG без геометок. Затем перетащите её в черновик SocialNet.'));
  const map = mode==='map' ? galleryMap() : null;
  els.content.replaceChildren(...[controls,hint && h('p',{class:'hint'},hint),map?.el,bar,wrap,more].filter(Boolean));
  els.content.scrollTop = 0;
  let eventKey;
  const keyFor = n => mode==='themes' ? galleryTheme(n) : mode==='events' ? eventKey : day(n);

  function update() {
    bar.hidden = !chosen.size;
    book.disabled=busy;
    reset.disabled = remove.disabled = busy;
    summary.textContent = 'Выбрано ' + chosen.size + ' · ' + bytes();
    for (const { members, check } of groups.values()) {
      let count = 0;
      for (const { n, box } of members) {
        box.checked = chosen.has(n.id);
        box.disabled = busy;
        if (box.checked) count++;
      }
      check.checked = count === members.length;
      check.indeterminate = count > 0 && !check.checked;
      check.disabled = busy;
    }
    more.disabled = busy || done;
    more.textContent = busy ? 'Загрузка…' : failed ? 'Не удалось загрузить. Повторить' :
      !done ? 'Показать ещё' : items.length ? 'Всего файлов · ' + items.length : empty || 'Фото и видео пока нет. Загрузите их в любую папку.';
  }

  function add(n) {
    const previous = items.at(-1);
    if (mode==='events' && (!previous || day(previous)!==day(n) || new Date(stamp(previous))-new Date(stamp(n))>3*3600000)) {
      eventKey = n.id;
    }
    const key = keyFor(n);
    map?.add(n);
    if (!groups.has(key)) {
      const date = new Date(stamp(n));
      const month = date.toLocaleDateString('ru-RU', { year: 'numeric', month: 'long' });
      if (mode!=='themes' && wrap.lastElementChild?.dataset.month !== month) wrap.append(h('h2', { class: 'g-month' }, month));
      let label = date.toLocaleDateString('ru-RU', { weekday: 'short', month: 'long', day: 'numeric' });
      if (mode==='themes') label = key;
      if (mode==='events') label += ' · до '+date.toLocaleTimeString('ru-RU',{hour:'2-digit',minute:'2-digit'});

      const check = h('input', { type: 'checkbox', 'aria-label': 'Выбрать за ' + label, onchange: () => selectDay(key, check.checked) });
      const grid = h('div', { class: 'g-grid', 'data-month': month });
      groups.set(key, { check, grid, members: [] });
      wrap.append(h('label', { class: 'g-day' }, check, label), grid);
    }
    const group = groups.get(key);
    const box = h('input', { type: 'checkbox', 'aria-label': 'Выбрать ' + n.name, onchange: () => {
      if (box.checked) chosen.set(n.id, n); else chosen.delete(n.id);
      update();
    } });
    const tile = h('button', { class: 'g-tile', title: n.name, 'aria-label': n.name, onclick: () => {
      if (busy && chosen.size) return;
      if (chosen.size) box.click();
      else preview(n,mode==='themes'||mode==='events' ? group.members.map(x=>x.n) : items);
    } });
    const fallback = () => tile.prepend(h('span', { class: 'g-ph' }, iconFor(n), ' ', n.name));
    if (hasThumb(n)) {
      const img = h('img', { loading: 'lazy', src: '/api/files/' + n.id + '/thumb?s=256', alt: '' });
      img.onerror = () => { img.remove(); fallback(); };
      tile.append(img);
    } else fallback();
    if (isVideo(n)) tile.append(h('span', { class: 'play' }, '▶'));
    group.grid.append(h('div', { class: 'g-frame' }, box, tile));
    group.members.push({ n, box });
    items.push(n);
  }

  async function selectDay(key, checked) {
    // A single day may span several pages. Never select a silently truncated day.
    while (mode !== 'themes' && checked && !done && cursor && keyFor(cursor) === key) {
      if (!await load()) return;
    }
    for (const { n } of groups.get(key).members) {
      if (checked) chosen.set(n.id, n); else chosen.delete(n.id);
    }
    update();
  }

  async function trash() {
    if (busy || !chosen.size) return;
    const nodes = [...chosen.values()];
    const text = 'Выбрано файлов: ' + nodes.length + '. Общий размер: ' + bytes() + '. Их можно будет восстановить из корзины.';
    busy = true;
    update();
    try {
      if (!await confirmDialog('Переместить в корзину?', text, 'В корзину') || !alive()) return;
      for (const [index, n] of nodes.entries()) {
        summary.textContent = 'Перемещение · ' + (index + 1) + ' из ' + nodes.length;
        try { await api('DELETE', '/api/files/' + n.id); chosen.delete(n.id); }
        catch (_) { /* Keep unsuccessful entries selected for retry. */ }
      }
      refreshUsage();
      toast('В корзине: ' + (nodes.length - chosen.size) + (chosen.size ? '. Не удалось: ' + chosen.size : ''), !!chosen.size);
      const removed = new Set(nodes.filter(n => !chosen.has(n.id)).map(n => n.id));
      const keep = items.filter(n => !removed.has(n.id));
      wrap.replaceChildren();
      groups.clear();
      map?.clear();
      items.length = 0;
      keep.forEach(add);
      map?.draw();
    } finally { busy = false; update(); }
  }

  async function load() {
    if (busy || done || !alive()) return false;
    busy = true;
    update();
    try {
      const params = new URLSearchParams(cursor ? {before:stamp(cursor),before_id:cursor.id} : {});
      if (mode) params.set('mode',mode);
      if (mode==='memories') params.set('tz',Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC');
      if (mode==='similar') params.set('similar',value.id);
      if (mode==='search') params.set('q',value);
      const query = params.size ? '?' + params : '';
      const batch = await api('GET', '/api/gallery' + query) || [];
      if (!alive()) return false;
      batch.forEach(add);
      map?.draw();
      cursor = batch.at(-1);
      failed = false;
      done = batch.length < 300;
      return true;
    } catch (e) { failed = true; report(e); return false; }
    finally { busy = false; update(); }
  }
  await load();
  if (!alive() || done) return;
  const observer = new IntersectionObserver(([entry]) => {
    if (!alive() || done) observer.disconnect();
    else if (entry.isIntersecting && !failed) load();
  });
  observer.observe(more);
  Connections.cleanups.push(()=>observer.disconnect());
}

// ---------- заметки ----------
async function viewNotes(openId) {
  setCrumbs([{ label: 'Заметки' }]);
  els.content.classList.add('notes-view');
  const d = await api('GET', '/api/notes');
  const items = d.items.sort((a, b) => new Date(b.updated_at) - new Date(a.updated_at));
  const list = h('div', { class: 'notes-list' });
  const pane = h('div', { class: 'note-pane' });
  let current = null, dirty = false, version = null;
  const ta = h('textarea', { class: 'editor', placeholder: 'Пишите в Markdown…' });
  const prev = h('div', { class: 'md-preview hidden' });
  const status = h('span', { class: 'sub' });
  const save = async () => {
    if (!current || !dirty) return;
    try {
      const nn = await api('PUT', `/api/files/${current.id}/content`, new Blob([ta.value], { type: 'text/markdown' }), { headers: { 'If-Match': version || '' } });
      version = nn.version_id; current.version_id = nn.version_id; current.updated_at = nn.updated_at; dirty = false;
      status.textContent = 'сохранено'; drawList2();
    } catch (e) { if (e.status === 412) toast('Заметку изменили на другом устройстве — откройте её заново', true); else report(e); }
  };
  let saveTimer;
  ta.addEventListener('input', () => { dirty = true; status.textContent = '…'; clearTimeout(saveTimer); saveTimer = setTimeout(save, 1200); });
  ta.addEventListener('keydown', e => { if ((e.ctrlKey || e.metaKey) && e.key === 's') { e.preventDefault(); save(); } });
  const toggle = h('button', { class: 'btn', onclick: () => {
    const editing = prev.classList.toggle('hidden');
    ta.classList.toggle('hidden', !editing);
    if (!editing) prev.innerHTML = renderMarkdown(ta.value);
    toggle.textContent = editing ? '👁 Просмотр' : '✏️ Правка';
  } }, '👁 Просмотр');
  const titleOf = n => n.name.replace(/\.(md|markdown|txt)$/i, '');
  const open = async n => {
    await save();
    current = n; version = n.version_id; dirty = false;
    const res = await fetch(`/api/files/${n.id}/content`, { credentials: 'same-origin' });
    ta.value = await res.text();
    prev.innerHTML = renderMarkdown(ta.value);
    status.textContent = 'изменена ' + fmtDate(n.updated_at);
    pane.replaceChildren(h('div', { class: 'editor-bar' },
      h('b', { class: 'note-title' }, titleOf(n)), status, h('span', { style: 'flex:1' }), toggle,
      h('button', { class: 'icon-btn', title: 'Ещё', onclick: e => {
        const r = e.currentTarget.getBoundingClientRect();
        contextMenu(r.left - 160, r.bottom + 4, [
          { icon: '✏️', label: 'Переименовать', onClick: async () => {
            const name = await askText('Название заметки', 'Название', titleOf(n), 'Сохранить');
            if (!name) return;
            try { await api('PATCH', '/api/files/' + n.id, { name: name + '.md' }); viewNotes(n.id); } catch (ex) { report(ex); }
          } },
          { icon: '🔗', label: 'Поделиться', onClick: () => shareDialog(n) },
          { icon: '🕓', label: 'Версии', onClick: () => detailsPanel(n, 'versions') },
          '-', { icon: '🗑️', label: 'Удалить', danger: true, onClick: async () => {
            if (!await confirmDialog('Удалить заметку?', `«${titleOf(n)}» будет перемещена в корзину.`)) return;
            await api('DELETE', '/api/files/' + n.id); viewNotes();
          } },
        ]);
      } }, '⋯')), ta, prev);
    drawList2();
    history.replaceState(null, '', '#/notes/' + n.id);
  };
  const drawList2 = () => list.replaceChildren(
    h('button', { class: 'btn primary', style: 'width:100%;justify-content:center;margin-bottom:10px', onclick: async () => {
      const name = await askText('Новая заметка', 'Название', 'Новая заметка', 'Создать');
      if (!name) return;
      const q = new URLSearchParams({ name: name + '.md', parent: d.folder_id, conflict: 'rename' });
      const n = await api('POST', '/api/files/upload?' + q, new Blob(['# ' + name + '\n\n'], { type: 'text/markdown' }));
      items.unshift(n); open(n);
    } }, '＋ Новая заметка'),
    ...items.map(n => h('div', { class: 'note-item' + (current && current.id === n.id ? ' active' : ''), onclick: () => open(n) },
      h('div', { class: 'nm' }, titleOf(n)), h('div', { class: 'sub' }, fmtDate(n.updated_at)))));
  drawList2();
  pane.append(h('div', { class: 'empty' }, h('div', { class: 'big' }, '🗒️'),
    items.length ? 'Выберите заметку слева' : 'Заметок пока нет. Они хранятся как Markdown-файлы в папке «Заметки» и синхронизируются вместе с остальными файлами.'));
  els.content.replaceChildren(h('div', { class: 'notes' }, list, pane));
  const target = items.find(n => n.id === openId);
  if (target) open(target);
}

// ---------- календарь ----------
let calMonth = null;
async function viewCalendar() {
  setCrumbs([{ label: 'Календарь' }]);
  if (!calMonth) { const n = new Date(); calMonth = new Date(n.getFullYear(), n.getMonth(), 1); }
  const first = new Date(calMonth);
  const startDow = (first.getDay() + 6) % 7; // понедельник — первый
  const gridStart = new Date(first); gridStart.setDate(1 - startDow);
  const gridEnd = new Date(gridStart); gridEnd.setDate(gridStart.getDate() + 42);
  const [events, cols, info] = await Promise.all([
    api('GET', `/api/events?from=${gridStart.toISOString()}&to=${gridEnd.toISOString()}`),
    api('GET', '/api/calendars'), api('GET', '/api/pim'),
  ]);
  if (state.view !== 'calendar') return;
  const byDay = {};
  for (const ev of events) {
    const s = new Date(ev.start), e = new Date(ev.end);
    for (let d = new Date(s.getFullYear(), s.getMonth(), s.getDate()); d < e || d.toDateString() === s.toDateString(); d.setDate(d.getDate() + 1)) {
      (byDay[d.toDateString()] = byDay[d.toDateString()] || []).push(ev);
      if (!ev.all_day) break;
    }
  }
  const today = new Date().toDateString();
  const cells = [];
  for (let i = 0; i < 42; i++) {
    const d = new Date(gridStart); d.setDate(gridStart.getDate() + i);
    const evs = byDay[d.toDateString()] || [];
    cells.push(h('div', { class: 'cal-cell' + (d.getMonth() !== first.getMonth() ? ' other' : '') + (d.toDateString() === today ? ' today' : ''),
      ondblclick: () => eventDialog(cols.calendars, d) },
      h('div', { class: 'cal-day' }, d.getDate()),
      evs.slice(0, 4).map(ev => h('div', { class: 'cal-ev', style: `border-left-color:${ev.color}`, title: ev.summary, onclick: () => eventView(ev) },
        ev.all_day ? '' : new Date(ev.start).toLocaleTimeString('ru-RU', { hour: '2-digit', minute: '2-digit' }) + ' ', ev.summary, ev.recurring ? ' ↻' : '')),
      evs.length > 4 ? h('div', { class: 'sub' }, '+ ещё ' + (evs.length - 4)) : null));
  }
  const shift = m => { calMonth = new Date(calMonth.getFullYear(), calMonth.getMonth() + m, 1); viewCalendar().catch(report); };
  els.content.replaceChildren(
    h('div', { class: 'cal-head' },
      h('button', { class: 'btn', onclick: () => shift(-1) }, '‹'),
      h('h2', null, first.toLocaleDateString('ru-RU', { month: 'long', year: 'numeric' })),
      h('button', { class: 'btn', onclick: () => shift(1) }, '›'),
      h('button', { class: 'btn ghost', onclick: () => { calMonth = null; viewCalendar(); } }, 'Сегодня'),
      h('span', { style: 'flex:1' }),
      h('button', { class: 'btn', onclick: () => davInfoDialog(info, cols) }, '📱 Подключить телефон'),
      h('button', { class: 'btn primary', onclick: () => eventDialog(cols.calendars, new Date()) }, '＋ Событие')),
    h('div', { class: 'cal-grid' }, ['Пн', 'Вт', 'Ср', 'Чт', 'Пт', 'Сб', 'Вс'].map(d => h('div', { class: 'cal-dow' }, d)), cells),
    h('div', { class: 'hint', style: 'margin-top:10px' }, 'Двойной щелчок по дню — новое событие. Календари синхронизируются по CalDAV с телефоном и Thunderbird.'));
}

function eventView(ev) {
  const fmt = d => new Date(d).toLocaleString('ru-RU', { day: 'numeric', month: 'long', hour: ev.all_day ? undefined : '2-digit', minute: ev.all_day ? undefined : '2-digit' });
  modal({
    title: ev.summary || 'Событие',
    body: [h('p', null, '🗓 ', fmt(ev.start), ' — ', fmt(ev.all_day ? new Date(new Date(ev.end) - 1) : ev.end), ev.recurring ? ' (повторяется)' : ''),
      ev.location ? h('p', null, '📍 ', ev.location) : null, ev.description ? h('p', { style: 'white-space:pre-wrap' }, ev.description) : null,
      h('p', { class: 'sub' }, 'Календарь: ' + ev.calendar)],
    buttons: [{ label: ev.recurring ? 'Удалить всю серию' : 'Удалить', danger: true, onClick: async () => {
      if (!await confirmDialog('Удалить событие?', ev.summary)) return false;
      await api('DELETE', '/api/events/' + ev.id); viewCalendar();
    } }, { label: 'Закрыть', primary: true }],
  });
}

function eventDialog(calendars, day) {
  const pad = n => String(n).padStart(2, '0');
  const dstr = d => `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
  const summary = h('input', { type: 'text', placeholder: 'Название' });
  const allDay = h('input', { type: 'checkbox' });
  const date = h('input', { type: 'date', value: dstr(day) });
  const t1 = h('input', { type: 'time', value: '10:00' });
  const t2 = h('input', { type: 'time', value: '11:00' });
  const date2 = h('input', { type: 'date', value: dstr(day) });
  const loc = h('input', { type: 'text', placeholder: 'Место' });
  const desc = h('textarea', { rows: 3, placeholder: 'Описание' });
  const rr = h('select', null, h('option', { value: '' }, 'не повторять'), h('option', { value: 'FREQ=DAILY' }, 'каждый день'),
    h('option', { value: 'FREQ=WEEKLY' }, 'каждую неделю'), h('option', { value: 'FREQ=MONTHLY' }, 'каждый месяц'), h('option', { value: 'FREQ=YEARLY' }, 'каждый год'));
  const cal = h('select', null, calendars.map(c => h('option', { value: c.id }, c.name)));
  const times = h('div', { class: 'row' }, h('div', null, h('label', null, 'Начало'), t1), h('div', null, h('label', null, 'Конец'), t2));
  allDay.addEventListener('change', () => times.classList.toggle('hidden', allDay.checked));
  modal({
    title: 'Новое событие',
    body: [summary,
      h('div', { class: 'row' }, h('div', null, h('label', null, 'Дата'), date), h('div', null, h('label', null, 'По (включительно)'), date2)),
      h('label', { class: 'check', style: 'margin-top:10px' }, allDay, 'Весь день'), times,
      h('div', { class: 'row' }, h('div', null, h('label', null, 'Повтор'), rr), h('div', null, h('label', null, 'Календарь'), cal)),
      h('label', null, 'Место'), loc, h('label', null, 'Описание'), desc],
    buttons: [{ label: 'Отмена' }, { label: 'Создать', primary: true, onClick: async () => {
      let start, end;
      if (allDay.checked) {
        start = new Date(date.value + 'T00:00:00Z');
        end = new Date(date2.value + 'T00:00:00Z'); end.setUTCDate(end.getUTCDate() + 1);
      } else {
        start = new Date(date.value + 'T' + t1.value); end = new Date(date2.value + 'T' + t2.value);
      }
      await api('POST', '/api/events', { calendar_id: +cal.value, summary: summary.value, location: loc.value, description: desc.value,
        start: start.toISOString(), end: end.toISOString(), all_day: allDay.checked, rrule: rr.value });
      toast('Событие создано'); viewCalendar();
    } }],
  });
}

function davInfoDialog(info, cols) {
  const row = (label, v) => h('div', null, h('label', null, label), h('div', { class: 'linkbox' }, h('input', { type: 'text', readonly: true, value: v }), h('button', { class: 'btn', onclick: () => copyText(v) }, 'Копировать')));
  modal({
    title: 'Синхронизация календарей и контактов', wide: true,
    body: [
      h('p', null, h('b', null, 'Android (DAVx⁵): '), 'добавьте аккаунт «Вход с URL и именем пользователя», адрес сервера — ', h('code', { class: 'inline' }, info.server),
        '. DAVx⁵ сам найдёт календари и контакты.'),
      h('p', null, h('b', null, 'iPhone / macOS: '), 'Настройки → Календарь → Учётные записи → Другое → CalDAV; для контактов — CardDAV. Сервер: адрес ниже.'),
      h('p', null, h('b', null, 'Thunderbird: '), 'Новый календарь → В сети → адрес CalDAV.'),
      row('CalDAV', info.caldav), row('CardDAV', info.carddav),
      h('p', { class: 'hint' }, 'Логин — ваше имя пользователя, пароль — пароль приложения из «Настроек» (обязательно, если включена 2FA).'),
      h('h4', { class: 'sect' }, 'Календари'), ...cols.calendars.map(c => row(c.name, c.url)),
      h('h4', { class: 'sect' }, 'Адресные книги'), ...cols.addressbooks.map(c => row(c.name, c.url)),
      h('div', { class: 'row-inline', style: 'margin-top:12px' }, h('button', { class: 'btn', onclick: async () => {
        const name = await askText('Новый календарь', 'Название', 'Работа', 'Создать');
        if (name) { await api('POST', '/api/calendars', { kind: 'cal', name }); toast('Календарь создан'); }
      } }, '＋ Календарь'), h('button', { class: 'btn', onclick: async () => {
        const name = await askText('Новая адресная книга', 'Название', 'Работа', 'Создать');
        if (name) { await api('POST', '/api/calendars', { kind: 'card', name }); toast('Адресная книга создана'); }
      } }, '＋ Адресная книга')),
    ],
  });
}

// ---------- контакты ----------
async function viewContacts() {
  Connections.stop();
  const contactsRoute = location.hash;
  setCrumbs([{ label: 'Контакты' }]);
  const [list, info, cols] = await Promise.all([api('GET', '/api/contacts'), api('GET', '/api/pim'), api('GET', '/api/calendars')]);
  if (location.hash !== contactsRoute) return;
  const q = h('input', { type: 'search', placeholder: 'Найти контакт…' });
  const body = h('div', { class: 'contacts' });
  const draw = () => {
    const s = q.value.trim().toLowerCase();
    const shown = list.filter(c => !s || [c.name, c.org, ...c.emails, ...c.phones].join(' ').toLowerCase().includes(s));
    body.replaceChildren(...(shown.length ? shown.map(c => h('div', { class: 'contact' },
      h('div', { class: 'avatar' }, (c.name || '?').slice(0, 1).toUpperCase()),
      h('div', { class: 'grow' }, h('div', { class: 'nm' }, c.name), c.org ? h('div', { class: 'sub' }, c.org) : null,
        h('div', { class: 'sub' }, [...c.phones.map(p => h('a', { href: 'tel:' + p }, p)), ...c.emails.map(e => h('a', { href: 'mailto:' + e }, e))].flatMap((x, i) => i ? [' · ', x] : [x]))),
      h('button', { class: 'icon-btn', title: 'Удалить', onclick: async () => {
        if (!await confirmDialog('Удалить контакт?', c.name)) return;
        await api('DELETE', '/api/contacts/' + c.id); viewContacts();
      } }, '🗑️'))) : [h('div', { class: 'empty' }, h('div', { class: 'big' }, '📇'), list.length ? 'Ничего не найдено.' : 'Контактов пока нет. Добавьте вручную или подключите телефон по CardDAV.')]));
  };
  q.addEventListener('input', draw);
  draw();
  els.content.replaceChildren(h('div', { class: 'cal-head' }, q, h('span', { style: 'flex:1' }),
    h('button', { class: 'btn', onclick: () => davInfoDialog(info, cols) }, '📱 Подключить телефон'),
    h('button', { class: 'btn primary', onclick: () => {
      const name = h('input', { type: 'text', placeholder: 'Имя и фамилия' });
      const org = h('input', { type: 'text', placeholder: 'Организация' });
      const tel = h('input', { type: 'text', placeholder: '+7 …' });
      const email = h('input', { type: 'text', placeholder: 'email@example.ru' });
      const note = h('textarea', { rows: 2, placeholder: 'Заметка' });
      modal({ title: 'Новый контакт', body: [name, h('label', null, 'Телефон'), tel, h('label', null, 'Email'), email, h('label', null, 'Организация'), org, h('label', null, 'Заметка'), note],
        buttons: [{ label: 'Отмена' }, { label: 'Сохранить', primary: true, onClick: async () => {
          await api('POST', '/api/contacts', { name: name.value, org: org.value, phones: [tel.value], emails: [email.value], note: note.value });
          viewContacts();
        } }] });
    } }, '＋ Контакт')), body);
  await Connections.mountContacts(els.content);
}

// ---------- журнал ----------
async function viewActivity() {
  setCrumbs([{ label: 'Журнал действий' }]);
  const list = await api('GET', '/api/activity?limit=300');
  const groups = {};
  for (const a of list) { const k = new Date(a.at).toLocaleDateString('ru-RU', { day: 'numeric', month: 'long', year: 'numeric' }); (groups[k] = groups[k] || []).push(a); }
  els.content.replaceChildren(list.length
    ? h('div', { class: 'card', style: 'max-width:900px' }, Object.entries(groups).map(([day, items]) => [h('h4', { class: 'sect' }, day), items.map(activityRow)]))
    : h('div', { class: 'empty' }, h('div', { class: 'big' }, '📜'), 'Событий пока нет.'));
}

// ---------- настройки ----------
async function viewSettings() {
  setCrumbs([{ label: 'Настройки' }]);
  await refreshUsage();
  const u = state.usage;
  const me = u.user;
  const authStatus = await api('GET', '/api/auth/status');
  const identities = await api('GET', '/api/auth/identities');
  const proofPassword = h('input', {id:'identity-password',type:'password',autocomplete:'current-password',placeholder:'Текущий локальный пароль'});
  const proofCode = h('input', {id:'identity-code',type:'text',autocomplete:'one-time-code',spellcheck:'false',autocapitalize:'off',placeholder:'Код из приложения или код восстановления'});
  const identityProof = () => ({password:proofPassword.value,code:proofCode.value});
  const linkIdentity = async (path) => {try {const r=await api('POST',path,identityProof());location.assign(r.authorization_url);}catch(e){report(e);}};
  const identityCard = h('div',{class:'card'},h('h2',null,'Способы входа'),
    h('p',{class:'hint'},'Привязка требует текущего пароля с 2FA либо повторного входа через провайдера не более 5 минут назад. Совпадение email не связывает аккаунты.'),
    authStatus.password_login ? h('div',{class:'row'},
      h('div',null,h('label',{for:'identity-password'},'Текущий локальный пароль'),proofPassword),
      me.totp_enabled ? h('div',null,h('label',{for:'identity-code'},'Код 2FA'),proofCode):null):null,
    ...identities.map(i=>h('div',{class:'list-row'},h('span',{class:'grow'},i.issuer),h('button',{class:'btn danger',onclick:async()=>{try{await api('DELETE','/api/auth/identities/'+i.id,identityProof());viewSettings();}catch(e){report(e);}}},'Отвязать'))),
    authStatus.mango_id ? h('button',{class:'btn',onclick:()=>linkIdentity('/api/auth/oidc/mango/link')},'Привязать Mango ID'):null,
    authStatus.oidc ? h('button',{class:'btn',onclick:()=>linkIdentity('/api/auth/oidc/link')},'Привязать '+authStatus.oidc_name):null,
    authStatus.mango_id ? h('a',{class:'btn',href:'/api/auth/oidc/mango/start?reauth=1'},'Повторный вход Mango ID'):null,
    authStatus.oidc ? h('a',{class:'btn',href:'/api/auth/oidc/start?reauth=1'},'Повторный вход '+authStatus.oidc_name):null);
  const recovery = await api('GET', '/api/me/recovery');
  const recoveryEmail = h('input', { type: 'email', value: recovery.email, autocomplete: 'email', placeholder: 'email@example.ru' });
  const recoveryPassword = h('input', { type: 'password', autocomplete: 'current-password', placeholder: 'Текущий пароль' });
  const recoveryCode = h('input', { type: 'text', autocomplete: 'one-time-code', placeholder: 'Код 2FA или код восстановления' });
  const sec = (title, ...kids) => h('div', { class: 'card' }, h('h2', null, title), ...kids);
  const apList = h('div'), sesList = h('div'), loginList = h('div'), tfa = h('div');

  const loadAP = async () => {
    const list = await api('GET', '/api/me/app-passwords');
    apList.replaceChildren(...(list.length ? list.map(ap => h('div', { class: 'list-row' },
      h('div', { class: 'grow' }, ap.name, h('div', { class: 'sub' }, 'создан ' + fmtDate(ap.created_at) + (ap.last_used_at ? ' · использовался ' + fmtDate(ap.last_used_at) : ' · не использовался'))),
      h('button', { class: 'btn danger', onclick: async () => { try { await api('DELETE', '/api/me/app-passwords/' + ap.id); loadAP(); } catch (e) { report(e); } } }, 'Отозвать')))
      : [h('div', { class: 'hint' }, 'Паролей приложений нет.')]));
  };
  const loadSessions = async () => {
    const list = await api('GET', '/api/me/sessions');
    sesList.replaceChildren(...h('div', null, list.map(s => h('div', { class: 'list-row' },
      h('div', { class: 'grow' }, uaName(s.user_agent), s.current ? h('span', { class: 'badge cur' }, 'это устройство') : null,
        h('div', { class: 'sub' }, `${s.ip || '—'} · вход ${fmtDate(s.created_at)} (${s.method}) · активность ${fmtDate(s.last_seen)}`)),
      s.current ? null : h('button', { class: 'btn danger', onclick: async () => { await api('DELETE', '/api/me/sessions/' + s.id); loadSessions(); } }, 'Завершить'))),
      list.length > 1 ? h('button', { class: 'btn', style: 'margin-top:10px', onclick: async () => { await api('DELETE', '/api/me/sessions'); toast('Остальные сеансы завершены'); loadSessions(); } }, 'Завершить все остальные') : null).childNodes);
  };
  const loadLogins = async () => {
    const list = await api('GET', '/api/me/logins');
    loginList.replaceChildren(...(list.length ? list.slice(0, 15).map(e => h('div', { class: 'list-row' },
      h('span', null, e.success ? '✅' : '⛔'),
      h('div', { class: 'grow' }, `${e.method} · ${e.ip || '—'}`, h('div', { class: 'sub' }, uaName(e.user_agent))),
      h('span', { class: 'sub' }, fmtDate(e.at)))) : [h('div', { class: 'hint' }, 'Записей нет.')]));
  };
  const drawTFA = () => {
    if (me.totp_enabled) {
      tfa.replaceChildren(h('p', null, '✅ Двухфакторная аутентификация включена. Осталось кодов восстановления: ', h('b', null, u.recovery_left)),
        h('p', { class: 'hint' }, 'Для WebDAV, CalDAV и клиента синхронизации используйте пароли приложений — основной пароль там больше не работает.'),
        h('button', { class: 'btn danger', onclick: async () => {
          const code = await askText('Отключить 2FA', 'Код из приложения или код восстановления', '', 'Отключить');
          if (!code) return;
          try { await api('POST', '/api/me/totp/disable', { code }); toast('2FA отключена'); viewSettings(); } catch (e) { report(e); }
        } }, 'Отключить'));
      return;
    }
    tfa.replaceChildren(h('p', { class: 'hint' }, 'Вход будет требовать код из приложения (Google Authenticator, Яндекс Ключ, Aegis, 2FAS, Bitwarden).'),
      h('button', { class: 'btn primary', onclick: async () => {
        try {
          const s = await api('POST', '/api/me/totp/setup');
          const code = h('input', { type: 'text', inputmode: 'numeric', placeholder: '123456', autocomplete: 'one-time-code' });
          modal({ title: 'Включение 2FA', body: [
            h('p', null, '1. Отсканируйте QR-код приложением-аутентификатором:'), qrSVG(s.uri, 5),
            h('p', { class: 'hint', style: 'text-align:center' }, 'или введите ключ вручную: ', h('code', { class: 'inline' }, s.secret.replace(/(.{4})/g, '$1 ').trim())),
            h('p', null, '2. Введите код из приложения:'), code],
          buttons: [{ label: 'Отмена' }, { label: 'Включить', primary: true, onClick: async () => {
            const r = await api('POST', '/api/me/totp/enable', { code: code.value });
            modal({ title: 'Коды восстановления', body: [
              h('p', null, 'Сохраните эти коды в надёжном месте. Каждый можно использовать один раз, если потеряете телефон:'),
              h('div', { class: 'codes' }, r.recovery_codes.map(c => h('code', null, c)))],
              buttons: [{ label: 'Скопировать', onClick: () => { copyText(r.recovery_codes.join('\n')); return false; } }, { label: 'Я сохранил(а)', primary: true }],
              onClose: () => viewSettings() });
          } }] });
        } catch (e) { report(e); }
      } }, 'Включить 2FA'));
  };

  const oldPw = h('input', { type: 'password', autocomplete: 'current-password' });
  const newPw = h('input', { type: 'password', autocomplete: 'new-password' });
  const apName = h('input', { type: 'text', placeholder: 'например: Ноутбук, Телефон, rclone, cloudbox-sync' });
  const davUrl = u.webdav_url;
  const pimInfo = await api('GET', '/api/pim');
  els.content.replaceChildren(...h('div', null,
    me.oidc ? null : sec('✉️ Восстановление пароля',
      h('p', { class: 'hint' }, recovery.email ? 'Подтверждённый email: ' + recovery.email : 'Добавьте email и подтвердите его по ссылке из письма.'),
      recovery.enabled ? [recoveryEmail, recoveryPassword, me.totp_enabled ? recoveryCode : null,
        h('button', { class: 'btn', onclick: async e => {
          e.target.disabled = true;
          try {
            await api('POST', '/api/me/recovery', { email: recoveryEmail.value, password: recoveryPassword.value, code: recoveryCode.value });
            recoveryPassword.value = recoveryCode.value = ''; toast('Письмо отправлено. Откройте ссылку, чтобы подтвердить email.');
          } catch (err) { report(err); } finally { e.target.disabled = false; }
        } }, 'Отправить подтверждение')]
        : h('p', { class: 'hint' }, 'Отправка писем не настроена администратором.')),
    sec('🔐 Двухфакторная аутентификация', tfa),
    sec('🔑 Пароли приложений',
      h('div', { class: 'hint' }, 'Для WebDAV, CalDAV/CardDAV и клиента синхронизации. Их можно отозвать, не меняя основной пароль.'),
      apList,
      h('div', { class: 'row', style: 'margin-top:10px' }, h('div', null, apName),
        h('button', { class: 'btn primary', onclick: async () => {
          try {
            const r = await api('POST', '/api/me/app-passwords', { name: apName.value });
            apName.value = '';
            modal({ title: 'Пароль приложения', body: [h('div', null, 'Логин: ', h('b', null, state.me.username)), h('div', { class: 'secret' }, r.password),
              h('div', { class: 'hint' }, 'Сохраните пароль — больше он показан не будет.')], buttons: [{ label: 'Скопировать и закрыть', primary: true, onClick: () => copyText(r.password) }] });
            loadAP();
          } catch (e) { report(e); }
        } }, 'Создать'))),
    identityCard,
    sec('Помощь со входом',
       h('p',{class:'hint'},'Разрешите администраторам CloudBox проверить IP, устройство и время входов за 30 дней. Доступ на 30 минут. Отзыв остановит новые запросы. Доступ владельца Mango по роли сохраняется.'),
       ...[true,false].map(allow=>h('button',{class:'btn',onclick:async()=>{
         try{await api('POST','/api/me/support-logins',{allow});toast(allow?'Доступ разрешён на 30 минут':'Доступ отозван')}catch(e){report(e)}
       }},allow?'Разрешить на 30 минут':'Отозвать разрешение'))),
    sec('💻 Сеансы', sesList),
    sec('📋 Журнал входов', loginList),
    sec('🗂 Подключение как сетевой диск (WebDAV)',
      h('div', { class: 'linkbox' }, h('input', { type: 'text', readonly: true, value: davUrl }), h('button', { class: 'btn', onclick: () => copyText(davUrl) }, 'Копировать')),
      h('ul', { class: 'hint', style: 'padding-left:18px;line-height:1.8' },
        h('li', null, 'Windows: Проводник → «Этот компьютер» → «Подключить сетевой диск» → вставьте адрес. Нужен HTTPS.'),
        h('li', null, 'Linux (GNOME/KDE): адрес ', h('code', { class: 'inline' }, davUrl.replace(/^http/, 'dav')), ' в файловом менеджере.'),
        h('li', null, 'macOS: Finder → «Подключение к серверу» (⌘K).'),
        h('li', null, 'Android: Solid Explorer, FolderSync, Total Commander (WebDAV-плагин).'),
        h('li', null, 'Чужие общие папки видны в каталоге «Доступно мне».'))),
    sec('📱 Автозагрузка фото с телефона',
      h('p', { class: 'hint' }, 'Вариант 1 — установите CloudBox как приложение (меню браузера → «Установить приложение» / «На экран Домой»). ',
        'После этого в Android в меню «Поделиться» появится CloudBox: выбранные фото загрузятся в папку «Загрузки с телефона».'),
      h('p', { class: 'hint' }, 'Вариант 2 — фоновая автозагрузка: FolderSync или PhotoSync (Android/iOS) → аккаунт WebDAV с адресом выше и паролем приложения → ',
        'синхронизация папки DCIM/Camera с папкой «Фото/Камера» в режиме «Только загрузка», расписание — по Wi-Fi.')),
    sec('🔄 Синхронизация папки на компьютере',
      h('p', { class: 'hint' }, 'Клиент cloudbox-sync (Windows, Linux, macOS) держит локальную папку в актуальном состоянии в обе стороны:'),
      h('pre', { class: 'code' }, `cloudbox-sync -server ${location.origin} -user ${state.me.username} \\\n  -local ~/CloudBox -remote / -watch 30s`),
      h('p', { class: 'hint' }, 'Пароль приложения передайте через переменную CLOUDBOX_PASSWORD.')),
    sec('📅 Календари и контакты', h('p', { class: 'hint' }, 'CalDAV: ', h('code', { class: 'inline' }, pimInfo.caldav), ' · CardDAV: ', h('code', { class: 'inline' }, pimInfo.carddav)),
      h('p', { class: 'hint' }, 'Для Android подойдёт DAVx⁵: достаточно указать адрес сервера ', h('code', { class: 'inline' }, pimInfo.server), '.')),
    me.oidc ? null : sec('🔒 Смена пароля',
      h('div', { class: 'row' }, h('div', null, h('label', null, 'Текущий пароль'), oldPw), h('div', null, h('label', null, 'Новый пароль'), newPw),
        h('button', { class: 'btn primary', onclick: async () => {
          try { await api('POST', '/api/me/password', { old_password: oldPw.value, new_password: newPw.value }); oldPw.value = newPw.value = ''; toast('Пароль изменён, другие сеансы завершены'); }
          catch (e) { report(e); }
        } }, 'Сменить'))),
    sec('💾 Хранилище',
      h('div', null, 'Занято: ', fmtSize(u.used_bytes), u.quota_bytes > 0 ? ' из ' + fmtSize(u.quota_bytes) : ' (без ограничения)'),
      h('div', { class: 'hint' }, 'Учитываются все версии файлов и корзина. Максимальный размер файла: ' + fmtSize(u.max_upload_bytes) +
        (u.encryption ? '. Файлы на сервере хранятся в зашифрованном виде (AES-256-GCM).' : '.')))).childNodes);
  if(me.is_admin) els.content.append(await aiSettingsCard());
  drawTFA();
  loadAP().catch(report); loadSessions().catch(report); loadLogins().catch(report);
}

function uaName(ua) {
  if (!ua) return 'Неизвестное устройство';
  const os = /Windows/.test(ua) ? 'Windows' : /Android/.test(ua) ? 'Android' : /iPhone|iPad/.test(ua) ? 'iOS' : /Mac OS/.test(ua) ? 'macOS' : /Linux/.test(ua) ? 'Linux' : '';
  const br = /Edg\//.test(ua) ? 'Edge' : /YaBrowser/.test(ua) ? 'Яндекс Браузер' : /Firefox/.test(ua) ? 'Firefox' : /Chrome/.test(ua) ? 'Chrome' : /Safari/.test(ua) ? 'Safari' :
    /Go-http-client/.test(ua) ? 'cloudbox-sync / API' : ua.split(' ')[0];
  return [br, os].filter(Boolean).join(', ');
}

// ---------- администрирование ----------
async function cloudChecks(mango,read){
  const [auth,ai]=await Promise.allSettled([read('GET','/api/auth/status'),read('GET','/api/admin/ai')]);
  const a=auth.value,d=ai.value,s=d?.settings,unknown='Не удалось прочитать параметры';
  const login=mango?'Mango ID':'Вход по паролю';
  const model=!s?unknown:s.mode==='off'?'Модель выключена':!s.model||!d.key_set?'Проверьте ключ и модель':s.mode==='gateway'?'Настроен шлюз Mango AI':'Настроено прямое подключение';
  return [
    [login,!a?unknown:(mango?a.mango_id:a.password_login)?'Включён':'Отключён. Проверьте конфигурацию сервера.'],
    ['Восстановление пароля',!a?unknown:a.password_recovery?'Включено':'Отключено'],
    ['Работа с файлами',!s?unknown:[
      s.disable_comparison?'Сравнение версий выключено':'Сравнение версий включено',
      s.disable_duplicates?'Поиск копий выключен':'Поиск копий включён'
    ].join(' · ')],
    ['Текстовая модель',model]
  ];
}

function cloudSetup(){
  const result=h('div',{'aria-live':'polite'});
  let current=0;
  async function start(mango){
    const id=++current;
    result.replaceChildren(h('p',null,'Читаем параметры…'));
    const rows=await cloudChecks(mango,api);
    if(id!==current)return;
    function show(i){
      const summary=i===rows.length;
      result.replaceChildren(h('h3',null,(mango?'С Mango':'Без Mango')+' · '+(summary?'Сводка':(i+1)+' / '+rows.length)));
      for(const [name,text] of summary?rows:[rows[i]])result.append(h('strong',null,name),h('p',null,text));
      if(i)result.append(h('button',{class:'btn',onclick:()=>show(i-1)},'Назад'));
      if(!summary)result.append(h('button',{class:'btn',onclick:()=>show(i+1)},i===rows.length-1?'Сводка':'Далее'));
      if(i>=2)result.append(h('a',{class:'btn',href:'#/settings'},'Настройки файлов и ИИ'));
    }
    show(0);
  }
  return h('section',{class:'card',style:'max-width:900px'},h('h2',null,'Быстрая настройка CloudBox'),
    h('p',null,'Проверка читает сохранённые параметры. Способ входа не меняется, письма и запросы модели не отправляются.'),
    h('button',{class:'btn',onclick:()=>start(false)},'Без Mango'),
    h('button',{class:'btn',onclick:()=>start(true)},'С Mango'),result);
}

function storageCard() {
  const status = h('div', {role:'status'});
  const refresh = h('button', {class:'btn', type:'button', onclick:load}, 'Обновить');
  async function load() {
    refresh.disabled = true;
    status.replaceChildren(h('p', null, 'Проверяем диск…'));
    try {
      const d = await api('GET', '/api/admin/storage');
      if (!(d.total > 0) || ![d.used,d.available,d.reserved].every(n=>Number.isFinite(n)&&n>=0)) throw Error();
      const percent = Math.floor(100 * d.used / d.total);
      status.replaceChildren(
        h('strong', null, 'Свободно ' + fmtSize(d.available) + ' из ' + fmtSize(d.total)),
        h('progress', {max:100,value:percent,'aria-label':'Использовано на диске, %'}),
        h('p',null, 'Занято ' + fmtSize(d.used) + ' · ' + percent + '% · Резерв системы ' + fmtSize(d.reserved)),
        h('p',null,'Включает другие данные на том же диске. Квоты пользователей считаются отдельно.'));
      if (d.available / d.total <= .1) status.prepend(h('strong',{class:'disk-warning'},'Свободно 10% или меньше'));
    } catch {
      status.replaceChildren(h('p',null,'Сведения о диске недоступны. Показатели квот отображаются отдельно.'));
    } finally { refresh.disabled = false; }
  }
  load();
  return h('section',{class:'card cloud-volume'},h('h2',null,'Диск хранилища'),status,refresh);
}

function antivirusCard() {
  const card=h('section',{class:'card',style:'max-width:900px;overflow-wrap:anywhere'});
  const form=h('form'), title=h('h2',null,'Проверка файлов · ClamAV');
  const note=h('p',{role:'status',class:'hint'},'Загружаем настройки…');
  card.append(title,form,note);
  async function load() {
    form.replaceChildren();
    try {
      const state=await api('GET','/api/admin/antivirus');
      const select=h('select',{style:'max-width:100%'});
      const timeout=h('input',{type:'number',min:'5',max:'180',step:'1',required:true,value:state.timeout});
      const check=h('button',{type:'button',class:'btn'},'Проверить подключение');
      const save=h('button',{type:'submit',class:'btn primary'},'Проверить и сохранить');
      if(state.shared){
        form.append(h('p',null,'Общая служба Mango'),h('a',{class:'btn',href:'https://id.mangoecosystem.ru/admin/mango-ecosystem/console/mango/admin/antivirus',target:'_blank',rel:'noopener noreferrer'},'Управление ClamAV'));
      } else {
        for(const target of state.targets)select.append(h('option',{value:target},target));
        select.value=state.target;
        form.append(h('p',null,'Свой сканер · адреса разрешены владельцем сервера'),
          h('div',{class:'row'},h('label',null,'Адрес сканера ',select),h('label',null,'Время ожидания, с ',timeout)));
      }
      const row=h('div',{class:'row',style:'margin-top:12px'},check);
      if(!state.shared)row.append(save);
      form.append(row);
      note.textContent=state.disabled?'Проверка отключена в конфигурации сервера.':state.invalid?'Настройки недействительны. Выберите доступный сканер.':'Если проверка не завершена, загрузка не публикуется.';
      if(state.disabled){check.disabled=save.disabled=true}
      async function submit(persist) {
        if(!form.reportValidity()||check.disabled)return;
        const body=state.shared?{}:{target:select.value,timeout:Number(timeout.value)};
        note.textContent='Проверяем тестовый файл…';
        check.disabled=save.disabled=select.disabled=timeout.disabled=true;
        try {
          await api(persist?'PUT':'POST','/api/admin/antivirus'+(persist?'':'/test'),body);
          note.textContent=persist?'Проверка пройдена. Настройки сохранены.':'ClamAV проверил тестовый файл.';
        }catch(e){note.textContent=e.message}
        finally{check.disabled=save.disabled=select.disabled=timeout.disabled=false}
      }
      form.oninput=()=>{note.textContent='Изменения не сохранены.'};
      form.onsubmit=e=>{e.preventDefault();submit(true)};
      check.onclick=()=>submit(false);
    } catch(e) {
      note.textContent='Не удалось загрузить настройки антивируса.';
      form.append(h('button',{type:'button',class:'btn',onclick:load},'Повторить'));
    }
  }
  load();
  return card;
}

// An explicit numeric zero removes a limit. Invalid input must never do so.
function adminQuotaBytes(raw) {
  const text = raw.trim().replace(',', '.');
  if (!/^\d+(?:\.\d+)?$/.test(text)) throw Error('Введите квоту в ГиБ, например 1,5. Для снятия ограничения введите 0.');
  const bytes = Math.round(Number(text) * 1073741824);
  if (!Number.isSafeInteger(bytes) || (bytes === 0 && /[1-9]/.test(text))) throw Error('Проверьте размер квоты.');
  return bytes;
}

async function viewAdmin() {
  setCrumbs([{ label: 'Администрирование' }]);
  const [users, groups] = await Promise.all([api('GET', '/api/admin/users'), api('GET', '/api/admin/groups')]);
  const name = h('input', { type: 'text', autocomplete: 'off' });
  const pw = h('input', { type: 'password', autocomplete: 'new-password', 'aria-label': 'Пароль нового пользователя' });
  const quota = h('input', { type: 'text', inputmode: 'decimal', 'aria-label': 'Квота в ГиБ', placeholder: 'по умолчанию' });
  const adm = h('input', { type: 'checkbox' });
  const gb = b => b > 0 ? (b / 1073741824).toFixed(b % 1073741824 ? 1 : 0) + ' ГиБ' : '∞';
  const gname = h('input', { type: 'text', placeholder: 'Название группы' });
  const used = users.reduce((sum, u) => sum + Number(u.used_bytes || 0), 0);
  const limited = users.filter(u => u.quota_bytes > 0);
  const nearLimit = limited.filter(u => u.used_bytes >= u.quota_bytes * .9);
  const metric = (label, value) => h('div', null, h('span', null, label), h('strong', null, String(value)));
  els.content.replaceChildren(
    h('mango-projects', { current: 'cloud' }),
    h('section', { class: 'cloud-summary', 'aria-label': 'Хранилище' },
      metric('Пользователи', users.length), metric('Группы', groups.length),
      metric('Занято файлами', fmtSize(used)), metric('Квота от 90%', nearLimit.length)),
    storageCard(),
    limited.length ? h('div', { class: 'card cloud-usage' }, h('h2', null, 'Загрузка квот'),
      limited.sort((a,b) => b.used_bytes/b.quota_bytes - a.used_bytes/a.quota_bytes).slice(0,5).map(u => {
        const percent = Math.floor(100 * u.used_bytes / u.quota_bytes);
        return h('div', null, h('span', null, u.username),
          h('progress', { value: Math.min(100,percent), max: 100, 'aria-label': u.username }), h('strong', null, percent + '%'));
      })) : null,
    antivirusCard(),
    cloudSetup(),
    h('a',{class:'btn',href:'https://id.mangoecosystem.ru/admin/mango-ecosystem/console/mango/admin/configuration#project-backups-cloudbox',target:'_blank',rel:'noopener noreferrer'},'Резервные копии · скачать и восстановить'),
    h('div', { class: 'card', style: 'max-width:900px' }, h('h2', null, 'Новый пользователь'),
      h('div', { class: 'row' },
        h('div', null, h('label', null, 'Имя'), name), h('div', null, h('label', null, 'Пароль'), pw),
        h('div', null, h('label', null, 'Квота, ГиБ (0 — без ограничения)'), quota)),
      h('div', { style: 'display:flex;gap:16px;align-items:center;margin-top:12px' },
        h('label', { class: 'check', style: 'margin:0' }, adm, 'Администратор'),
        h('button', { class: 'btn primary', onclick: async () => {
          try {
            const body = { username: name.value.trim(), password: pw.value, is_admin: adm.checked };
            if (quota.value !== '') body.quota_bytes = adminQuotaBytes(quota.value);
            await api('POST', '/api/admin/users', body); toast('Пользователь создан'); viewAdmin();
          } catch (e) { report(e); }
        } }, 'Создать'))),
    h('table', { class: 'files', style: 'max-width:900px;margin-bottom:16px' },
      h('thead', null, h('tr', null, h('th', null, 'Пользователь'), h('th', { class: 'c-size' }, 'Занято'), h('th', { class: 'c-size' }, 'Квота'), h('th', { class: 'c-date' }, 'Создан'), h('th', { class: 'c-act' }))),
      h('tbody', null, users.map(u => h('tr', null,
        h('td', null, u.username, u.is_admin ? h('span', { class: 'badge' }, 'админ') : null, u.totp_enabled ? h('span', { class: 'badge' }, '2FA') : null,
          u.oidc ? h('span', { class: 'badge' }, 'SSO') : null, u.id === state.me.id ? h('span', { class: 'badge' }, 'вы') : null),
        h('td', { class: 'c-size' }, fmtSize(u.used_bytes)),
        h('td', { class: 'c-size' }, gb(u.quota_bytes)),
        h('td', { class: 'c-date' }, fmtDate(u.created_at)),
        h('td', { class: 'c-act' }, h('button', { class: 'icon-btn', onclick: e => {
          const r = e.currentTarget.getBoundingClientRect();
          contextMenu(r.left - 190, r.bottom + 4, [
            { icon: '◷', label: 'Активность пользователя', onClick: () => {
              const box=h('div'),viewer=state.me.id;
              let stop;
              modal({title:'Активность пользователя',body:[box],onClose:()=>stop?.()});
              stop=mangoLoginReview(box,'CloudBox и Docs · '+u.username,
                reason=>api('POST','/api/admin/users/'+u.id+'/activity',{reason}),
                'До 100 попыток входа за 30 дней. Владельцу Mango входы доступны по роли. Другим администраторам нужно разрешение в настройках пользователя. Содержимое файлов и запросы к ним не выгружаются.',
                ()=>state.me?.id===viewer && state.view==='admin');
            }},
            { icon: '💾', label: 'Изменить квоту', onClick: async () => {
              const v = await askText('Квота для ' + u.username, 'ГиБ (0 — без ограничения)', u.quota_bytes ? String(u.quota_bytes / 1073741824) : '0', 'Сохранить');
              if (v === null) return;
              try { await api('PATCH', '/api/admin/users/' + u.id, { quota_bytes: adminQuotaBytes(v) }); viewAdmin(); } catch (ex) { report(ex); }
            } },
            { icon: '🔑', label: 'Сбросить пароль', onClick: async () => {
              const v = await askText('Новый пароль для ' + u.username, 'Не короче 8 символов', '', 'Сохранить', 'password');
              if (!v) return;
              try { await api('PATCH', '/api/admin/users/' + u.id, { password: v }); toast('Пароль изменён'); } catch (ex) { report(ex); }
            } },
            u.totp_enabled ? { icon: '📵', label: 'Сбросить 2FA', onClick: async () => {
              if (!await confirmDialog('Сбросить 2FA?', `Пользователь ${u.username} сможет войти только по паролю и заново включить 2FA.`, 'Сбросить')) return;
              try { await api('PATCH', '/api/admin/users/' + u.id, { reset_2fa: true }); viewAdmin(); } catch (ex) { report(ex); }
            } } : null,
            { icon: '👑', label: u.is_admin ? 'Снять права админа' : 'Сделать админом', onClick: async () => {
              try { await api('PATCH', '/api/admin/users/' + u.id, { is_admin: !u.is_admin }); viewAdmin(); } catch (ex) { report(ex); }
            } },
            '-',
            { icon: '🗑️', label: 'Удалить пользователя', danger: true, onClick: async () => {
              if (!await confirmDialog('Удалить ' + u.username + '?', 'Все файлы пользователя будут удалены безвозвратно.')) return;
              try { await api('DELETE', '/api/admin/users/' + u.id); viewAdmin(); } catch (ex) { report(ex); }
            } },
          ]);
        } }, '⋯')))))),
    h('div', { class: 'card', style: 'max-width:900px' }, h('h2', null, 'Группы'),
      h('div', { class: 'hint' }, 'Группам можно давать доступ к папкам так же, как пользователям.'),
      ...groups.map(g => h('div', { class: 'list-row' },
        h('span', null, '👥'), h('div', { class: 'grow' }, h('b', null, g.name), h('div', { class: 'sub' }, g.members.length ? g.members.map(m => m.username).join(', ') : 'нет участников')),
        h('button', { class: 'btn', onclick: () => {
          const boxes = users.map(u => h('label', { class: 'check' }, h('input', { type: 'checkbox', value: u.id, checked: g.members.some(m => m.id === u.id) }), u.username));
          modal({ title: 'Участники «' + g.name + '»', body: boxes, buttons: [{ label: 'Отмена' }, { label: 'Сохранить', primary: true, onClick: async () => {
            await api('PUT', `/api/admin/groups/${g.id}/members`, { user_ids: boxes.map(b => b.firstChild).filter(i => i.checked).map(i => +i.value) });
            viewAdmin();
          } }] });
        } }, 'Участники'),
        h('button', { class: 'btn danger', onclick: async () => {
          if (!await confirmDialog('Удалить группу?', `Доступ, выданный группе «${g.name}», будет закрыт.`)) return;
          await api('DELETE', '/api/admin/groups/' + g.id); viewAdmin();
        } }, 'Удалить'))),
      h('div', { class: 'row-inline', style: 'margin-top:10px' }, gname, h('button', { class: 'btn primary', onclick: async () => {
        try { await api('POST', '/api/admin/groups', { name: gname.value }); viewAdmin(); } catch (e) { report(e); }
      } }, 'Создать группу'))));
}

// The editor always loads the selected version. Rendering via canvas also
// strips EXIF coordinates from the exported copy.
async function gallerySource(n) {
  if (!n.version_id || n.size > 64*1024*1024) throw Error('Выберите фото до 64 МиБ и обновите галерею');
  const img = new Image();
  img.src = '/api/files/'+n.id+'/content?inline=1&version='+encodeURIComponent(n.version_id);
  await img.decode();
  if (img.naturalWidth*img.naturalHeight > 32000000) throw Error('Для обработки выберите фото до 32 Мп');
  return img;
}

function galleryBlob(canvas, type) {
  return new Promise((resolve,reject) => canvas.toBlob(blob => {
    if (blob) resolve(blob); else reject(Error('Не удалось сформировать изображение'));
  }, type, .93));
}

async function editGalleryPhoto(n) {
  const img = await gallerySource(n);
  if (state.view !== 'gallery') return;
  const canvas = h('canvas',{'aria-label':'Предпросмотр правок'});
  const size = h('span',{class:'hint'});
  let angle = 0, flip = false;
  const slider = (name,min,max,value)=>h('input',{type:'range',min,max,value,'aria-label':name,oninput:()=>draw(canvas,1000)});
  const brightness = slider('Яркость',30,180,100), contrast = slider('Контраст',30,180,100);
  const crop = slider('Обрезка',0,75,0);
  const reset = () => {
    angle = 0; flip = false; crop.value = 0; brightness.value = contrast.value = 100;
    draw(canvas,1000);
  };
  function draw(target,limit) {
    const w = img.naturalWidth, h = img.naturalHeight;
    const percent = 1 - crop.value/100;
    const width = Math.max(1,Math.round(w*percent)), height = Math.max(1,Math.round(h*percent));
    const rotated = angle%2===1;
    const ratio = Math.min(1,limit/Math.max(width,height));
    target.width = Math.max(1,Math.round((rotated?height:width)*ratio));
    target.height = Math.max(1,Math.round((rotated?width:height)*ratio));
    size.textContent = (rotated?height:width)+' × '+(rotated?width:height);
    const ctx = target.getContext('2d');
    ctx.translate(target.width/2,target.height/2);
    ctx.scale(flip?-1:1,1);
    ctx.rotate(angle*Math.PI/2);
    ctx.filter = 'brightness('+brightness.value+'%) contrast('+contrast.value+'%)';
    ctx.drawImage(img,(w-width)/2,(h-height)/2,width,height,-width*ratio/2,-height*ratio/2,width*ratio,height*ratio);
  }
  const action = (label,fn) => h('button',{class:'btn',onclick:()=>{fn();draw(canvas,1000)}},label);
  const body = h('div',{class:'g-editor'},canvas,
    h('div',{class:'g-editor-tools'},action('↻ Повернуть',()=>angle=(angle+1)%4),action('Отразить',()=>flip=!flip),action('Сбросить',reset),size),
    [crop,brightness,contrast].map(input=>h('label',null,input.getAttribute('aria-label'),input)),
    h('span',{class:'hint'},'Обрезка по центру. Копия сохранится в той же папке без геометок. Оригинал останется на месте.'));
  reset();
  let saving = false;
  const save = async () => {
    if (saving) return false;
    saving = true;
    try {
      const result = h('canvas');
      draw(result,Infinity);
      const jpeg = n.mime==='image/jpeg';
      const blob = await galleryBlob(result,jpeg?'image/jpeg':'image/png');
      if (!body.isConnected) return false;
      const fileName = [...n.name.replace(/\.[^.]+$/,'')].slice(0,50).join('')+' — копия'+(jpeg?'.jpg':'.png');
      const query = new URLSearchParams({name:fileName,conflict:'rename'});
      if (n.parent_id) query.set('parent',n.parent_id);
      const saved = await api('POST','/api/files/upload?'+query,blob);
      toast('Сохранено · '+saved.name);
      refreshUsage();
      if (state.view==='gallery') viewGallery();
      return true;
    } finally { saving = false; }
  };
  modal({title:'Редактор · '+n.name,wide:true,body,
    buttons:[{label:'Отмена'},{label:'Сохранить копию',primary:true,onClick:save}]});
}

function socialPicker() {
  return location.origin==='https://cloud.mangoecosystem.ru' && location.hash==='#/gallery?picker=socialnet';
}

async function sendGalleryPhoto(n,button) {
  const target = 'https://social.mangoecosystem.ru';
  const opener = window.opener;
  const failed = Error('SocialNet не подтвердил получение. Проверьте черновик и при необходимости прикрепите фотографию вручную.');
  if (!socialPicker() || !n.version_id || n.e2e) throw failed;
  const image = await gallerySource(n);
  const canvas = h('canvas');
  const ratio = Math.min(1,2560/Math.max(image.naturalWidth,image.naturalHeight));
  canvas.width = Math.max(1,Math.round(image.naturalWidth*ratio));
  canvas.height = Math.max(1,Math.round(image.naturalHeight*ratio));
  const ctx = canvas.getContext('2d');
  ctx.fillStyle = '#fff';
  ctx.fillRect(0,0,canvas.width,canvas.height);
  ctx.drawImage(image,0,0,canvas.width,canvas.height);
  const jpeg = await galleryBlob(canvas,'image/jpeg');
  if (jpeg.size>8*1024*1024) throw Error('Фото превышает 8 МиБ после обработки. Выберите снимок поменьше.');
  if (!button.isConnected || !socialPicker() || window.opener!==opener) return;
  if (!opener || opener.closed) {
    const href=URL.createObjectURL(jpeg);
    const link=document.createElement('a');
    link.download='socialnet-photo.jpg';
    link.href=href;
    link.click();
    setTimeout(()=>URL.revokeObjectURL(href),30000);
    return;
  }
  const file = new File([jpeg],'photo.jpg',{type:'image/jpeg'});
  let timer, receive;
  try {
    await new Promise((resolve,reject)=>{
      receive = event=>{
        if (event.origin===target && event.source===opener && event.data?.type==='mango:cloudbox-accepted') resolve();
      };
      timer = setTimeout(()=>reject(failed),8000);
      window.addEventListener('message',receive);
      opener.postMessage({type:'mango:cloudbox-photo',file},target);
    });
    window.close();
  } finally {
    clearTimeout(timer);
    window.removeEventListener('message',receive);
  }
}

// Shared, memory-only login review used by the three administration surfaces.
function mangoLoginReview(container, title, load, hint, valid=()=>true) {
  const make=(tag,text,cls)=>{
    const n=document.createElement(tag);
    if(text!=null)n.textContent=text;
    if(cls)n.className=cls;
    return n;
  };
  const panel=make('section',null,'mango-review');
  const form=make('form'),label=make('label','Основание проверки'),reason=make('textarea');
  const show=make('button','Открыть записи','btn primary'), clear=make('button','Скрыть','btn');
  const live=make('p'),area=make('div');
  reason.required=true;reason.minLength=10;reason.maxLength=500;reason.rows=2;
  reason.placeholder='Номер обращения и причина без личных данных';reason.autocomplete='off';
  label.append(reason);show.type='submit';clear.type='button';clear.hidden=true;
  live.setAttribute('role','status');form.append(label,show,clear);
  panel.append(make('h3',title),make('p',hint),form,live,area);
  container.replaceChildren(panel);
  let epoch=0, expiry=0;
  function hide() {
    epoch++;clearTimeout(expiry);reason.value='';show.disabled=false;clear.hidden=true;
    area.replaceChildren();live.textContent='';
  }
  function hidden(){if(document.hidden)hide()}
  function close(){hide();document.removeEventListener('visibilitychange',hidden);window.removeEventListener('pagehide',close);window.removeEventListener('hashchange',close);observer.disconnect()}
  const observer=new MutationObserver(()=>{if(!panel.isConnected||!valid())close()});
  observer.observe(document.body,{childList:true,subtree:true,attributes:true,attributeFilter:['open']});
  document.addEventListener('visibilitychange',hidden);window.addEventListener('pagehide',close);window.addEventListener('hashchange',close);
  clear.onclick=hide;
  form.onsubmit=async e=>{
    e.preventDefault();const why=reason.value.trim();
    if(why.length<10||why.length>500||/[\x00-\x1f\x7f]/.test(why)){live.textContent='Укажите причину одной строкой, от 10 до 500 символов.';return}
    hide();const id=epoch;show.disabled=true;clear.hidden=false;live.textContent='Загрузка входов…';
    try{
      const data=await load(why);
      if(!panel.isConnected||!valid()||epoch!==id||document.hidden)return;
      if(!Array.isArray(data.events))throw Error('Данные недоступны');
      const events=data.events.slice(0,100);
      live.textContent=(events.length?'Записей за 30 дней — '+events.length:'За последние 30 дней записей нет.')+' Просмотр записан в журнал. Данные скроются через 5 минут.';
      if(/^[a-f0-9]{64}$/.test(data.link)){
        const a=make('a','Поиск, видео и музыка в SocialNet →');
        a.href='https://social.mangoecosystem.ru/admin?tab=users#mango='+data.link;
        a.rel='noopener noreferrer';a.target='_blank';
        area.append(a,make('p','В SocialNet нужны отдельные права. Для видео и музыки нужно разрешение пользователя.'));
      }else area.append(make('p','Нет однозначной связи с Mango ID. История поиска, видео и музыки SocialNet здесь недоступна.'));
      const list=make('ol');
      for(const row of events){
        const li=make('li'),d=new Date(row.at);
        li.append(make('strong',row.state+' · '+(Number.isFinite(+d)?d.toLocaleString('ru-RU'):'Дата не указана')),
          make('div',row.ip?'IP '+row.ip:'IP не записан'),make('div',row.agent||'Клиент не указан'));
        if(row.location)li.append(make('div',row.location));
        list.append(li);
      }
      if(events.length){
        const filter=make('input');filter.type='search';filter.placeholder='Поиск по IP, дате или устройству';
        filter.setAttribute('aria-label',filter.placeholder);
        const count=make('span');
        filter.oninput=()=>{let n=0;for(const li of list.children){li.hidden=!li.textContent.toLowerCase().includes(filter.value.trim().toLowerCase());if(!li.hidden)n++}count.textContent='Найдено — '+n};
        area.append(filter,count,list);
      }
      expiry=setTimeout(hide,300000);
    }catch(err){if(epoch===id){hide();live.textContent='Записи недоступны. Проверьте права владельца, вход и основание.'}}
    finally{if(epoch===id)show.disabled=false}
  };
  return close;
}

function bookNumber(text) {
  const lines=text.trim().split(/\r?\n/);
  for(const line of [lines.at(-1),lines[0]]){
    const m=line.match(/^\s*(?:стр\.?\s*)?[-—–]?\s*([1-9]\d{0,3})\s*[-—–]?\s*$/iu);
    if(m)return Number(m[1]);
  }
  return null;
}

function galleryBook(chosen,alive) {
  if(!chosen.length || chosen.length>40 || chosen.some(n=>n.e2e || !n.version_id ||
      !/^image\/(jpeg|png|webp)$/i.test(n.mime) || n.size>16*1024*1024)){
    toast('Выберите до 40 фото JPEG, PNG или WebP, каждое до 16 МиБ, без сквозного шифрования.');
    return;
  }
  const pages=chosen.map((n,i)=>({n,order:i,number:null}));
  const list=h('div',{class:'book-list'}), status=h('p',{role:'status'});
  const consent=h('input',{type:'checkbox'});
  const detect=h('button',{class:'btn',disabled:true},'Распознать номера');
  const sort=h('button',{class:'btn'},'По номерам');
  const exportButton=h('button',{class:'btn primary'},'Скачать PDF');
  const account=state.me;
  const current=()=>alive()&&list.isConnected&&account===state.me;
  let running=false;
  function lock(value){
    running=value;
    for(const b of [consent,exportButton,sort,...list.querySelectorAll('input')])b.disabled=value;
    detect.disabled=value||!consent.checked;
  }
  consent.onchange=()=>lock(false);
  function render(){
    list.replaceChildren(...pages.map(({n,number},i)=>{
      const input=h('input',{type:'number',min:1,max:9999,value:number??'',placeholder:'—','aria-label':'Номер листа '+(i+1)});
      input.oninput=()=>{pages[i].number=input.validity.valid&&input.value?Number(input.value):null};
      return h('label',null,h('img',{src:'/api/files/'+n.id+'/thumb?s=256',loading:'lazy',alt:''}),h('span',null,n.name),input);
    }));
  }
  sort.onclick=()=>{
    pages.sort((a,b)=>(a.number??Infinity)-(b.number??Infinity)||a.order-b.order);
    const found=pages.filter(p=>p.number!==null).map(p=>p.number);
    const missing=pages.length-found.length;
    status.textContent='Без номера в конце — '+missing+'. Повторных номеров — '+(found.length-new Set(found).size)+'. Проверьте порядок.';
    render();
  };
  detect.onclick=async()=>{
    if(running||!consent.checked)return;
    lock(true);
    let failures=0;
    for(const [i,p] of pages.entries()){
      if(!current())return;
      if(p.number!==null)continue;
      status.textContent='Распознавание · '+(i+1)+' из '+pages.length;
      try{
        const r=await api('POST','/api/files/'+p.n.id+'/vision/ocr',{version_id:p.n.version_id,consent:true});
        p.number=bookNumber(r.pages[0].text);
      }catch{failures++}
    }
    if(!current())return;
    consent.checked=false;lock(false);sort.onclick();
    if(failures)status.textContent+=' Ошибок OCR — '+failures+'. Можно проставить номера вручную.';
  };
  exportButton.onclick=async()=>{
    if(running)return;
    lock(true);
    try{
      const {scanPdf}=await import('/paper-tools.js');
      const bytes=[];
      let size=0;
      for(const [i,{n}] of pages.entries()){
        if(!current())return;
        status.textContent='Сборка PDF · '+(i+1)+' из '+pages.length;
        const image=await gallerySource(n);
        if(!current())return;
        const ratio=Math.min(1,2000/Math.max(image.naturalWidth,image.naturalHeight));
        const canvas=document.createElement('canvas');
        canvas.width=Math.max(1,Math.round(image.naturalWidth*ratio));canvas.height=Math.max(1,Math.round(image.naturalHeight*ratio));
        const ctx=canvas.getContext('2d');ctx.fillStyle='white';ctx.fillRect(0,0,canvas.width,canvas.height);ctx.drawImage(image,0,0,canvas.width,canvas.height);
        const data=await galleryBlob(canvas,'image/jpeg');
        canvas.width=canvas.height=0;
        if((size+=data.size)>48*1024*1024)throw Error('Разделите подборку на несколько PDF.');
        bytes.push(await data.arrayBuffer());
      }
      const pdf=await scanPdf(bytes);
      if(!current())return;
      const link=h('a',{download:'Страницы.pdf',href:URL.createObjectURL(new Blob([pdf],{type:'application/pdf'}))});
      link.click();setTimeout(()=>URL.revokeObjectURL(link.href),30000);
      status.textContent='Готово · '+pages.length+' стр.';
    }catch(e){status.textContent=e.message||'Сборка не удалась.'}
    finally{lock(false)}
  };
  render();
  modal({title:'Собрать PDF',wide:true,body:[
    h('p',null,'Страницы попадут в PDF в показанном порядке. Исправьте номера и нажмите «По номерам». Оригиналы останутся без изменений.'),
    h('label',{class:'check'},consent,'Разрешаю передать выбранные фото без номера в Mango Vision для OCR. Доступно для своих файлов.'),
    h('div',{class:'g-controls'},detect,sort,exportButton),status,list
  ]});
}
