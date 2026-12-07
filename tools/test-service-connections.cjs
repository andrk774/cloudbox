// Run: NODE_PATH=<Playwright node_modules> node tools/test-service-connections.cjs <artifact-directory>
const {chromium}=require('playwright');
const fs=require('fs'),path=require('path'),assert=require('node:assert/strict');
const base=path.resolve(__dirname,'../web/static'),out=process.argv[2];
(async()=>{
 const browser=await chromium.launch({channel:'chrome',headless:true});
 try{
  for(const width of [1280,390]){
   const page=await browser.newPage({viewport:{width,height:900}}),errors=[];page.on('pageerror',e=>errors.push(e.message));
   await page.route('http://127.0.0.1:15480/**',route=>route.fulfill({contentType:'text/html',body:'<!doctype html><html><body></body></html>'}));
   await page.goto('http://127.0.0.1:15480/');
   await page.setContent('<html lang="ru"><body><main class="content" id="content"></main></body></html>');
   await page.addStyleTag({content:fs.readFileSync(path.join(base,'app.css'),'utf8')+fs.readFileSync(path.join(base,'connections.css'),'utf8')});
   const app=fs.readFileSync(path.join(base,'app.js'),'utf8');await page.addScriptTag({content:app.slice(0,app.indexOf('class ApiError'))});
   await page.addScriptTag({content:`
    const els={content:document.getElementById('content')};const Talk={view:null};
    const setCrumbs=()=>{},toast=()=>{},confirmDialog=async()=>true,fmtDate=x=>x;
    const avatarOf=name=>h('div',{class:'avatar'},name.slice(0,1));
    window.sent=[];window.failSend=true;window.extraMessage=false;
    window.serviceList=[{provider:'socialnet',configured:true,connected:true,chats:true,account:'Alice Social'},{provider:'messenger',configured:true,connected:true,chats:true,account:'Alice Messenger'}];
    class FakeEvents {constructor(){this.listeners={};window.events=this;}addEventListener(n,f){this.listeners[n]=f;}close(){this.closed=true;}}
    window.EventSource=FakeEvents;
    async function api(method,url,body){
     if(url==='/api/contacts')return [{id:1,name:'Local friend',org:'',emails:['local@example.test'],phones:[]}];
     if(url==='/api/pim')return {};if(url==='/api/calendars')return [];
     if(url==='/api/connections')return window.serviceList;
     if(url.endsWith('/contacts'))return {items:[{id:'9',name:url.includes('socialnet')?'Social friend':'Messenger friend',emails:[],phones:[]}],next:''};
     if(url.endsWith('/chats'))return {items:[{id:'1',title:'Test chat',unread:0}],next:''};
     if(url.endsWith('/messages')){
      if(method==='POST'){window.sent.push({...body});if(window.failSend){window.failSend=false;throw new Error('Connection lost');}return {ok:true};}
      return {items:[{id:'1',text:window.extraMessage?'Updated incoming message':'Hello',at:'2026-12-01T10:00:00Z',mine:false,sender:'Test friend'}],next:''};
     }
     throw new Error('Unexpected endpoint '+url);
    }
   `});
   await page.addScriptTag({path:path.join(base,'views.js')});await page.addScriptTag({path:path.join(base,'connections.js')});
   await page.evaluate(()=>viewContacts());
   await page.getByText('Social friend',{exact:true}).waitFor();assert.equal(await page.getByText('Local friend',{exact:true}).count(),1);
   await page.getByRole('button',{name:'Показать контакты',exact:true}).nth(1).click();await page.getByText('Messenger friend',{exact:true}).waitFor();assert.equal(await page.getByText('Social friend',{exact:true}).count(),0);
   await page.getByRole('searchbox',{name:'Поиск подключённых контактов'}).fill('missing');await page.getByText('Ничего не найдено.',{exact:true}).waitFor();
   await page.getByRole('searchbox',{name:'Поиск подключённых контактов'}).fill('');
   assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth>innerWidth),false);
   if(out){fs.mkdirSync(out,{recursive:true});await page.screenshot({path:path.join(out,'contacts-'+width+'.png'),fullPage:true});}
   await page.evaluate(async()=>{Connections.stop();await Connections.viewChat('socialnet','1');});await page.getByText('Hello',{exact:true}).waitFor();
   await page.getByRole('textbox',{name:'Текст сообщения'}).fill('Test reply');await page.getByRole('button',{name:'Отправить',exact:true}).click();
   await page.getByText(/Connection lost/).waitFor();assert.equal(await page.getByRole('textbox',{name:'Текст сообщения'}).inputValue(),'Test reply');
   await page.getByRole('button',{name:'Отправить',exact:true}).click();await page.waitForFunction(()=>window.sent.length===2);
   const sent=await page.evaluate(()=>window.sent);assert.equal(sent[0].request_id,sent[1].request_id);
   await page.evaluate(()=>{window.extraMessage=true;window.events.listeners.change();});await page.getByText('Updated incoming message',{exact:true}).waitFor();
   if(out)await page.screenshot({path:path.join(out,'chat-'+width+'.png'),fullPage:true});
   await page.evaluate(()=>Connections.stop());assert.equal(await page.evaluate(()=>window.events.closed),true);assert.deepEqual(errors,[]);
   await page.close();console.log('PASS contacts/chat UI '+width+'px: source separation, local preservation, search, retry ID, live refresh, cleanup');
  }
 }finally{await browser.close();}
})().catch(e=>{console.error(e);process.exitCode=1});
