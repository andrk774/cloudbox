// Invoked only by TestSharedFileSearchAndTransfer with CB_BROWSER_TEST=1.
// Two isolated browser contexts, real CloudBox API and local PostgreSQL.
'use strict';
const {chromium}=require('playwright');
const assert=require('node:assert/strict');
const {base,alice,bob,id}=JSON.parse(require('fs').readFileSync(0,'utf8'));
assert.match(base,/^http:\/\/127\.0\.0\.1:\d+$/);
(async()=>{
  const chrome=await chromium.launch({channel:'chrome',headless:true});
  const errors=[];
  const client=async(value,width)=>{
    const context=await chrome.newContext({viewport:{width,height:840},serviceWorkers:'block'});
    await context.addCookies([{url:base,name:'cb_session',value,httpOnly:true}]);
    const page=await context.newPage();
    page.setDefaultTimeout(6000);
    page.on('pageerror',e=>errors.push(e.message));
    return page;
  };
  try {
    const owner=await client(alice,1200), recipient=await client(bob,390);
    await owner.goto(base+'/#/file-id/'+id);
    await owner.locator('.preview .stage pre').waitFor();
    await owner.keyboard.press('Escape');
    await owner.getByTitle('Ещё',{exact:true}).click();
    await owner.locator('.ctx').getByText('Поделиться').click();
    const revoke=owner.getByRole('button',{name:'Закрыть доступ',exact:true});
    await revoke.waitFor();
    await recipient.goto(base+'/#/search/'+encodeURIComponent('фонарь')+'?scope=shared');
    await recipient.waitForFunction(()=>!!Talk.peer);
    const row=recipient.locator('tr .fname');
    assert.match(await row.innerText(),/Смета/);
    await row.click();
    await recipient.locator('.cw-preview-stage pre').waitFor();
    await recipient.getByRole('button',{name:'Открыть на весь экран'}).click();
    await recipient.locator('.preview .stage pre').waitFor();
    assert.match(await recipient.locator('.preview').innerText(),/контрольная строка/);
    await recipient.evaluate(()=>{
      window.signals=0;
      window.addEventListener('cloudbox-access-changed',()=>window.signals++);
    });
    const started=Date.now();
    await revoke.click();
    await recipient.waitForFunction(()=>window.signals>0);
    await recipient.locator('.preview').waitFor({state:'detached'});
    await recipient.getByText(/Ничего не найдено/).waitFor();
    assert.equal(await recipient.locator('.cw-inspector.has-file').count(),0);
    const delta=Date.now()-started;
    assert.equal(await row.count(),0);
    assert.doesNotMatch(await recipient.locator('body').innerText(),/Смета|контрольная/);
    for(const suffix of ['','/content','/thumb?s=256']) {
      const response=await recipient.request.get(base+'/api/files/'+id+suffix);
      assert.equal(response.status(),404);
    }
    console.log('PASS two Chrome sessions: SSE cleared snippet, result, preview in '+delta+'ms. Direct file, content and thumb 404.');
    const until=owner.getByLabel('Срок доступа получателя');
    await until.fill('2099-01-02T11:30');
    await owner.getByPlaceholder('Имя пользователя или группы…').fill('bob');
    await owner.locator('.picker .row').filter({hasText:'bob'}).click();
    const confirmation=owner.locator('.overlay').last();
    assert.match(await confirmation.innerText(),/bob · только просмотр · до/);
    await confirmation.getByRole('button',{name:'Открыть доступ'}).click();
    await recipient.locator('tr .snippet').waitFor();
    await revoke.click();
    await recipient.getByText(/Ничего не найдено/).waitFor();
    assert.deepEqual(errors,[]);
    console.log('PASS new dated grant restores live search, second revoke removes it.');

    // Anonymous public access does not grant a CloudBox search entitlement.
    await owner.getByLabel('Срок публичной ссылки').fill('2099-01-02T11:30');
    await owner.getByRole('button',{name:'Создать ссылку',exact:true}).click();
    assert.match(await confirmation.innerText(),/Любой человек со ссылкой · просмотр и скачивание · до/);
    await confirmation.getByRole('button',{name:'Создать',exact:true}).click();
    const address=await owner.locator('.linkbox input').inputValue();
    assert(address.startsWith(base+'/s/'));
    const guest=await chrome.newPage({serviceWorkers:'block'});
    guest.setDefaultTimeout(6000);
    await guest.goto(address);
    await guest.locator('.pub-file h1').waitFor();
    assert.match(await guest.locator('.pub-file h1').innerText(),/Смета/);
    const shared=await recipient.request.get(base+'/api/search?scope=shared&q='+encodeURIComponent('фонарь'));
    assert.deepEqual(await shared.json(),[]);
    await owner.locator('.linkbox').getByRole('button',{name:'Удалить',exact:true}).click();
    await confirmation.getByRole('button',{name:'Удалить',exact:true}).click();
    await owner.locator('.linkbox').waitFor({state:'detached'});
    await guest.bringToFront();
    await guest.getByText(/Ссылка отозвана/).waitFor({timeout:14000});
    assert.equal(await guest.locator('.pub-file').count(),0);
    assert.equal((await guest.request.get(base+'/api/public/'+address.split('/').pop()+'/content')).status(),404);
    assert.deepEqual(errors,[]);
    console.log('PASS anonymous page cleared on public link revoke. No search entitlement.');
  } finally { await chrome.close(); }
})().catch(e=>{console.error(e);process.exitCode=1;});
