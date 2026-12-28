'use strict';
/* File workspace uses existing permission-checked APIs. No ecosystem footer or external assets. */
window.CloudWorkspace = (() => {
  let filter='all', mode='list', node=null, tab='preview', panel=null, pane=null, lastFocus=null, previewAbort=null;
  const groups=[['all','Все файлы'],['folders','Папки'],['documents','Документы'],['images','Изображения'],['video','Видео'],['audio','Аудио'],['archives','Архивы']];
  const paths={folder:'M3 7h6l2-3h8a2 2 0 0 1 2 2v13H3z',file:'M6 3h8l4 4v14H6z M14 3v5h4 M9 12h6 M9 16h6',grid:'M3 3h7v7H3z M14 3h7v7h-7z M3 14h7v7H3z M14 14h7v7h-7z',list:'M8 5h13 M8 12h13 M8 19h13 M3 5h1 M3 12h1 M3 19h1',spark:'m12 3 2.5 6.5L21 12l-6.5 2.5L12 21l-2.5-6.5L3 12l6.5-2.5z',close:'m6 6 12 12 M18 6 6 18',arrow:'M5 12h14 M14 7l5 5-5 5',clock:'M12 8v5l3 2 M21 12a9 9 0 1 1-18 0 9 9 0 0 1 18 0',lock:'M7 10V7a5 5 0 0 1 10 0v3 M5 10h14v11H5z',download:'M12 3v12 M7 10l5 5 5-5 M4 17v4h16v-4'};
  function icon(name){const svg=document.createElementNS('http://www.w3.org/2000/svg','svg');for(const [k,v] of Object.entries({viewBox:'0 0 24 24',width:'20',height:'20',fill:'none',stroke:'currentColor','stroke-width':'1.7','stroke-linecap':'round','stroke-linejoin':'round','aria-hidden':'true'}))svg.setAttribute(k,v);const path=document.createElementNS(svg.namespaceURI,'path');path.setAttribute('d',paths[name]||paths.file);svg.append(path);return svg;}
  function kind(n){if(n.is_dir)return 'folders';if(isImage(n)||(n.mime||'').startsWith('image/'))return 'images';if(isVideo(n))return 'video';if(isAudio(n))return 'audio';if(/^(zip|rar|7z|tar|gz|bz2|xz)$/.test(extOf(n)))return 'archives';return 'documents';}
  function prefKey(){return 'cb-workspace-view:'+state.me.id;}
  function reset(){filter='all';node=null;previewAbort?.abort();panel?.remove();panel=null;pane=null;}
  function selectMode(value){mode=value;try{localStorage.setItem(prefKey(),value);}catch(_){}drawList();}
  function draw(opts){
    if(state.sort.key==='topic'&&state.view!=='files')state.sort={key:'name',dir:1};
    try{mode=localStorage.getItem(prefKey())==='grid'?'grid':'list';}catch(_){}
    const all=state.items||[],shown=all.filter(n=>filter==='all'||kind(n)===filter);
    for(const id of state.selected)if(!shown.some(n=>n.id===id))state.selected.delete(id);
    state.items=shown;
    try{drawBaseList({...opts,emptyText:filter==='all'?opts.emptyText:'В этой категории пока нет файлов.'});}finally{state.items=all;}
    const body=h('div',{class:'cw-file-body'},...Array.from(els.content.childNodes));
    if(mode==='grid'&&!matchMedia('(max-width: 700px)').matches&&shown.length){
      const table=body.querySelector('table.files');
      if(table)table.replaceWith(h('div',{class:'cw-grid'},(opts.noSort?shown:sortedItems().filter(n=>filter==='all'||kind(n)===filter)).map(n=>tile(n,shown))));
    }
    const folderList=all.filter(n=>n.is_dir&&!n.e2e).sort((a,b)=>Number(b.favorite)-Number(a.favorite)).slice(0,4);
    const quick=filter==='all'&&state.view==='files'&&folderList.length?h('section',{class:'cw-quick','aria-label':'Быстрый доступ к папкам'},
      h('div',{class:'cw-section-head'},h('h2',null,'Быстрый доступ'),h('span',null,'Папки в этом разделе')),
      h('div',{class:'cw-folders'},folderList.map(n=>h('button',{class:'cw-folder',onclick:()=>openNode(n,all)},h('span',{class:'cw-folder-icon'},icon('folder')),h('span',null,h('strong',null,n.name),h('small',null,n.favorite?'Избранная папка':'Открыть папку')),icon('arrow'))))):null;
    const title=state.view==='files'?(state.crumbs.at(-1)?.name||'Все файлы'):({recent:'Недавние',favorites:'Избранное',shared:'Доступно мне',search:'Результаты поиска',tag:'Файлы с тегом'}[state.view]||'Файлы');
    const controls=h('div',{class:'cw-controls'},h('div',{class:'cw-filters','aria-label':'Тип файлов'},groups.map(([id,label])=>h('button',{class:'cw-filter'+(filter===id?' active':''),'aria-pressed':filter===id?'true':'false',onclick:()=>{filter=id;state.selected.clear();drawList();}},label))),
      h('div',{class:'cw-view-switch','aria-label':'Вид файлов'},...['list','grid'].map(v=>h('button',{class:mode===v?'active':'','aria-label':v==='list'?'Список':'Плитка','aria-pressed':mode===v?'true':'false',onclick:()=>selectMode(v)},icon(v)))));
    const selectAll=h('input',{type:'checkbox','aria-label':'Выбрать все показанные файлы',checked:shown.length>0&&shown.every(n=>state.selected.has(n.id)),onchange:e=>{shown.forEach(n=>e.target.checked?state.selected.add(n.id):state.selected.delete(n.id));drawList();}});
    const sort=h('select',{'aria-label':'Сортировка файлов',onchange:e=>{const [key,dir]=e.target.value.split(':');state.sort={key,dir:Number(dir)};drawList({...opts,noSort:false});}},...['name:1','name:-1','date:-1','date:1','size:-1','size:1'].map((v,i)=>h('option',{value:v},['Название: А–Я','Название: Я–А','Сначала новые','Сначала старые','Сначала большие','Сначала маленькие'][i])));sort.value=state.sort.key+':'+state.sort.dir;
    if(state.view==='files'){
      sort.add(new Option('По содержимому','topic:1'));
      sort.value=state.sort.key+':'+state.sort.dir;
      sort.addEventListener('change',async e=>{
        if(sort.value!=='topic:1'){autoTopics(false);return;}
        e.stopImmediatePropagation();
        const previous=state.sort;
        sort.disabled=true;
        state.sort={key:'topic',dir:1};
        try{await viewFiles(state.parent);}
        catch(error){if(sort.isConnected){state.sort=previous;sort.value=previous.key+':'+previous.dir;report(error);}}
        finally{sort.disabled=false;}
      },true);
      if(state.sort.key==='topic'){
        const automatic=h('input',{type:'checkbox',checked:autoTopics(),onchange:e=>{
          if(autoTopics(e.target.checked)!==e.target.checked){
            e.target.checked=false;toast('Браузер не сохранил настройку',true);
          }
        }});
        body.prepend(h('label',{class:'hint'},automatic,' Сортировать по содержимому во всех открываемых папках на этом устройстве'));
      }
      if(state.sort.key==='topic')body.prepend(h('p',{class:'hint'},'Темы подобраны по словам в индексе. Файлы остаются в своих папках. Зашифрованные файлы и файлы без индекса показаны в конце.'));
    }
    const main=h('section',{class:'cw-main'},h('div',{class:'cw-heading'},h('div',null,h('p',{class:'cw-eyebrow'},'ВАШЕ ОБЛАЧНОЕ ПРОСТРАНСТВО'),h('h1',null,title),h('p',null,'Файлы, идеи и важное — под рукой.')),h('button',{class:'cw-ai-launch',onclick:()=>node?show('ai'):openAssistant()},icon('spark'),'ИИ-помощник')),quick,controls,
      h('div',{class:'cw-list-heading'},h('label',null,selectAll,h('span',null,'Объектов: '+shown.length)),sort),body);
    if(node) node=shown.find(n=>n.id===node.id);
    if(!node){
      previewAbort?.abort();
      node=null;
      pane=null;
    }
    panel=h('aside',{class:'cw-inspector'+(node?' has-file':''),'aria-label':'Панель файла'});
    els.content.classList.add('cw-content');els.content.replaceChildren(h('div',{class:'cw-workspace'},main,panel));
    if(node)buildPanel();else emptyPanel();
  }
  function tile(n,list){const card=h('article',{class:'cw-tile '+kind(n)+(state.selected.has(n.id)?' selected':''),oncontextmenu:e=>{e.preventDefault();nodeMenu(n,e.clientX,e.clientY,list);}});
    card.append(h('label',{class:'cw-tile-check'},h('input',{type:'checkbox','aria-label':'Выбрать '+n.name,checked:state.selected.has(n.id),onchange:e=>{e.target.checked?state.selected.add(n.id):state.selected.delete(n.id);drawList();}})),h('button',{class:'cw-tile-open',onclick:()=>n.is_dir?openNode(n,list):open(n)},h('div',{class:'cw-tile-art'},thumbIcon(n,256)),h('strong',{title:n.name},n.name),h('span',null,n.is_dir?'Папка':(state.sort.key==='topic'?fileTopic(n)+' · ':'')+fmtSize(n.size))),h('button',{class:'cw-tile-more',title:'Действия с '+n.name,onclick:e=>{const r=e.currentTarget.getBoundingClientRect();nodeMenu(n,r.left-160,r.bottom,list);}},'⋯'));
    if(n.is_dir&&!n.e2e&&writable(n))attachDropTarget(card,n.id);return card;}
  function emptyPanel(){panel.replaceChildren(h('div',{class:'cw-inspector-empty'},h('span',{class:'cw-empty-orbit'},icon('file')),h('h2',null,'Всё о файле — здесь'),h('p',null,'Выберите файл, чтобы увидеть содержимое, историю изменений и доступ.'),h('div',{class:'cw-empty-features'},icon('clock'),'История версий',icon('lock'),'Права доступа',icon('spark'),'Ответы по документу')));}
  function close(){previewAbort?.abort();node=null;if(panel?.classList.contains('cw-floating')){panel.remove();panel=null;}else if(panel){panel.classList.remove('has-file');panel.removeAttribute('role');panel.removeAttribute('aria-modal');emptyPanel();}lastFocus?.focus();}
  function open(n,t='preview'){lastFocus=document.activeElement;node=n;tab=({info:'preview',versions:'history',activity:'history'}[t]||t);if(!panel?.isConnected){panel=h('aside',{class:'cw-inspector cw-floating has-file','aria-label':'Панель файла'});document.body.append(panel);}panel.classList.add('has-file');buildPanel();if(matchMedia('(max-width: 1100px)').matches){panel.setAttribute('role','dialog');panel.setAttribute('aria-modal','true');panel.querySelector('.cw-close').focus();}}
  function openAssistant(){const chosen=state.items.find(n=>state.selected.has(n.id)&&!n.is_dir);if(chosen)return open(chosen,'ai');if(!panel?.isConnected)return;panel.replaceChildren(h('div',{class:'cw-inspector-empty'},icon('spark'),h('h2',null,'ИИ-помощник'),h('p',null,'Откройте документ и выберите «ИИ». Можно попросить пересказ или задать вопрос по содержимому.'),h('button',{class:'btn',onclick:close},'Понятно')));panel.classList.add('has-file');}
  function buildPanel(){
    const tabs=[['preview','Просмотр'],['history','История'],['access','Доступ'],['ai','ИИ']];
    if(['comments','tags'].includes(tab))tabs.push([tab,tab==='comments'?'Комментарии':'Теги']);
    pane=h('div',{class:'cw-pane'});
    panel.replaceChildren(h('div',{class:'cw-inspector-header'},h('span',{class:'cw-panel-kicker'},'СВЕДЕНИЯ О ФАЙЛЕ'),h('button',{class:'icon-btn cw-close','aria-label':'Закрыть панель файла',onclick:close},icon('close'))),
      h('h2',{class:'cw-file-title'},node.name),h('div',{class:'cw-panel-tabs',role:'tablist'},tabs.map(([id,label])=>h('button',{role:'tab','aria-selected':tab===id?'true':'false',class:tab===id?'active':'',onclick:()=>show(id)},label))),pane);
    loadPane(node,tab,pane);
  }
  function show(t){tab=t;buildPanel();}
  async function loadPane(n,t,target){previewAbort?.abort();target.replaceChildren(h('p',{class:'hint'},'Загрузка…'));try{
    if(t==='preview')await renderPreview(n,target);
    else if(t==='history'){if(n.is_dir)await detActivity(n,target);else await detVersions(n,target);}
    else if(t==='access')await access(n,target);
    else if(t==='ai')await assistant(n,target);
    else if(t==='comments')await detComments(n,target);else if(t==='tags')await detTags(n,target);
  }catch(e){if(e.name!=='AbortError')target.replaceChildren(h('div',{class:'error'},e.message));}}
  async function renderPreview(n,target){
    const full=await api('GET','/api/files/'+n.id);const stage=h('div',{class:'cw-preview-stage '+kind(n)});const src='/api/files/'+n.id+'/content?inline=1';
    if(full.e2e){stage.append(icon('lock'),h('p',null,'Зашифрованный файл. Откройте защищённую папку.'));}
    else if(isImage(n))stage.append(h('img',{src,alt:n.name}));
    else if(isVideo(n))stage.append(h('video',{src,controls:true,playsinline:true,preload:'metadata'}));
    else if(isAudio(n))stage.append(icon('file'),h('audio',{src,controls:true,preload:'metadata'}));
    else if(isPDF(n))stage.append(h('iframe',{src,title:'Предпросмотр '+n.name}));
    else if(isDocumentPreview(n)){try{stage.append(await documentPreview(n))}catch(e){stage.append(h('p',null,e.message))}}
    else if(isText(n)&&n.size<=2*1024*1024){previewAbort=new AbortController();const response=await fetch(src,{signal:previewAbort.signal,credentials:'same-origin'});if(!response.ok)throw Error('Не удалось открыть файл');stage.append(h('pre',null,await response.text()));}
    else stage.append(thumbIcon(n,256),h('p',null,n.is_dir?'Папка':'Предпросмотр этого формата недоступен'));
    target.replaceChildren(...[stage,!full.e2e&&canPreview(n)?h('button',{class:'btn cw-expand',onclick:()=>preview(n,[n])},'Открыть на весь экран'):null,
      isPDF(full)&&!full.e2e?h('button',{class:'btn cw-expand',onclick:async()=>{
       try{const {editPages}=await import('/pdf-pages.js');if(target.isConnected)await editPages(full,{h,modal});}catch(e){report(e);}
      }},'Изменить страницы PDF'):null,
      h('dl',{class:'cw-metadata'},h('dt',null,'Размер'),h('dd',null,n.is_dir?'—':fmtSize(full.size)),h('dt',null,'Изменён'),h('dd',null,fmtDate(full.updated_at)),h('dt',null,'Тип'),h('dd',null,full.is_dir?'Папка':full.mime||'Файл'),h('dt',null,'Доступ'),h('dd',null,writable(full)?'Чтение и изменение':'Только просмотр')),
      h('div',{class:'cw-panel-actions'},h('a',{class:'btn primary',href:'/api/files/'+n.id+(n.is_dir?'/zip':'/content')},icon('download'),'Скачать'),h('button',{class:'btn',onclick:()=>show('access')},'Поделиться')),
      h('button',{class:'btn ghost',onclick:()=>{tab='comments';buildPanel();}},'Комментарии'),h('button',{class:'btn ghost',onclick:()=>{tab='tags';buildPanel();}},'Теги')].filter(Boolean));
  }
  async function access(n,target){const data=await api('GET','/api/files/'+n.id+'/access');target.replaceChildren(h('div',{class:'cw-access-summary'},icon('lock'),h('h3',null,data.owner?'Вы управляете доступом':'Доступ к файлу'),h('p',null,data.owner?'Файл доступен вам и указанным ниже участникам.':('Владелец: '+data.owner_name+'. '+(data.can_write?'Вы можете изменять файл.':'Только просмотр.')))),
      ...[...(data.user_shares||[]),...(data.inherited||[])].map(u=>h('div',{class:'cw-member'},h('span',{class:'cw-avatar'},(u.target_name||'?')[0].toUpperCase()),h('div',null,h('strong',null,u.target_name),h('small',null,(u.can_write?'Может изменять':'Может просматривать')+' · '+Connections.until(u.expires_at)+(u.node_id!==n.id?' · через папку':''))))),
      h('p',{class:'hint'},'Публичных ссылок: '+(data.links||[]).length),data.owner?h('button',{class:'btn primary',onclick:()=>shareDialog(n)},'Управлять доступом'):null);}
  async function assistant(n,target){
    const status=await api('GET','/api/docs/ai/status');
    if(n.is_dir||n.e2e){target.replaceChildren(h('p',null,'Выберите незашифрованный документ, чтобы задать вопрос.'));return;}
    if(!status.enabled){target.replaceChildren(h('div',{class:'cw-ai-intro'},icon('spark'),h('h3',null,'Помощник по документам'),h('p',null,'Краткий пересказ и ответы на вопросы по содержимому выбранного файла.'),h('div',{class:'cw-ai-status'},'ИИ пока не подключён'),h('p',{class:'hint'},'Администратор должен настроить провайдера и модель. Содержимое файлов сейчас никуда не отправляется.')));await visionCard(n,target);await formatPanel(n,target,status);return;}
    const full=await api('GET','/api/files/'+n.id);
    const question=h('textarea',{rows:3,placeholder:'Что важно в этом документе?','aria-label':'Вопрос по документу',maxlength:2000});
    const consent=h('input',{type:'checkbox'}),result=h('div',{class:'cw-ai-answer','aria-live':'polite'});
    const summary=h('button',{class:'btn',disabled:true},'Пересказать документ'),ask=h('button',{class:'btn primary',disabled:true},'Спросить');
    consent.addEventListener('change',()=>summary.disabled=ask.disabled=!consent.checked);
    const send=async summarise=>{if(!consent.checked||consent.disabled)return;consent.disabled=summary.disabled=ask.disabled=true;result.textContent='Читаю документ…';try{const data=await api('POST','/api/files/'+n.id+'/assistant',{question:summarise?'Кратко перескажи документ: основные мысли, решения и важные детали.':question.value,version_id:full.version_id,consent:consent.checked});result.replaceChildren(...[h('div',{class:'cw-ai-text'},data.answer),h('a',{href:'#/file/'+n.id},'Источник: '+n.name),data.truncated?h('p',{class:'hint'},'Ответ основан на начальной части большого документа.'):null].filter(Boolean));}catch(e){result.textContent=e.message;}finally{consent.checked=false;consent.disabled=false;summary.disabled=ask.disabled=true;}};
    summary.onclick=()=>send(true);ask.onclick=()=>send(false);
    target.replaceChildren(h('div',{class:'cw-ai-intro'},icon('spark'),h('h3',null,'Обсудим документ'),h('p',null,'Ответы опираются на выбранный файл. Проверяйте важные выводы по оригиналу.')),
      h('label',{class:'check'},consent,'Разрешаю однократно передать имя и текст этой версии моего документа и вопрос провайдеру '+status.provider),summary,question,ask,result);
    await visionCard(n,target);await formatPanel(n,target,status);
  }
  async function formatPanel(n,target,status){
    if(!/\.docx$/i.test(n.name)||n.e2e||n.size>10*1024*1024)return;
    const full=await api('GET','/api/files/'+n.id), fields={}, form=h('fieldset'),result=h('p',{'aria-live':'polite'});
    const specs=[['font','Шрифт','Times New Roman'],['size_pt','Размер шрифта',14,8,24,.5],['line_spacing','Межстрочный интервал',1.5,1,2,.1],['left_mm','Левое поле, мм',30,10,40,.5],['right_mm','Правое поле, мм',15,10,40,.5],['top_mm','Верхнее поле, мм',20,10,40,.5],['bottom_mm','Нижнее поле, мм',20,10,40,.5],['indent_mm','Отступ первой строки, мм',12.5,0,20,.5],['alignment','Выравнивание','both']];
    for(const [key,label,value,min,max,step] of specs){let control;if(key==='font'||key==='alignment'){control=h('select',{'aria-label':label},...(key==='font'?[['Times New Roman','Times New Roman'],['Arial','Arial'],['Calibri','Calibri']]:[['both','По ширине'],['left','По левому краю']]).map(([id,title])=>h('option',{value:id},title)));control.value=value;}else control=h('input',{type:'number',value,min,max,step,required:true,'aria-label':label});fields[key]=control;form.append(h('label',null,label,control));}
    const name=h('input',{type:'text',value:n.name.replace(/\.docx$/i,'')+' — оформлено.docx',required:true,maxlength:240,'aria-label':'Имя оформленной копии'});form.append(h('label',null,'Имя новой копии',name));
    if(status.enabled){const requirements=h('textarea',{rows:4,maxlength:4000,placeholder:'Например: Arial 12, интервал 1,5, поля по 20 мм','aria-label':'Требования к оформлению'}),consent=h('input',{type:'checkbox'}),plan=h('button',{type:'button',class:'btn'},'Подобрать параметры с ИИ');
      plan.onclick=async()=>{if(!consent.checked){result.textContent='Подтвердите отправку требований провайдеру';return}form.disabled=true;result.textContent='Подбираю параметры…';try{const data=await api('POST','/api/docs/format-plan',{requirements:requirements.value,consent:true});for(const [k,v] of Object.entries(data.profile))if(fields[k])fields[k].value=v;result.textContent=data.notice;}catch(e){result.textContent=e.message}finally{form.disabled=false}};
      form.prepend(h('label',null,'Требования',requirements),h('label',{class:'check'},consent,'Разрешаю передать эти требования провайдеру '+status.provider+'. Текст документа для подбора параметров не отправляется.'),plan);
    }
    form.append(h('button',{type:'submit',class:'btn primary'},'Создать оформленную копию'));
    const submit=h('form',{onsubmit:async e=>{e.preventDefault();const profile=Object.fromEntries(Object.entries(fields).map(([k,input])=>[k,input.type==='number'?Number(input.value):input.value]));form.disabled=true;result.textContent='Оформляю…';try{const data=await api('POST','/api/files/'+n.id+'/format',{version:full.version_id,name:name.value,profile});result.replaceChildren(h('span',null,'Копия сохранена в «Все файлы». '),h('a',{href:'/api/files/'+data.file.id+'/content'},'Скачать '+data.file.name));}catch(e){result.textContent=e.message}finally{form.disabled=false}}},form,result);
    target.append(h('section',{class:'cw-format'},h('h3',null,'Оформить DOCX'),h('p',{class:'hint'},'Создаётся отдельная копия A4 в ваших файлах. Меняются шрифт и интервалы основного текста, поля всех разделов. Стили заголовков, таблицы и изображения сохраняются. Титульный лист, библиографию и соответствие конкретному стандарту проверьте отдельно.'),submit));
    window.CloudReportForm?.attach(n,full,target);
  }
  document.addEventListener('keydown',e=>{if(e.key==='Escape'&&panel?.classList.contains('has-file')&&!document.querySelector('.overlay,.preview'))close();if(e.key==='Tab'&&panel?.getAttribute('aria-modal')==='true'){const items=[...panel.querySelectorAll('button:not(:disabled),a[href],input,textarea,select')].filter(x=>x.offsetParent!==null);if(!items.length)return;const first=items[0],last=items.at(-1);if(e.shiftKey&&document.activeElement===first){e.preventDefault();last.focus();}else if(!e.shiftKey&&document.activeElement===last){e.preventDefault();first.focus();}}});
  matchMedia('(max-width: 700px)').addEventListener('change',()=>{if(els.content?.classList.contains('cw-content'))drawList();});
  return {draw,open,reset,kind};
})();
