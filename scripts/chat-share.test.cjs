// node --test scripts/chat-share.test.cjs  (Playwright Chromium, optional CHROME path)
// All origins and accounts are simulated. No account, network or real public link is used.
const assert = require('node:assert/strict');
const { test, before, after } = require('node:test');
const path = require('node:path');
const { chromium } = require('playwright');

const cloud = 'https://cloud.mangoecosystem.ru';
const messenger = 'https://messenger.mangoecosystem.ru';
const social = 'https://social.mangoecosystem.ru';
const nonce = '1234567890abcdef'.repeat(2);
const token = 'AAAA_bbb-1234567';
const item = { id: 'folder-1', is_dir: true, name: 'Проект' };
const share = {
  url: cloud + '/s/' + token, node_id: item.id, node_name: item.name, is_dir: true,
  id: 'share-1', has_password: true, allow_upload: true, downloads: 5,
};
const picker = target => cloud + '/?chat=1#/chat-share/' + target + '/' + nonce;
const action = page => page.getByRole('button', { name: 'Вставить в чат' });
let browser;
before(async () => { browser = await chromium.launch({ executablePath: process.env.CHROME }); });
after(async () => { await browser.close(); });

async function fixture(t, width = 1100) {
  const ctx = await browser.newContext({ serviceWorkers: 'block', viewport: { width, height: 820 } });
  ctx.setDefaultTimeout(10000);
  const errors = [];
  ctx.on('page', page => page.on('pageerror', error => errors.push(error.message)));
  t.after(async () => { await ctx.close(); assert.deepEqual(errors, []); });
  const state = { signedIn: true, links: [share], checked: 0, writes: [] };
  await ctx.route('**/*', async route => {
    const req = route.request();
    const { origin, pathname: file, searchParams } = new URL(req.url());
    if (origin === messenger || origin === social) {
      return route.fulfill({ contentType: 'text/html', body: '<title>Chat</title>' });
    }
    if (origin !== cloud) return route.abort();
    if (!file.startsWith('/api/')) {
      const name = file === '/' ? 'index.html' : file.slice(1);
      if (!/^[\w.-]+$|^vendor\/[\w.-]+$/.test(name)) return route.abort();
      return route.fulfill({ path: path.join(__dirname, '../web/static', name) });
    }
    let json = [];
    if (req.method() !== 'GET') state.writes.push(file);
    if (file === '/api/auth/status') json = { logged_in: state.signedIn, password_login: true };
    if (file === '/api/me') json = { user: { id: 42, username: 'demo' } };
    if (file === '/api/files') json = { items: [item], breadcrumbs: [], can_write: true };
    if (file === '/api/files/' + item.id + '/access') json = { owner: true, links: state.links, user_shares: [] };
    if (file === '/api/shares') {
      if (searchParams.get('node') === item.id) state.checked++;
      if (req.method() === 'POST') {
        state.created = req.postDataJSON();
        state.links = [share];
      }
      json = state.links;
    }
    return route.fulfill({ json });
  });
  return { ctx, state, page: await ctx.newPage() };
}

test('Messenger returns only the public URL on explicit click, waits for the right acknowledgement', async t => {
  const { ctx, page, state } = await fixture(t);
  await page.goto(messenger);
  await page.evaluate(() => { window.inbox = []; window.onmessage = e => window.inbox.push(e.data); });
  const opened = ctx.waitForEvent('page');
  await page.evaluate(url => { window.picker = window.open(url); }, picker('messenger'));
  const box = await opened;
  await box.locator('button[title="Поделиться"]').click();
  await action(box).waitFor();
  assert.deepEqual(await page.evaluate(() => window.inbox), []);
  assert.match(await box.locator('.modal').innerText(), /скачиваний: 5/);
  await action(box).click();
  await page.waitForFunction(() => window.inbox.length > 0);
  assert.deepEqual(await page.evaluate(() => window.inbox), [{ type: 'mango.cloudbox.share.v1', nonce, url: share.url }]);
  await page.evaluate(origin => window.picker.postMessage({ type: 'mango.cloudbox.accept.v1', nonce: 'wrong' }, origin), cloud);
  await box.evaluate(nonce => {
    const data = { type: 'mango.cloudbox.accept.v1', nonce };
    window.dispatchEvent(new MessageEvent('message', { data, origin: 'https://example.org', source: window.opener }));
    window.dispatchEvent(new MessageEvent('message', { data, origin: 'https://messenger.mangoecosystem.ru', source: window }));
  }, nonce);
  assert.equal(box.isClosed(), false);
  const closed = box.waitForEvent('close');
  await page.evaluate(([nonce, origin]) => window.picker.postMessage({ type: 'mango.cloudbox.accept.v1', nonce }, origin), [nonce, cloud]);
  await closed;
  assert.equal(state.checked, 1);
  assert.deepEqual(state.writes, []);
});

