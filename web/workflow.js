/* 新版界面的暂存、任务跟踪、校对与交付 */
'use strict';
function resetImport(){
  const st=S.cfg||{};
  S.set.direction=DIRS[st.direction]?st.direction:'auto';
  S.set.engine=st.engine||'external';S.set.outDir=st.outputDir||'';
  S.set.glossaries=(st.glossaries||[]).slice();S.set.useMemory=st.useMemory!==false;
  S.set.widthWarn=st.widthWarn||2;
  S.pop=null;
}
function exampleLink(){
  if(S.demo||!S.info?.hasExample||S.files.length||S.handoff||S.uploads)return '';
  const ready=!!S.info.activeAcad;
  return `<div class="try-example"><button class="btn sm" data-act="example" ${!ready||S.busy?'disabled':''}>${S.exampleBusy?'正在准备样图…':'用样图试一遍'}</button><span>${ready?'用配套词库练习校对和出图，不调用 AI。':'请先在「设置 → AutoCAD 与输出」中确认 AutoCAD 可用。'}</span></div>`;
}
async function runExample(){
  if(S.demo||!S.info?.hasExample||S.busy||S.gone)return;
  if(S.files.length||S.handoff||S.uploads)return toast('已有图纸，请先处理这批图纸。');
  if(nEdits())return toast('请先保存校对，再开始练习。');
  if(!S.info.activeAcad)return toast('需要先安装或指定 AutoCAD。');
  if(S.offline)return toast('本机服务未连接，请重新打开 CADTrans。');
  const wizard=$('#wiz').classList.contains('on');
  S.busy=true;S.exampleBusy=true;
  if(wizard)renderWizard();else renderImport();
  try{
    const job=await api('/api/example',{method:'POST',body:'{}'});
    if(!job?.id)throw new Error('没有收到练习任务编号，请检查历史任务。');
    if(wizard)closeWizard();
    await refreshJobs();await selectJob(job.id);
  }catch(e){toast('未能打开样图。'+e.message)}
  finally{
    S.busy=false;S.exampleBusy=false;
    if($('#wiz').classList.contains('on'))renderWizard();
    if(S.view===0)renderImport();
    if(S.view===2)renderReview();
  }
}
function stageData(handoffId=''){
  return {files:S.files.map(f=>f.path),glossaries:S.set.glossaries.slice(),direction:S.set.direction,
    outDir:(S.set.outDir||'').trim(),useMemory:!!S.set.useMemory,...(handoffId?{handoffId}:{})};
}
function stageWarn(err){
  S.stageError='图纸未能暂存。'+err.message;
  toast(S.stageError);
}
const staged=CADFlow.stager(async text=>{
  const next=JSON.parse(text);
  const current=()=>!S.uploads&&S.view===0&&CADFlow.sameStage(next,stageData(next.handoffId));
  if(next.handoffId&&!current())throw new Error('图纸或设置已变化，请核对后再复制。');
  const saved=await CADFlow.sendStage(api,next,S.stageTag||'',current);
  if(!CADFlow.sameStage(saved,next))throw new Error('图纸或术语表可能已移动，请重新选择文件。');
  S.stageTag=saved.handoffId||'';
  S.stageError='';
  return saved;
},stageWarn);
function syncStaged(){
  if(S.demo||!S.booted||S.handoff||S.busy)return;
  const data=stageData(),txt=JSON.stringify(data);
  if(S.stageText===txt)return;
  S.stageText=txt;
  staged.schedule(data);
}
async function clearStaged(id){
  if(S.demo)return;
  if(id)S.stageTag=id;
  const next=stageData();
  S.stageText=JSON.stringify(next);
  try{await staged.flush(next)}
  catch(e){toast('任务已创建。暂存列表已变化，请核对下次导入的文件。')}
}
function apiReady(){return CADFlow.apiReady(S.cfg)}
function preflight(engine){
  if(S.offline)return '本机服务未响应。请重新打开 CADTrans。';
  if(S.uploads)return '正在导入文件，请稍候。';
  if(!S.files.length)return '请先放入 DWG 图纸。';
  if(!S.demo&&!S.info?.activeAcad)return '未找到 AutoCAD。请检查「设置 → AutoCAD 与输出」。';
  if(!S.demo&&engine==='api'&&!apiReady())return '请先设置翻译服务并测试连接。';
  return '';
}
function importHint(){
  if(S.demo)return '<span class="warning">演示模式 · 仅模拟流程，不会翻译或生成文件。</span>';
  if(S.offline)return '<span class="warning">本机服务未响应。请重新打开 CADTrans，当前选择仍在这里。</span>';
  if(!S.info?.activeAcad)return '本机未找到 AutoCAD。出图前请先 <button class="inline-link" data-act="cadsettings">检查程序位置</button>。';
  if(S.uploads)return '正在导入图纸和术语表，请稍候…';
  if(S.set.engine==='none')return '只用术语表和记忆库。未匹配的文字可在审阅时手动补译，或保留原文。';
  const manual='<button class="inline-link" data-act="manualreview">只用词库，手动补译</button>';
  if(S.set.engine==='api')return apiReady()?'核对图纸、翻译方向与输出位置后开始。确认后才会生成新图。':
    '还未设置翻译服务。可先 <button class="inline-link" data-act="engsettings">填写接口并测试</button>，或 '+manual+'。';
  const chosen=CADAssistantSearch.choiceName(S.info);
  const change='<button class="inline-link" data-act="wizard" data-w="2">切换助手</button>';
  if(prefersFiles())return '本机任务 · '+esc(chosen)+'。发一次指令，助手写好译文后回这里校对。'+change;
  const old=oldConnector();
  if(old)return `${esc(old.name)} 仍指向旧程序。<button class="inline-link" data-act="wizard" data-w="2" data-repair="${esc(old.id)}">更新所选助手路径</button>后重启该助手，或${manual}。`;
  if(S.info.installed&&staleExe())return '助手仍在运行旧程序。请完全退出该助手，再重新打开并<button class="inline-link" data-act="wizard" data-w="2">检查连接</button>。';
  const guide='<button class="inline-link" data-act="wizard" data-w="2">连接助手 / 看教程</button>';
  if(chosen&&assistantChoice()?.route==='connect')return '连接器 · '+esc(chosen)+(verifiedClient()?'。发出指令后回这里校对。':'。助手未验证，可先打开助手检查连接。')+change;
  if(verifiedClient())return '把翻译指令发给已连接的助手，译完回这里校对。'+change;
  return '先'+guide+'，下次沿用这次的选择。也可'+manual+'。';
}
function canStart(engine){
  const error=preflight(engine);
  if(!error)return true;
  toast(error);
  if(!S.demo&&!S.info?.activeAcad)openSettings('cad');
  else if(engine==='api'&&!apiReady())openSettings('engine');
  return false;
}
function handoffFor(snapshot){
  const target=snapshot.direction==='auto'?'自动识别':snapshot.direction==='en2zh'?'中文':langOf(snapshot.direction.slice(3))[1];
  const connector=prefersFiles()?'':CADAssistantSearch.choiceName(S.info)||AIN();
  return {id:snapshot.handoffId,text:CADFlow.daily(snapshot.handoffId,target),snapshot,connector,copied:false,at:Date.now()};
}
async function startHandoff(){
  if(S.busy||!canStart('external'))return;
  S.busy=true;renderImport();
  try{
    if(!await finishSettings())return;
    const snapshot=stageData(CADFlow.id());
    const saved=S.demo?snapshot:await staged.flush(snapshot);
    if(!CADFlow.sameStage(saved,stageData(snapshot.handoffId)))throw new Error('文件已改变，请重新检查图纸后再复制。');
    const handoff=handoffFor(snapshot);
    if(!S.demo)CADFlow.ownHandoff(handoff.id);
    S.handoff=handoff;
    if(S.demo){
      setTimeout(()=>{
        if(S.handoff===handoff)demoApi('/api/jobs',{method:'POST',body:JSON.stringify({...snapshot,engine:'external'})});
      },2600);
    }else handoff.copied=await copyText(handoff.text);
  }catch(e){
    if(e.cancelled)return toast(e.message);
    openModal(`<div class="dlg"><h3>未复制翻译指令</h3><p>${esc(e.message)}</p></div>`);
  }finally{S.busy=false;if(S.view===0)renderImport()}
}
async function copyHandoff(){
  const h=S.handoff;
  if(!h||S.demo)return;
  try{
    const saved=await api('/api/staged');
    if(!CADFlow.sameStage(saved,h.snapshot)||!CADFlow.sameStage(saved,stageData(h.id)))return toast('本次暂存已变化，请返回检查文件并重新复制。');
    h.copied=await copyText(h.text);
    if(S.view===0)renderImport();
  }catch(e){toast('暂时无法核对本次图纸。'+e.message)}
}
async function cancelHandoff(){
  const h=S.handoff;
  if(!h||S.busy)return;
  S.busy=true;
  try{
    if(!S.demo){
      S.stageTag=h.id;
      await staged.flush(stageData());
    }
    S.handoff=null;
  }catch(e){
    S.handoff=null;S.stageText=JSON.stringify(stageData());
    toast('未能撤回旧指令，请勿继续发送。'+e.message);
  }finally{if(!S.demo)CADFlow.ownHandoff('');S.busy=false;if(S.view===0)renderImport()}
}
function handoffHtml(){
  const h=S.handoff,files=prefersFiles();
  // 选用本机文件方式不改变已发出的连接器指令，也不能把它标成发给新助手的任务。
  const recipient=files&&h.connector||AIN();
  const status=S.offline?'本机服务未响应，请重新打开 CADTrans。':S.demo?'仅演示，不会连接或生成文件。':
    files?'本批仍在等连接器接收。新任务将使用 '+CADAssistantSearch.choiceName(S.info)+'。':'正在等待本次任务，尚未开始翻译。';
  return `<div class="handoff"><div class="hi">${ICS.send}</div>
    <h2>${S.demo?'正在模拟助手接单':h.copied?'指令已复制，请发给 '+esc(recipient):h.restored?'继续等待助手接收本次图纸':'请复制指令，发给助手'}</h2>
    <p class="sub">${S.files.length} 张图纸 · ${esc(DIRS[S.set.direction])} · 本次编号 ${esc(h.id.slice(-6))}</p>
    ${S.demo?'':`<ol class="olist">
      <li><div>打开已连接的 AI 助手，在对话框按 <span class="kb">Ctrl + V</span> 粘贴，发送。</div></li>
      <li><div>如需确认使用工具，核对名称为 <b>cadtrans</b>。${files&&!nEdits()?'要改用本机任务，先点「返回修改图纸」。':'助手接到这批图纸后，这里自动显示进度。'}</div></li>
    </ol>`}
    <div class="live" role="status"><span class="spin"></span>${esc(status)}</div>
    <div class="acts" style="margin-top:16px">
      ${S.demo?'':`<button class="btn sm" data-act="hcopy">${ICS.copy} 再复制指令</button>
        <button class="btn sm" data-act="wizard" data-w="2">检查连接</button>`}
      <button class="btn sm ghost" data-act="hcancel">返回修改图纸</button>
    </div></div>`;
}

