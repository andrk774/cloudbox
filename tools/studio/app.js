import * as Y from 'yjs'
import * as A from '@automerge/automerge'
import QRCode from 'qrcode'

const $=id=>document.getElementById(id)
const show=e=>{ $('message').hidden=!e; $('message').textContent=e?.message||String(e||'') }
const button=(id,fn)=>$(id).onclick=async()=>{
  $(id).disabled=true;show(null)
  try{await fn()}catch(e){show(e)}finally{$(id).disabled=false}
}
const scope=new URLSearchParams(location.search).get('scope')||'direct'
async function api(op,input={},raw){
 const query=raw?'?'+new URLSearchParams({scope,...input}):''
 const r=await fetch('/studio/api/'+op+query,{method:'POST',redirect:'error',body:raw||JSON.stringify({scope,...input})})
 if(r.status===403)throw Error('Откройте клиент заново, чтобы продолжить.')
 const v=await r.json()
 if(!r.ok)throw Error(v.error||'Ошибка запроса')
 return v
}
let page='desk'
function select(id){
 page=id
 for(const el of document.querySelectorAll('section'))el.hidden=el.id!==page
 for(const b of document.querySelectorAll('[data-page]'))b.setAttribute('aria-current',b.dataset.page===page?'page':'false')
 if(id!=='vault')$('password').value=$('confirm').value=''
}
for(const b of document.querySelectorAll('[data-page]'))b.onclick=()=>select(b.dataset.page)
select('desk')
for(const [id,action] of Object.entries({folder:'',received:'received',restored:'restored',archive:'backup'}))button(id,()=>api('open',{action}))
const note=$('note'),ydoc=new Y.Doc(),text=ydoc.getText('body')
let parts=A.init(),incoming=false,writing=false,initialized=false,docTimer,composing=false
const known=new Set(),pending=[]
function enqueue(name,data){
 pending.push({name,data})
 $('saved').textContent='Сохранение…'
 clearTimeout(docTimer);docTimer=setTimeout(flush,400)
}
function bytes(encoded){return Uint8Array.from(atob(encoded),x=>x.charCodeAt(0))}
async function flush(){
 if(writing||!pending.length)return
 writing=true
 try{
  while(pending.length){
   const {name,data}=pending[0]
   const {name:file}=await api('write',{name},data)
   known.add(file);pending.shift()
  }
  $('saved').textContent='Сохранено на ПК'
 }catch(e){$('saved').textContent='Не сохранено';show(e)}finally{writing=false}
}
window.addEventListener('beforeunload',e=>{if(pending.length){e.preventDefault();e.returnValue=true}})
function render(){
 if(note.value!==text.toString()){
  const pos=note.selectionStart
  note.value=text.toString();note.setSelectionRange(pos,pos)
 }
 const list=$('items');list.replaceChildren()
 for(const id of Object.keys(parts).sort()){
  const item=parts[id]
  if(!item||typeof item.name!=='string'||!/^p[0-9a-f-]{36}$/.test(id))continue
  const row=document.createElement('div');row.className='row'
  const label=document.createElement('label'),check=document.createElement('input')
  check.type='checkbox';check.checked=!!item.done;check.onchange=()=>change(d=>{d[id].done=check.checked})
  label.append(check,document.createTextNode(item.name))
  const del=document.createElement('button');del.textContent='×';del.className='pale';del.setAttribute('aria-label','Убрать '+item.name)
  del.onclick=()=>change(d=>{delete d[id]})
  row.append(label,del);list.append(row)
 }
 if(!list.children.length){const el=document.createElement('p');el.textContent='Пока пусто. Добавьте первый пункт.';list.append(el)}
}
async function load(){
 if(incoming||composing)return
 incoming=true
 try{
  let changed=false, skipped=0
  for(const name of await api('list')){
   if(known.has(name))continue
   try {
   const data=bytes(await api('read',{name}))
   if(name.endsWith('.note'))Y.applyUpdate(ydoc,data,'remote')
   else [parts]=A.applyChanges(parts,[data])
   known.add(name);changed=true
   }catch{skipped++}
  }
  if(skipped)show(new Error('Не удалось прочитать изменений — '+skipped+'. Повторю при обновлении.'))
  if((changed||!initialized)&&!composing)render()
  if(!initialized){
   initialized=true;note.disabled=$('plus').disabled=false
   $('saved').textContent='Сохранено на ПК'
  }
 }finally{incoming=false}
}
note.oncompositionstart=()=>{composing=true}
note.oncompositionend=()=>{composing=false;note.oninput()}
note.oninput=()=>{
 const next=Array.from(note.value),prev=Array.from(text.toString())
 let head=0,tail=0,limit=Math.min(next.length,prev.length)
 while(head<limit&&prev[head]===next[head])head++
 while(tail<limit-head&&prev[prev.length-tail-1]===next[next.length-tail-1])tail++
 const start=prev.slice(0,head).join('').length
 const removed=prev.slice(head,prev.length-tail).join('').length
 const inserted=next.slice(head,next.length-tail).join('')
 ydoc.transact(()=>{if(removed)text.delete(start,removed);if(inserted)text.insert(start,inserted)},'local')
}
ydoc.on('update',(update,origin)=>{
 if(origin!=='local')return
 if(!writing&&pending.at(-1)?.name==='note')update=Y.mergeUpdates([pending.pop().data,update])
 enqueue('note',update)
})
function change(fn){
 parts=A.change(parts,fn)
 enqueue('parts',A.getLastLocalChange(parts));render()
}
$('add').onsubmit=e=>{
 e.preventDefault()
 const name=$('part').value.trim();if(!initialized||!name)return
 const id='p'+crypto.randomUUID();change(d=>{d[id]={name,done:false}});$('part').value=''
}
$('space').onchange=async()=>{
 await flush()
 if(pending.length){$('space').value=scope;return}
 location.search='?scope='+encodeURIComponent($('space').value)
}
let exchange,renderedQR=''
const phases={waiting:'Жду телефон',pending:'Подтвердите запрос',accepted:'Запрос принят',moving:'Идёт передача',done:'Передача завершена',exists:'Файл уже есть в Mango Received. Переименуйте отправляемый файл и создайте новый QR.',error:'Ошибка передачи. Проверьте имя, размер и доступное место.',closed:'Срок кода истёк'}
const size=n=>new Intl.NumberFormat('ru',{maximumFractionDigits:2}).format(n/1048576)+' МиБ'
async function state(){
 const data=await api('state')
 $('root').textContent=data.root;$('source').textContent='Снимок · '+data.root
 if(data.current&&$('space').options.length===1)$('space').add(new Option('Mango ID · файлы проектов',data.current))
 $('space').value=scope
 for(const el of [$('own'),$('ip')]){
  if(el.dataset.ips!==JSON.stringify(data.ips)){
   el.dataset.ips=JSON.stringify(data.ips)
   const list=$(el.id+'-list')
   list.replaceChildren(...data.ips.map(ip=>new Option(ip,ip)))
   if(!el.value&&data.ips.length&&document.activeElement!==el)el.value=data.ips[0]
  }
 }
 $('engine').textContent=data.running?'Syncthing запущен':'Остановлено'
 exchange=data.exchange;$('invite').hidden=!exchange
 if(!exchange)return
 if(renderedQR!==exchange.qr){
  await QRCode.toCanvas($('qr'),exchange.qr,{width:256,margin:4,color:{dark:'#142f28'}});renderedQR=exchange.qr
 }
 $('qr').hidden=exchange.state!=='waiting'
 $('host').textContent=exchange.address+' · '+exchange.qr.split('/')[5].slice(0,8).toUpperCase()
 $('phase').textContent=phases[exchange.state]
 $('file').textContent=exchange.name?exchange.name+' · '+size(exchange.size):''
 $('pin').textContent=exchange.state==='waiting'?'PIN для LocalSend · '+exchange.pin:''
 $('decide').hidden=exchange.state!=='pending'
 $('peer').textContent=(exchange.offering?'Отправить на ':'Получить от ')+exchange.peer+'?'
}
button('identity',async()=>{$('device').value=(await api('identity')).id})
button('connect',async()=>{
 await api('start',{ip:$('own').value.trim(),peerIP:$('address').value.trim(),id:$('remote').value.trim().toUpperCase(),accept:$('agree').checked})
 $('agree').checked=false;await state()
})
button('stop',async()=>{await api('stop');await state()})
button('receive',async()=>{await api('receive',{ip:$('ip').value.trim()});await state()})
button('cancel',async()=>{await api('cancel');await state()})
button('send',()=>$('pick').click())
$('pick').onchange=async()=>{
 const file=$('pick').files[0];if(!file)return
 try{
  if(!file.size||file.size>128*1048576)throw Error('Выберите непустой файл до 128 МиБ')
  await api('offer',{name:file.name,ip:$('ip').value.trim()},file);await state()
 }catch(e){show(e)}finally{$('pick').value=''}
}
for(const id of ['accept','deny'])button(id,async()=>{await api('approve',{id:exchange.request,accept:id==='accept'});await state()})
async function backup(action,id){
 const password=$('password').value
 if(action==='save'&&password!==$('confirm').value)throw Error('Пароли не совпадают')
 $('report').textContent='Kopia работает…'
 try{
  await flush();if(pending.length)throw Error('Дождитесь сохранения изменений')
  const out=await api('backup',{password,action,id})
  if(out.path){$('report').textContent='Восстановлено в '+out.path;return}
  $('snapshots').replaceChildren()
  $('report').textContent='Снимков в архиве · '+out.items.length
  for(const item of out.items){
   const row=document.createElement('div');row.className='row'
   row.append(document.createTextNode(new Date(item.startTime).toLocaleString('ru')+' · '+size(item.stats.totalSize)))
   const b=document.createElement('button');b.className='pale';b.textContent='Восстановить'
   b.onclick=()=>{if(confirm('Восстановить этот снимок в новую папку?'))backup('restore',item.id).catch(show)}
   row.append(b);$('snapshots').append(row)
  }
 }catch(e){$('report').textContent='Операция не завершена';throw e}
 finally{$('password').value=$('confirm').value=''}
}
button('backup',()=>backup('save'));button('list',()=>backup('list'))
async function poll(){
 try{await state();await load();if(pending.length&&!writing)await flush()}
 catch(e){show(e)}
 finally{setTimeout(poll,page==='share'?950:2200)}
}
poll()
