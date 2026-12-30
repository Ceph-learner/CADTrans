// 本机助手目录、扫描和查找。工具教程来自本地文件。
(() => {
  'use strict';
  const common=['workbuddy','doubao','codex','deepseekharness'];
  const aliases={
    workbuddy:['腾讯','腾讯工作助手','tencent','work buddy','workbuddy ai','wb'],
    doubao:['字节','字节跳动','抖音','火山','bytedance','dou bao'],
    codebuddy:['腾讯','tencent','workbuddy code','workbuddy code cn','codebuddy cn'],
    tongyi:['阿里','阿里巴巴','通义','千问','qianwen','tongyiqianwen','qwen'],
    lingma:['通义','阿里','灵码'],qwen:['阿里','千问代码'],qoder:['阿里'],
    deepseekharness:['dsh','deepseek harness','deepseek harness desktop','深度求索','深度求索工具'],
    kimi:['月之暗面','moonshot'],kimicli:['月之暗面','moonshot'],
    codex:['openai','gpt'],claude:['anthropic','克劳德'],claudecode:['anthropic','克劳德'],
    gemini:['谷歌','google','双子座'],antigravity:['谷歌','google'],
    vscode:['微软','github','copilot'],kiro:['亚马逊','aws','amazon'],
    trae:['字节','bytedance'],traecn:['字节','bytedance'],generic:['通用','其他','tongyong','qita']
  };
  const normalize=value=>String(value||'').normalize('NFKD').toLowerCase().replace(/[\u0300-\u036f\s._/()·（）-]+/g,'');
  const escape=s=>String(s??'').replace(/[&<>"']/g,c=>({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c]));
  function catalog(rows){
    const docs=window.CADAssistants||{},all=new Map();
    for(const row of rows||[]){
      if(row?.id&&row.id!=='generic'&&Object.hasOwn(docs,row.id))all.set(row.id,{...row,mode:row.mode||'direct'});
    }
    for(const [id,doc] of Object.entries(docs)){
      if(!all.has(id))all.set(id,{id,name:doc.name||id,mode:'manual'});
    }
    for(const [id,name] of [['workbuddy','WorkBuddy'],['doubao','豆包'],['codex','Codex'],['deepseekharness','DeepSeek Harness'],['generic','通用助手']]){
      if(!all.has(id))all.set(id,{id,name,mode:id==='doubao'?'files':'manual'});
    }
    for(const c of all.values()){
      const doc=docs[c.id];
      c.name=({codex:'Codex',deepseekharness:'DeepSeek Harness',workbuddy:'WorkBuddy',doubao:'豆包'})[c.id]||c.name||doc?.name||c.id;
      if(Array.isArray(doc?.steps)&&!doc.steps.length)c.mode='files';
      if(!c.found&&c.mode==='direct')c.mode='manual';
    }
    // An installed application is stronger evidence than a leftover folder.
    // Prefer known defaults only among candidates with the same evidence.
    const rank=c=>c.current&&!c.disabled&&!c.err?0:c.found&&c.has?1:
      c.found&&!configOnly(c)?2:c.found?3:c.id==='generic'?4:5;
    const pinRank=c=>common.includes(c.id)?common.indexOf(c.id):common.length;
    return [...all.values()].sort((a,b)=>rank(a)-rank(b)||pinRank(a)-pinRank(b));
  }
  // 打开页面时扫描一次。向导切换、重开、任务页可共享这个结果。
  let cached=null,pending=null;
  function scan(api,retry=false){
    if(pending)return pending;
    if(cached&&!retry)return Promise.resolve(cached);
    const ctrl=new AbortController();
    let timer;
    const deadline=new Promise((_,fail)=>{
      timer=setTimeout(()=>{fail(new Error('timeout'));ctrl.abort()},6500);
    });
    pending=Promise.race([api('/api/mcp/clients',{signal:ctrl.signal}),deadline]).then(result=>{
      if(!Array.isArray(result?.clients))throw new Error('无效的助手列表');
      return {clients:catalog(result.clients),error:''};
    }).catch(()=>({clients:catalog([]),error:'无法自动查找本机助手。可重新检查，或手动选择。'})).then(result=>{
      cached=result;
      return result;
    }).finally(()=>{clearTimeout(timer);pending=null});
    return pending;
  }
  function matches(clients,value){
    const q=normalize(value);
    if(!q)return [];
    return clients.map(c=>{
      const names=[c.id,c.name,window.CADAssistants?.[c.id]?.name,...(aliases[c.id]||[])].filter(Boolean).map(normalize);
      const score=names[0]===q?0:names.includes(q)?1:names.some(n=>n.startsWith(q))?2:names.some(n=>n.includes(q))?3:4;
      return {c,score};
    }).filter(r=>r.score<4).sort((a,b)=>a.score-b.score).map(r=>r.c);
  }
  function configOnly(c){return /^(?:用户配置|配置目录|配置文件)$/.test(c?.detectedBy||'')}
  function online(info,id){
    return info?.mcpClients?.find(c=>CADFlow.samePath(c.exe,info.exe)&&CADFlow.matchAssistant(c.name,id));
  }
  function status(c,verified,failed,active){
    if(c.id==='generic')return '其他本机助手';
    if(c.disabled)return '已停用';
    if(c.err)return '需检查';
    if(verified(c.id))return '已验证';
    if(active(c.id))return '在线 · 待测试';
    if(c.current)return '已配置';
    if(failed)return '可手动选择';
    if(!c.found)return '未检测到';
    if(c.has)return '路径待检查';
    if(configOnly(c))return '发现配置';
    return '已发现';
  }
  function mount(root,{clients=[],selected='',scanning=false,error='',verified=()=>false,active=()=>false,onPick,onRetry}){
    const scope=root.dataset.picker,compact=scope==='paste',side=compact||root.closest('.as-side');
    root.dataset.current=selected;
    root.classList.remove('as-searching');
    root.setAttribute('aria-busy',String(scanning));
    const found=clients.filter(c=>c.found||c.current||verified(c.id)||active(c.id));
    const priority=c=>verified(c.id)?2:active(c.id)?1:0;
    const detected=found.filter(c=>c.id!=='generic'&&!common.includes(c.id)).sort((a,b)=>priority(b)-priority(a));
    const configCount=found.filter(c=>configOnly(c)&&!c.current&&!verified(c.id)&&!active(c.id)).length;
    const summary=scanning?'正在查找本机 AI 助手…':error||(!found.length?'未发现本机助手，仍可手动选择。':
      (found.length>configCount?'找到 '+(found.length-configCount)+' 个助手'+(configCount?'，另有 '+configCount+' 份配置':''):'仅发现 '+configCount+' 份配置'));
    const retry=`<button type="button" class="as-retry" ${compact?'data-retry':'data-act="wrefresh"'} ${scanning?'disabled':''}>重新检查</button>`;
    const note=`<div class="as-summary"><span role="status" class="as-state ${scanning?'scanning':error?'failed':found.length?'found':''}">${escape(summary)}</span>${retry}</div>`;
    if(scanning){
      root.innerHTML=note;
      root.onclick=null;
      return;
    }
    const byId=k=>clients.find(c=>c.id===k);
    const title=c=>c.id==='generic'?'通用助手':c.name;
    const card=(c,style='')=>{
      const state=status(c,verified,!!error,active);
      const mark=c.err||c.disabled||c.has&&!c.current?'attention':verified(c.id)||active(c.id)||c.current?'online':c.found?'found':'absent';
      return `<button type="button" class="as-tool ${style}" data-mark="${mark}" data-tool="${escape(c.id)}" aria-pressed="${selected===c.id}" title="${escape(title(c)+' · '+state)}"><b>${escape(title(c))}</b><small>${escape(state)}</small></button>`;
    };
    const pins=common.map(byId).filter(Boolean).map(c=>card(c,'as-pin')).join('');
    const more=detected.length>4?`<button type="button" class="as-more" aria-expanded="false">另 ${detected.length-4} 个</button>`:'';
    const foundHtml=detected.length?`<div class="as-local" role="group" aria-label="本机其他助手"><span class="as-label">本机其他助手</span>${detected.map(c=>card(c)).join('')}${more}</div>`:'';
    const inputId=scope+'-search',listId=scope+'-matches';
    const search=`<div class="as-query"><svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true"><circle cx="10" cy="10" r="7"/><path d="m15 15 6 6"/></svg>
      <input id="${inputId}" type="search" autocomplete="off" spellcheck="false" role="combobox" aria-autocomplete="list" aria-expanded="false" aria-controls="${listId}" aria-label="搜索其他 AI 助手" placeholder="${side?'搜助手':'搜索名称或拼音'}">
    </div>`;
    const generic=byId('generic');
    const fallback=generic?`<button type="button" class="as-tool as-generic" data-tool="generic" aria-pressed="${selected==='generic'}" title="能操作电脑或读写本机文件的其他助手">通用助手</button>`:'';
    root.innerHTML=`<div class="as-head">${note}<div class="as-search">${search}${fallback}</div></div>
      <div id="${listId}" role="listbox" aria-label="匹配的助手" class="as-results" hidden></div>
      <div class="as-empty" role="status" hidden></div>
      <div class="as-pins" role="group" aria-label="常用助手">${pins}</div>
      ${foundHtml}`;
    const input=root.querySelector('input'),list=root.querySelector('.as-results'),message=root.querySelector('.as-empty');
    let cursor=-1,items=[];
    function highlight(){
      const options=list.querySelectorAll('[role=option]');
      options.forEach((el,i)=>el.setAttribute('aria-selected',String(i===cursor)));
      if(cursor>=0)input.setAttribute('aria-activedescendant',listId+'-'+cursor);
      else input.removeAttribute('aria-activedescendant');
    }
    function filter(){
      const query=input.value.trim(),all=matches(clients,query);
      items=all.slice(0,6);cursor=items.length?0:-1;
      input.setAttribute('aria-expanded',String(!!items.length));
      list.hidden=!items.length;
      root.classList.toggle('as-searching',!!items.length);
      list.innerHTML=items.map((c,i)=>`<button type="button" role="option" tabindex="-1" id="${listId}-${i}" data-tool="${escape(c.id)}"><b>${escape(title(c))}</b><small>${escape(status(c,verified,!!error,active))}</small></button>`).join('');
      message.hidden=!query||!!items.length&&all.length===items.length;
      message.textContent=message.hidden?'':items.length?'匹配到 '+all.length+' 个助手，继续输入可缩小范围。':'没有匹配的助手。请换个关键词，或选「通用助手」。';
      highlight();
    }
    function choose(id){
      if(!byId(id))return;
      input.value='';filter();onPick(id);
    }
    root.onclick=e=>{
      const b=e.target.closest('button');
      if(!b||b.disabled)return;
      if(b.dataset.tool)choose(b.dataset.tool);
      else if(b.classList.contains('as-more')){
        const open=b.parentElement.classList.toggle('expanded');
        b.setAttribute('aria-expanded',String(open));
        b.textContent=open?'收起':'另 '+(detected.length-4)+' 个';
      }else if(b.hasAttribute('data-retry'))onRetry?.();
    };
    input.oninput=filter;
    input.onkeydown=e=>{
      if(e.isComposing||e.keyCode===229){e.stopPropagation();return}
      if(e.key==='Escape'){
        e.preventDefault();e.stopPropagation();
        if(input.value){input.value='';filter()}else input.blur();
      }else if(e.key==='Enter'){
        e.preventDefault();e.stopPropagation();
        if(items[cursor])choose(items[cursor].id);
      }else if(items.length&&(e.key==='ArrowDown'||e.key==='ArrowUp')){
        e.preventDefault();e.stopPropagation();
        cursor=(cursor+(e.key==='ArrowDown'?1:-1)+items.length)%items.length;
        highlight();list.children[cursor].scrollIntoView({block:'nearest'});
      }
    };
  }
  // The Windows profile is authoritative across ports, WebView sessions,
  // upgrades and UI editions. Reuse the old browser keys for existing users.
  let lastChoice=null,chain=Promise.resolve(),saving=0,revision=0;
  function validChoice(value){
    const doc=window.CADAssistants?.[value?.id];
    return !!doc&&Object.hasOwn(window.CADAssistants,value.id)&&
      (value.route==='files'||value.route==='connect'&&(value.id==='generic'||doc.steps?.length>0));
  }
  function choice(info){
    const saved=info?.assistantChoice;
    if(validChoice(saved))return saved;
    if(saved?.route==='paste'&&validChoice({...saved,route:'files'}))return {id:saved.id,route:'files'};
    if(lastChoice&&!info?.assistantChoice)return lastChoice;
    try{
      const route=localStorage.getItem('cadtrans.d1.assistantRoute');
      const id=localStorage.getItem(route==='connect'?'cadtrans.d1.assistant':'cadtrans.paste.assistant');
      const old={id,route:!route||route==='paste'?'files':route};
      if(validChoice(old))return old;
    }catch(_){}
    return null;
  }
  function choiceName(info){
    const id=choice(info)?.id;
    return id==='generic'?'通用助手':window.CADAssistants?.[id]?.name||'';
  }
  function remember(api,info,id,route){
    const value={id,route};
    if(!validChoice(value))return Promise.reject(new Error('请重新选择助手和使用方式。'));
    const store=async()=>{
      const saved=info?.assistantChoice;
      if(info&&Object.hasOwn(info,'assistantChoice')&&(saved?.id!==id||saved?.route!==route)){
        const result=await api('/api/assistant-choice',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(value)});
        if(result.id!==id||result.route!==route)throw new Error('保存助手选择失败。');
      }
      if(info)info.assistantChoice=value;
      lastChoice=value;
      try{
        localStorage.setItem('cadtrans.d1.assistantRoute',route);
        localStorage.setItem(route==='files'?'cadtrans.paste.assistant':'cadtrans.d1.assistant',id);
      }catch(_){}
      return value;
    };
    ++saving;++revision;
    const promise=chain.then(store).finally(()=>{--saving;++revision});
    chain=promise.catch(()=>{});
    return promise;
  }
  window.CADAssistantSearch=Object.freeze({catalog,scan,matches,mount,configOnly,online,choice,choiceName,remember,
    saving:()=>saving>0,revision:()=>revision,current:()=>pending?null:cached});
})();