function offerReviewRecovery(job){
  const rev=CADFlow.revision(job);
  CADReviewRecovery.open(job,()=>S.view===2&&S.cur===job.id&&CADFlow.revision(curJob())===rev&&!nEdits()&&!S.busy,
    draft=>{
      Object.assign(S.edits,draft);
      S.rv.q='';S.rv.filter=S.rv.mode==='table'?'mod':'all';
      rebuildQueue(Number(Object.keys(draft)[0]));renderReview();
    },toast);
}
async function saveEdits(j){
  if(!nEdits())return;
  const request=CADFlow.editRequest(j,S.edits);
  const saved=await call('/api/job/update',{method:'POST',body:JSON.stringify(request)});
  if(saved.ok!==true||!Number.isSafeInteger(saved.revision)||saved.updated!==Object.keys(request.edits).length)
    throw new Error('未能确认所有修改都已保存，请保留本页并查看任务。');
  if(curJob()!==j)throw new Error('当前任务已改变，请重新打开原任务核对。');
  if(!S.demo)await CADReviewRecovery.clear(j.id,request.revision);
  j.revision=saved.revision;
  if(saved.status)j.status=saved.status;
  for(const entry of ents()){
    if(Object.hasOwn(request.edits,entry.id)){
      entry._core=entry.dstCore=entry.dst=request.edits[entry.id];
      if(S.edits[entry.id]===request.edits[entry.id])delete S.edits[entry.id];
    }
  }
}
function reviewFailure(message,error){
  const affected=CADFlow.errorEntry(error,curJob());
  const conflict=error.status===409||/另一窗口|版本冲突/.test(error.message);
  const hint=conflict?'请先复制本页修改，再重新打开任务核对新版本。':
    /参数|格式码|编号|占位符|未翻译|空译文/.test(error.message)?'请核对原文和译文中的编号、参数及格式，修正后再生成。':'请检查错误原因后再试。';
  openModal(`<div class="dlg"><h3>${esc(message)}</h3><p>${esc(hint)}</p><pre>${esc(error.message)}</pre>
    <div class="row">${nEdits()?'<button class="btn" data-act="copyEdits">复制本页修改</button>':''}
      ${affected?`<button class="btn" data-act="errorentry" data-id="${affected.id}">定位该词条</button>`:''}
      ${conflict?'<button class="btn" data-act="reloadJob">重新打开任务</button>':''}</div></div>`);
}
async function submitReview(generate){
  const job=curJob();
  if(!job||S.busy||S.view!==2)return;
  if(CADReviewShelf.count(job.id))return toast("请先处理暂存的旧稿。");
  if(CADReviewRecovery.pending(job))return toast('正在检查上次校对，请稍候。');
  if(!generate&&!nEdits())return toast('当前没有需要保存的修改');
  let saved=false,submitted=false;
  const table=S.rv.mode==='table',pos=$('#rbody .tbl')?.scrollTop||0;
  const focused=table?focusedRow():S.rv.queue[S.rv.idx],page=S.rv.page;
  const editFocus=table?document.activeElement?.dataset?.id:document.activeElement?.id==='dstTa';
  const anchor=editFocus?document.activeElement.selectionStart:null;
  S.busy=true;$('#s2').inert=true;updUnsaved();
  let keepScroll=table;
  try{
    const hasEdits=nEdits()>0;
    await saveEdits(job);saved=true;
    if(hasEdits)S.savedReview={id:job.id,revision:CADFlow.revision(job)};
    if(generate){
      if(S.cur!==job.id||nEdits())throw new Error('任务或修改已变化，请核对后再生成。');
      await call(CADFlow.finalizeURL(job),{method:'POST'});
      submitted=true;
      job.status='queued';job.stage='继续生成';job.progress=0;
      toast('已提交生成，原图保持不变');
    }
    await refreshJobs();
    await loadDetail(false);
    if(S.cur!==job.id)return;
    if(submitted)setView(jobStep(curJob()));
    else{
      if(S.rv.filter==='mod'){
        S.rv.filter='all';S.rv.q='';keepScroll=false;
      }
      rebuildQueue(focused);
      S.rv.page=page;
      if(!keepScroll&&table){positionTable(focused);S.rv.focusRow=focused}
      S.lastStep=jobStep(curJob());
    }
  }catch(e){
    if(!submitted){
      if(saved&&!nEdits()&&e.status!==409&&S.cur===job.id){
        try{await loadDetail();rebuildQueue(focused)}catch(_){}
      }
      reviewFailure(!saved?'校对未保存':'尚未提交生成',e);
    }
    else toast('已提交，暂时无法读取进度。请稍后查看历史任务。');
  }finally{
    S.busy=false;$('#s2').inert=false;
    if(S.view===2){
      renderReview();
      if(keepScroll&&$('#rbody .tbl'))$('#rbody .tbl').scrollTop=pos;
      if(editFocus&&!$('#modal.on')){
        const input=table?$('#rbody input[data-id="'+editFocus+'"]'):$('#dstTa');
        if(input){
          input.focus({preventScroll:true});
          if(anchor!=null)input.setSelectionRange(anchor,anchor);
        }
      }
    }
  }
}
function renderDeliver(){
  const j=curJob(),el=$('#s3');
  if($('#toastWrap').textContent==='已提交生成，原图保持不变')$('#toastWrap').classList.remove('on');
  if(!j){el.innerHTML='<div class="wrap center"><h1>还没有交付内容</h1></div>';return}
  const res=CADFlow.result(j);
  const extras=outFiles().filter(p=>!/\.dwg$/i.test(p));
  // 任务可能使用独立子目录。只展示成果共同所在的位置，避免误用设置中的上级目录。
  const outputs=[...res.drawings.map(d=>d.path),...extras,j.notes].filter(Boolean);
  const dirs=outputs.map(p=>String(p).match(/^(.*[\\/])[^\\/]+$/)?.[1]||'');
  const folder=dirs[0]&&dirs.every(p=>CADFlow.samePath(p,dirs[0]))?dirs[0].replace(/([^:\\/])[\\/]$/,'$1'):'';
  const alert=res.attention?`<span class="delivery-alert">${res.failed||!res.drawings.length?'未完成':res.unknown?'未全部核验':'需要复核'}</span>`:
    `<svg class="check" viewBox="0 0 120 120" aria-hidden="true"><circle cx="60" cy="60" r="54"/><path d="M36 62l16 16 32-34"/></svg>`;
  const cards=res.drawings.map(({path,name,check})=>{
    const status=CADFlow.describeCheck(check);
    return `<div class="file-result">
      <button class="fi2" data-act="openfile" data-p="${esc(path)}" title="在文件夹中定位 · ${esc(path)}">
        ${IC.dwg.replace('class="fi"','')}<div><b>${esc(base(path))}</b>
        <small class="${status==='文字复检通过'?'success':'warning'}">${esc(name?name+' · ':'')}${esc(status)}</small></div></button>
      ${check?.reviewLayer?`<button class="btn sm" data-act="clearmarks" data-p="${esc(path)}">另存无标记副本</button>`:''}</div>`;
  }).join('');
  const delivered=new Set(res.drawings.map(d=>d.file));
  const warnings=(j.files||[]).filter(f=>f.err||!delivered.has(f)).map(f=>
    `<div class="warning">${esc(f.name)} · ${esc(f.err||'未找到输出文件')}</div>`).join('');
  const docs=extras.map(p=>`<button class="fi2" data-act="openfile" data-p="${esc(p)}" title="在文件夹中定位 · ${esc(p)}">${/\.xlsx?$/i.test(p)?IC.xls:IC.doc}
      <div><b>${esc(base(p))}</b><small>${/\.xlsx?$/i.test(p)?'翻译对照表':'附加文件'} · 在文件夹中定位</small></div></button>`).join('')+
    (S.detail?.notesText?`<button class="fi2" data-act="notes">${IC.doc}<div><b>交付须知</b><small>注意事项与复核建议</small></div></button>`:'');
  const practice=j.example&&res.help.includes('练习图')?res.help.match(/[^。]+。?/g):null;
  const guide=practice?.length>1?`<ol class="delivery-steps">${practice.map(text=>`<li>${esc(text)}</li>`).join('')}</ol>`:`<span>${esc(res.help)}</span>`;
  el.innerHTML=`<div class="wrap center delivery">
    <div class="delivery-body">
    <div class="delivery-head">
      ${alert}<h1>${esc(res.title)}</h1>
      ${res.drawings.length?`<p class="sub">${res.drawings.length} 份 DWG · 请在 AutoCAD 里检查文字遮挡、表格和外部参照，再打印或交付。</p>`:''}
    </div>
    ${res.help&&res.drawings.length?`<div class="delivery-guide">${guide}${res.hasReport?'<button class="btn sm" data-act="openreport">打开 Excel</button>':''}</div>`:''}
    ${warnings||cards||docs?`<div class="flist" role="region" aria-label="交付文件">
      ${warnings}${cards?`<div class="delivery-drawings">${cards}</div>`:''}
      ${docs?`<div class="delivery-docs">${docs}</div>`:''}
    </div>`:''}
    </div>
    <div class="delivery-foot">
      ${folder?`<div class="delivery-path"><span>输出位置</span><span class="location" title="${esc(folder)}"><bdi dir="ltr">${esc(folder)}</bdi></span>
        <button class="btn sm ghost copy-output" aria-label="复制输出路径">复制路径</button></div>`:''}
      <div class="acts delivery-actions">
        <button class="btn${outputs.length?'':' primary'}" data-act="taskfiles" ${outputs.length?'':'data-focus'}>图纸与成果</button>
        <button class="btn" data-act="backreview">重新校对并生成新版</button>
        <button class="btn ghost" data-act="newjob">翻译新图纸</button>
        ${outputs.length?`<button class="btn primary" data-act="openfolder" data-focus>${IC.folder} 打开输出文件夹</button>`:''}
      </div>
    </div></div>`;
  if(folder)el.querySelector('.copy-output').onclick=()=>copyText(folder);
}
function clearMarksDialog(path){
  const job=curJob();
  if(S.demo||!job)return toast('演示模式不会读写文件');
  const item=CADFlow.drawingChecks(job).find(d=>d.path===path&&d.check?.reviewLayer);
  if(!item)return toast('没有找到这份图纸的校对图层');
  S.clean={id:job.id,path};
  openModal(`<div class="dlg"><h3>另存无校对标记的副本</h3>
    <p>请先在 AutoCAD 中保存并关闭「${esc(base(path))}」。</p>
    <p>将移除副本里的 <b>${esc(item.check.reviewLayer)}</b> 校对标记，原文件保留。操作可能需要半分钟。</p>
    <div class="row"><button class="btn" data-act="cancelModal">取消</button>
    <button class="btn primary" data-act="clearconfirmed">已保存并关闭，另存副本</button></div></div>`);
}
async function clearConfirmed(t){
  if(S.cleaning||S.demo||S.clean?.id!==S.cur)return;
  t.disabled=true;t.textContent='正在另存…';S.cleaning=true;
  for(const b of t.closest('.dlg').querySelectorAll('button'))b.disabled=true;
  try{
    const d=await api('/api/clear-review',{method:'POST',body:JSON.stringify(S.clean)});
    if(!d.path)throw new Error('没有收到副本路径，请检查输出文件夹');
    openModal(`<div class="dlg"><h3>已另存无校对标记的副本</h3><p class="paths">${esc(d.path)}</p>
      <div class="row">
      <button class="btn primary" data-act="openfile" data-p="${esc(d.path)}">在文件夹中定位</button></div></div>`);
  }catch(e){
    openModal(`<div class="dlg"><h3>未能另存副本</h3><p>${esc(e.message)}</p></div>`);
  }finally{S.cleaning=false;S.clean=null}
}

