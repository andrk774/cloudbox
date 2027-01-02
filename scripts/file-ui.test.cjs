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

async function menuTool(page, item, label) {
  await page.evaluate(n => nodeMenu(n, 40,40,[n]), item);
  await page.locator('.ctx').getByText(label).click();
}

async function toolReady(page, label) {
  await page.waitForFunction(txt => document.querySelector('.file-tools')?.parentElement.innerText.includes(txt)
    || document.querySelector('.file-tools')?.parentElement.lastChild.textContent.match(/ошиб|не удалось|недоступ|invalid|undefined|fail|error|is not|cannot|повреждён/i),label);
  const text = await page.locator('.file-tools').locator('..').innerText();
  assert(text.includes(label), text);
}

test('File tools · ZIP downloads only the selected entry and refuses ignored ranges', async t => {
  const {page}=await fixture(t,390);
  const body=Buffer.from(await page.evaluate(async()=>{
    const {ZipWriter,Uint8ArrayWriter,TextReader,Uint8ArrayReader}=await import('/vendor/zip-reader.js');
    const writer=new ZipWriter(new Uint8ArrayWriter(), {useWebWorkers:false,useWebAssembly:false});
    await writer.add('other.bin',new Uint8ArrayReader(new Uint8Array(320000)),{level:0});
    await writer.add('folder/notes.txt',new TextReader('Hello ZIP!'));
    return Array.from(await writer.close());
  }));
  const n={name:'big.zip',mime:'application/zip',id:'zip',size:body.length,version_id:'z1'};
  let bytes=0;
  await page.route('**/api/files/zip/content?version=z1',r=>{
    const req=r.request();
    const [,a,b]=/^bytes=(\d+)-(\d+)$/.exec(req.headers().range);
    const chunk=body.subarray(+a,+b+1);
    bytes+=chunk.length;
    return r.fulfill({status:206,headers:{'content-range':'bytes '+a+'-'+b+'/'+body.length,'content-length':String(chunk.length)},body:chunk});
  });
  await menuTool(page,n,'Скачать файл из ZIP');
  await toolReady(page,'folder/notes.txt');
  const line=page.locator('.ft-row').filter({hasText:'notes.txt'});
  const download=page.waitForEvent('download',{timeout:6000});
  await line.getByRole('button').click();
  const result=await download;
  assert.equal(result.suggestedFilename(),'notes.txt');
  assert.equal(fs.readFileSync(await result.path(),'utf8'),'Hello ZIP!');
  assert(bytes>0 && bytes < body.length/2,'read '+bytes+' bytes');
  await page.keyboard.press('Escape');
  await page.route('**/api/files/zip/content?version=z1',r=>r.fulfill({status:200,body:'no range'}));
  await menuTool(page,n,'Скачать файл из ZIP');
  await toolReady(page,'Частичная загрузка недоступна');
});

test('File tools · assemble selected PDF pages into a new rotated copy', async t => {
  const {page}=await fixture(t);
  const pdf=Buffer.from(await page.evaluate(async()=>{
    const {PDFDocument}=await import('/vendor/pdf-lib-1.17.1.min.js');
    const doc=await PDFDocument.create();
    doc.addPage([80,160]);doc.addPage([210,100]);
    return Array.from(await doc.save());
  }));
  const items=['one','two'].map(id=>({name:id+'.pdf',id,mime:'application/pdf',size:pdf.length,version_id:'v1'}));
  const writes=[];
  for(const item of items) await page.route('**/api/files/'+item.id+'/content?version=v1',r=>r.fulfill({
    contentType:item.mime,headers:{'content-length':String(pdf.length)},body:pdf}));
  await page.route('**/api/files/upload?*',r=>{
    const req=r.request();
    writes.push([new URL(req.url()).searchParams,req.postDataBuffer()]);
    return r.fulfill({status:201,json:{id:'copy',name:'Сборка.pdf',mime:'application/pdf'}});
  });
  await page.evaluate(items=>{state.items=items; state.selected=new Set(items.map(n=>n.id));drawList();},items);
  await page.locator('.selbar').getByText('Собрать PDF').click();
  await toolReady(page,'Создать PDF');
  const input=page.getByLabel('Страницы · one.pdf');
  await input.fill('3');
  await page.getByText('Создать PDF',{exact:true}).click();
  await toolReady(page,'Проверьте номера');
  await input.fill('2');
  await page.getByLabel('Поворот · one.pdf').selectOption('90');
  await page.getByLabel('Страницы · two.pdf').fill('1');
  await page.getByText('Создать PDF',{exact:true}).click();
  await toolReady(page,'Копия готова');
  assert.equal(writes.length,0);
  await page.getByText('Сохранить копию в CloudBox',{exact:true}).click();
  await toolReady(page,'Копия сохранена');
  assert.equal(writes.length,1);
  assert.equal(writes[0][0].get('conflict'),'rename');
  assert(!writes[0][0].has('parent'));
  if (process.env.CB_PDFCPU) {
    require('node:child_process').execFileSync(process.env.CB_PDFCPU, ['validate','--offline','--conf','disable','-'],
      {input:writes[0][1],timeout:15000,stdio:['pipe','pipe','pipe']});
  }
  assert.deepEqual(await page.evaluate(async data=>{
    const {PDFDocument}=await import('/vendor/pdf-lib-1.17.1.min.js');
    return (await PDFDocument.load(Uint8Array.from(data))).getPages().map(p=>[p.getWidth(),p.getRotation().angle]);
  },Array.from(writes[0][1])),[[210,90],[80,0]]);
});

