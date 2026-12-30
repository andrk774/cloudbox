// CHROME=/path/to/chromium node --test scripts/file-ui.test.cjs
// All requests intercepted, including XHR. No accounts, files or external services needed.
const assert = require('node:assert/strict');
const { test, before, after } = require('node:test');
const { chromium } = require('playwright');
const path = require('node:path');
const fs = require('node:fs');
const site = 'https://cloud.test';
const folder = { id:'work', name:'Проект', is_dir:true };
const child = { id:'child', name:'Документы', is_dir:true };
const lock = { id:'locked', name:'Сейф', is_dir:true, e2e:true };
const file = { id:'f', name:'Текст.txt', size:256, mime:'text/plain' };
const photos = Array.from({ length:12 }, (_,i) => ({ id:'p'+i, name:'Фото '+i+'.jpg', size:1024,
  created_at:'2026-01-01T00:00:00Z', mime:'image/jpeg' }));
let browser;
before(async () => { browser = await chromium.launch({ executablePath: process.env.CHROME }); });
after(async () => browser.close());

async function fixture(t, width=1360, reducedMotion='no-preference') {
  const page = await browser.newPage({ viewport:{width,height:860}, reducedMotion, serviceWorkers:'block' });
  page.setDefaultTimeout(10000);
  const errors = [], writes = [];
  page.on('pageerror', error => errors.push(error.message));
  t.after(async () => { await page.close(); assert.deepEqual(errors, []); });
  const root = [folder,lock,file];
  await page.route('**/*', async route => {
    const request = route.request();
    const { origin, pathname, searchParams } = new URL(request.url());
    if (origin !== site) return route.abort();
    if (!pathname.startsWith('/api/')) {
      const name = pathname === '/' ? 'index.html' : pathname.slice(1);
      if (!/^[\w.-]+$|^vendor\/[\w.-]+$/.test(name)) return route.abort();
      const file = path.resolve(__dirname, '../web/static', name);
      return fs.existsSync(file) ? route.fulfill({path:file}) : route.abort();
    }
    let json = [];
    if (pathname === '/api/sync/tree') json = {entries:[]};
    if (request.method() !== 'GET') writes.push(pathname);
    if (pathname === '/api/auth/status') json = {logged_in:true};
    if (pathname === '/api/me') json = {user:{id:1,username:'demo'},max_upload_bytes:1024,webdav_url:site+'/dav'};
    if (pathname === '/api/files') {
      const id = searchParams.get('parent');
      const items = id === 'work' ? [child] : id ? [] : root;
      json = { items, breadcrumbs:id === 'child' ? [folder,child] : id ? [folder] : [], can_write:true };
    }
    if (pathname === '/api/files/locked') return route.fulfill({ status:403, json:{error:'Только чтение'} });
    if (pathname === '/api/files/f' && request.method() === 'DELETE') root.splice(root.indexOf(file),1);
    if (pathname === '/api/gallery') json = photos;
    if (pathname.endsWith('/thumb')) return route.fulfill({contentType:'image/svg+xml',
      body:'<svg xmlns="http://www.w3.org/2000/svg" width="64" height="64"><rect width="64" height="64" fill="#6984bc"/></svg>'});
    return route.fulfill({json});
  });
  await page.goto(site + '/#/files');
  await page.locator('.cw-main').waitFor();
  return {page,writes};
}

test('perimeter reflects bytes across two files, partial failure stays visible',async t => {
  const {page} = await fixture(t);
  await page.evaluate(() => {
    window.requests = [];
    window.XMLHttpRequest = class {
      upload = {};
      open() {}
      setRequestHeader() {}
      send(file) { this.file = file; requests.push(this); }
      progress(loaded) { this.upload.onprogress({lengthComputable:true,loaded,total:this.file.size}); }
      complete(status) { this.status = status; this.onload(); }
    };
  });
  await page.locator('input[type=file][multiple]').setInputFiles([100,300].map(n=>({
    name:n+'.txt', mimeType:'text/plain', buffer:Buffer.alloc(n)
  })));
  await page.evaluate(() => { requests[0].progress(100); requests[1].progress(100); });
  assert.equal(await page.locator('.upload-button rect').evaluate(r=>r.style.strokeDashoffset),'50');
  assert.equal(await page.locator('.upload-percent').textContent(),'50%');
  await page.locator('[aria-controls=upload-items]').click();
  assert.equal(await page.locator('.uploads.minimized').count(),1);
  await page.evaluate(() => { requests[0].complete(201); requests[1].complete(403); });
  await page.locator('.up-item.fail').waitFor();
  assert.equal(await page.locator('.uploads progress').evaluate(el=>el.value),50);
  assert.equal(await page.locator('.upload-button.in-progress').count(),0);
  await page.getByLabel('Закрыть загрузки').click();
  await page.locator('.uploads').waitFor({state:'detached'});
});