async function refreshJobs(){
  const request=S.jobsRequest=(S.jobsRequest||0)+1;
  let jobs;
  try{
    jobs=await call('/api/jobs');
    if(!Array.isArray(jobs))throw new Error('任务列表格式错误');
  }catch(e){if(!S.booted)throw e;return false}
  if(request!==S.jobsRequest)return false;
  S.jobs=jobs;
  const prev=S.prevSt;S.prevSt={};
  S.jobs.forEach(j=>{S.prevSt[j.id]=j.status;if(prev&&prev[j.id]&&prev[j.id]!==j.status)onStatusChange(j)});
  renderSteps();if(S.drawer)renderDrawer();
  return true;
}
function running(job){return ['running','queued','waiting_ai'].includes(job?.status)}
async function loadDetail(brief=false,background=false){
  const id=S.cur;if(!id)return false;
  const request=S.detailRequest=(S.detailRequest||0)+1;
  const response=await call('/api/job?id='+encodeURIComponent(id)+(brief?'&brief=1'+(CADTaskTools.showingLogs()?'&logs=1':''):''));
  if(S.cur!==id||request!==S.detailRequest||response?.job?.id!==id)return false;
  // A poll started just before the first keystroke may return after a
  // different window saved. Never attach a newer revision to local edits.
  if(background&&(nEdits()||S.busy))return false;
  if(brief&&!running(response.job))return loadDetail(false,background);
  if(brief)response.job.entries=curJob()?.entries||[];
  else prep(response.job);
  S.detail=response;
  CADTaskTools.sync(response);
  return true;
}
async function selectJob(id,view){
  const previous={cur:S.cur,detail:S.detail};
  S.cur=id;S.detail=null;S.edits={};S.rv.lastId=null;
  try{
    if(!await loadDetail(running(curSum())))return;
    const j=curJob();
    if(!j)return;
    const step=jobStep(j);
    setView((view===2||CADReviewShelf.count(j.id))&&step>=2?2:step);
  }catch(e){
    if(S.cur!==id)return;
    Object.assign(S,previous);toast('无法打开任务。'+e.message);
    if(!S.cur)setView(0);else if(S.view===2)renderReview();
  }
}
async function poll(){
  if(S.polling||S.busy||S.gone||S.busyNav)return;
  S.polling=true;
  try{
    const prior=curJob(),id=S.cur;
    if(!await refreshJobs()||S.busy||id!==S.cur)return;
    if(S.handoff&&S.view===0){
      const h=S.handoff,match=S.jobs.find(j=>j.handoffId===h.id);
      if(match){
        if(!S.demo)CADFlow.ownHandoff('');
        S.handoff=null;S.files=[];S.edits={};resetImport();renderConn();
        toast('助手已接收本次图纸');
        await selectJob(match.id);
        await clearStaged(h.id);
        return;
      }
      if(!S.demo&&Date.now()-h.at>45000&&!h.hinted){
        h.hinted=true;toast('还未接到这次任务。请检查助手对话中是否需要确认工具调用。');
      }
    }
    const summary=curSum();
    if(!S.cur||!summary||!prior||nEdits())return;
    if(prior.status!==summary.status||running(summary)){
      if(!await loadDetail(running(summary),true))return;
    }
    const next=jobStep(curJob());
    if(next!==S.lastStep){
      const was=S.lastStep;S.lastStep=next;
      if(S.view===was&&!S.busyNav){S.rv.lastId=null;setView(next)}
      else renderSteps();
    }else if(S.view===1)patchTranslate();
  }catch(e){if(!S.offline)toast('暂时无法刷新任务。'+e.message)}
  finally{S.polling=false}
}
async function finishSettings(){
  if(saveT||SV.dirty&&!SV.saving)return saveCfgNow();
  return SV.saving?await SV.saving:true;
}
function saveCfgNow(){
  clearTimeout(saveT);saveT=null;
  const next=mergedCfg();
  const prior=SV.saving||Promise.resolve();
  const run=prior.then(async()=>{
    try{
      const saved=await call('/api/settings',{method:'POST',body:JSON.stringify(next)});
      if(SV.saving!==run)return true;
      if(!saveT){
        SV.dirty=false;
        if(saved?.apiKey==='********'&&cv('apiKey')===next.apiKey){
          S.cfg.apiKey='********';
          const input=$('#setp input[data-k=apiKey]');
          if(input&&input!==input.ownerDocument.activeElement)input.value='********';
        }
      }
      if(S.savedEngine!==next.engine&&!S.handoff)S.set.engine=next.engine||'external';
      if(S.savedDirection!==next.direction&&!S.files.length)S.set.direction=next.direction||'auto';
      S.savedDirection=next.direction;S.savedEngine=next.engine;S.set.widthWarn=next.widthWarn||2;
      if(typeof saved?.outputDir==='string'){
        if(!saveT&&S.cfg.outputDir===next.outputDir)S.cfg.outputDir=saved.outputDir;
        next.outputDir=saved.outputDir;
      }
      if(S.savedOut!==next.outputDir&&!S.handoff)S.set.outDir=next.outputDir||'';
      if(S.savedMem!==next.useMemory&&!S.handoff)S.set.useMemory=next.useMemory!==false;
      S.savedOut=next.outputDir;S.savedMem=next.useMemory;
      S.notify=next.desktopNotify!==false;
      applyFont(next.fontFamily);savedMark('已保存',true);renderConn();
      if(S.view===0&&!$('#setp').classList.contains('on'))renderImport();
      if(S.cur&&S.detail)prep(S.detail.job);
      if(!S.demo&&next.acadPath!==S.info?.settings?.acadPath)refreshInfo();
      return true;
    }catch(e){
      if(SV.saving===run){SV.dirty=true;savedMark('保存失败',false);toast('设置未保存。'+e.message)}
      return false;
    }
  });
  SV.saving=run;
  run.finally(()=>{if(SV.saving===run)SV.saving=null});
  return run;
}
function bootError(error){
  S.offline=true;S.booted=false;S.demo=false;
  $('#mtext').textContent='本机服务未连接 · 未进入演示模式';
  $('#mdot').className='demo';
  $('#s0').className='screen on';
  $('#s0').innerHTML=`<div class="wrap center"><h1>暂时连不上 CADTrans</h1>
    <p class="sub">请确认本机的 CADTrans 正在运行。如果刚升级过，请重新打开软件。</p>
    <div class="fail"><p>未载入图纸或任务。${esc(error.message)}</p>
      <div class="acts"><button class="btn primary" data-act="reconnect">重新连接</button>
        <button class="btn" data-act="demo">体验演示</button></div>
      <p class="gf">演示只在此页模拟流程，不会保存设置或生成真实文件。</p>
    </div></div>`;
  $('.top .tools').inert=true;
}
async function boot(manualDemo=false){
  if(S.booting||S.booted)return;
  S.booting=true;
  let theme=null;
  try{theme=localStorage.getItem('cadtrans_theme');applyAccent(localStorage.getItem('cadtrans_accent')||'')}catch(e){}
  if(load('motion')==='off')document.documentElement.dataset.motion='off';
  document.documentElement.dataset.ambient=load('ambient')||'on';
  S.demo=manualDemo||location.protocol==='file:';
  S.offline=false;
  applyThemeMode(theme||'system');
  try{
    if(S.demo)demoInit();
    const c=new AbortController(),timeout=setTimeout(()=>c.abort(),12000);
    try{
      S.info=await call('/api/info',{signal:c.signal});
      if(!S.info?.settings)throw new Error('服务未提供软件设置。');
      const st=S.cfg=CADFlow.preferences(S.info.settings);
      S.savedOut=st.outputDir;S.savedMem=st.useMemory;
      S.savedDirection=st.direction;S.savedEngine=st.engine;
      resetImport();
      S.notify=st.desktopNotify!==false;applyFont(st.fontFamily);
      if(theme==='wallpaper')applyThemeMode(theme);
      S.files=[];
      if(!S.demo){
        const sg=await api('/api/staged',{signal:c.signal});
        if(sg.files?.length)addPaths0(sg.files);
        if(sg.files?.length)S.set.glossaries=(sg.glossaries||[]).slice();
        if(sg.files?.length&&sg.direction&&DIRS[sg.direction])S.set.direction=sg.direction;
        if(sg.files?.length)S.set.outDir=sg.outDir??sg.outputDir??'';
        if(typeof sg.useMemory==='boolean'&&sg.files?.length)S.set.useMemory=sg.useMemory;
        S.stageTag=sg.handoffId===CADFlow.ownHandoff()?sg.handoffId||'':'';
        if(S.stageTag&&S.stageTag===CADFlow.ownHandoff()&&S.files.length&&CADFlow.sameStage(sg,stageData(S.stageTag))){
          S.set.engine='external';S.handoff=handoffFor(stageData(S.stageTag));
          S.handoff.restored=true;
        }
      }
      S.stageText=JSON.stringify(stageData());
      await refreshJobs();
    }finally{clearTimeout(timeout)}
  }catch(e){bootError(e);return}
  finally{S.booting=false}
  S.booted=true;$('.top .tools').inert=false;
  updFootInfo();renderConn();
  if(S.demo){
    document.body.classList.add('demo');
    if(location.protocol!=='file:'){
      const tools=$('.top .tools');
      if(!tools.querySelector('[data-act=reconnect]'))tools.insertAdjacentHTML('afterbegin','<button class="uibtn" data-act="reconnect">退出演示</button>');
    }
  }
  const own=!S.demo&&CADFlow.ownHandoff();
  const received=own&&S.jobs.find(j=>j.handoffId===own);
  if(received&&S.handoff){
    CADFlow.ownHandoff('');S.handoff=null;S.files=[];resetImport();renderConn();
    await clearStaged(own);
  }
  const current=received&&!S.files.length?received:!S.files.length&&S.jobs.find(j=>running(j)||j.status==='waiting_finalize');
  if(own&&!S.handoff)CADFlow.ownHandoff('');
  if(current&&!S.demo&&location.hash!=='#connect')await selectJob(current.id);
  if(!S.cur)setView(0);
  if(S.demo)setInterval(poll,700);
  else{
    CADFlow.watchJobs(poll,()=>!!S.handoff||running(curJob())||S.jobs.some(running),()=>S.gone);
    refreshSysStats();
    setInterval(()=>{if(!document.hidden&&!S.gone)refreshSysStats()},7000);
    setInterval(()=>{if(!document.hidden)refreshInfo()},5000);
    document.addEventListener('visibilitychange',()=>{if(!document.hidden)refreshInfo()});
    if(!S.info.installed)checkUpdate(true);
    maybeWizard();
  }
}
const WORKFLOW_ACTIONS={
  reconnect(){location.reload()},
  demo(){boot(true)},
  example(){runExample()},
  manualreview(){S.set.engine='none';renderConn();renderImport()},
  engsettings(){openSettings('engine')},
  cadsettings(){openSettings('cad')},
  hcopy(){copyHandoff()},
  hcancel(){cancelHandoff()},
  resume(){if(S.cur)copyText(CADFlow.resume(S.cur))},
  finalize(){submitReview(true)},draft(){submitReview(false)},
  copyEdits(){
    const text=ents().filter(e=>Object.hasOwn(S.edits,e.id))
      .map(e=>[e.id,e._src,S.edits[e.id]].join('\t')).join('\n');
    copyText(text);
  },
  reloadJob(){closeModal();guardEdits(()=>selectJob(S.cur,2))},
  errorentry(t){
    closeModal();S.rv.mode='card';S.rv.filter='all';S.rv.q='';rebuildQueue(+t.dataset.id);renderReview();
    $('#dstTa')?.focus();
  },
  async openreport(){
    const path=curJob()?.report;
    if(!path||!/\.xlsx$/i.test(path)||S.demo)return toast('没有可打开的对照表');
    try{await call('/api/open?path='+encodeURIComponent(path))}
    catch(e){toast('打开 Excel 失败，请到输出文件夹中查看。'+e.message)}
  },
  clearmarks(t){clearMarksDialog(t.dataset.p)},clearconfirmed(t){clearConfirmed(t)}
};