test('File tools · JPEG copy strips APP1 and never creates a public link on its own',async t=>{
  const {page,writes}=await fixture(t,390);
  const image=Buffer.from(await page.evaluate(()=>{
    const canvas=document.createElement('canvas');
    canvas.width=40;canvas.height=20;
    canvas.getContext('2d').fillRect(0,0,20,20);
    return canvas.toDataURL('image/jpeg').split(',')[1];
  }),'base64');
  const tag=Buffer.from('Exif\x00\x00GPS-PRIVATE');
  const photo=Buffer.concat([image.subarray(0,2),Buffer.from([255,225,0,tag.length+2]),tag,image.subarray(2)]);
  const n={name:'original.jpg',id:'img',mime:'image/jpeg',size:photo.length,version_id:'v1'};
  await page.route('**/api/files/img/content?version=v1',r=>r.fulfill({body:photo,contentType:'image/jpeg',headers:{'content-length':String(photo.length)}}));
  await menuTool(page,n,'Копия без EXIF');
  await toolReady(page,'Копия готова');
  const event=page.waitForEvent('download');
  await page.getByText('Скачать копию',{exact:true}).click();
  const result=fs.readFileSync(await (await event).path());
  assert.equal(result.readUInt16BE(0),0xffd8);
  assert(!result.includes(Buffer.from('Exif')) && !result.includes(tag));
  assert.deepEqual(writes,[]);
});

test('File tools · compare PDF versions and review similar photo pairs explicitly',async t=>{
  const {page,writes}=await fixture(t);
  const n={id:'scan',name:'contract.pdf',version_id:'new',mime:'application/pdf',size:125};
  const versions=['new','old'].map(id=>({id,current:id==='new',size:125,sha256:'f'.repeat(64),created_at:'2026-01-01T00:00:00Z'}));
  await page.route('**/api/files/scan/versions',r=>r.fulfill({json:versions}));
  const images=await page.evaluate(()=>[0,1].map(i=>{
    const canvas=document.createElement('canvas');
    canvas.width=80;canvas.height=50;
    const ctx=canvas.getContext('2d');
    ctx.fillStyle='white';ctx.fillRect(0,0,80,50);
    if (i) {ctx.fillStyle='black';ctx.fillRect(10,10,12,18);}
    return canvas.toDataURL().split(',')[1];
  }));
  await page.route('**/api/files/scan/scan-page?*',r=>{
    const q=new URL(r.request().url()).searchParams;
    const body=Buffer.from(images[q.get('version')==='new'?1:0],'base64');
    return r.fulfill({contentType:'image/png',body});
  });
  await page.evaluate(async n=>{
    const pane=document.createElement('section');
    document.body.prepend(pane);
    await detVersions(n,pane);
  },n);
  await page.getByText('Сравнить сканы',{exact:true}).click();
  await toolReady(page,'Красным отмечены');
  assert((await page.locator('.ft-page canvas').evaluate(c=>c.getContext('2d').getImageData(14,14,1,1).data[0]))>150);
  await page.keyboard.press('Escape');
  let called=0;
  await page.route('**/api/similar-photos',r=>{
    called++;
    const A={...photos[0],name:'Макет <b>обложки</b>.jpg'},B=photos[1];
    return r.fulfill({json:{pairs:[{A,B}],checked:2,skipped:0}});
  });
  await page.evaluate(()=>runFileTool('pairs'));
  await toolReady(page,'Найти похожие пары');
  assert.equal(called,0);
  await page.getByText('Найти похожие пары').click();
  await toolReady(page,'Сходство приблизительное');
  assert.equal(await page.locator('.ft-pair a').count(),2);
  assert.equal(await page.locator('.ft-pair b').count(),0);
  assert.equal(await page.locator('.ft-pair a span').first().textContent(),'Макет <b>обложки</b>.jpg');
  assert.equal(called,1);
  assert.deepEqual(writes,[]);
});

test('File tools · a failed or insufficient photo comparison is not an empty result', async t => {
  const {page} = await fixture(t);
  let reply;
  await page.route('**/api/similar-photos', r => r.fulfill(reply));
  for (const [response, message] of [
    [{status:422, json:{error:'Не удалось прочитать миниатюры'}}, 'Не удалось прочитать миниатюры'],
    [{json:{pairs:[], checked:0, skipped:2}}, 'Для сравнения нужно хотя бы два доступных снимка'],
    [{json:{pairs:[], checked:1, skipped:1}}, 'Для сравнения нужно хотя бы два доступных снимка'],
    [{json:{pairs:[], checked:2, skipped:0}}, 'Похожих пар среди проверенных фото нет'],
  ]) {
    reply = response;
    await page.evaluate(() => runFileTool('pairs'));
    await toolReady(page, 'Найти похожие пары');
    await page.getByText('Найти похожие пары').click();
    await page.waitForFunction(() =>
      !document.querySelector('.file-tools').inert &&
      document.querySelector('.file-tools').parentElement.lastChild.textContent.length > 0);
    assert.equal(await page.locator('.file-tools').locator('..').locator('[role=status]').innerText(), message);
    await page.keyboard.press('Escape');
  }
});
