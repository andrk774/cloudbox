'use strict';
async function detAI(n,pane){
 const full=await api('GET','/api/files/'+n.id),result=h('div',{'aria-live':'polite'});
 const consent=h('input',{type:'checkbox',autocomplete:'off'});
 const button=h('button',{class:'btn primary',disabled:true},'Кратко пересказать');let busy=false;
 consent.onchange=()=>{button.disabled=busy||!consent.checked;};
 pane.replaceChildren(h('p',{class:'hint'},'Пересказ доступен владельцу файла. Ответ может содержать ошибки.'),
  h('label',{class:'check'},consent,'Разрешаю передать текст выбранной версии провайдеру ИИ для одного пересказа.'),button,result);
 button.onclick=async()=>{if(busy||!consent.checked)return;busy=true;consent.disabled=button.disabled=true;result.textContent='Готовим пересказ…';
  try{const x=await api('POST','/api/files/'+n.id+'/ai/summary',{version_id:full.version_id,request_id:crypto.randomUUID(),consent:consent.checked});
   result.replaceChildren(h('p',{style:'white-space:pre-wrap;overflow-wrap:anywhere'},x.text),h('a',{href:x.source.url,target:'_blank',rel:'noopener'},'Источник: '+x.source.name),h('p',{class:'hint'},'Версия: '+x.source.version_id),x.partial?h('p',{class:'hint'},'Пересказ основан на ограниченном извлечённом фрагменте. Полнота документа не подтверждена.'):h('p',{class:'hint'},'Обработано символов: '+x.characters));
  }catch(e){result.textContent=e.message;}finally{busy=false;consent.checked=false;consent.disabled=false;button.disabled=true;}
 };
}
async function aiSettingsCard(){
 const card=h('section',{class:'card'},h('h2',null,'ИИ · подключение'));
 try{
 const d=await api('GET','/api/admin/ai'),s=d.settings,form=h('form'),status=h('p',{'aria-live':'polite'});
 const select=(name,label,options,value)=>{const el=h('select',{name},...options.map(([v,t])=>h('option',{value:v},t)));el.value=value;form.append(h('label',null,label,el));return el;};
 const input=(name,label,value,type='text')=>{const el=h('input',{name,type,value});form.append(h('label',null,label,el));return el;};
 const mode=select('mode','Режим',[['off','Выключено'],['direct','Прямое подключение'],['gateway','Через Mango AI']],s.mode||(s.enabled?'direct':'off'));
 const provider=select('provider','Провайдер',[['openai','OpenAI'],['yandex','Yandex AI Studio']],s.provider);
 const model=input('model','Текстовая модель',s.model);model.maxLength=256;
 const secret=input('key',d.key_set?'Ключ сохранён · пустое поле сохраняет ключ':'Серверный API-ключ','','password');secret.autocomplete='new-password';
 const clear=h('input',{type:'checkbox'});form.append(h('label',null,clear,' Удалить ключ'));
 const all=h('input',{type:'checkbox',checked:s.all_users});form.append(h('label',null,all,' Разрешить всем пользователям'));
 const budget=input('budget','Месячный резерв, USD',s.monthly_microusd/1e6,'number');budget.min='0.01';budget.max='1000';budget.step='0.01';
 const reserve=input('reserve','Резерв одного запроса, USD',s.request_microusd/1e6,'number');reserve.min='0.000001';reserve.step='0.000001';
 const calls=input('calls','Запросов на пользователя в месяц',s.user_monthly_calls,'number');calls.min='1';calls.max='10000';
 const save=h('button',{class:'btn primary',type:'submit'},'Сохранить'),test=h('button',{class:'btn',type:'button'},'Проверить текст · возможен расход');
 const wizard=document.createElement('fieldset'),heading=document.createElement('legend'),summary=document.createElement('p');
 heading.textContent='Быстрая настройка';summary.setAttribute('role','status');wizard.append(heading);
 for(const [id,label] of [['off','Локально'],['direct','Свой провайдер'],['gateway','Mango AI']]){
  const choose=document.createElement('button');choose.type='button';choose.textContent=label;
  choose.onclick=()=>{mode.value=id;mode.dispatchEvent(new Event('change',{bubbles:true}));if(id!=='off')model.focus();};wizard.append(choose);
 }
 const checkSetup=()=>{
  const local='Сравнение версий работает без подключения к ИИ.';
  const missing=[];
  if(!model.value.trim())missing.push('модель');
  if(clear.checked||(!d.key_set&&!secret.value))missing.push('ключ');
  if(!(Number(reserve.value)>0&&Number(budget.value)>=Number(reserve.value)))missing.push('бюджет');
  summary.textContent=local+' '+(mode.value==='off'?'Генерация отключена.':(mode.value==='gateway'?'Mango AI требует настроенного шлюза. ':'Прямое подключение. ')+(missing.length?'Укажите: '+missing.join(', '):'Поля заполнены. После сохранения проверьте подключение кнопкой теста.'));
 };
 const duplicates=h('input',{type:'checkbox',checked:!s.disable_duplicates});
 const compare=h('input',{type:'checkbox',checked:!s.disable_comparison});
 wizard.append(h('label',null,duplicates,' Разрешить поиск копий файлов'),h('label',null,compare,' Разрешить локальное сравнение версий'),summary);form.prepend(wizard);form.addEventListener('input',checkSetup);form.addEventListener('change',checkSetup);checkSetup();
 let busy=false;async function run(fn){if(busy)return;busy=true;save.disabled=test.disabled=true;status.textContent='';try{await fn();}catch(e){status.textContent=e.message;}finally{busy=false;save.disabled=test.disabled=false;}}
 form.onsubmit=e=>{e.preventDefault();run(async()=>{const body={settings:{...s,disable_duplicates:!duplicates.checked,disable_comparison:!compare.checked,mode:mode.value,enabled:mode.value!=='off',provider:provider.value,model:model.value,all_users:all.checked,monthly_microusd:Math.round(+budget.value*1e6),request_microusd:Math.round(+reserve.value*1e6),user_monthly_calls:+calls.value}};if(clear.checked||secret.value)body.key=clear.checked?'':secret.value;await api('PUT','/api/admin/ai',body);d.key_set=!clear.checked&&!!(secret.value||d.key_set);secret.value='';clear.checked=false;checkSetup();status.textContent='Настройки сохранены. Генерация не запускалась.';});};
 test.onclick=()=>run(async()=>{status.textContent=(await api('POST','/api/admin/ai/test',{})).message;});
 form.append(h('p',{class:'hint'},'Резерв — ограничение попыток, а не счёт провайдера. Ошибки также учитываются. Mango AI подключается через CB_AI_GATEWAY_URL на сервере и отдельный ключ приложения. В этом разделе проверяется только текст. Изображения, OCR и речь не включаются автоматически.'),save,test,status);card.append(form);
 }catch(e){card.append(h('p',{class:'error'},e.message));}
 return card;
}
