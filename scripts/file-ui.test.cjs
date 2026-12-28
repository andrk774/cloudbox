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
