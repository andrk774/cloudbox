// Run from the repo with Playwright in NODE_PATH. CHROME_PATH is optional.
// Serve the real client from disk, with disposable files and no external requests.
const { chromium } = require('playwright');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const root = path.resolve(__dirname, '../web/static');
const origin = 'https://cloudbox.test';

async function exercise(browser, width) {
  const page = await browser.newPage({ viewport: { width, height: 900 }, serviceWorkers: 'block' });
  page.setDefaultTimeout(9000);
  const errors = [];
  page.on('pageerror', e => errors.push(e.message));
  const note = { id: 'plan', name: 'Plan.txt', mime: 'text/plain', size: 4, favorite: true };
  const map = { id: 'map', name: 'Map.pdf', mime: 'application/pdf', size: 8 };
  let delay;
  await page.route('**/*', async route => {
    const req = route.request();
    const { origin: host, pathname: url, search } = new URL(req.url());
    if (host !== origin) return route.abort();
    if (!url.startsWith('/api/')) {
      const file = path.join(root, url === '/' ? 'index.html' : url);
      return file.startsWith(root + path.sep) && fs.statSync(file, { throwIfNoEntry: false })?.isFile()
        ? route.fulfill({ path: file }) : route.fulfill({ status: 404 });
    }
    if (delay && delay.url === url + search) await delay.gate;
    const json = data => route.fulfill({ json: data });
    if (url === '/api/auth/status') return json({ logged_in: true });
    if (url === '/api/me') return json({ user: { id: 1, username: 'Demo' }, used_bytes: 12 });
    if (url === '/api/files') return json({ items: [note, map], breadcrumbs: [], can_write: true });
    if (url === '/api/files/plan') return json(note);
    if (url === '/api/files/plan/content') return route.fulfill({ body: 'Plan' });
    if (url === '/api/files/plan/favorite') {
      note.favorite = req.method() === 'PUT';
      return json({});
    }
    if (url === '/api/favorites') return json(note.favorite ? [note] : []);
    if (url === '/api/search') return json([search === '?q=map' ? map : note]);
    if (url === '/api/talk/events') return route.fulfill({ status: 204, body: '' });
    return json([]);
  });
  const go = hash => page.evaluate(value => { location.hash = '#/' + value; }, hash);
  const row = name => page.locator('.fname').filter({ hasText: name });
  const btn = name => page.getByRole('button', { name, exact: true });
  const search = async term => {
    await page.locator('.search').fill(term);
    await page.locator('.search').press('Enter');
  };
  async function finishLate(url, start) {
    let release;
    const gate = new Promise(resolve => { release = resolve; });
    const pending = page.waitForRequest(origin + url);
    delay = { url, gate };
    await start();
    await pending;
    // Shared files default to the shared scope. Keep the test searching my files.
    if (url==='/api/shared-with-me') await go('search/map');
    else await search('map');
    await row(map.name).waitFor();
    const finished = page.waitForResponse(origin + url);
    delay = undefined;
    release();
    await (await finished).finished();
    await page.evaluate(() => new Promise(done => requestAnimationFrame(() => requestAnimationFrame(done))));
    assert.equal(new URL(page.url()).hash, '#/search/map');
    assert.deepEqual(await page.locator('.fname .nm').allTextContents(), [map.name], url);
  }
  try {
    await page.goto(origin);
    await row(note.name).waitFor();
    await finishLate('/api/search?q=plan', () => search('plan'));
    await finishLate('/api/favorites', () => go('favorites'));
    await finishLate('/api/recent', () => go('recent'));
    await finishLate('/api/shared-with-me', () => go('shared'));
    await finishLate('/api/tags/3/files', () => go('tag/3'));
    await finishLate('/api/files/plan', () => go('file/plan'));
    await go('favorites');
    await row(note.name).click();
    await page.locator('.cw-preview-stage pre').waitFor();
    if (width > 1100) {
      await btn('Видео').click();
      assert.equal(await page.locator('.cw-inspector.has-file').count(), 0);
      await btn('Все файлы').click();
      await btn('Убрать из избранного').click();
    } else {
      await btn('Закрыть панель файла').click();
      await page.getByTitle('Ещё', { exact: true }).click();
      await page.locator('.ctx').getByText('Убрать из избранного').click();
    }
    await page.locator('.cw-file-body .empty').waitFor();
    assert.equal(note.favorite, false);
    assert.equal(await page.locator('.cw-inspector.has-file').count(), 0);
    assert.match(await page.locator('.cw-file-body').innerText(), /избранное|звёздочкой/i);
    assert.deepEqual(errors, []);
    console.log('PASS file workspace', width);
  } finally {
    await page.close();
  }
}

(async () => {
  const browser = await chromium.launch({ executablePath: process.env.CHROME_PATH || process.env.CHROMIUM_PATH });
  try {
    await exercise(browser, 1440);
    await exercise(browser, 390);
  } finally {
    await browser.close();
  }
})().catch(e => { console.error(e); process.exitCode = 1; });
