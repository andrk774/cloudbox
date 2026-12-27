'use strict';
// Remote data is kept only in the current view, never in localStorage.
const Connections = {
  names: {socialnet:'SocialNet', messenger:'Mango Messenger'}, cleanups: [],
  stop() { this.cleanups.splice(0).forEach(fn => fn()); },
  path(p, suffix='') { return '/api/connections/'+encodeURIComponent(p)+suffix; },
  tabs(active) {return h('nav',{class:'connection-tabs','aria-label':'Источник чатов'},h('a',{class:'btn'+(!active?' primary':''),href:'#/talk'},'CloudBox'),...Object.entries(this.names).map(([id,name])=>h('a',{class:'btn'+(active===id?' primary':''),href:'#/talk-external/'+id},name)));},
  async connect(p,chats,contacts) {
    if (!contacts && !chats) throw new Error('Выберите хотя бы одно разрешение.');
    const data=await api('POST',this.path(p,'/start'),{chats,contacts});
    location.assign(data.authorization_url);
  },
  grantLabel(e, inherited=false) {
    const who=(e.group_id?'группа ':'')+e.target_name;
    const rights=e.can_write?'просмотр и изменение':'только просмотр';
    return who+' · '+rights+' · '+this.until(e.expires_at)+(inherited?' · через папку':'');
  },
  until(value) {
    return value?'до '+new Date(value).toLocaleString('ru-RU',{dateStyle:'short',timeStyle:'medium'})+' по местному времени':'без срока, до отзыва';
  },
  // A chat and a CloudBox grant are different audiences. Never infer
  // a recipient's CloudBox identity from a Messenger display name.
  async reviewLink(id) {
    const info=await api('GET','/api/files/'+encodeURIComponent(id)+'/access');
    if (!info.owner || !info.audience_revision) throw new Error('Не удалось проверить права. Обновите окно доступа.');
    const grants=[...info.user_shares.map(e=>this.grantLabel(e)),
      ...(info.inherited||[]).map(e=>this.grantLabel(e,true))];
    const audience=grants.length?'Доступ в CloudBox, кроме вас\n'+grants.map(g=>'• '+g).join('\n'):
      'Сейчас открыть файл по этой ссылке можете только вы.';
    return {revision:info.audience_revision, text:audience+
      '\nСсылка не даёт новых прав. Она работает, пока действует хотя бы одно разрешение. Отдельная копия в чате не создаётся. Уже скачанные файлы останутся у получателей.'};
  },
  async sendFile(n) {
    const body=h('div',null,h('p',{role:'status'},'Проверяем подключение…'));
    const dialog=modal({title:'Передать в Mango Messenger',body});
    const connected=(await api('GET','/api/connections').catch(e=>{dialog.close();throw e;})).find(c=>c.provider==='messenger');
    if(!connected?.connected || !connected.chats) {
      body.replaceChildren(h('p',null,'Разрешите доступ к чатам Mango Messenger. Можно оставить контакты выключенными.'),
        h('a',{class:'btn',href:'#/contacts',onclick:dialog.close},'Настроить подключение'));
      return;
    }
    const data=await api('GET',this.path('messenger','/chats')).catch(e=>{dialog.close();throw e;});
    const choices=data.items.filter(c=>!c.protected);
    if (!choices.length) {body.replaceChildren('Нет доступных обычных бесед.');return;}
    const chat=h('select',{'aria-label':'Беседа'},h('option',{value:''},'Выберите беседу'),
      choices.map(c=>h('option',{value:c.id},(c.title||'Чат')+' · '+c.id.slice(0,8))));
    const supported=/\.(jpe?g|png|gif|webp|heic|mp4|webm|mp3|m4a|ogg|aac|pdf|zip|docx|xlsx|pptx|txt|md|csv)$/i.test(n.name);
    const allowCopy=supported && n.size>0 && n.size<=10*1024*1024;
    const mode=h('select',{'aria-label':'Способ передачи'},
      h('option',{value:'link'},'Внутренняя ссылка'),
      h('option',{value:'copy',disabled:!allowCopy},'Отдельная копия'));
    const hint=h('p',{class:'hint'}),status=h('p',{role:'status'});
    const send=h('button',{class:'btn primary',disabled:true},'Продолжить');
    let ticket=null;
    const update=()=>{
      hint.textContent=mode.value==='link' ?
        'Ссылка не выдаёт прав. Для открытия нужен доступ в CloudBox. Его можно отозвать в настройках файла.' :
        'В чат попадёт независимая копия с именем файла. Отзыв доступа в CloudBox её не удалит.';
      status.textContent='';
      send.disabled=!chat.value;
    };
    chat.onchange=mode.onchange=update;update();
    send.onclick=async()=>{
      if (!chat.value || send.disabled) return;
      const key=chat.value+'/'+mode.value;
      if (ticket?.key!==key) ticket={key,id:crypto.randomUUID()};
      send.disabled=chat.disabled=mode.disabled=true;
      try {
        const link=mode.value==='link'?await this.reviewLink(n.id):null;
        if (!body.isConnected) return;
        const text='«'+n.name+'»\nПолучатели сообщения — участники беседы «'+chat.selectedOptions[0].textContent+'».\n\n'+
          (link?link.text:'Участники смогут открыть и скачать отдельную копию. Права на оригинал не изменятся. CloudBox не ограничивает срок хранения копии в беседе. Отзыв доступа и удаление оригинала её не удалят.');
        if (!await confirmDialog('Подтвердите передачу',text,mode.value==='copy'?'Отправить копию':'Отправить ссылку',false) || !body.isConnected) return;
        await api('POST',this.path('messenger','/chats/'+encodeURIComponent(chat.value)+'/files'),
          {node_id:n.id,version_id:n.version_id,name:n.name,mode:mode.value,audience_revision:link?.revision,confirmed:true,request_id:ticket.id,generation:data.generation});
        dialog.close();
        toast(mode.value==='copy'?'Копия отправлена':'Ссылка отправлена');
      } catch(e) { status.textContent=e.message; }
      finally { send.disabled=chat.disabled=mode.disabled=false; }
    };
    body.replaceChildren(h('p',null,h('strong',null,n.name),' · '+fmtSize(n.size)),
      h('p',{class:'hint'},'Аккаунт · '+connected.account+' · обычные беседы'),
      h('label',null,'Беседа',chat),h('label',null,'Способ передачи',mode),
      !allowCopy?h('p',{class:'hint'},supported?'Для копии нужен непустой файл до 10 МиБ.':'Этот формат можно отправить только ссылкой.') : '',hint,status,send);
  },
  help(code='CB-101') {
    const topics=new Map([
      ['CB-101',['Как найти общий документ','Выберите «Доступные мне» в строке поиска. Укажите часть имени или текста. В списке будут только доступные вам документы. Если документ пропал, попросите владельца проверить доступ к файлу или его папке.']],
      ['CB-102',['Внутренняя ссылка и отдельная копия','Откройте «Поделиться» у своего файла, затем «В Mango Messenger». Внутреннюю ссылку сможет открыть только пользователь с доступом. Владелец может отозвать разрешение в том же окне. Копия останется в беседе независимо от оригинала.']],
      ['CB-103',['Как выбрать аудиторию альбома','В галерее нажмите «Добавить фото или видео». Новый альбом виден только вам. При выборе существующей папки проверьте получателей и наличие публичных ссылок до подтверждения.']]
    ]);
    if(!topics.has(code)){location.hash='#/help/CB-101';return;}
    const [title,text]=topics.get(code);
    const article=new URL('/#/help/'+code,location.origin).href;
    setCrumbs([{label:'Помощь'},{label:code}]);
    els.content.replaceChildren(h('section',{class:'card'},
      h('nav',{class:'connection-tools','aria-label':'Статьи'},Array.from(topics,([id,[t]])=>
        h('a',{href:'#/help/'+id,class:'btn'+(id===code?' primary':''),title:t},id))),
      h('h2',null,title),h('p',null,text),
      h('div',{class:'connection-tools'},
        h('button',{class:'btn',onclick:()=>copyText(article)},'Скопировать ссылку на статью'),
        h('button',{class:'btn primary',onclick:()=>this.ask(code,article).catch(report)},'Задать вопрос в Messenger'))));
  },
  async ask(code,article) {
    const current=(await api('GET','/api/connections')).find(c=>c.provider==='messenger');
    if(!current?.connected || !current.chats) {
      const setup=modal({title:'Обращение · '+code,body:h('a',{href:'#/contacts',class:'btn',
        onclick:()=>setup.close()},'Подключить чаты Mango Messenger')});
      return;
    }
    const page=await api('GET',this.path('messenger','/chats'));
    if (state.view!=='help') return;
    const recipient=h('select',{'aria-label':'Получатель'},h('option',{value:''},'Выберите беседу'),
      page.items.filter(c=>!c.protected).map(c=>h('option',{value:c.id},(c.title||'Чат')+' · '+c.id.slice(0,8))));
    const question=h('textarea',{rows:4,maxlength:3000,'aria-label':'Вопрос'});
    const attachment=h('input',{type:'text',placeholder:'Внутренняя ссылка на файл','aria-label':'Ссылка на файл'});
    const send=h('button',{class:'btn primary'},'Проверить обращение');
    const error=h('p',{role:'status'});
    const dialog=modal({title:'Обращение · '+code, body:h('div',null,
      h('p',{class:'hint'},'Выберите беседу со службой поддержки. Вопрос увидят все её участники.'),
      h('label',null,'Получатель',recipient), h('label',null,'Вопрос',question),
      h('label',null,'Файл по желанию',attachment),
      h('p',{class:'hint'},'Вставьте внутреннюю ссылку из окна «Поделиться». Права на файл сохранятся.'),
      error,send)});
    let ticket=null;
    send.onclick=async()=>{
      const chat=recipient.value, body=question.value.trim(), link=attachment.value.trim();
      if(!chat || !body) {error.textContent='Выберите беседу и введите вопрос.';return;}
      const prefix=location.origin+'/#/file-id/';
      const id=link.slice(prefix.length);
      if(link && (!link.startsWith(prefix)||!/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i.test(id))){
        error.textContent='Нужна внутренняя ссылка CloudBox на конкретный файл.';
        return;
      }
      const text=['Вопрос по статье '+code,article,body,link].filter(Boolean).join('\n');
      if(!ticket || ticket.chat!==chat || ticket.text!==text) ticket={chat,text,id:crypto.randomUUID()};
      send.disabled=recipient.disabled=attachment.disabled=question.disabled=true;
      try {
        let review='';
        if(link){
          const file=await api('GET','/api/files/'+id);
          if(file.e2e||file.is_dir||file.owner) throw new Error('Выберите собственный обычный файл.');
          review='\n\n'+(await this.reviewLink(id)).text;
        }
        if(!send.isConnected || !await confirmDialog('Отправить в «'+recipient.selectedOptions[0].textContent+'»?',text+review,'Отправить вопрос',false) || !send.isConnected) return;
        await api('POST', this.path('messenger','/chats/'+encodeURIComponent(chat)+'/messages'),
          {text,request_id:ticket.id,generation:page.generation});
        dialog.close();toast('Обращение отправлено');
      } catch(e){error.textContent=e.message;}
      finally {send.disabled=recipient.disabled=attachment.disabled=question.disabled=false;}
    };
  },
  async mountContacts(container) {
    const root=h('section',{class:'card connection-panel'},h('h2',null,'Контакты из ваших сервисов'));container.prepend(root);
    const providers=h('div',{class:'connection-providers'}),output=h('div'),status=h('p',{class:'hint',role:'status'});
    const search=h('input',{type:'search',placeholder:'Найти среди подключённых контактов…','aria-label':'Поиск подключённых контактов'});
    const more=h('button',{class:'btn',hidden:true},'Показать ещё'),refresh=h('button',{class:'btn'},'Обновить');
    root.append(h('p',{class:'hint'},'Друзья SocialNet и адресная книга Mango Messenger. Изменения отображаются при обновлении; контакты CloudBox остаются ниже.'),providers,h('div',{class:'connection-tools'},search,refresh),status,output,more);
    let active='',items=[],next='',busy=false,serial=0,stopped=false;
    this.cleanups.push(()=>{stopped=true;++serial;});const alive=()=>!stopped&&root.isConnected;
    const draw=()=>{
      const q=search.value.toLocaleLowerCase(),visible=items.filter(c=>[c.name,...c.emails,...c.phones].join(' ').toLocaleLowerCase().includes(q));
      output.replaceChildren(...visible.map(c=>h('article',{class:'contact connection-contact'},avatarOf(c.name,'direct'),h('div',{class:'grow'},h('strong',null,c.name||'Без имени'),h('div',{class:'sub'},this.names[active]),h('div',{class:'sub'},[...c.emails,...c.phones].join(' · '))),c.profile_url?h('a',{class:'btn',href:c.profile_url,target:'_blank',rel:'noopener noreferrer'},'Профиль'):null)));
      if(!visible.length)output.append(h('p',{class:'hint'},items.length?'Ничего не найдено.':'Контактов для отображения пока нет.'));
    };
    const load=async(append=false)=>{
      if(!active||busy||!alive())return;busy=true;const ticket=++serial;refresh.disabled=true;more.disabled=true;
      try {const page=await api('GET',this.path(active,'/contacts')+(append&&next?'?after='+encodeURIComponent(next):''));if(!alive()||ticket!==serial)return;
        items=append?Array.from(new Map([...items,...page.items].map(c=>[c.id,c])).values()):page.items;next=page.next;more.hidden=!next;draw();status.textContent='Обновлено '+new Date().toLocaleTimeString('ru-RU')+' · '+items.length+' контактов';
      }catch(e){if(alive()&&ticket===serial){items=[];next='';more.hidden=true;output.replaceChildren();status.textContent=e.message;}}
      finally{if(ticket===serial){busy=false;refresh.disabled=false;more.disabled=false;}}
    };
    const select=id=>{++serial;busy=false;active=id;items=[];next='';output.replaceChildren();more.hidden=true;providers.querySelectorAll('[data-source]').forEach(b=>b.classList.toggle('primary',b.dataset.source===id));load();};
    search.oninput=draw;refresh.onclick=()=>load();more.onclick=()=>load(true);
    try {const list=await api('GET','/api/connections');if(!alive())return;
      providers.replaceChildren(...list.map(p=>{
        const chats=h('input',{type:'checkbox',checked:p.chats});
        const contacts=h('input',{type:'checkbox',checked:p.provider==='socialnet'||p.contacts===true});
        const connect=h('button',{class:'btn',disabled:!p.configured,onclick:async()=>{connect.disabled=true;try{await this.connect(p.provider,chats.checked,contacts.checked);}catch(e){status.textContent=e.message;connect.disabled=false;}}},p.connected?'Изменить доступ':'Подключить');
        const card=h('div',{class:'connection-provider'},h('h3',null,this.names[p.provider]),h('p',{class:'hint'},p.connected?p.account:p.configured?'Аккаунт ещё не подключён':'Администратор ещё не настроил интеграцию'),p.provider==='messenger'?h('label',{class:'connection-choice'},contacts,'Контакты из адресной книги'):null,h('label',{class:'connection-choice'},chats,'Чаты и отправка сообщений'),h('div',{class:'connection-tools'},connect));
        if(p.connected)card.append(h('button',{class:'btn','data-source':p.provider,hidden:p.contacts===false,onclick:()=>select(p.provider)},'Показать контакты'),h('a',{class:'btn',hidden:!p.chats,href:'#/talk-external/'+p.provider},'Открыть чаты'),h('button',{class:'btn danger',onclick:async()=>{
          if(!await confirmDialog('Отключить '+this.names[p.provider]+'?','Контакты и чаты этого сервиса больше не будут доступны в CloudBox. Локальные контакты сохранятся.'))return;
          try{const result=await api('DELETE',this.path(p.provider));this.stop();await viewContacts();if(!result.remote_revoked)toast('В CloudBox доступ закрыт. Для отзыва на стороне сервиса откройте его настройки подключений.');}catch(e){status.textContent=e.message;}
        }},'Отключить'));return card;
      }));
      const first=list.find(p=>p.connected && p.contacts!==false);if(first)select(first.provider);else{status.textContent='Разрешите доступ к контактам, чтобы видеть их здесь.';refresh.disabled=true;}
    }catch(e){if(alive())status.textContent=e.message;}
    const onFocus=()=>{if(!document.hidden)load();};window.addEventListener('focus',onFocus);const timer=setInterval(onFocus,30000);
    this.cleanups.push(()=>{clearInterval(timer);window.removeEventListener('focus',onFocus);});
  },
  async viewChat(provider,id) {
    if(!this.names[provider]){location.hash='#/talk';return;}setCrumbs([{label:'Чат',href:'#/talk'},{label:this.names[provider]}]);Talk.view=null;
    const root=h('section',{class:'connection-chat'}),status=h('p',{class:'hint',role:'status'}),list=h('aside',{class:'connection-chat-list'}),pane=h('section',{class:'connection-chat-pane'});
    root.append(this.tabs(provider),h('a',{class:'btn',href:'#/contacts'},'Управление подключением'),status,h('div',{class:'connection-chat-layout'},list,pane));els.content.replaceChildren(root);
    let stopped=false,busy=false,pending=false,chats=[],chatNext='',messageNext='',messages=[],sending=false,request=null;
    const alive=()=>!stopped&&root.isConnected;this.cleanups.push(()=>{stopped=true;});
    const input=h('textarea',{rows:3,maxlength:4000,placeholder:'Сообщение…','aria-label':'Текст сообщения'}),send=h('button',{class:'btn primary',disabled:true},'Отправить');
    const box=h('div',{class:'connection-messages','aria-live':'polite'}),older=h('button',{class:'btn',hidden:true},'Предыдущие сообщения'),more=h('button',{class:'btn',hidden:true},'Ещё чаты');
    const renderChats=()=>list.replaceChildren(...chats.map(c=>h('a',{class:'connection-chat-row'+(c.id===id?' active':''),href:'#/talk-external/'+provider+'/'+encodeURIComponent(c.id)},h('strong',null,c.title||'Чат'),c.unread?h('span',{class:'badge'},c.unread):null)),more);
    const renderMessages=()=>{
      const stick=box.scrollHeight-box.scrollTop-box.clientHeight<100;messages.sort((a,b)=>a.at.localeCompare(b.at)||a.id.localeCompare(b.id,undefined,{numeric:true}));
      box.replaceChildren(...messages.map(m=>h('article',{class:'connection-message'+(m.mine?' mine':'')},h('small',null,m.mine?'Вы':m.sender),h('p',null,m.text||'Вложение'),m.unsupported?h('small',null,'Вложения и специальные сообщения доступны в исходном сервисе.'):null,h('time',null,fmtDate(m.at)))));if(stick)box.scrollTop=box.scrollHeight;
    };
    if(id)pane.append(h('h2',null,'Переписка'),older,box,h('p',{class:'hint'},'Текст отправляется через '+this.names[provider]+'. Вложения, звонки и зашифрованные сообщения открывайте в исходном приложении.'),input,send);else pane.append(h('p',{class:'empty'},'Выберите чат.'));
    const refresh=async()=>{
      if(!alive())return;if(busy){pending=true;return;}busy=true;
      try{const [page,history]=await Promise.all([api('GET',this.path(provider,'/chats')),id?api('GET',this.path(provider,'/chats/'+encodeURIComponent(id)+'/messages')):null]);if(!alive())return;
        chats=page.items;chatNext=page.next;more.hidden=!chatNext;renderChats();if(history){messages=history.items;messageNext=history.next;older.hidden=!messageNext;renderMessages();send.disabled=sending;}
        status.textContent='Подключено · '+this.names[provider]+(page.limit&&chats.length>=page.limit?' · Показаны последние '+page.limit+' чатов':'');
      }catch(e){if(alive()){send.disabled=true;messages=[];chats=[];box.replaceChildren();list.replaceChildren();status.textContent=e.message;}}
      finally{busy=false;if(pending){pending=false;setTimeout(refresh,200);}}
    };
    more.onclick=async()=>{more.disabled=true;try{const page=await api('GET',this.path(provider,'/chats')+'?before='+encodeURIComponent(chatNext));if(!alive())return;chats=Array.from(new Map([...chats,...page.items].map(c=>[c.id,c])).values());chatNext=page.next;more.hidden=!chatNext;renderChats();}catch(e){status.textContent=e.message;}finally{more.disabled=false;}};
    older.onclick=async()=>{older.disabled=true;try{const page=await api('GET',this.path(provider,'/chats/'+encodeURIComponent(id)+'/messages')+'?before='+encodeURIComponent(messageNext));if(!alive())return;messages=Array.from(new Map([...page.items,...messages].map(m=>[m.id,m])).values());messageNext=page.next;older.hidden=!messageNext;renderMessages();}catch(e){status.textContent=e.message;}finally{older.disabled=false;}};
    send.onclick=async()=>{const text=input.value.trim();if(!text||sending)return;if(!request||request.text!==text)request={text,request_id:crypto.randomUUID()};sending=true;send.disabled=true;input.disabled=true;
      try{await api('POST',this.path(provider,'/chats/'+encodeURIComponent(id)+'/messages'),request);if(!alive())return;input.value='';request=null;await refresh();}
      catch(e){if(alive())status.textContent=e.message+' Текст сохранён. Повторная отправка не создаст копию.';}
      finally{sending=false;input.disabled=false;if(alive())send.disabled=false;}
    };
    const connected=await api('GET','/api/connections');if(!alive())return;const current=connected.find(c=>c.provider===provider);
    if(!current?.connected||!current.chats){status.textContent='Для переписки подключите аккаунт и разрешите чаты во вкладке «Контакты».';return;}
    await refresh();if(!alive())return;
    const stream=new EventSource(this.path(provider,'/events'));let debounce;
    const queue=()=>{clearTimeout(debounce);debounce=setTimeout(refresh,200);};stream.addEventListener('change',queue);
    stream.onerror=()=>{if(alive()){status.textContent='Восстанавливаем соединение…';send.disabled=true;queue();}};
    const fallback=setInterval(()=>{if(!document.hidden)queue();},30000);window.addEventListener('focus',queue);
    this.cleanups.push(()=>{stream.close();clearTimeout(debounce);clearInterval(fallback);window.removeEventListener('focus',queue);});
  }
};