test('tree expands from keyboard and mobile, respects protected folders and links', async t => {
  const {page} = await fixture(t,375,'reduce');
  await page.locator('.menu-toggle').click();
  const home = page.locator('a[data-view=files]');
  await home.press('ArrowRight');
  const first = page.locator('a[data-folder=work]');
  await first.waitFor();
  assert.equal(await page.locator('.folder-tree .tree-toggle').count(),2);
  assert.equal(await page.locator('a[data-folder=locked]').getAttribute('href'),'#/e2e/locked');
  await first.press('ArrowRight');
  await page.locator('a[data-folder=child]').click();
  await page.getByRole('heading',{name:child.name,exact:true}).waitFor();
  assert.equal(await page.locator('.app.menu-open').count(),0);
  assert.equal(await page.locator('.folder-tree ul').first().evaluate(el => getComputedStyle(el).animationName),'none');
});

test('cancel, denied and successful removals are distinct, only success animates', async t => {
  const {page,writes} = await fixture(t);
  await page.evaluate(() => {
    window.removals=[];
    const animate = Element.prototype.animate;
    Element.prototype.animate = function(...args) {
      if (this.dataset.fileId) removals.push(this.dataset.fileId);
      return animate.apply(this,args);
    };
  });
  await page.getByLabel('Выбрать '+file.name,{exact:true}).check();
  const trash = page.locator('.selbar .danger');
  await trash.click();
  await page.locator('.modal footer .btn').first().click();
  assert(!writes.includes('/api/files/f'));
  await page.getByLabel('Выбрать '+lock.name,{exact:true}).check();
  await trash.click();
  await page.locator('.modal footer .danger').click();
  await page.locator('[data-file-id=f]').waitFor({state:'detached'});
  await page.locator('[data-file-id=locked]').waitFor();
  assert.deepEqual(await page.evaluate(()=>removals),['f']);
  assert(writes.includes('/api/files/locked'));
});

test('gallery resizes in place, remembers density, and supports keyboard preview', async t => {
  const {page} = await fixture(t);
  await page.locator('a[data-view=gallery]').click();
  const grid = page.locator('.g-grid').first();
  const columns = () => grid.evaluate(el=>getComputedStyle(el).gridTemplateColumns.split(' ').length);
  assert(await columns()>3);
  await page.setViewportSize({width:360,height:740});
  await page.emulateMedia({colorScheme:'dark', reducedMotion:'reduce'});
  assert.equal(await columns(),3);
  await page.locator('.gallery-size button[value=large]').click();
  assert.equal(await columns(),2);
  assert(await page.locator('.gallery-view').evaluate(el => el.scrollWidth<=el.clientWidth));
  await page.reload();
  assert.equal(await columns(),2);
  await page.locator('.g-tile').first().press('Enter');
  await page.locator('.preview').waitFor();
});

test('oversize never enters transport, reduced motion still permits deletion in grid view',async t => {
  const {page,writes} = await fixture(t,1360,'reduce');
  await page.locator('input[type=file][multiple]').setInputFiles({
    name:'too-big.txt',mimeType:'text/plain',buffer:Buffer.alloc(1025)
  });
  assert.match(await page.locator('.up-item.fail').innerText(),/слишком большой/);
  assert.equal(await page.locator('.upload-button.in-progress').count(),0);
  assert(!writes.includes('/api/files/upload'));
  await page.getByLabel('Закрыть загрузки').click();
  assert.equal(await page.locator('.uploads').count(),0);
  await page.getByRole('button',{name:'Плитка',exact:true}).click();
  await page.locator('.cw-tile[data-file-id=f] input').check();
  await page.locator('.selbar .danger').click();
  await page.locator('.modal footer .danger').click();
  await page.locator('.cw-tile[data-file-id=f]').waitFor({state:'detached'});
  assert(writes.includes('/api/files/f'));
});

