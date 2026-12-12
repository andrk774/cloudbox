'use strict';
window.CloudReportForm = (() => {
  function attach(node, full, target) {
    const fields = {}, sources = [], appendices = [], contributors = [];
    const fieldset = h('fieldset'), result = h('div', {'aria-live':'polite', class:'cw-report-result'});
    function field(parent, key, label, options={}) {
      const {multiline, ...attrs}=options;
      const control=h(multiline?'textarea':'input', {type:multiline?undefined:'text', rows:multiline?3:undefined,
        maxlength:500, 'aria-label':label, ...attrs});
      fields[key]=control;parent.append(h('label',null,label,control));return control;
    }
    function group(title, open=false) {
      const content=h('div',{class:'cw-report-fields'});
      fieldset.append(h('details',{open},h('summary',null,title),content));return content;
    }
    const title=group('1. Титульный лист',true);
    field(title,'organization','Полное название организации',{required:true});
    field(title,'abbreviation','Сокращённое название организации',{required:true,maxlength:150});
    field(title,'ministry','Министерство или ведомство (при наличии)');
    field(title,'udc','Индекс УДК',{required:true,maxlength:80});
    field(title,'research_number','Регистрационный номер НИР',{maxlength:150});
    field(title,'report_number','Регистрационный номер отчёта',{maxlength:150});
    field(title,'approver','Утверждающий: должность, инициалы и фамилия',{required:true,maxlength:300});
    field(title,'supervisor','Руководитель НИР: должность, степень, инициалы и фамилия',{required:true,maxlength:300});
    field(title,'topic','Тема НИР',{required:true});
    field(title,'title','Название отчёта',{required:true});
    fields.kind=h('select',{'aria-label':'Вид отчёта'},h('option',{value:'final'},'Заключительный'),h('option',{value:'interim'},'Промежуточный'));
    title.append(h('label',null,'Вид отчёта',fields.kind));
    const stage=field(title,'stage','Номер этапа',{type:'number',min:1,max:999});
    const stageVisibility=()=>{stage.parentElement.hidden=fields.kind.value!=='interim';stage.required=fields.kind.value==='interim';};
    fields.kind.onchange=stageVisibility;stageVisibility();
    field(title,'code','Шифр программы или темы (при наличии)',{maxlength:150});
    field(title,'city','Место составления отчёта',{required:true,maxlength:100});
    field(title,'year','Год отчёта',{type:'number',required:true,min:1900,max:2200,value:new Date().getFullYear()});
    title.append(h('p',{class:'hint'},'Регистрационные номера заполняются после присвоения. Для подписей будут оставлены места.'));
    const authors=group('2. Исполнители');
    const authorList=h('div',{class:'cw-report-items'});authors.append(authorList);
    function addAuthor(){
      if(contributors.length>=50)return;
      const entry={},panel=h('fieldset',{class:'cw-report-item'},h('legend',null,'Исполнитель'));
      for(const [key,label,maxlength] of [['role','Должность и степень',200],['name','Инициалы и фамилия',200],['sections','Выполненные разделы',300]]){
        entry[key]=h('input',{required:true,maxlength,'aria-label':label});panel.append(h('label',null,label,entry[key]));
      }
      panel.append(h('button',{type:'button',class:'btn',onclick:()=>{contributors.splice(contributors.indexOf(entry),1);panel.remove();}},'Удалить исполнителя'));
      contributors.push(entry);authorList.append(panel);
    }
    authors.append(h('button',{type:'button',class:'btn',onclick:addAuthor},'Добавить исполнителя'));addAuthor();
    const abstract=group('3. Реферат');
    field(abstract,'keywords','Ключевые слова: от 5 до 15, через запятую',{multiline:true,required:true,maxlength:1600});
    field(abstract,'abstract','Текст реферата',{multiline:true,required:true,maxlength:3000,rows:6,placeholder:'Объект, цель, методы, результаты, применение и эффективность работы'});
    abstract.append(h('p',{class:'hint'},'Объём, число таблиц, изображений, источников и приложений добавляются автоматически. Проверьте, что реферат помещается на одной странице.'));
    const sections=group('4. Введение, заключение и термины');
    field(sections,'introduction','Введение',{multiline:true,required:true,maxlength:20000,rows:5});
    field(sections,'conclusion','Заключение',{multiline:true,required:true,maxlength:20000,rows:5});
    field(sections,'terms','Термины — название и определение через тире',{multiline:true,maxlength:100000});
    field(sections,'abbreviations','Сокращения — обозначение и расшифровка через тире',{multiline:true,maxlength:100000});
    const sourceGroup=group('5. Использованные источники');
    sourceGroup.append(h('p',{class:'hint'},'Добавляйте в порядке первого упоминания. В тексте используйте ссылки [1], [2] и далее. Сервис не ищет и не придумывает источники.'));
    const sourceList=h('div',{class:'cw-report-items'});sourceGroup.append(sourceList);
    function addSource() {
      if(sources.length>=100)return;
      const entry={}, panel=h('fieldset',{class:'cw-report-item'}), legend=h('legend',null,'Источник');panel.append(legend);
      const type=h('select',{'aria-label':'Тип источника'},h('option',{value:'book'},'Книга'),h('option',{value:'article'},'Статья'),h('option',{value:'web'},'Электронный ресурс'));
      panel.append(h('label',null,'Тип источника',type));entry.kind=type;
      const controls={};
      for(const [key,label,required,attrs] of [
        ['authors','Авторы источника',false,{}],['title','Название источника',true,{}],
        ['year','Год публикации',true,{type:'number',min:1500,max:2200}],
        ['city','Город издания',true,{}],['publisher','Издатель',true,{}],
        ['journal','Название журнала',true,{}],['issue','Номер журнала',false,{}],
        ['pages','Страницы / число страниц',false,{}],['url','URL источника',true,{type:'url',maxlength:2048}],
        ['accessed','Дата обращения',true,{type:'date'}]
      ]) {const input=h('input',{type:'text',maxlength:1000,'aria-label':label,required,...attrs});entry[key]=input;controls[key]=h('label',null,label,input);panel.append(controls[key]);}
      const refresh=()=>{for(const [key,wrap] of Object.entries(controls)){
        const visible=!['city','publisher','journal','issue','pages','url','accessed'].includes(key)
          || type.value==='book'&&['city','publisher','pages'].includes(key)
          || type.value==='article'&&['journal','issue','pages'].includes(key)
          || type.value==='web'&&['url','accessed'].includes(key);
        wrap.hidden=!visible;entry[key].disabled=!visible;
      }entry.pages.required=type.value==='article';};type.onchange=refresh;refresh();
      panel.append(h('button',{type:'button',class:'btn',onclick:()=>{sources.splice(sources.indexOf(entry),1);panel.remove();renumber();}},'Удалить источник'));
      entry.panel=panel;entry.legend=legend;sources.push(entry);sourceList.append(panel);renumber();
    }
    function renumber(){sources.forEach((s,i)=>s.legend.textContent='Источник '+(i+1));}
    sourceGroup.append(h('button',{type:'button',class:'btn',onclick:addSource},'Добавить источник'));addSource();
    const apps=group('6. Приложения (необязательно)'), appList=h('div',{class:'cw-report-items'});apps.append(appList);
    apps.append(h('button',{type:'button',class:'btn',onclick:()=>{
      if(appendices.length>=20)return;
      const title=h('input',{required:true,maxlength:500,'aria-label':'Название приложения'}),text=h('textarea',{required:true,maxlength:20000,rows:5,'aria-label':'Текст приложения'});
      const a={title,text},panel=h('fieldset',{class:'cw-report-item'},h('legend',null,'Текстовое приложение'),h('label',null,'Название приложения',title),h('label',null,'Текст приложения',text),h('button',{type:'button',class:'btn',onclick:()=>{appendices.splice(appendices.indexOf(a),1);panel.remove();}},'Удалить приложение'));
      appendices.push(a);appList.append(panel);
    }},'Добавить приложение'));
    const objects=group('7. Таблицы, рисунки и формулы');
    const tables=field(objects,'tableTitles','Подписи таблиц — по одной на строке, в порядке документа',{multiline:true,maxlength:100000});
    const figures=field(objects,'figureTitles','Подписи рисунков — по одной на строке, в порядке документа',{multiline:true,maxlength:100000});
    const headerRows=field(objects,'headerRows','Повторять первые строки заголовка таблиц',{type:'number',min:0,max:10,value:1});
    const tableBreaks=field(objects,'tableBreaks','Переносы таблиц — после строк',{multiline:true,maxlength:100000});
    objects.append(h('p',{class:'hint'},'Необязательно. По одной строке для каждой подписанной таблицы: номера строк через запятую, например 12, 24. Для таблицы без переноса укажите «-». Считайте строки исходной таблицы с 1, включая заголовок. Каждая часть начнётся с новой страницы с подписью продолжения и повтором заголовка. Разрыв внутри объединённой ячейки не допускается. Проверьте, помещается ли каждая часть на страницу.'));
    const formulas=h('input',{type:'checkbox'});objects.append(h('label',null,formulas,'Нумеровать отдельные формулы Word (OMML)'));
    objects.append(h('p',{class:'hint'},'Подписи вводите без номера. Если заполняете список, укажите подпись для каждого объекта этого вида и удалите прежние подписи из основной части. Каждый рисунок и формула должны быть отдельным абзацем. Объединённые ячейки сохраняются. Переносы и расположение подписей проверьте перед печатью. Для повторяемого заголовка с рисунками, полями или закладками сначала подготовьте текстовый вариант.'));
    const books=group('8. Несколько книг');
    const bookTitles=field(books,'bookTitles','Названия всех книг — по одному на строке',{multiline:true,maxlength:6020});
    const bookNumber=field(books,'bookNumber','Номер создаваемой книги',{type:'number',min:1,max:20,value:1});
    const starts={};for(const [key,label] of [['first_page','Первый номер страницы'],['first_section','Первый номер раздела'],['first_table','Первый номер таблицы'],['first_figure','Первый номер рисунка'],['first_formula','Первый номер формулы']])starts[key]=field(books,key,label,{type:'number',min:1,max:99999,value:1});
    books.append(h('p',{class:'hint'},'Оставьте названия пустыми для одного отчёта. Каждая книга создаётся из своего DOCX. Укажите одинаковый список книг и общие реквизиты. После разбивки предыдущих книг на страницы задайте продолжение нумерации. В содержание первой книги войдут названия остальных книг.'));
    const output=group('9. Сохранение',true);
    const name=field(output,'copyName','Имя копии отчёта',{required:true,maxlength:240,value:node.name.replace(/\.docx$/i,'')+' — отчёт НИР.docx'});
    output.append(h('button',{type:'submit',class:'btn primary'},'Собрать отчёт НИР'));
    function definitions(value) {
      return value.split(/\r?\n/).filter(s=>s.trim()).map(line=>{const m=line.match(/^(.+?)\s+[—–-]\s+(.+)$/);if(!m)throw Error('Для каждого термина и сокращения укажите название — расшифровку');return {name:m[1].trim(),meaning:m[2].trim()};});
    }
    const form=h('form',{onsubmit:async e=>{
      e.preventDefault();
      try {
        const report=Object.fromEntries(Object.entries(fields).filter(([k])=>k!=='copyName').map(([k,c])=>[k,c.value.trim()]));
        report.year=Number(report.year);report.stage=report.kind==='interim'?Number(report.stage):0;
        report.authors=contributors.map(a=>Object.fromEntries(Object.entries(a).map(([key,c])=>[key,c.value.trim()])));
        report.keywords=report.keywords.split(',').map(s=>s.trim()).filter(Boolean);
        report.terms=definitions(report.terms);report.abbreviations=definitions(report.abbreviations);
        report.sources=sources.map(s=>Object.fromEntries(Object.entries(s).filter(([k,c])=>!['panel','legend'].includes(k)&&!c.disabled).map(([k,c])=>[k,k==='year'?Number(c.value):c.value.trim()])));
        report.appendices=appendices.map(a=>({title:a.title.value.trim(),text:a.text.value.trim()}));
        const lines=value=>value.split(/\r?\n/).map(s=>s.trim()).filter(Boolean);
        if(tables.value.trim()||figures.value.trim()||formulas.checked||tableBreaks.value.trim())report.objects={tables:lines(tables.value),figures:lines(figures.value),table_header_rows:Number(headerRows.value),number_formulas:formulas.checked};
        if(tableBreaks.value.trim()){
          const entries=tableBreaks.value.replace(/\r\n/g,'\n').replace(/\n$/,'').split('\n');
          report.objects.table_break_rows=entries.map(line=>{
            if(line.trim()==='-')return [];
            if(!/^\s*[1-9][0-9]*(?:\s*,\s*[1-9][0-9]*)*\s*$/.test(line))throw Error('Укажите номера строк через запятую или «-» для таблицы без переноса');
            const rows=line.split(',').map(Number);
            if(rows.some((n,i)=>!Number.isSafeInteger(n)||n<=(i?rows[i-1]:Number(headerRows.value))))throw Error('Строки переноса должны возрастать и находиться после заголовка таблицы');
            return rows;
          });
          if(entries.length!==report.objects.tables.length)throw Error('Для переносов укажите подпись и строку настроек для каждой таблицы');
        }
        if(bookTitles.value.trim())report.book={number:Number(bookNumber.value),titles:lines(bookTitles.value),...Object.fromEntries(Object.entries(starts).map(([k,c])=>[k,Number(c.value)]))};
        for(const key of ['tableTitles','figureTitles','headerRows','tableBreaks','bookTitles','bookNumber',...Object.keys(starts)])delete report[key];
        fieldset.disabled=true;result.textContent='Собираю отчёт…';
        const data=await api('POST','/api/files/'+node.id+'/format',{version:full.version_id,name:name.value,report});
        result.replaceChildren(h('p',null,'Отчёт сохранён. Исходный файл не изменён.'),h('a',{href:'/api/files/'+data.file.id+'/content'},'Скачать '+data.file.name),h('h4',null,'Перед печатью'),h('ul',null,...(data.review?.manual_review||[]).map(s=>h('li',null,s))));
      } catch(e) {result.textContent=e.message;} finally {fieldset.disabled=false;}
    }},fieldset,result);
    form.addEventListener('invalid',e=>{for(let p=e.target.parentElement;p&&p!==form;p=p.parentElement)if(p.tagName==='DETAILS')p.open=true;},true);
    target.append(h('section',{class:'cw-format cw-report'},h('h3',null,'Отчёт НИР по ГОСТ 7.32-2017'),h('p',{class:'hint'},'Выбранный DOCX используется как основная часть. Заголовки уровней 1–3 получают нумерацию. Титульный лист и остальные разделы задайте ниже. Документ с уже собранной структурой или несколькими разделами сначала подготовьте как основную часть. Этот режим работает без отправки документа ИИ.'),form));
  }
  return {attach};
})();
