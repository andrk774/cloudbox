'use strict';
(() => {
  const D=window.MangoDocs,{t,el,icon,button,iconButton,api,toast}=D;
  const app=document.getElementById('app'),id=new URLSearchParams(location.search).get('id');
  let editor=null,session=null,node=null,closing=false,timer=null,polling=false,loaded=false;
  let status='opening',dirty=false,engineDirty=false,dirtyEpoch=0,saveEpoch=-1,version='',baseline='',savePending=false,queuedSave=false,queueTimer=null,pollFailures=0;
  let statusNode,titleNode,saveButton,banner,stage,toolbar;
  function setStatus(next,message){status=next;if(statusNode){statusNode.dataset.state=next;statusNode.replaceChildren(el('span',{class:'status-dot'}),message||t(next))}if(saveButton)saveButton.disabled=!loaded||closing||node?.can_write===false||savePending||queuedSave||status==='revoked'}
  function renderChrome(){const exit=iconButton(t('exit'),'arrow',leave);titleNode=el('div',{class:'editor-title'},el('strong',{},node?.name||t('editor')));statusNode=el('span',{class:'editor-status',role:'status'});titleNode.append(statusNode);saveButton=button(t('save'),requestSave,'primary','check');toolbar.replaceChildren(exit,el('a',{class:'brand',href:'/docs/',onclick:event=>{event.preventDefault();leave()}},el('span',{class:'brand-mark','aria-hidden':'true'},'m')),titleNode,saveButton,D.preferenceControls(renderChrome));setStatus(status);if(node?.can_write===false){banner.hidden=false;banner.textContent=t('readOnly')}}
  function stopEditor(){clearInterval(timer);clearTimeout(queueTimer);queuedSave=false;timer=null;loaded=false;try{editor?.destroyEditor()}catch{}editor=null}
  function showError(message,revoked=false){stopEditor();setStatus(revoked?'revoked':'error',revoked?t('revoked'):t('editorError'));stage.replaceChildren(el('div',{class:'empty'},icon(revoked?'lock':'file'),el('h2',{},t(revoked?'revoked':'editorError')),el('p',{},message),button(t('exit'),leave,'primary')))}
  function validateScriptURL(value){const url=new URL(value,location.origin);if(url.username||url.password||(url.protocol!=='https:'&&url.origin!==location.origin))throw new Error('Unsafe editor API URL');return url.href}
  function loadScript(url){return new Promise((resolve,reject)=>{if(window.DocsAPI?.DocEditor){resolve();return}const script=document.createElement('script');let finished=false;const timeout=setTimeout(()=>done(new Error(t('editorError')+': timeout')),30000);function done(error){if(finished)return;finished=true;clearTimeout(timeout);script.onload=null;script.onerror=null;if(error){script.remove();reject(error)}else resolve()}script.src=validateScriptURL(url);script.async=true;script.onload=()=>window.DocsAPI?.DocEditor?done():done(new Error(t('editorError')));script.onerror=()=>done(new Error(t('networkError')));document.head.append(script)})}
  async function mountEditor(reply,config){
    if(!reply.frame_url){await loadScript(reply.api_url);return new window.DocsAPI.DocEditor('office-editor',config)}
    const origin=new URL(reply.engine_origin).origin,frameURL=new URL(reply.frame_url);
    if(frameURL.origin!==origin||origin===location.origin||frameURL.pathname!=='/docs/frame/'+session||frameURL.search||frameURL.hash||frameURL.username||frameURL.password)throw new Error('Unsafe editor frame URL');
    if(frameURL.protocol!=='https:'&&!(['localhost','127.0.0.1','[::1]'].includes(frameURL.hostname)&&frameURL.protocol==='http:'))throw new Error('HTTPS editor required');
    const frame=el('iframe',{title:'Mango Docs editor',src:frameURL.href,sandbox:'allow-scripts allow-same-origin allow-downloads allow-forms',referrerpolicy:'no-referrer'});frame.style.cssText='border:0;width:100%;height:100%;display:block';
    let initialized=false,destroyed=false;
    const send=message=>frame.contentWindow?.postMessage({...message,session},origin);
    const handler=event=>{if(destroyed||event.source!==frame.contentWindow||event.origin!==origin||event.data?.session!==session||event.data?.kind!=='mango-docs-event')return;const {event:kind,data}=event.data;
      if(kind==='bridgeReady'){if(initialized)return;initialized=true;send({kind:'mango-docs-init',ticket:reply.engine_ticket,config:reply.config});return}
      if(!initialized)return;
      if(['onAppReady','onDocumentReady','onRequestClose'].includes(kind))config.events[kind]?.();
      else if(kind==='onDocumentStateChange')config.events[kind]?.({data:data===true});
      else if(kind==='onError')config.events[kind]?.({data:{errorDescription:String(data?.errorDescription||t('editorError')).slice(0,500)}});
    };
    window.addEventListener('message',handler);stage.replaceChildren(frame);
    return {destroyEditor(){destroyed=true;send({kind:'mango-docs-destroy'});window.removeEventListener('message',handler);frame.remove()}};
  }
  async function poll(){if(!session||closing||polling)return;polling=true;try{const data=await api('GET','/api/docs/sessions/'+encodeURIComponent(session));pollFailures=0;if(data.revoked||data.state==='revoked'){dirty=false;showError(t('revoked'),true);return}if(data.error||data.state==='error'){clearTimeout(queueTimer);queuedSave=false;savePending=false;setStatus('error',data.error||t('saveError'));return}const previous=version;version=data.version==null?version:String(data.version);if(data.state==='saving'){setStatus('saving');return}if(data.state==='saved'){
      // A previous saved snapshot does not prove that the latest browser edits are durable.
      const advanced=version&&version!==baseline;
      const coversEdits=savePending&&!engineDirty&&saveEpoch===dirtyEpoch;
      if(!queuedSave&&(!dirty||advanced&&coversEdits)){dirty=false;savePending=false;saveEpoch=-1;baseline=version;setStatus('saved');if(node?.can_write!==false)banner.hidden=true}
      else if(advanced&&savePending){savePending=false;saveEpoch=-1;baseline=version;setStatus(engineDirty?'dirty':'accepted');banner.hidden=true}
    }else if(!dirty&&!savePending&&data.state==='accepted')setStatus('accepted');
  }catch(err){pollFailures++;if(err.status===401||err.status===403||err.status===404){showError(t('sessionExpired'),true);return}if(pollFailures>=2)setStatus('error',t('networkError'));}finally{polling=false}}
  function requestSave(){
    if(!session||closing||!loaded||savePending||queuedSave)return;
    queuedSave=true;setStatus('saving');banner.hidden=false;banner.textContent=t('savingWait');
    // A force-save only includes changes already accepted by the engine. Wait
    // for its real clean event before fixing the epoch covered by this request.
    queueTimer=setTimeout(()=>{if(!queuedSave)return;queuedSave=false;setStatus('error',t('saveError'));banner.hidden=true},90000);
    void flushQueuedSave();
  }
  async function flushQueuedSave(){
    if(!queuedSave||engineDirty||savePending||closing||!loaded)return;
    clearTimeout(queueTimer);queuedSave=false;saveEpoch=dirtyEpoch;savePending=true;baseline=version;setStatus('saving');
    try{
      const result=await api('POST','/api/docs/sessions/'+encodeURIComponent(session)+'/save',{});
      if(result?.state==='error')throw new Error(result.error||t('saveError'));
      if(result?.state==='saved'){
        savePending=false;
        if(!engineDirty&&saveEpoch===dirtyEpoch){dirty=false;version=result.version==null?version:String(result.version);baseline=version;saveEpoch=-1;setStatus('saved')}
        else{saveEpoch=-1;setStatus(engineDirty?'dirty':'accepted')}
      }
      await poll();if(!savePending)banner.hidden=true;
    }catch(err){savePending=false;saveEpoch=-1;setStatus('error',err.message);toast(err.message)}
  }
  async function leave(){if(closing)return;if((dirty||savePending)&&!window.confirm(t('leaveWarning')))return;closing=true;stopEditor();if(session){try{await api('DELETE','/api/docs/sessions/'+encodeURIComponent(session))}catch{/* The server lease also expires. Navigation must remain possible after loss of access. */}}location.href='/docs/'}
  window.addEventListener('beforeunload',event=>{if(!closing&&(dirty||savePending)){event.preventDefault();event.returnValue=''}});
  document.addEventListener('visibilitychange',()=>{if(!document.hidden)poll()});
  async function openWithRetry(){
    for(let attempt=0;attempt<30;attempt++){
      if(closing)throw new Error(t('editorError'));
      try{return await api('POST','/api/docs/editor/'+encodeURIComponent(id),{lang:D.lang,theme:D.prefs.get('theme',document.documentElement.dataset.theme||'light')})}
      catch(err){if(err.status!==503||attempt===29)throw err;setStatus('opening',err.message);await new Promise(resolve=>setTimeout(resolve,1000))}
    }
  }
  async function start(){toolbar=el('header',{class:'editor-toolbar'});banner=el('div',{class:'editor-banner',hidden:true,role:'status'});stage=el('main',{class:'editor-stage'},el('div',{class:'empty'},icon('clock'),el('p',{},t('opening'))));app.replaceChildren(el('div',{class:'editor-shell'},toolbar,banner,stage));renderChrome();if(!id){showError(t('noEditorId'));return}try{node=await api('GET','/api/files/'+encodeURIComponent(id));document.title=node.name+' · Mango Docs';if(node.e2e)throw new Error(t('encryptedHint'));renderChrome();const reply=await openWithRetry();session=reply.session_id;if(!session||!reply.config||!reply.api_url)throw new Error(t('editorError'));const initial=await api('GET','/api/docs/sessions/'+encodeURIComponent(session));if(initial.revoked)throw new Error(t('revoked'));version=initial.version==null?'':String(initial.version);baseline=version;if(closing)return;stage.replaceChildren(el('div',{id:'office-editor'}));const config={...reply.config,width:'100%',height:'100%',events:{...(reply.config.events||{}),onAppReady:()=>{loaded=true;setStatus(dirty?'dirty':initial.state==='saved'?'saved':'accepted')},onDocumentReady:()=>{loaded=true;setStatus(dirty?'dirty':initial.state==='saved'?'saved':'accepted')},onDocumentStateChange:event=>{engineDirty=event?.data===true;if(engineDirty){dirty=true;dirtyEpoch++;if(!savePending)baseline=version;setStatus('dirty')}else if(dirty){setStatus(savePending||queuedSave?'saving':'accepted')}if(!engineDirty&&queuedSave)void flushQueuedSave()},onError:event=>{clearTimeout(queueTimer);queuedSave=false;savePending=false;setStatus('error',event?.data?.errorDescription||t('saveError'));toast(event?.data?.errorDescription||t('saveError'))},onRequestClose:leave}};editor=await mountEditor(reply,config);timer=setInterval(poll,5000);await poll()}catch(err){showError(err.message)}}
  start();
})();