test('file motion choices persist and respect the system reduced motion preference',async t => {
  const {page} = await fixture(t);
  await page.locator('a[data-view=settings]').click();
  const options = page.locator('.content mango-motion-options');
  await options.getByRole('button',{ name:'Плавное' }).click();
  await options.locator('[data-effect=folders]').uncheck();
  await page.reload();
  await options.waitFor();
  assert.equal(await page.evaluate(()=>window.mangoMotion.level),'soft');
  assert.equal(await options.locator('[data-effect=folders]').isChecked(),false);
  assert.equal(await options.locator('[data-effect=delete]').isChecked(),true);
  await page.locator('a[data-view=files]').click();
  await page.locator('.cw-main').waitFor();
  await page.locator('.tree-toggle').first().click();
  assert.equal(await page.locator('.folder-tree ul').first().evaluate(el=>getComputedStyle(el).animationName),'none');
  await page.emulateMedia({reducedMotion:'reduce'});
  await page.waitForFunction(()=>window.mangoMotion.level==='off');
  assert.equal(await page.evaluate(()=>window.mangoMotion.enabled('delete')),false);
});
const reviewRows = [
  {...child,path:'Документы'}, {...file,id:'nested',is_dir:false,path:'Документы/первый.txt'},
  {...file,id:'second',is_dir:false,path:'второй.txt'}
];
test('Nested removal counts descendants and refuses a changed snapshot', async t => {
  const { page,writes } = await fixture(t);
  let reads=0;
  await page.route('**/api/sync/tree?root=work', r=>r.fulfill({json:{entries:++reads===1?reviewRows:reviewRows.slice(1)}}));
  await page.getByLabel('Выбрать '+folder.name,{exact:true}).check();
  await page.locator('.selbar .danger').click();
  const dialog=page.locator('.modal');
  assert.match(await dialog.innerText(),/вложений — 2\. Папок — 2/);
  await dialog.locator('footer .danger').click();
  await page.getByText(/Состав папок изменился/).waitFor();
  assert(!writes.includes('/api/files/work'));
  await page.locator('.selbar .danger').click();
  await dialog.locator('footer .danger').click();
  await page.waitForFunction(()=>!document.querySelector('.modal'));
  await page.waitForTimeout(100);
  assert.equal(writes.filter(p=>p==='/api/files/work').length,1);
});
test('A bulk import displays actual replacements before starting any job', async t=>{
  const {page,writes}=await fixture(t);
  page.on('dialog',d=>d.accept('5'));
  await page.locator('input[type=file][multiple]').first().setInputFiles([file.name,'a.txt','b.txt','c.txt','d.txt'].map(name=>({
    name,mimeType:'text/plain',buffer:Buffer.from('fixture')
  })));
  const dialog=page.locator('.modal');
  assert.match(await dialog.innerText(),/Возможных замен — 1\./);
  assert.match(await dialog.innerText(),/Текст\.txt/);
  await dialog.locator('footer').getByText('Отмена').click();
  assert.equal(await page.locator('.up-item').count(),0);
  assert.equal(writes.length,0);
});
test('Folder audience review, guest preview and group grant cancellations',async t=>{
  const {page,writes}=await fixture(t,390);
  const group={group_id:1,id:'team',target_name:'Редакторы',can_write:false,node_id:folder.id};
  const direct={user_id:2,id:'friend',target_name:'Читатель',can_write:false,node_id:folder.id};
  const good='/s/example_link_00001';
  await page.route('**/api/files/work/access',r=>r.fulfill({json:{owner:true,user_shares:[direct,group],links:
    [good,'https://example.invalid'+good].map((url,i)=>({id:'link'+i,url,token:'example_link_00001',downloads:0}))}}));
  await page.route('**/api/files/child/access',r=>r.fulfill({json:{owner:true,inherited:[group],user_shares:[
    {...group,id:'duplicate'}, {...direct,node_id:'child',target_name:'Дополнительный'}]}}));
  await page.route('**/api/sync/tree?root=work',r=>r.fulfill({json:{entries:reviewRows}}));
  await page.locator('[data-file-id=work] button[title="Ещё"]').first().click();
  await page.locator('.ctx').getByText('Поделиться').click();
  const view=page.locator('.modal').first();
  await view.getByText('Сравнить права вложенных папок').click();
  await view.getByText(/С дополнительными правами — 1/).waitFor();
  await view.getByText('Документы · 1',{exact:true}).click();
  await view.getByText(/Дополнительный/).waitFor();
  const preview=view.getByRole('link',{name:/как гость/});
  assert.equal(await preview.count(),1);
  assert.equal(await preview.getAttribute('href'),good);
  assert.equal(await preview.getAttribute('rel'),'noopener noreferrer');
  await view.getByRole('button',{name:'Закрыть доступ'}).first().click();
  const confirm=page.locator('.modal').last();
  assert.match(await confirm.innerText(),/Редакторы/);
  await confirm.locator('footer').getByText('Отмена').click();
  const check=view.locator('.list-row').filter({hasText:'Редакторы'}).locator('input[type=checkbox]');
  await check.click();
  await page.getByText("Изменить права?", { exact:true }).waitFor();
  assert.match(await confirm.innerText(),/Вложенных папок — 1\. Файлов — 2/);
  await confirm.locator('footer').getByText('Отмена').click();
  assert(!(await check.isChecked()));
  assert.equal(writes.length,0);
});
test('Pinned version verification suggests a verified neighbour and guards restore/undo',async t=>{
  const {page}=await fixture(t,375);
  const digest=require('node:crypto').createHash('sha256').update('good').digest('hex');
  let current='new';
  const versions=()=>['new','old'].map((id,i)=>({id,current:id===current,size:4,sha256:digest,created_at:'2026-01-0'+(i+1)+'T00:00:00Z'}));
  const calls=[];
  await page.route('**/api/files/f',r=>r.fulfill({json:{...file,version_id:current}}));
  await page.route('**/api/files/f/versions',r=>r.fulfill({json:versions()}));
  await page.route('**/api/files/f/content?version=*',r=>r.fulfill({body:r.request().url().endsWith('=old')?'good':'junk'}));
  await page.route('**/api/files/f/versions/*/restore',async r=>{
    const req=r.request();
    calls.push([req.url().split('/').at(-2),await req.headerValue('if-match')]);
    current=calls.length===1?'restored':'new';
    await r.fulfill({json:{...file,version_id:current}});
  });
  await page.evaluate(async data=>{
    const pane=document.createElement('section');
    pane.id='version-review';
    document.body.prepend(pane);
    Object.defineProperty(navigator,'clipboard',{value:{writeText:async text=>{window.copied=text;}}});
    await detVersions(data,pane);
  },file);
  const pane=page.locator('#version-review');
  await pane.getByText('Проверка и ссылка на редакцию').click();
  await pane.getByText('Копировать ссылку на версию').click();
  assert.equal(await page.evaluate(()=>window.copied),site+'/api/files/f/content?version=new');
  await pane.getByText('Проверить целостность').click();
  assert.equal(await pane.getByText(/Скачать проверенную версию/).getAttribute('href'),'/api/files/f/content?version=old');
  await pane.getByText('Восстановить',{exact:true}).click();
  current='another';
  await page.locator('.modal footer .primary').click();
  await page.getByText(/Файл уже изменён/).waitFor();
  assert.equal(calls.length,0);
  current='new';
  await page.evaluate(data=>detVersions(data,document.querySelector('#version-review')),file);
  await pane.getByText('Восстановить',{exact:true}).click();
  await page.locator('.modal footer .primary').click();
  await page.getByRole('button',{name:'Отменить восстановление'}).click();
  await page.getByText(/Предыдущее содержимое возвращено/).waitFor();
  assert.deepEqual(calls,[['old','new'],['new','restored']]);
});

