// 未保存的校对只在本窗口内转交。桌面意外关闭恢复由 review-recovery.js
// 独立处理。这里只留修改行，不保留整份任务，也不调用保存校对或生成接口。
(() => {
  'use strict';
  const drafts=new Map();
  const editable=job=>typeof job?.id==='string'&&job.id&&Array.isArray(job.entries)&&['waiting_finalize','done'].includes(job.status);
  const version=job=>job.revision??0; // 旧任务无 revision，按校对接口约定视为 0。
  const summary=d=>({id:d.id,name:d.name,revision:d.revision,count:d.rows.size});
  const original=e=>String(e.srcCore||e.src||'');
  const translation=e=>String(e.dstCore??e.dst??'');

  function keep(job,edits){
    if(!editable(job)||drafts.has(job.id)||!edits||typeof edits!=='object'||Array.isArray(edits))return false;
    const revision=version(job);
    if(!Number.isSafeInteger(revision)||revision<0)return false;
    const rows=new Map();
    for(const e of job.entries){
      if(!e||!Object.hasOwn(edits,e.id))continue;
      const value=edits[e.id];
      if(!Number.isSafeInteger(e.id)||e.id<0||rows.has(e.id)||typeof value!=='string')return false;
      rows.set(e.id,{src:original(e),raw:e.src,base:translation(e),value});
    }
    if(!rows.size||rows.size!==Object.keys(edits).length)return false;
    drafts.set(job.id,{id:job.id,name:job.name||job.id,created:job.created,revision,rows});
    return true;
  }

  function take(job){
    const d=drafts.get(job?.id);
    if(!d)return null;
    const conflict={...summary(d),conflict:true};
    if(d.removing||!editable(job)||version(job)!==d.revision||job.created!==d.created)return conflict;
    // 同版本也要核对修改行，避免从旧备份还原任务后把译文安到错误的文字上。
    const edits={};
    for(const e of job.entries){
      const row=d.rows.get(e?.id);
      if(!row)continue;
      if(Object.hasOwn(edits,e.id)||row.src!==original(e)||row.raw!==e.src||row.base!==translation(e))return conflict;
      edits[e.id]=row.value;
    }
    if(Object.keys(edits).length!==d.rows.size)return conflict;
    drafts.delete(job.id);
    return {...summary(d),conflict:false,edits};
  }

  function count(id){
    if(id!==undefined)return drafts.get(id)?.rows.size||0;
    let total=0;
    for(const d of drafts.values())total+=d.rows.size;
    return total;
  }
  function text(id){
    const d=drafts.get(id);
    if(!d)return '';
    return Array.from(d.rows,([key,row])=>[key,row.src,row.value||'（空译文）'].join('\t')).join('\n');
  }
  async function discard(id,revision){
    const d=drafts.get(id);
    if(!d||d.removing||d.revision!==revision)return false;
    d.removing=true;
    try{
      if(window.CADReviewRecovery&&!await window.CADReviewRecovery.clear(id,revision))return false;
      return drafts.get(id)===d&&drafts.delete(id);
    }catch(_){return false}
    finally{d.removing=false}
  }

  window.CADReviewShelf=Object.freeze({keep,take,count,text,discard,list:()=>Array.from(drafts.values(),summary)});
})();
