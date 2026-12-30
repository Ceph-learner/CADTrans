// The per-window capability is the only value stored in sessionStorage.
// Review text stays in memory and in a separate, revision-bound local file.
(() => {
  'use strict';
  const noop=()=>{};
  window.CADReviewRecovery={open:noop,changed:noop,pending:()=>false,clear:()=>true};
  if(top!==window||location.hostname!=='127.0.0.1'||!window.chrome?.webview?.postMessage)return;
  const seat='cadtrans.recovery.window';
  const fragment=location.hash.slice(1).split('&');
  const token=fragment.find(x=>/^reviewRecovery=[a-z0-9]{12,64}$/i.test(x));
  let key=token?.split('=')[1];
  if(key){
    const keep=fragment.filter(x=>x!==token).join('&');
    history.replaceState(history.state,'',location.pathname+location.search+(keep?'#'+keep:''));
    try{sessionStorage.setItem(seat,key)}catch(_){}
  }else{
    try{key=sessionStorage.getItem(seat)}catch(_){}
  }
  if(!key)return;

  const states=new Map();
  // A declined prompt belongs to this visit only. A later visit must probe
  // again, without retaining a large job object in the recovery journal.
  const deferredVisits=new WeakSet();
  const conflict='任务或临时草稿已更新，请保留本页修改，重新打开任务核对。';
  async function send(state,action,options={}){
    const signal=AbortSignal.timeout(9000);
    const res=await fetch('/api/review-recovery',{
      method:'POST',mode:'same-origin',redirect:'error',referrerPolicy:'no-referrer',cache:'no-store',signal,
      headers:{'Content-Type':'application/json','X-CADTrans-Recovery':key},
      body:JSON.stringify({action,id:state.id,revision:state.revision,stamp:state.stamp,...options})
    });
    const data=await res.json();
    if(!res.ok||data.ok!==true)throw new Error(res.status===409?conflict:(data.error||'无法读取临时草稿。'));
    return data;
  }

  // The confirmation is modal in both layouts. No keyboard shortcut in the
  // review pane should confirm, submit or discard while the choice is open.
  function ask(job,info,stale){
    const box=document.createElement('dialog');
    box.className='review-recovery';
    box.setAttribute('aria-labelledby','recovery-title');
    box.setAttribute('aria-describedby','recovery-detail');
    box.classList.add('panel-question');
    box.innerHTML=`<div class="panel-heading"><h2 id="recovery-title">${stale?'任务已有更新':'恢复上次未保存的校对？'}</h2>
      <button type="button" value="later" aria-label="关闭并保留草稿"></button></div>
      <p id="recovery-detail"></p>
      <pre hidden aria-label="旧草稿内容" tabindex="0" style="white-space:pre-wrap;overflow-wrap:anywhere;user-select:text;max-height:min(30vh,220px);overflow:auto;font:inherit;line-height:1.7;font-size:14px;padding:12px;background:var(--bg);border-radius:9px;margin:0 0 18px"></pre>
      <div class="question-actions">
        <button type="button" class="btn sec" value="discard">${stale?'放弃旧草稿':'放弃'}</button>
        ${stale?'<button type="button" class="btn primary" value="later" autofocus>暂不处理</button>':'<button type="button" class="btn primary" value="restore" autofocus>恢复</button>'}</div>`;
    CADPanels.closeButton(box.querySelector('.panel-heading button'));
    box.querySelector('p').textContent='「'+(job.name||job.id)+'」有 '+info.count+' 条未保存的修改。'+(stale?
      '旧稿仅供对照，不能恢复。暂不处理会保留旧稿，本次编辑请手动保存。':
      '恢复只会填入编辑区。点 × 或按 Esc 会保留草稿，本次新修改需手动保存。');
    if(stale){
      const preview=box.querySelector('pre');
      preview.textContent=Object.entries(info.previous||{}).map(([id,v])=>'ID '+id+'　'+(v||'（空译文）')).join('\n');
      preview.hidden=false;
    }
    document.body.append(box);
    return new Promise(resolve=>{
      box.onkeydown=e=>e.stopPropagation();
      box.oncancel=e=>{e.preventDefault();box.querySelector('[data-panel-close]').click()};
      box.onclick=e=>{
        const button=e.target.closest('button[value]');
        if(!button||!['later','discard','restore'].includes(button.value))return;
        box.close();box.remove();resolve(button.value);
      };
      box.showModal();
    });
  }

  function warn(state,message){
    if(!state.warned)state.notice(message);
    state.warned=true;
  }
  async function probe(s,job,current,restore){
    try{
      const info=await send(s,'probe');
      if(!info.stamp){s.ready=true;return}
      if(!current()){
        // A slow lookup must never overwrite changes already being typed.
        if(s.dirty)warn(s,'本任务另有临时草稿。请先保存正在编辑的内容。');
        return;
      }
      if(info.revision>s.revision)throw new Error(conflict);
      const choice=await ask(job,info,info.revision!==s.revision);
      if(!current())return;
      if(choice==='later'){
        s.deferred=true;deferredVisits.add(job);
        s.notice('草稿已保留。本次新修改请点「保存校对」。');
        return;
      }
      if(choice==='discard'){
        await send(s,'discard',{revision:info.revision,stamp:info.stamp});
      }else if(choice==='restore'){
        // Validate again after the choice, including updates by an assistant
        // while the modal was visible. Only update the in-memory editor.
        const {edits}=await send(s,'restore',{stamp:info.stamp});
        if(!current())return;
        const valid=new Set((job.entries||[]).map(e=>String(e.id)));
        if(!edits||!Object.keys(edits).length||Object.entries(edits).some(([id,v])=>!valid.has(id)||typeof v!=='string'))
          throw new Error('草稿词条与此任务不匹配，未恢复。');
        s.stamp=info.stamp;
        restore(edits);
        s.notice('已恢复 '+Object.keys(edits).length+' 条修改，请核对后保存。');
      }
      s.ready=true;
    }catch(e){
      warn(s,'未恢复临时草稿。'+e.message);
      s.failed=true;
    }finally{s.pending=false}
  }
  function open(job,current,restore,notice){
    if(!job?.entries?.length||!['waiting_finalize','done'].includes(job.status))return;
    const revision=CADFlow.revision(job);
    const last=states.get(job.id);
    if(last?.deferred&&last.revision===revision&&deferredVisits.has(job))return;
    if(last?.revision===revision&&(last.ready||last.pending||last.failed||last.dirty))return;
    const s={id:job.id,revision,stamp:'',pending:true,notice};
    states.set(job.id,s);
    s.queue=probe(s,job,current,restore);
  }

  async function discard(s){
    if(s.stamp){
      await send(s,'discard');
      s.stamp='';
    }
  }
  function flush(s){
    clearTimeout(s.timer);
    s.started=0;
    const edits={...s.edits};
    s.queue=s.queue.then(async()=>{
      if(!s.ready)return;
      if(Object.keys(edits).length){
        const response=await send(s,'write',{edits});
        s.stamp=response.stamp;
      }else await discard(s);
      s.warned=false;
    }).catch(e=>warn(s,'未能更新临时草稿，请点「保存校对」。'+e.message));
  }
  function changed(job,edits,revision=CADFlow.revision(job)){
    const s=states.get(job?.id);
    if(!s)return;
    if(s.revision!==revision&&!s.deferred)return;
    if(s.deferred){
      warn(s,'保留了旧草稿，本次修改不会自动暂存。请点「保存校对」。');
      return;
    }
    s.edits=edits;
    s.dirty=!!Object.keys(edits).length;
    if(!s.dirty){flush(s);return}
    if(!s.started)s.started=Date.now();
    clearTimeout(s.timer);
    s.timer=setTimeout(()=>flush(s),Math.min(350,Math.max(0,1600-Date.now()+s.started)));
  }

  async function clear(id,revision){
    const s=states.get(id);
    if(!s||s.revision!==revision)return true;
    clearTimeout(s.timer);
    s.started=0;
    await s.queue;
    try{
      await discard(s);
      s.dirty=false;s.edits=null;
      return true;
    }catch(e){
      s.notice('未能清除临时草稿。'+e.message);
      return false;
    }
  }
  window.CADReviewRecovery={open,changed,clear,pending:job=>!!states.get(job?.id)?.pending};
})();