test('OCR requires an explicit action, renders text safely and clears the private index', async t=>{
  const {page}=await fixture(t,390);
  const scan={...photos[0],version_id:'v1'};
  const actions=[];
  await page.route('**/api/files/p0', r=>r.fulfill({json:scan}));
  await page.route('**/api/files/p0/ocr', r=>{
    const req=r.request();
    if(req.method()==='GET')return r.fulfill({json:{available:true,indexed:false,version_id:'v1'}});
    actions.push([req.method(),req.postDataJSON()]);
    return r.fulfill({json:{text:'<b>Счёт</b> ИТОГ итог',pages:1}});
  });
  await page.evaluate(n=>CloudWorkspace.open(n),scan);
  const card=page.locator('.scan-card');
  await card.locator('summary').click();
  const read=card.getByRole('button',{name:'Распознать текст'});
  await read.waitFor();
  assert.deepEqual(actions,[]);
  await read.click();
  await card.getByRole('searchbox').fill('итог');
  assert.equal(await card.locator('mark').count(),2);
  assert.equal(await card.locator('pre b').count(),0);
  await card.getByRole('checkbox').check();
  await read.click();
  await card.getByRole('button',{name:'Удалить текст из поиска'}).click();
  await card.getByText(/Текст удалён/).waitFor();
  assert.deepEqual(actions,[['POST',{version_id:'v1',index:false}],['POST',{version_id:'v1',index:true}],['DELETE',{version_id:'v1'}]]);
  assert.equal(await card.locator('pre').count(),0);
  assert.equal(await card.evaluate(x=>x.scrollWidth<=x.clientWidth+1),true);
});
