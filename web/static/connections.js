'use strict';
// Remote data is kept only in the current view, never in localStorage.
const Connections = {
  names: {socialnet:'SocialNet', messenger:'Mango Messenger'}, cleanups: [],
  stop() { this.cleanups.splice(0).forEach(fn => fn()); },
  path(p, suffix='') { return '/api/connections/'+encodeURIComponent(p)+suffix; },
  tabs(active) {return h('nav',{class:'connection-tabs','aria-label':'Источник чатов'},h('a',{class:'btn'+(!active?' primary':''),href:'#/talk'},'CloudBox'),...Object.entries(this.names).map(([id,name])=>h('a',{class:'btn'+(active===id?' primary':''),href:'#/talk-external/'+id},name)));},
  async connect(p,chats) {const data=await api('POST',this.path(p,'/start'),{chats});location.assign(data.authorization_url);},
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
        const connect=h('button',{class:'btn',disabled:!p.configured,onclick:async()=>{connect.disabled=true;try{await this.connect(p.provider,chats.checked);}catch(e){status.textContent=e.message;connect.disabled=false;}}},p.connected?'Изменить доступ':'Подключить');
        const card=h('div',{class:'connection-provider'},h('h3',null,this.names[p.provider]),h('p',{class:'hint'},p.connected?p.account:p.configured?'Аккаунт ещё не подключён':'Администратор ещё не настроил интеграцию'),h('label',{class:'connection-choice'},chats,'Также подключить чаты и отправку сообщений'),h('div',{class:'connection-tools'},connect));
        if(p.connected)card.append(h('button',{class:'btn','data-source':p.provider,onclick:()=>select(p.provider)},'Показать контакты'),h('a',{class:'btn',hidden:!p.chats,href:'#/talk-external/'+p.provider},'Открыть чаты'),h('button',{class:'btn danger',onclick:async()=>{
          if(!await confirmDialog('Отключить '+this.names[p.provider]+'?','Контакты и чаты этого сервиса больше не будут доступны в CloudBox. Локальные контакты сохранятся.'))return;
          try{const result=await api('DELETE',this.path(p.provider));this.stop();await viewContacts();if(!result.remote_revoked)toast('В CloudBox доступ закрыт. Для отзыва на стороне сервиса откройте его настройки подключений.');}catch(e){status.textContent=e.message;}
        }},'Отключить'));return card;
      }));
      const first=list.find(p=>p.connected);if(first)select(first.provider);else{status.textContent='Подключите аккаунт, чтобы увидеть контакты.';refresh.disabled=true;}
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
