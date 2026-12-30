// In-window drafts and the recovery journal have separate lifetimes.
// Only Save updates the revision used to generate a DWG.
(() => {
  'use strict';
  const shelf=window.CADReviewShelf;
  const pending=id=>shelf.list().find(v=>v.id===id);
  function guard(fn){
    if(S.busy||S.busyNav)return toast('正在处理当前任务，请稍候。');
    if(!S.cur||!nEdits())return fn();
    S.pendingNav=fn;
    S.navOwner=curJob();
    openModal(`<div class="dlg" id="review-guard"><h3>还有 ${nEdits()} 条校对没保存</h3>
      <div>可以留在这个窗口里，回来继续改。退出软件前仍要保存。</div>
      <div class="review-draft-actions">
        <button class="btn danger ghost" data-act="discardgo">放弃修改</button>
        <button class="btn" data-act="cancelModal">取消</button>
        <button class="btn primary" data-act="keepgo" data-focus>保留并切换</button>
      </div></div>`);
  }
  async function leave(keep){
    const j=curJob(),fn=S.pendingNav;
    if(!j||S.busy||S.busyNav||S.navOwner!==j||!fn)return;
    S.busyNav=true;
    const body=$('#s2');
    body.inert=true;
    try{
      if(keep){
        if(!shelf.keep(j,S.edits))return toast('请先保存当前任务，再切换。');
      }else if(!S.demo&&!await CADReviewRecovery.clear(j.id,CADFlow.revision(j)))return;
      S.navOwner=null;S.pendingNav=null;
      closeModal();S.edits={};
      await fn();
    }finally{
      S.busyNav=false;
      body.inert=S.view!==2;
      if(S.view===2&&curJob()===j&&!nEdits())renderReview();
    }
  }
  function showList(){
    const rows=shelf.list();
    openDrawer(false);
    if(!rows.length){closeModal();return}
    openModal(`<div class="dlg shelf-review"><h3>暂时保留的修改</h3>
      <div>切回任务可以继续校对。点「查看」可复制修改或放弃。</div>
      <div class="shelf-scroll">${rows.map(v=>`<div class="shelf-item">
        <span>${esc(v.name)} · ${v.count} 条</span>
        <button class="btn sm" data-act="shelfview" data-id="${esc(v.id)}">查看</button>
      </div>`).join('')}</div></div>`);
  }
  function view(id){
    const v=pending(id);if(!v)return showList();
    const key=esc(id);
    openModal(`<div class="dlg shelf-review"><h3>${esc(v.name)} · 暂存 ${v.count} 条</h3>
      <div>按词条编号、原文和手改译文排列。切回同一版本可继续编辑。</div>
      <pre tabindex="0">${esc(shelf.text(id))}</pre>
      <div class="review-draft-actions">
        <button class="btn danger ghost" data-act="shelfask" data-id="${key}">放弃修改</button>
        <button class="btn" data-act="shelfcopy" data-id="${key}">复制修改</button>
        ${S.jobs.some(j=>j.id===id)&&!(S.cur===id&&S.view===2)?`<button class="btn primary" data-act="shelfopen" data-id="${key}">返回任务</button>`:''}
      </div></div>`);
  }
  async function discard(t){
    if(S.busy||S.busyNav)return;
    const id=t.dataset.id,rev=Number(t.dataset.rev);
    const controls=t.closest('.dlg').querySelectorAll('button:enabled');
    S.busy=true;
    for(const b of controls)b.disabled=true;
    let ok=false;
    try{ok=await shelf.discard(id,rev)}
    finally{S.busy=false;for(const b of controls)b.disabled=false}
    if(!ok)return toast('未能清除修改，请核对当前任务。');
    if(t.isConnected)closeModal();
    if(S.drawer)renderDrawer();
    if(S.cur===id&&S.view===2)await selectJob(id,2);
    toast('已放弃这份暂存修改，保存过的校对稿不变。');
  }
  function restore(j,el){
    if(nEdits()||!shelf.count(j.id))return true;
    const kept=shelf.take(j);
    if(!kept)return true;
    if(kept.conflict){
      el.innerHTML=`<div class="wrap center shelf-review" id="shelf-conflict">
        <h1>任务已更新</h1>
        <p class="sub">保留的 ${kept.count} 条修改基于旧稿。请先复制对照，放弃旧修改后可继续编辑新稿。</p>
        <pre tabindex="0">${esc(shelf.text(j.id))}</pre>
        <div class="review-draft-actions">
          <button class="btn" data-act="shelfask" data-id="${esc(j.id)}">放弃旧修改</button>
          <button class="btn primary" data-act="shelfcopy" data-id="${esc(j.id)}">复制修改</button>
        </div></div>`;
      return false;
    }
    S.edits=kept.edits;
    const R=S.rv,first=Number(Object.keys(kept.edits)[0]);
    R.lastId=j.id;R.q='';R.filter=R.mode==='table'?'mod':'all';
    rebuildQueue(first);
    if(R.mode==='table'){positionTable(first);R.focusRow=first}
    toast('已带回 '+kept.count+' 条修改，核对后请保存。');
    return true;
  }
  function openTask(id){
    // openDrawer also updates the backdrop. Remove the preview first,
    // otherwise it observes an open modal and leaves a click-blocking layer.
    return guard(async()=>{
      // Even a clean editor may receive another keystroke while the new
      // task is loading. Keep the old task inert until the switch resolves.
      const review=$('#s2'),outer=!!S.busyNav;
      S.busyNav=true;review.inert=true;
      try{
        closeModal();openDrawer(false);
        await selectJob(id,shelf.count(id)?2:undefined);
      }finally{
        S.busyNav=outer;
        review.inert=outer||S.view!==2;
      }
    });
  }
  const actions={
    keepgo(){return leave(true)},
    discardgo(){return leave(false)},
    shelflist:showList,
    shelfopen(t){return openTask(t.dataset.id)},
    shelfview(t){view(t.dataset.id)},
    shelfcopy(t){const text=shelf.text(t.dataset.id);if(text)return copyText(text)},
    shelfask(t){
      const v=pending(t.dataset.id);if(!v)return;
      openModal(`<div class="dlg"><h3>放弃这 ${v.count} 条修改？</h3><div>「${esc(v.name)}」已经保存的校对稿和图纸都会保留。</div>
         <div class="review-draft-actions"><button class="btn" data-act="cancelModal" data-focus>取消</button>
         <button class="btn danger" data-act="shelfdiscard" data-id="${esc(v.id)}" data-rev="${v.revision}">确认放弃</button></div></div>`);
    },
    shelfdiscard:discard
  };
  window.CADReviewNav=Object.freeze({guard,restore,openTask,actions});
})();
