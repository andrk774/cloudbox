const {test}=require('node:test'),assert=require('node:assert/strict');
const src=require('node:fs').readFileSync('web/static/views.js','utf8');
const checks=require('node:vm').runInNewContext(src.slice(src.indexOf('async function cloudChecks'),src.indexOf('function cloudSetup'))+';cloudChecks');
test('local login and independent file toggles',async()=>{
 const rows=await checks(false,async(m,url)=>{
  assert.equal(m,'GET');
  return url.endsWith('status')?{password_login:true}:{settings:{mode:'off',disable_duplicates:true}};
 });
 assert.equal(rows[0][1],'Включён');
 assert.match(rows[2][1],/версий включено.*копий выключен/);
 assert.match(rows[3][1],/выключена/);
});
test('failed model settings do not hide Mango ID',async()=>{
 const rows=await checks(true,async(m,url)=>{
  if(url.endsWith('ai'))throw Error();
  return {mango_id:true,password_login:false};
 });
 assert.equal(rows[0][1],'Включён');
 assert.match(rows[3][1],/Не удалось/);
});