test('SocialNet on a phone survives login reload and returns via the fixed fragment after link creation', async t => {
  const { page, state } = await fixture(t, 375);
  state.signedIn = false;
  state.links = [];
  await page.goto(picker('socialnet'));
  await page.locator('input[type=password]').first().waitFor();
  assert.equal(page.url(), cloud + '/');
  state.signedIn = true;
  await page.reload();
  await page.locator('button[title="Поделиться"]').click();
  await page.getByPlaceholder('без пароля').fill('demo-only');
  await page.getByText('Разрешить гостям', { exact: false }).click();
  await page.getByRole('button', { name: 'Создать ссылку', exact: true }).click();
  await page.locator('.modal footer').getByRole('button', { name: 'Создать', exact: true }).click();
  await action(page).waitFor();
  assert.equal(state.created.allow_upload, true);
  assert.equal(state.created.password, 'demo-only');
  assert.equal(state.checked, 0);
  assert.equal(await page.locator('.modal .body').evaluate(el => el.scrollWidth <= el.clientWidth + 1), true);
  await action(page).click();
  await page.waitForURL(social + '/?cloudbox=return#' + nonce + '/' + token);
  assert.equal(state.checked, 1);
  assert.deepEqual(state.writes, ['/api/shares']);
});

test('Missing opener gives instructions. Invalid, expired and withdrawn links cannot be transferred', async t => {
  const { page, state } = await fixture(t);
  state.links = [share, ...[share.url + '?key=secret', share.url + '#hidden', 'https://example.org/s/' + token]
    .map(url => ({ ...share, url })), { ...share, expires_at: '2000-01-01T00:00:00Z' }];
  await page.goto(picker('messenger'));
  await page.locator('.chat-share-banner a').click();
  await action(page).first().waitFor();
  assert.equal(await action(page).count(), 1);
  await action(page).click();
  await page.getByText(/не подтвердил вставку/).waitFor();
  state.links = [];
  await action(page).click();
  await page.getByText(/больше не действует/).waitFor();
  await page.locator('.chat-share-banner button').click();
  assert.equal(await action(page).count(), 0);
  assert.equal(state.checked, 2);
  await page.reload();
  assert.equal(await page.locator('.chat-share-banner').count(), 0);
});

test('Regular sharing and invalid or elapsed sessions do not enable chat actions', async t => {
  const { page } = await fixture(t);
  await page.goto(picker('unknown'));
  await page.waitForSelector('.files');
  assert.equal(await page.locator('.chat-share-banner').count(), 0);
  await page.goto(cloud + '/#/shares');
  await page.locator('.linkbox').waitFor();
  assert.equal(await action(page).count(), 0);
  await page.evaluate(nonce => sessionStorage.setItem('cloudbox.chatShare.v1', JSON.stringify({
    target: 'messenger', nonce, until: Date.now() - 1,
  })), nonce);
  await page.reload();
  await page.locator('.linkbox').waitFor();
  assert.equal(await action(page).count(), 0);
  assert.equal(await page.evaluate(() => sessionStorage.getItem('cloudbox.chatShare.v1')), null);
});

test('Private folder link keeps the audience unchanged, public expiry needs a future date', async t => {
  const { page, state } = await fixture(t, 390);
  await page.addInitScript(() => Object.defineProperty(navigator, 'clipboard', {
    value: { writeText: async text => { window.privateURL = text; } }
  }));
  await page.goto(cloud + '/#/files');
  await page.locator('button[title="Ещё"]').click();
  await page.locator('.ctx').getByText('Поделиться').click();
  await page.getByRole('button', { name:'Копировать внутреннюю ссылку' }).click();
  assert.equal(await page.evaluate(() => window.privateURL), cloud + '/#/file-id/' + item.id);
  assert.deepEqual(state.writes, []);
  const expiry = page.getByLabel('Срок публичной ссылки');
  const delta = await expiry.evaluate(e => Date.parse(e.value) - Date.now());
  assert.ok(Math.abs(delta - 7 * 86400000) < 120000);
  await expiry.fill('');
  await page.getByRole('button', {name:'Создать ссылку', exact:true}).click();
  await page.getByText('Укажите будущую дату окончания.', {exact:true}).waitFor();
  assert.deepEqual(state.writes, []);
});

