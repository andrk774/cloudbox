'use strict';
const token=location.hash.slice(1);history.replaceState(null,'',location.pathname);
const $=id=>document.getElementById(id);let state;
function status(message){$('status').textContent=message;}
async function api(path,body){const response=await fetch(path,{method:body?'POST':'GET',headers:{'X-Setup-Token':token,...(body?{'Content-Type':'application/json'}:{})},...(body?{body:JSON.stringify(body)}:{})});const data=await response.json();if(!response.ok)throw Error(data.error||'Ошибка запроса');return data;}
function draw(){
 $('intro').textContent=state.project.title+' · Настройки подключения сохраняются для этого приложения.';
 $('auth').value=state.config.auth;$('panels').replaceChildren();
 for(const name of state.project.supports){
  const schema=state.schema[name],settings=state.config[name]||{};const panel=document.createElement('section');
  const title=document.createElement('h2');title.textContent=schema.title;panel.append(title);
  const toggle=document.createElement('label');toggle.className='toggle';const enable=document.createElement('input');enable.type='checkbox';enable.id=name+'-enabled';enable.checked=!!settings.enabled;toggle.append(enable,document.createTextNode('Подключить сервис'));panel.append(toggle);
  const fields=document.createElement('div');fields.className='fields';fields.hidden=!enable.checked;enable.addEventListener('change',()=>{fields.hidden=!enable.checked;});
  for(const [key,label,type,fallback] of schema.fields){const wrap=document.createElement('label');wrap.textContent=label;const input=document.createElement('input');input.type=type;input.id=name+'-'+key;input.autocomplete=type==='password'?'new-password':'off';input.spellcheck=false;const value=settings[key]??fallback;input.value=Array.isArray(value)?value.join(', '):value;wrap.append(input);if(type==='password'&&settings[key+'_set']){input.placeholder='Сохранён — оставьте пустым, чтобы не менять';const hint=document.createElement('span');hint.className='hint';hint.textContent='Секрет сохранён на сервере и не передаётся в браузер.';wrap.append(hint);}fields.append(wrap);}
  panel.append(fields);$('panels').append(panel);
 }
 $('destination').textContent='Каталог: '+state.output;
 $('command').textContent='docker compose -f <ваш compose.yaml> -f '+state.output+'/compose.services.json config --quiet\n'+'docker compose -f <ваш compose.yaml> -f '+state.output+'/compose.services.json up -d '+state.services.join(' ');
 $('form').hidden=false;
}
function collect(){const config={version:1,project:state.config.project,auth:$('auth').value};for(const name of state.project.supports){config[name]={enabled:$(name+'-enabled').checked};for(const [key,,type] of state.schema[name].fields){const value=$(name+'-'+key).value;config[name][key]=key==='urls'?value.split(',').map(x=>x.trim()).filter(Boolean):type==='number'?Number(value):type==='password'?value:value.trim();}}return config;}
async function action(path){$('check').disabled=$('save').disabled=true;status(path==='/check'?'Проверяем соединения…':'Сохраняем…');try{const data=await api(path,collect());if(data.config){state.config=data.config;draw();}if(data.results){$('results').replaceChildren();for(const r of data.results){const row=document.createElement('div');row.className='result'+(r.ok?'':' failed');row.textContent=(r.ok?'✓ ':'✕ ')+state.schema[r.service].title+': '+r.detail;$('results').append(row);}status(data.results.length?'Проверка завершена. Результаты ниже.':'Нет включённых сервисов.');}else status(data.message);}catch(e){status(e.message);}finally{$('check').disabled=$('save').disabled=false;}}
$('form').addEventListener('submit',e=>{e.preventDefault();action('/save');});$('check').addEventListener('click',()=>action('/check'));
$('stop').addEventListener('click',async()=>{try{await api('/stop',{});$('form').hidden=true;$('stop').disabled=true;status('Мастер закрыт. Теперь можно закрыть эту вкладку.');}catch(e){status(e.message);}});
if(!token){status('Откройте полную ссылку из терминала, включая символ # и код доступа. После обновления страницы откройте её заново.');}else api('/api').then(data=>{state=data;draw();}).catch(e=>status(e.message));
