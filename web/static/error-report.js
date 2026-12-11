/* Bounded code metadata only; no messages, document paths, user IDs or tokens. */
(() => {
  let budget=5,reset=Date.now();
  const send=(error,fallback='Error')=>{
    if(!state.me)return;
    if(Date.now()-reset>=60000){reset=Date.now();budget=5}if(budget--<=0)return;
    const names=['Error','TypeError','ReferenceError','SyntaxError','RangeError','URIError'];
    const type=error instanceof Error&&names.includes(error.name)?error.name:fallback,frames=[];
    for(const line of String(error instanceof Error?error.stack||'':'').split('\n')){
      const match=line.match(/(https?:\/\/[^\s)]+):(\d+):(\d+)\)?$/);if(!match)continue;
      try{const url=new URL(match[1]);if(url.origin===location.origin&&/^\/[a-zA-Z0-9_-]{1,80}\.js$/.test(url.pathname))frames.push('/web'+url.pathname+':'+match[2]+':'+match[3])}catch{}
    }
    void api('POST','/api/diagnostics/events',{source:'web',event:{type,component:'web',frames:frames.slice(0,12)}}).catch(()=>{});
  };
  window.addEventListener('error',e=>{if(e.error)send(e.error)});
  window.addEventListener('unhandledrejection',e=>send(e.reason,'UnhandledRejection'));
})();
