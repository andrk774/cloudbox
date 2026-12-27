// Local UI test with synthetic records. No API request leaves Playwright.
const {chromium}=require('playwright');
const fs=require('node:fs'),path=require('node:path'),assert=require('node:assert/strict');
const base=path.resolve(__dirname,'../web/static'), out=process.argv[2];
const host=process.env.CB_COMPAT_WEB;
const fixture='http://127.0.0.1:15480';
const node={id:'ab989f8f-b315-46dc-82c7-fe62e955c8fb',name:'Смета.txt',size:100,version_id:'v1',mime:'text/plain'};
const other={...node,id:'53f3f678-f0cc-4d1b-b8c8-cf124cc01d4a',owner:'Автор',can_write:false,snippet:'Часть документа'};
const folder={id:'cff3dea9-b1ad-48a0-8579-28c43c38b3e0',name:'Фотографии',is_dir:true};
const chat={id:'8122450d-9903-4c30-b931-55a969e47028',title:'Команда'};
async function scenario(browser,width){
 const page=await browser.newPage({viewport:{width,height:860},serviceWorkers:'block'}),errors=[],sent=[],uploads=[],questions=[];
 page.setDefaultTimeout(4500);
 page.on('pageerror',e=>errors.push(e.message));
 let revoked=false,retry=true;
 await page.route('**/*', async r=>{
   const req=r.request(),url=new URL(req.url()),p=url.pathname.replace(/^\/api\/access\/files\//,'/api/files/');
   const json=(object,status=200)=>r.fulfill({status,json:object});
   if(url.origin!==fixture) {errors.push(p);return r.abort();}
   if(!p.startsWith('/api/')){
     const file=path.join(host&&!['/connections.js','/talk.js'].includes(p)
         ? (['/app.js','/app.css','/views.js','/workspace.js','/share.js'].includes(p)?path.resolve(base,'../compat'):host)
         : base,p==='/'?'index.html':p);
     if(!fs.existsSync(file))return r.fulfill({status:404});
     if(p==='/app.js')return r.fulfill({contentType:'text/javascript',body:fs.readFileSync(file,'utf8').replace('Talk.start();','')});
     return r.fulfill({path:file});
   }
   if(host&&p==='/api/duplicates/summary')return json({count:0});
   if(p==='/api/auth/status')return json({logged_in:true});
   if(p==='/api/me')return json({user:{username:'Tester'},unread:0,talk_unread:0});
   if(p==='/api/tags'||p==='/api/gallery')return json([]);
   if(p==='/api/files')return json({items:[node,folder],breadcrumbs:[],can_write:true});
   if(p==='/api/files/'+node.id)return json(node);
   if(p==='/api/connections/messenger/chats/'+chat.id+'/messages'){questions.push(req.postDataJSON());return json({ok:true});}
   if(p==='/api/files/'+node.id+'/access')return json({owner:true,user_shares:[{target_name:'Тестовый получатель',expires_at:'2099-01-02T15:10:00Z'}],inherited:[{target_name:'Планирование',group_id:2,can_write:true}],links:[],audience_revision:'rev'});
   if(p==='/api/files/'+folder.id+'/access')return json({owner:true,user_shares:[{target_name:'Друзья',group_id:2}],links:[]});
   if(p==='/api/files/upload'){uploads.push(url.search);return json({ok:true});}
   if(p==='/api/files/'+other.id)return revoked?json({error:'нет доступа'},404):json(other);
   if(p==='/api/files/'+other.id+'/content')return r.fulfill({contentType:'text/plain',body:'Документ для просмотра'});
   if(p==='/api/search')return json(url.searchParams.get('scope')==='shared'?(revoked?[]:[other]):[node]);
   if(p==='/api/connections')return json([{provider:'messenger',connected:true,chats:true,contacts:false,account:'Тест'}]);
   if(p==='/api/connections/messenger/chats')return json({items:[chat,{title:'Приватный',protected:true,id:'hidden'}],generation:'gen'});
   if(p==='/api/connections/messenger/chats/'+chat.id+'/files'){
     sent.push(req.postDataJSON());
     if(retry){retry=false;return json({error:'Ошибка связи'},502);}
     return json({ok:true});
   }
   errors.push('unexpected '+p);
   return json({},404);
 });
 const btn=name=>page.getByRole('button',{name,exact:true});
 const go=hash=>page.evaluate(h=>{location.hash=h;},hash);
 const snap=async key=>{
   assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth>innerWidth),false);
   if(out){fs.mkdirSync(out,{recursive:true});await page.screenshot({path:path.join(out,key+'-'+width+'.png')});}
 };
 try{
   await page.goto(fixture+'/');
   const search=page.locator('.file-search input');
   await search.fill('Смета');
   await search.press('Enter');
   await page.waitForURL(/#\/search\/[^?]+$/);
   await page.getByLabel('Область поиска').selectOption('shared');
   await page.getByText('Часть документа').waitFor();
   await snap('shared');
   assert(new URL(page.url()).hash.endsWith('scope=shared'));
   revoked=true;
   await page.evaluate(()=>window.dispatchEvent(new Event('focus')));
   await page.getByText(/Ничего не найдено/).waitFor();
   assert.equal(await page.getByText('Часть документа').count(),0);
   revoked=false;
   await go('#/file-id/'+other.id);
   await page.getByText('Документ для просмотра').waitFor();
   revoked=true;
   await page.evaluate(()=>window.dispatchEvent(new Event('focus')));
   await page.locator('.preview').waitFor({state:'detached'});
   await page.locator('table.files').waitFor({state:'detached'});
   if(out) await page.locator('#toasts .err').first().waitFor({state:'detached',timeout:8000});
   const openSend=async()=>{
     await page.locator('tr').filter({hasText:node.name}).getByTitle('Ещё',{exact:true}).click();
     await page.locator('.ctx').getByText('Поделиться').click();
     await btn('В Mango Messenger').click();
     await page.getByLabel('Беседа',{exact:true}).selectOption(chat.id);
     assert.equal(await page.getByText('Приватный').count(),0);
   };
   await go('#/files');
   await openSend();
   await btn('Продолжить').click();
   await page.locator('.overlay').last().getByText(/Тестовый получатель · только просмотр · до/).waitFor();
   const review=await page.locator('.overlay').last().innerText();
   assert.match(review,/Планирование · просмотр и изменение · без срока, до отзыва · через папку/);
   assert.match(review,/участники беседы «Команда/);
   await snap('link-review');
   await btn('Отмена').click();
   assert.equal(sent.length,0);
   await btn('Продолжить').click();
   await btn('Отправить ссылку').click();
   await page.getByText('Ошибка связи').waitFor();
   await btn('Продолжить').click();
   await btn('Отправить ссылку').click();
   await page.locator('.overlay').waitFor({state:'detached'});
   assert.equal(sent.length,2);
   assert.equal(sent[0].request_id,sent[1].request_id);
   assert.equal(sent[1].mode,'link');
   assert.equal(sent[1].audience_revision,'rev');
   await openSend();
   await page.getByLabel('Способ передачи').selectOption('copy');
   await snap('copy');
   await btn('Продолжить').click();
   await page.locator('.overlay').last().getByText(/не ограничивает срок хранения копии/).waitFor();
   await snap('copy-review');
   await btn('Отправить копию').click();
   await page.locator('.overlay').waitFor({state:'detached'});
   assert.equal(sent[2].mode,'copy');
   assert(sent.every(p=>p.confirmed&&p.version_id==='v1'&&p.generation==='gen'));
   await go('#/gallery');
   await btn('Добавить фото или видео').click();
   await page.getByLabel('Альбом',{exact:true}).selectOption(folder.id);
   await page.getByText(/группа Друзья/).waitFor();
   await page.getByLabel('Фото или видео',{exact:true}).setInputFiles({name:'a.jpg',mimeType:'image/jpeg',buffer:Buffer.from('fixture')});
   await snap('album');
   await btn('Добавить в альбом').click();
   await page.locator('.overlay').last().getByRole('button',{name:'Отмена'}).click();
   assert.equal(uploads.length,0);
   await btn('Добавить в альбом').click();
   await page.locator('.overlay').last().getByRole('button',{name:'Загрузить'}).click();
   await page.locator('.overlay').waitFor({state:'detached'});
   assert.equal(uploads.length,1);assert(uploads[0].includes(folder.id));
   await go('#/help/CB-102');
   await btn('Задать вопрос в Messenger').click();
   await page.getByLabel('Получатель',{exact:true}).selectOption(chat.id);
   await page.getByLabel('Вопрос',{exact:true}).fill('Как отозвать доступ?');
   await page.getByLabel('Ссылка на файл',{exact:true}).fill('https://other.test/#/file-id/'+node.id);
   await btn('Проверить обращение').click();
   await page.getByText(/Нужна внутренняя/).waitFor();
   assert.equal(questions.length,0);
   await page.getByLabel('Ссылка на файл',{exact:true}).fill(fixture+'/#/file-id/'+node.id);
   await btn('Проверить обращение').click();
   await btn('Отмена').click();
   assert.equal(questions.length,0);
   await btn('Проверить обращение').click();
   await btn('Отправить вопрос').click();
   await page.locator('.overlay').waitFor({state:'detached'});
   assert.equal(questions.length,1);
   assert(questions[0].text.includes('CB-102')&&questions[0].text.includes(node.id));
   assert.deepEqual(errors,[]);
   console.log('PASS '+width+'px: scoped search, revocation, authenticated preview, confirmations, retry, copy, album audience and support');
 }catch(err){console.error(errors,await page.locator('body').innerText());throw err;}
 finally{await page.close();}
}
(async()=>{
  const browser=await chromium.launch({channel:'chrome',headless:true});
  try{for (const width of [1280,390])await scenario(browser,width);}
  finally{await browser.close();}
})().catch(e=>{console.error(e);process.exitCode=1});
