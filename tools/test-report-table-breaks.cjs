// Synthetic UI contract. No files are uploaded and no live API is used.
const {chromium}=require('playwright');
const fs=require('node:fs'),path=require('node:path'),assert=require('node:assert/strict');
const root=path.resolve(__dirname,'../web/static');
(async()=>{
 const browser=await chromium.launch({headless:true,...(process.env.CHROME_PATH?{executablePath:process.env.CHROME_PATH}:{})});
 try{
  const page=await browser.newPage({viewport:{width:1280,height:1000}});const errors=[];page.on('pageerror',e=>errors.push(e.message));
  await page.setContent('<!doctype html><html lang="ru"><head><meta name="viewport" content="width=device-width,initial-scale=1"></head><body><main id="mount" style="max-width:1100px;margin:auto;padding:16px"></main></body></html>');
  await page.addStyleTag({path:path.join(root,'app.css')});
  const app=fs.readFileSync(path.join(root,'app.js'),'utf8');
  await page.addScriptTag({content:app.slice(0,app.indexOf('class ApiError'))});
  await page.addScriptTag({content:`window.calls=[];async function api(method,url,body){window.calls.push({method,url,body});return {file:{id:'copy-id',name:'Копия.docx'},review:{manual_review:['Проверьте страницы']}};}`});
  await page.addScriptTag({path:path.join(root,'report-format.js')});
  await page.evaluate(()=>CloudReportForm.attach({id:'source-id',name:'Исходный.docx'},{version_id:'original-version'},document.querySelector('#mount')));
  // Fill unrelated required metadata once so this test exercises real form submission.
  await page.evaluate(()=>{
   document.querySelectorAll('details').forEach(e=>e.open=true);
   document.querySelectorAll('input[required],textarea[required]').forEach(e=>{if(!e.value)e.value=e.type==='number'?'2026':'Синтетические данные';});
  });
  const captions=page.getByLabel('Подписи таблиц — по одной на строке, в порядке документа',{exact:true});
  const breaks=page.getByLabel('Переносы таблиц — после строк',{exact:true});
  const submit=page.getByRole('button',{name:'Собрать отчёт НИР',exact:true});
  await captions.fill('Первая таблица\nВторая таблица');
  await page.getByLabel('Повторять первые строки заголовка таблиц',{exact:true}).fill('1');
  for(const text of ['3, 3\n-','1\n-','3, 5','3.5\n-','0\n-','\n3, 5']){
   await breaks.fill(text);await submit.click();
   assert.equal(await page.evaluate(()=>calls.length),0,'invalid request sent: '+text);
   assert(await page.locator('.cw-report-result').innerText());
  }
  await breaks.fill('3, 5\n-');
  for(const width of [1280,390]){
   await page.setViewportSize({width,height:1000});
   assert(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth+1),'overflow '+width);
  }
  await submit.click();await page.getByText('Отчёт сохранён. Исходный файл не изменён.',{exact:true}).waitFor();
  const first=await page.evaluate(()=>calls[0]);
  assert.equal(first.method,'POST');assert.equal(first.url,'/api/files/source-id/format');assert.equal(first.body.version,'original-version');
  assert.deepEqual(first.body.report.objects,{tables:['Первая таблица','Вторая таблица'],figures:[],table_header_rows:1,number_formulas:false,table_break_rows:[[3,5],[]]});
  assert(!('tableBreaks' in first.body.report));
  assert.equal(await breaks.inputValue(),'3, 5\n-');
  await breaks.fill('');await submit.click();
  const second=await page.evaluate(()=>calls[1]);assert(!('table_break_rows' in second.body.report.objects));
  assert.deepEqual(errors,[]);
  console.log(JSON.stringify({mockApi:true,tableMapping:true,invalidBreaksBlocked:true,originalVersion:true,optionalBreaks:true,widths:[1280,390],pageErrors:errors}));
 }finally{await browser.close();}
})().catch(e=>{console.error(e);process.exitCode=1;});
