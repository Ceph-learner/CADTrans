// Task details are built only while the user has the panel open.
// Reuse the normal status poll. No timer or second list of jobs.
(() => {
  'use strict';
  const nameOf=p=>base(p)||'文件';
  const safeNumber=n=>Number.isFinite(n)&&n>=0?n:0;
  const pct=n=>Math.round(Math.min(1,safeNumber(n))*100);
  const list=arr=>Array.isArray(arr)?arr:[];
  const currentPanel=()=>CADFloat.byId('task-details');
  const showingLogs=()=>!!CADFloat.find('#task-details:not([hidden]) #logpre');
  const native=()=>document.documentElement.classList.contains('desktop-window');
  function doc(path,what){
    if(!path)return '';
    const p=esc(path),name=esc(nameOf(path));
    const copy=native()
      ? `<button class="btn sm ghost" data-act="savecopy" data-p="${p}" title="选择文件夹并保存另一份">另存</button>`
      : S.demo?'' : `<a class="btn sm ghost" href="/api/download?path=${encodeURIComponent(path)}" download="${name}">下载</a>`;
    return `<div class="task-file">
      <div class="task-filename" title="${p}"><span>${esc(what)}</span><b>${name}</b></div>
      <div class="task-file-actions" role="group" aria-label="${name}">
        <button class="btn sm" data-act="opendocument" data-p="${p}">打开</button>
        <button class="btn sm ghost" data-act="openfile" data-p="${p}">定位</button>${copy}
      </div></div>`;
  }
  function fileRows(j){
    const byFile=new Map();
    for(const d of CADFlow.drawingChecks(j)){
      if(!byFile.has(d.file))byFile.set(d.file,[]);
      byFile.get(d.file).push(d);
    }
    const rows=list(j.files).map((f,i)=>{
      const stage=f.err||f.stage||f.status||'排队中';
      const result=(byFile.get(f)||[]).map(o=>doc(o.path,o.name||'成图')).join('');
      const counts=`${safeNumber(f.ents)} 个对象 · 已写入 ${safeNumber(f.replaced)} 处 · 失败 ${safeNumber(f.failed)} 处`;
      return `<article class="task-drawing">
        <header class="task-meta"><b>${i+1}　${esc(f.name||nameOf(f.src))}</b>
          <small>${esc(f.ver?'DWG '+f.ver:'版本待识别')}</small></header>
        <div class="task-progress ${f.err?'task-error':''}"><span>${esc(stage)}</span>
         ${f.err?'':`<progress max="100" value="${pct(f.progress)}" aria-label="单图当前阶段"></progress><small>${pct(f.progress)}%</small>`}</div>
        <div class="task-counts">${counts}${f.reviewCount?' · 需复核 '+safeNumber(f.reviewCount)+' 处':''}</div>
        ${doc(f.src,'原图')}${result}
      </article>`;
    }).join('');
    const reports=doc(j.report,'翻译对照表')+doc(j.notes,'交付须知');
    return (reports?' <section class="task-reports">'+reports+'</section>':'')+(rows||'<p>暂无图纸。</p>');
  }
  function sync(detail=S.detail){
    const pane=currentPanel(),j=detail?.job;
    if(!pane||!j||j.id!==pane.dataset.job)return;
    const pre=pane.querySelector('#logpre');
    if(pre){
      const log=detail.log||'暂无日志';
      if(log===pre.textContent)return;
      const pos=pre.scrollTop;
      pre.textContent=log;
      pre.scrollTop=pane.querySelector('#task-follow').checked?pre.scrollHeight:pos;
    }else{
      const parent=pane.querySelector('#task-files');
      const os=fileRows(j);
      if(os===parent.lastHTML)return;
      const top=parent.scrollTop;
      const active=parent.contains(parent.ownerDocument.activeElement)?parent.ownerDocument.activeElement:null;
      parent.innerHTML=parent.lastHTML=os;
      // Results may be inserted above the current row while a keyboard user
      // is reading. Return to the same document and action, never an index.
      if(active&&active!==parent){
        const same=[...parent.querySelectorAll('button,a')].find(el=>
          el.tagName===active.tagName&&el.dataset.act===active.dataset.act&&
          el.dataset.p===active.dataset.p&&el.getAttribute('href')===active.getAttribute('href'));
        (same||parent).focus({preventScroll:true});
      }
      parent.scrollTop=top;
    }
  }
  async function loadLog(pane){
    const id=pane.dataset.job;
    if(S.demo||!id)return;
    const when=S.detailRequest;
    try{
      const r=await call('/api/job?id='+encodeURIComponent(id)+'&brief=1&logs=1');
      if(pane===currentPanel()&&S.cur===id&&S.detailRequest===when)sync(r);
    }catch(e){if(pane===currentPanel())toast('日志暂时无法更新。'+e.message)}
  }
  function open(logs=false){
    const j=curJob();if(!j)return toast('请先打开一个任务。');
    const title=esc(j.name||'当前任务');
    openModal(`<div class="dlg" id="task-details" data-job="${esc(j.id)}">
        <h3 title="${title}">${title}</h3>
        <div class="task-tabs"><div class="seg2" role="group" aria-label="任务详情">
         <button class="${logs?'':'on'}" data-act="taskfiles" aria-pressed="${!logs}">图纸与成果</button>
         <button class="${logs?'on':''}" data-act="logs" aria-pressed="${logs}">运行日志</button></div>
        ${logs?'<label><input type="checkbox" id="task-follow" checked> 跟随最新</label>':'<small>进度按每张图的当前阶段显示</small>'}</div>
        ${logs?'<pre id="logpre" tabindex="0" aria-label="最近运行日志"></pre>':'<div id="task-files" tabindex="0"></div>'}
        <div class="row">${logs?'<button class="btn ghost" data-act="copylog">复制日志</button>':'<button class="btn ghost" data-act="openfolder">打开输出文件夹</button>'}</div></div>`);
    sync();
    if(logs){
      const pre=$('#logpre');
      $('#task-follow').onchange=e=>{if(e.target.checked)pre.scrollTop=pre.scrollHeight};
      pre.addEventListener('wheel',e=>{if(e.deltaY<0)$('#task-follow').checked=false},{passive:true});
      loadLog(currentPanel());
    }
  }
  function defaults(){
    const paths=list(cv('glossaries'));
    return `<div class="grp"><h4>新任务的默认术语表</h4>
      <div class="slist task-defaults">
        <p>可在导入时单独增删。已放入图纸的任务继续用自己的清单。</p>
        ${paths.map((p,i)=>`<div class="task-glo"><span title="${esc(p)}">${esc(nameOf(p))}</span>
          <button class="btn sm ghost" data-act="dropdefault" data-i="${i}" aria-label="移除 ${esc(nameOf(p))}">移除</button></div>`).join('')}
        <div class="task-glo-buttons"><button class="btn sm" data-act="pickdefault">添加术语表</button>
        ${S.set.glossaries.length?'<button class="btn sm ghost" data-act="usedefaults">使用导入页的清单</button>':''}</div>
      </div></div>`;
  }
  function remember(paths){
    const prev=list(cv('glossaries'));
    const matches=prev.length===S.set.glossaries.length&&prev.every((p,i)=>CADFlow.samePath(p,S.set.glossaries[i]));
    const next=[];
    for(const p of paths){
      if(typeof p==='string'&&p.trim()&&!next.some(k=>CADFlow.samePath(k,p)))next.push(p);
    }
    if(!S.files.length&&!S.handoff&&matches)S.set.glossaries=next.slice();
    setCfg('glossaries',next,true);
    renderSettings();
  }
  async function saveCopy(t){
    if(S.demo)return toast('演示模式不会保存文件。');
    if(t.disabled||S.savingDocument||S.cur!==currentPanel()?.dataset.job)return;
    const id=S.cur,path=t.dataset.p;
    S.savingDocument=true;t.disabled=true;
    try{
      const r=await call('/api/save-document',{method:'POST',body:JSON.stringify({id,path})});
      if(r.cancelled)return;
      if(!r.path)throw new Error('没有收到保存结果');
      if(S.cur===id&&currentPanel()){
        const panel=currentPanel();
        let note=panel.querySelector('.task-saved');
        if(!note){
          note=document.createElement('p');
          note.className='task-saved';note.setAttribute('role','status');
          panel.querySelector('.row').before(note);
        }
        note.textContent='已另存到 '+r.path;
      }else toast('已另存 '+base(r.path));
    }catch(e){toast('未能另存。'+e.message)}
    finally{S.savingDocument=false;t.disabled=false}
  }
  const actions={
    taskfiles(){open(false)},
    copylog(){const text=$('#logpre')?.textContent;if(text)copyText(text)},
    async opendocument(t){
      if(S.demo)return toast('演示模式不会打开文件。');
      try{await call('/api/open?path='+encodeURIComponent(t.dataset.p))}
      catch(e){toast('请点「定位」查看文件。'+e.message)}
    },
    savecopy:saveCopy,
    async pickdefault(){
      try{
        const data=await call('/api/pick?kind=glossary');
        if(!data?.paths?.length||SV.view!=='mem'||!$('#setp').classList.contains('on'))return;
        remember([...list(cv('glossaries')),...data.paths]);
      }catch(e){toast('选择失败。'+e.message)}
    },
    dropdefault(t){remember(list(cv('glossaries')).filter((_,i)=>i!==Number(t.dataset.i)))},
    usedefaults(){remember(S.set.glossaries)},
    async historyrefresh(t){
      // Keep keyboard focus on Refresh while its request is in flight.
      if(t.hasAttribute('aria-busy'))return;
      t.setAttribute('aria-busy','true');
      try{toast(await refreshJobs()?'任务列表已刷新':'暂时无法刷新任务列表')}
      finally{t.removeAttribute('aria-busy')}
    }
  };
  window.CADTaskTools=Object.freeze({open,sync,showingLogs,defaults,actions});
})();
