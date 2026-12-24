'use strict';
const $=id=>document.getElementById(id);
const spaces={'Shared':'Обмен между проектами','Web-Agent':'Материалы агента','Forma':'Сцены и модели','Robotics-Lab':'Экспорт проектов и отчётов','Mobile-Bridge':'Файлы с телефона','Control-Deck':'Профили устройств','Artex':'Материалы помощника','Mango-IDE':'Рабочие файлы','Mango-Code':'Экспорт задач','Steel-Warden':'Экспорт игровых материалов','SocialNet':'Черновики публикаций','Messenger':'Документы для переписки','Docs':'Документы и таблицы','Memory':'Выбранные заметки','Devices':'Отчёты об устройствах','Browser':'Сохранённые страницы','Live':'Записи','Skills':'Экспорт навыков','PC':'Материалы с ПК','Desktop':'Файлы рабочего стола'};
let profile=null,selected='Shared',files=[],serial=0,uploading=false,loading=false;
function status(message,error=false){$('status').textContent=message;$('status').className=error?'error':''}
function login(){serial++;profile=null;files=[];$('list').replaceChildren();$('profile').textContent='';$('area').hidden=true;$('login').hidden=false;status('')}
async function api(path,options={}){
 const r=await fetch('/api/'+path,{...options,cache:'no-store',redirect:'error'});
 if(r.status===401){login();throw Error('Сеанс завершён. Войдите снова.')}
 const data=await r.json().catch(()=>({}));
 if(!r.ok)throw Error(data.error||'Запрос не выполнен · '+r.status);
 return data;
}
function draw(){
 const list=$('list');list.replaceChildren();
 const visible=files.filter(f=>f.name.toLocaleLowerCase().includes($('search').value.toLocaleLowerCase().trim()));
 if(!visible.length){const p=document.createElement('p');p.className='empty';p.textContent=files.length?'Ничего не найдено':'Здесь появятся файлы проекта';list.append(p)}
 for(const f of visible){
  const row=document.createElement('div'),link=document.createElement('a'),meta=document.createElement('span');
  row.className='item';link.textContent=f.name;const id=encodeURIComponent(f.id);
  if(f.is_dir){link.href='/#/files/'+id;meta.textContent='Папка ↗'}
  else{link.href='/api/files/'+id+'/content';link.download=f.name;meta.textContent=(f.size||0).toLocaleString('ru')+' Б'}
  row.append(link,meta);list.append(row);
 }
}
async function listing(parent){return (await api('files?parent='+encodeURIComponent(parent))).items||[]}
async function openFolder(space,create){
 let parent='';
 for(const name of ['Mango Ecosystem',space]){
  let node=(await listing(parent)).find(n=>n.name===name);
  if(!node&&create){
   try{node=await api('files/folder',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({parent,name})})}
   catch(e){node=(await listing(parent)).find(n=>n.name===name);if(!node)throw e}
  }
  if(!node)return null;
  if(!node.is_dir||node.e2e||!node.id)throw Error('Нужна обычная папка '+name);
  parent=node.id;
 }
 return parent;
}
async function verifyProfile(){
 const me=await api('me');
 if(profile===null||profile!==me.user.id){
  login();
  throw Error('Профиль изменился. Откройте страницу заново.');
 }
}
async function refresh(){
 if(uploading||$('area').hidden)return;
 const n=++serial;loading=true;
 try{await verifyProfile();const id=await openFolder(selected,false);const rows=id?await listing(id):[];if(n!==serial)return;
  files=rows;draw();status('Обновлено в '+new Date().toLocaleTimeString('ru')+' · Проверка каждые 30 секунд')
 }catch(e){if(n===serial)status(e.message,true)}finally{if(n===serial)loading=false}
}
function select(space){
 if(uploading||!Object.hasOwn(spaces,space))return;
 selected=space;$('project').value=space;$('search').value='';$('name').textContent=space==='Shared'?'Общие файлы':space.replaceAll('-',' ');
 $('tip').textContent=spaces[space]+' · Виден только ваш каталог. Файлы не публикуются автоматически.';
 for(const b of $('nav').children)b.setAttribute('aria-pressed',String(b.dataset.space===space));
 files=[];$('list').replaceChildren();refresh()
}
for(const key of Object.keys(spaces)){
 const label=key==='Shared'?'Общие файлы':key.replaceAll('-',' ');
 $('project').add(new Option(label,key));const b=document.createElement('button');b.textContent=label;b.dataset.space=key;b.onclick=()=>select(key);$('nav').append(b)
}
$('project').onchange=e=>select(e.target.value);$('refresh').onclick=refresh;$('search').oninput=draw;
$('add').onclick=()=>$('file').click();
$('file').onchange=async()=>{
 const batch=Array.from($('file').files);if(!batch.length||uploading)return;
 serial++;uploading=true;loading=false;
 const controls=document.querySelectorAll('button,select');controls.forEach(e=>e.disabled=true);
 let done=0,problem='';
 try{
  await verifyProfile();
  const id=await openFolder(selected,true);
  for(const f of batch){
   await verifyProfile();
   status('Загрузка · '+f.name);
   await api('files/upload?'+new URLSearchParams({parent:id,name:f.name,conflict:'rename'}),{method:'POST',body:f,headers:{'Content-Type':'application/octet-stream'}});done++
  }
 }catch(e){problem=e.message}
 finally{
  $('file').value='';uploading=false;controls.forEach(e=>e.disabled=false);await refresh();
  if(problem)status('Загружено '+done+' из '+batch.length+'. '+problem,true)
 }
};
(async()=>{
 const auth=await api('auth/status');
 if(!auth.logged_in){if(!auth.mango_id){$('signin').href='/';$('signin').textContent='Войти в CloudBox'}login();return}
 const me=await api('me');profile=me.user.id;$('profile').textContent=me.user.username;
 $('area').hidden=false;const initial=location.hash.slice(1);select(Object.hasOwn(spaces,initial)?initial:'Shared');
 setInterval(()=>{if(!document.hidden&&!loading)refresh()},30000);
 document.addEventListener('visibilitychange',()=>{if(!document.hidden)refresh()});
})().catch(e=>status(e.message,true));