test('Link controls support legacy deadlines, rotation and explicit subtree review', async t => {
  const { page } = await fixture(t, 390);
  const active = { ...share, token };
  const calls = [];
  await page.route('**/api/files/folder-1/access', route =>
    route.fulfill({ json: { owner:true, links:[active], user_shares:[] } }));
  await page.route('**/api/shares/*/*', route => {
    const req = route.request();
    const task = new URL(req.url()).pathname.split('/').pop();
    const body = req.method() === 'POST' ? req.postDataJSON() : null;
    calls.push({task, body});
    if (task === 'review') return route.fulfill({json:{count:3,version:'v1'}});
    if (task === 'rotate') {
      active.token = 'changed-token-012';
      active.url = cloud + '/s/' + active.token;
    }
    if (task === 'shorten') active.expires_at = body.expires_at;
    if (task === 'revoke-tree') active.expires_at = '2000-01-01T00:00:00Z';
    return route.fulfill({json:{count:3}});
  });
  await page.goto(cloud + '/#/files');
  await page.locator('button[title="Ещё"]').click();
  await page.locator('.ctx').getByText('Поделиться').click();
  const click = name => page.getByRole('button', {name,exact:true}).click();
  await page.getByText('Нет срока действия · указать дату').click();
  await page.getByLabel('Новый срок ссылки').fill('2099-12-20T10:00');
  assert.ok(await page.locator('.modal .body').evaluate(el => el.scrollWidth <= el.clientWidth + 1));
  await click('Сохранить срок');
  await page.getByText('Срок и замена адреса').click();
  assert.equal(calls[0].body.token, token);
  await click('Заменить адрес');
  await click('Заменить');
  await page.locator('.linkbox input[value*="changed-token"]').waitFor();
  assert.equal(calls[1].body.token, token);
  const tree = 'Проверить ссылки в папке и вложениях';
  await click(tree);
  await page.getByText(/Действующих ссылок и запросов файлов — 3/).waitFor();
  await click('Отмена');
  assert.deepEqual(calls.map(c => c.task), ['shorten','rotate','review']);
  await click(tree);
  await click('Закрыть ссылки');
  await page.getByText('Срок ссылки истёк').waitFor();
  assert.equal(calls.at(-1).body.version, 'v1');
  assert.ok(await page.getByRole('button', {name:'Копировать',exact:true}).isDisabled());
});

test('Cancelling a move that changes the audience sends no change to the server', async t => {
  const { page } = await fixture(t, 390);
  const actions = [];
  const team = { id:'team', name:'Команда', is_dir:true };
  await page.route('**/api/files*', route => {
    const nested = route.request().url().includes('parent=team');
    return route.fulfill({json:{items:nested?[]:[item,team], breadcrumbs:nested?[team]:[], can_write:true}});
  });
  await page.route('**/api/shares/*/move-review', route => {
    actions.push(route.request().postDataJSON());
    return route.fulfill({json:{new_recipients:2,new_links:1}});
  });
  await page.route('**/api/files/folder-1', route => {
    actions.push(route.request().method());
    return route.fulfill({json:item});
  });
  await page.goto(cloud + '/#/files');
  await page.locator('[data-file-id=folder-1] button[title="Ещё"]').first().click();
  await page.locator('.ctx').getByText('Переместить').click();
  await page.locator('.modal .picker').getByText(/Команда/).click();
  await page.getByText('Куда: /Команда').waitFor();
  await page.getByRole('button',{name:'Переместить сюда'}).click();
  const warning = page.locator('.modal').filter({hasText:'Новых получателей — 2'});
  await warning.getByRole('button',{name:'Отмена'}).click();
  assert.deepEqual(actions, [{parent:'team'}]);
  await page.getByRole('button',{name:'Переместить сюда'}).click();
  await warning.getByRole('button',{name:'Переместить',exact:true}).click();
  await page.getByText('Перемещено: 1',{exact:true}).waitFor();
  assert.deepEqual(actions, [{parent:'team'}, {parent:'team'}, 'PATCH']);
});
