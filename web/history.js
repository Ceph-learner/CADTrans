// Keep row controls alive across polls. A removal decision belongs to one
// specific preview, not to a row number, the current editor or a job name.
window.CADHistory = (() => {
  'use strict';
  function timestamp(j) {
    const date=String(j.created||'');
    const stamp=date.replace(/[-: ]/g,'');
    const m=/^(\d{8})-(\d{6})-(\d{3})$/.exec(j.id);
    return m && stamp===m[1]+m[2] ? date+'.'+m[3] : date||j.id;
  }
  function row(d,j) {
    const el=d.createElement('div');
    el.dataset.id=j.id;
    el.innerHTML=`<i class="dot"></i><div class="tj">
      <div role="button" tabindex="0" data-act="openjob">
        <div class="n"></div><div class="draft-n" hidden></div>
        <div class="m history-date"></div><div class="m history-info"></div>
      </div>
      <button class="del" data-act="deljob" aria-label="删除任务" title="删除任务">${IC.trash}</button>
      <button class="del" data-act="jobfolder" aria-label="打开输出文件夹" title="打开输出文件夹">${IC.folder}</button>
    </div>`;
    for(const b of el.querySelectorAll('[data-act]'))b.dataset.id=j.id;
    const open=el.querySelector('[data-act=openjob]');
    open.onkeydown=e=>{
      if(e.key==='Enter'||e.key===' '){
        e.preventDefault();
        if(!e.repeat)open.click();
      }
    };
    return el;
  }
  function update(el,j) {
    const count=CADReviewShelf.count(j.id),direction=jobDirLbl(j);
    const info=`${ST[j.status]||j.status} · ${direction?direction+' · ':''}${j.fileCount} 张${j.entryCount?' · '+j.entryCount+' 条':''} · ${Math.round((j.progress||0)*100)}%`;
    el.className='ti '+stClass(j.status);
    el.querySelector('.tj').classList.toggle('cur',j.id===S.cur);
    const label=el.querySelector('.n');
    if(label.textContent!==j.name)label.textContent=label.title=j.name;
    const draft=el.querySelector('.draft-n');
    draft.hidden=!count;
    if(count)draft.textContent=count+' 条未保存';
    const date=el.querySelector('.history-date');
    const created=timestamp(j);
    if(date.textContent!==created)date.textContent=created;
    if(date.title!==j.id)date.title=j.id;
    const state=el.querySelector('.history-info');
    if(state.textContent!==info)state.textContent=info;
    el.querySelector('[data-act=deljob]').dataset.rev=CADFlow.revision(j);
  }
  function render(){
    const d=$('#drawer'),doc=d.ownerDocument;
    if(!d.querySelector('.dh')){
      d.innerHTML=`<div class="dh"><b>历史任务</b><button data-act="closeAll" aria-label="关闭历史任务"></button></div>
        <div class="history-actions">
          <button class="btn sm" data-act="newjob">＋ 新任务</button>
          <button class="btn sm" data-act="outroot" title="打开默认输出目录">打开输出目录</button>
          <button class="btn sm ghost" data-act="historyrefresh">刷新</button>
        </div>
        <button class="btn sm shelf-link" data-act="shelflist" hidden></button>
        <div class="tl"></div>`;
    }
    const count=CADReviewShelf.count(),link=d.querySelector('.shelf-link');
    link.hidden=!count;
    if(count)link.textContent='查看暂存修改 · '+count+' 条';
    const list=d.querySelector('.tl'),focus=doc.activeElement;
    const inside=list.contains(focus)||focus===link,scroll=S.drawer?list.scrollTop:0;
    const rows=new Map([...list.querySelectorAll('.ti')].map(el=>[el.dataset.id,el]));
    if(S.jobs.length)list.querySelector('.empty')?.remove();
    let next=list.firstElementChild;
    for(const j of S.jobs){
      const el=rows.get(j.id)||row(doc,j);
      rows.delete(j.id);
      update(el,j);
      if(el!==next)list.insertBefore(el,next);
      next=el.nextElementSibling;
    }
    for(const el of rows.values())el.remove();
    if(!list.childElementCount)list.innerHTML='<div class="empty">还没有任务</div>';
    CADPanels.mount(d,'history');
    if(inside&&S.drawer&&CADPanels.topLayer(doc)===d){
      const target=focus.isConnected&&!focus.hidden?focus:d.querySelector('[data-act=historyrefresh]');
      if(target!==doc.activeElement)target.focus({preventScroll:true});
    }
    list.scrollTop=scroll;
    const request=S.confirmDel;
    if(request?.preview&&!request.pending&&active(request)&&!unchanged(request)){
      fail(request,'任务已更新或移除，请关闭后重新核对。');
    }
  }

  function pathKey(value){
    // Match Windows separators and path boundaries, including a pending
    // paste from the import screen that has not yet reached the server.
    const path=String(value||'').trim().replace(/\\/g,'/').replace(/^\/\/\?\/(UNC\/)?/i,'');
    const parts=[];
    for(const part of path.toLowerCase().split('/')){
      if(!part||part==='.')continue;
      if(part==='..')parts.pop();
      else parts.push(part.replace(/[ .]+$/,''));
    }
    return parts.join('/');
  }
  function selected(p){
    const dir=pathKey(p.outDir);
    if(!dir)return false;
    return [...S.files.map(f=>f.path),...(S.set.glossaries||[]),...(cv('glossaries')||[])]
      .some(value=>{const file=pathKey(value);return file===dir||file.startsWith(dir+'/')});
  }
  function bytes(n){
    if(n<1024)return n+' B';
    const i=Math.min(3,Math.floor(Math.log2(n)/10));
    return (n/1024**i).toFixed(1)+' '+['B','KB','MB','GB'][i];
  }
  function unchanged(r){
    const j=S.jobs.find(j=>j.id===r.id);
    return !!j&&CADFlow.revision(j)===r.revision&&
      (S.cur!==r.id||!!curJob()&&CADFlow.revision(curJob())===r.revision);
  }
  function active(r){
    return S.confirmDel===r&&r.box===CADFloat.byId('history-delete')&&r.box.closest('#modal.on');
  }
  function blocked(id){
    if(S.busy||S.busyNav||S.savingDocument||S.uploads)return '正在处理其他操作，请稍后重试。';
    if(CADReviewShelf.count(id))return '请先切回任务，保存或放弃暂存的修改。';
    if(id===S.cur&&nEdits())return '请先保存当前任务的校对。';
    if(id===S.cur&&CADReviewRecovery.pending(curJob()))return '正在检查上次校对，请稍候。';
    return '';
  }
  function showError(r,text){
    const note=r.box.querySelector('.delete-error');
    note.textContent=text;
    note.hidden=false;
    r.box.querySelector('.panel-content').scrollTop=0;
  }
  function fail(r,text){
    r.preview=null;
    const box=r.box;
    box.removeAttribute('aria-busy');
    const loading=box.querySelector('.delete-loading');
    if(loading)loading.remove();
    const option=box.querySelector('[data-recycle]');
    if(option)option.disabled=true;
    box.querySelector('[data-act=dodel]').disabled=true;
    showError(r,text);
  }
  function choice(r){
    const p=r.preview,box=r.box,check=box.querySelector('[data-recycle]');
    const recycle=check.checked&&!check.disabled;
    box.querySelector('h3').textContent=recycle?'删除历史并回收成果？':'删除历史任务？';
    box.querySelector('[data-act=dodel]').textContent=recycle?'删除并回收成果':'仅删除历史';
    box.querySelector('.delete-kept').textContent=!recycle&&p.hasOutput?'原图、导入副本和成果保留。':'原图和导入副本保留。';
    const alert=box.querySelector('.delete-reason');
    alert.textContent=check.disabled||recycle?p.reason||'':'';
    alert.hidden=!alert.textContent;
    if(recycle&&!alert.hidden)alert.scrollIntoView({block:'nearest'});
  }
  function ready(r,p){
    if(!unchanged(r)||p?.id!==r.id||p.revision!==r.revision)throw new Error('任务已更新或移除，请关闭后重新核对。');
    if(typeof p.token!=='string'||!p.token.trim()||!(p.files==null||Array.isArray(p.files))||
       p.canRecycle&&(!p.hasOutput||!pathKey(p.outDir))||
       !Number.isSafeInteger(p.bytes)||p.bytes<0||typeof p.canRecycle!=='boolean'||typeof p.hasOutput!=='boolean'){
      throw new Error('未能核对删除范围，请取消后重试。');
    }
    const files=p.files||[],box=r.box;
    if(p.hasOutput&&selected(p)){
      p.canRecycle=false;
      p.reason='本次成果已选作待翻译图纸或术语表，不能回收。';
    }
    const content=box.querySelector('.delete-loading');
    content.className='delete-summary';
    content.innerHTML=`<div class="delete-job"><b title="${esc(p.name)}">${esc(p.name)}</b><time title="${esc(r.id)}">${esc(timestamp(p))}</time></div>
      <div>永久删除任务记录、校对稿、标记清单和工作副本。<br><span class="delete-kept"></span></div>
      ${p.hasDraft?'<div class="delete-caution">有未恢复的校对草稿，删除后无法找回。</div>':''}
      ${p.hasAgentReply?'<div class="delete-caution">助手文件夹里有译文，删除后无法找回。如需使用，请先取消并导入译文。</div>':
        p.hasAgentFiles?'<div class="delete-caution">本次助手任务文件也会清除。请先确认助手已停止。</div>':''}
      ${p.hasMarks?'<div class="delete-caution">图纸有校对标记。如需无标记副本，请先到交付页另存。</div>':''}
      ${p.hasOutput?`<div class="delete-output">
        <div class="delete-meta"><strong>已识别成果 · ${files.length} 个文件 · ${bytes(p.bytes)}</strong>
          <button class="btn sm" data-act="jobfolder" data-id="${esc(r.id)}">打开成果目录</button></div>
        ${p.outDir?`<div class="delete-path">${esc(p.outDir)}</div>`:''}
        ${files.length?`<details><summary>查看文件名</summary><ul>${files.map(f=>`<li>${esc(f)}</li>`).join('')}</ul></details>`:''}
      </div>`:''}
      <div><label><input type="checkbox" data-recycle ${p.canRecycle?'':'disabled'}>同时将本次成果文件夹移到回收站</label>
      <div class="delete-reason" role="status"></div></div>`;
    r.preview=p;
    const check=box.querySelector('[data-recycle]');
    check.onchange=()=>{if(r.preview&&active(r))choice(r)};
    choice(r);
    box.removeAttribute('aria-busy');
    box.querySelector('[data-act=dodel]').disabled=false;
  }
  async function preview(t,e){
    e.stopPropagation();
    if(S.confirmDel||!t.isConnected||!S.drawer||CADPanels.topLayer(t.ownerDocument)!==$('#drawer'))return;
    const r={id:t.dataset.id,revision:Number(t.dataset.rev)};
    const reason=blocked(r.id);
    if(reason)return toast(reason);
    if(!unchanged(r))return toast('任务已更新，请重新打开任务核对。');
    openModal(`<div class="dlg" id="history-delete" aria-busy="true">
      <h3>删除历史任务？</h3>
      <div class="delete-error" role="alert" hidden></div>
      <div class="delete-loading" role="status">正在核对任务和成果…</div>
      <div class="row">
        <button type="button" class="btn" data-act="cancelModal" data-focus>取消</button>
        <button type="button" class="btn danger" data-act="dodel" disabled>仅删除历史</button>
      </div></div>`);
    r.box=CADFloat.byId('history-delete');
    S.confirmDel=r;
    // A held Enter from the previous action must never confirm a deletion.
    // An intentional Space press on the focused button remains accessible.
    r.box.querySelector('[data-act=dodel]').onkeydown=event=>{
      if(event.key==='Enter'||event.repeat)event.preventDefault();
    };
    try{
      const p=await call(CADFlow.controlURL('delete-preview',r),{method:'POST'});
      if(active(r))ready(r,p);
    }catch(err){
      if(active(r))fail(r,err.message);
    }
  }
  function applyRemoval(r,result){
    const index=S.jobs.findIndex(j=>j.id===r.id);
    // Invalidate a GET started before the write. The local result must
    // remain correct even if the next request is offline.
    S.jobsRequest=(S.jobsRequest||0)+1;
    S.jobs=S.jobs.filter(j=>j.id!==r.id);
    delete S.seen[r.id];
    if(S.prevSt)delete S.prevSt[r.id];
    if(S.cur===r.id){
      S.detailRequest=(S.detailRequest||0)+1;
      S.cur=null;S.detail=null;S.edits={};S.rv.lastId=null;
      setView(0);
    }else renderSteps();
    S.confirmDel=null;
    closeModal();
    if(S.drawer){
      render();
      const drawer=$('#drawer');
      const rows=drawer.querySelectorAll('[data-act=openjob]');
      (rows[Math.min(index,rows.length-1)]||drawer.querySelector('[data-act=newjob]')).focus({preventScroll:true});
    }
    const done=result.recycled?'已删除历史，成果已移到回收站。':result.keptOutput?'已删除历史，成果已保留。':'已删除历史。';
    toast(done+(result.warning||''));
    refreshJobs();
  }
  async function remove(t,e){
    const r=S.confirmDel;
    if(!e?.isTrusted||!r?.preview||r.pending||!active(r)||!r.box.contains(t)||t.disabled)return;
    if(CADPanels.topLayer(t.ownerDocument)!==r.box.parentElement)return;
    const reason=blocked(r.id);
    if(reason||!unchanged(r))return fail(r,reason||'任务已更新，请关闭后重新核对。');
    const check=r.box.querySelector('[data-recycle]'),recycle=check.checked;
    if(recycle&&(!r.preview.canRecycle||check.disabled||selected(r.preview))){
      return fail(r,'本次成果已选作待翻译图纸或术语表，不能回收。请取消后重新核对。');
    }
    const drawer=$('#drawer'),editor=$('#s2'),cancel=r.box.querySelector('[data-act=cancelModal]');
    const close=r.box.querySelector('[data-panel-close]');
    r.pending=true;S.busy=true;
    drawer.inert=editor.inert=true;
    check.disabled=t.disabled=cancel.disabled=close.disabled=true;
    r.box.setAttribute('aria-busy','true');
    r.box.tabIndex=-1;r.box.focus({preventScroll:true});
    const label=t.textContent;
    t.textContent='正在删除…';
    let result;
    try{
      result=await call(CADFlow.controlURL('delete',r),{
        method:'POST',headers:{'Content-Type':'application/json'},
        body:JSON.stringify({recycle,token:r.preview.token})
      });
      if(result?.ok!==true)throw new Error('未确认删除结果，请先刷新历史任务。');
    }catch(err){
      result=null;
      if(active(r)){
        t.textContent=label;
        cancel.disabled=close.disabled=false;
        fail(r,err.status?'删除失败。'+err.message:err.message);
        cancel.focus({preventScroll:true});
      }
    }finally{
      S.busy=false;r.pending=false;
      drawer.inert=!S.drawer;editor.inert=S.view!==2;
    }
    if(result&&active(r))applyRemoval(r,result);
  }

  // The offline walkthrough uses the same two-step contract. It never
  // requests the file system or a real recycle operation.
  function demo(url,body,d){
    const job=d?.job;
    if(!job||Number(url.searchParams.get('revision'))!==CADFlow.revision(job))throw new Error('演示任务已更新，请重新核对。');
    if(running(job))throw new Error('任务进行中，请先中断或等待完成。');
    const files=[...new Set(job.files.flatMap(f=>[...(f.outFiles||[]),f.out]).concat(job.report,job.notes).filter(Boolean))];
    const hasOutput=!!files.length,revision=CADFlow.revision(job);
    const token=JSON.stringify([job.id,revision,files]);
    if(url.pathname==='/api/job/delete-preview'){
      return {id:job.id,name:job.name,created:job.created,revision,outDir:job.outDir||'',
        files:files.map(base),bytes:files.length*524288,canRecycle:hasOutput,hasOutput,token,
        reason:hasOutput?'':'没有可回收的成果。',hasMarks:job.files.some(f=>f.reviewCount),hasDraft:false};
    }
    if(body.token!==token||typeof body.recycle!=='boolean'||body.recycle&&!hasOutput)throw new Error('演示任务已变化，请重新核对。');
    delete DEMO.jobs[job.id];
    return {ok:true,recycled:body.recycle,keptOutput:hasOutput&&!body.recycle};
  }
  return {render,demo,actions:{deljob:preview,dodel:remove}};
})();
