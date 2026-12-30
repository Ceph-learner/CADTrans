// 交接、校对和出图规则。
'use strict';
const CADFlow = (() => {
  function id() {
    const bytes = crypto.getRandomValues(new Uint8Array(12));
    return Array.from(bytes, b => b.toString(16).padStart(2, '0')).join('');
  }
  // 仅保存本页发起的交接编号，避免刷新后转到无关历史任务。
  function ownHandoff(id) {
    const key='cadtrans.currentHandoff';
    try {
      if(id===undefined)return sessionStorage.getItem(key)||'';
      if(id)sessionStorage.setItem(key,id);
      else sessionStorage.removeItem(key);
    } catch(_) {return ''}
  }
  // Prefer explicit client names over substrings, especially for regional
  // editions and editor extensions. Unknown clients can still prove a live
  // connection by returning this session's one-time challenge.
  const aliases={
    workbuddy:['tencentworkbuddy','腾讯workbuddy','workbuddyai'],codebuddy:['workbuddycode','workbuddycodecn','codebuddycn','workbuddycodeide','codebuddyide'],
    claude:['claudeai','claudedesktop','claudedesktopapp'],claudecode:['claudecodecli','claudecodeagent'],
    kiro:['kiroide','kirocli'],cursor:['cursorvscode','cursoride','cursoragent'],
    cline:['clinevscode','clinecli'],windsurf:['windsurfide','windsurfcascade'],
    trae:['traeide'],traecn:['traecnide','traechina','trae国内版'],
    qoder:['qoderide','qodercli'],lingma:['qodercn','qodercnide','通义灵码','lingmaide'],
    deepseekharness:['dsh','dshmcpclient','deepseekharnessdesktop','deepseekharnesscli'],
    codex:['codexcli','openaicodex','codexdesktop','codexappserver','codexmcpclient'],
    gemini:['geminicli','googlegeminicli'],mistral:['mistralvibe','mistralvibecode'],
    kimi:['kimiwork'],kimicli:['kimicode','kimicodecli'],qwen:['qwencode','qwencodecli'],
    tongyi:['千问','通义千问','qianwen'],vscode:['githubcopilot','githubcopilotchat','visualstudiocode','codeoss','vscodeinsiders','vscodegithubcopilot'],
    opencode:['opencodecli','opencodedesktop'],cherry:['cherrystudio'],
    antigravity:['antigravityide','antigravitycli','googleantigravity'],openclaw:['openclawgateway']
  };
  function assistantId(name){
    const normalize=value=>String(value||'').toLowerCase().replace(/[\s_./-]+/g,'');
    const key=normalize(String(name||'').trim().replace(/[\s_/@-]+v?\d+(?:\.\d+){1,3}$/i,''));
    if(!key||key==='generic')return '';
    const docs=window.CADAssistants||{};
    if(Object.hasOwn(docs,key))return key;
    for(const [id,names] of Object.entries(aliases))if(key===id||names.includes(key))return id;
    for(const [id,doc] of Object.entries(docs))if(id!=='generic'&&normalize(doc.name)===key)return id;
    return '';
  }
  function matchAssistant(name,id){
    return !id||id!=='generic'&&assistantId(name)===id;
  }
  async function scanResult(v,d=document){
    const items=Array.isArray(v?.files)?v.files:[];
    if(v?.unreadable>0){
      const message='有 '+v.unreadable+' 处未能读取，如「'+(v.firstUnreadable||'子目录')+'」。';
      if(!items.length)throw new Error(message+' 请检查文件夹权限。');
      if(!await CADPanels.confirmAction('只加入找到的 '+items.length+' 张图纸？',message+' 这些位置里的图纸不会加入本次任务。','加入已找到的图纸',d))return null;
    }
    return items;
  }
  async function upload(files,send){
    const source=Array.from(files);
    const valid=source.filter(f=>/\.(dwg|xlsx|xlsm|csv|tsv|txt|md|markdown)$/i.test(f.name));
    if(!valid.length)throw new Error('请放入 DWG 图纸或术语表。');
    const form=new FormData();
    valid.forEach(f=>form.append('files',f));
    // Send drawings and manuals in one operation. Apply neither list when
    // the backend rejected a file or an earlier release returned fewer paths.
    const paths=await send(form,valid);
    if(!Array.isArray(paths)||paths.length!==valid.length||paths.some((p,i)=>
        typeof p!=='string'||!p||/\.dwg$/i.test(valid[i].name)!==/\.dwg$/i.test(p))){
      throw new Error('收到的文件清单不完整。本批未加入，请重新导入。');
    }
    const dwg=[],glossaries=[],sizes={};
    for(let i=0;i<paths.length;i++){
      const p=paths[i];
      if(/\.dwg$/i.test(p)){dwg.push(p);sizes[p]=valid[i].size}
      else glossaries.push(p);
    }
    return {dwg,glossaries,sizes,skipped:source.length-valid.length};
  }
  // 设置用 outputDir，单批暂存与创建任务用 outDir。兼容旧资料中的别名，空串表示用默认目录。
  function preferences(raw){
    const {outDir,...settings}=raw||{};
    settings.outputDir=settings.outputDir??outDir??'';
    for (const key of ['layoutSchemes','layoutSchemesEnZh']) {
      if (!Array.isArray(settings[key])||!settings[key].length) settings[key]=['smart'];
    }
    return settings;
  }
  function providerAdvice(url,model){
    let host='';
    try{host=new URL(String(url||'')).hostname.toLowerCase()}catch(_){}
    if(host==='api.deepseek.com'&&/^deepseek-(chat|reasoner)$/i.test(String(model||'').trim()))return '旧模型名已停用。点上方 DeepSeek 选用 deepseek-flash，再测试连接。';
    if(host==='api.openai.com'&&/^gpt-4(o|\.1)-mini(?:-|$)/i.test(String(model||'').trim()))return '旧模型将停用。可点上方 OpenAI，选用 gpt-6-luna 后测试。';
    if(host==='api.openai.com'||host==='api.deepseek.com'||host==='dashscope.aliyuncs.com')return '请核对账号支持的模型和调用费用。';
    return '';
  }
  function apiReady(settings) {
    const url=String(settings?.baseUrl||'').trim();
    const publicService=/^https?:\/\/(?:api\.deepseek\.com|api\.openai\.com|dashscope\.aliyuncs\.com|open\.bigmodel\.cn|api\.moonshot\.cn)(?:\/|$)/i.test(url);
    return !!(url&&settings?.model?.trim()&&(settings.apiKey||!publicService));
  }
  const samePath = (a, b) => !!a && !!b &&
    String(a).replaceAll('/', '\\').toLowerCase() === String(b).replaceAll('/', '\\').toLowerCase();
  const sameList = (a, b) => (a || []).length === (b || []).length &&
    (a || []).every((x, i) => samePath(x, b[i]));
  function sameStage(a, b) {
    return !!a && !!b && a.handoffId === b.handoffId &&
      sameList(a.files, b.files) && sameList(a.glossaries, b.glossaries) &&
      (a.direction || '') === (b.direction || '') && (a.outDir || '') === (b.outDir || '') &&
      a.useMemory === b.useMemory;
  }
  // 只有用户明确复制新指令时才能替换别的交接。确认后仍要核对编号，防止窗口再次变化。
  async function sendStage(api,state,expected='',current=()=>true){
    const post=expectedHandoffId=>api('/api/staged',{method:'POST',body:JSON.stringify({...state,expectedHandoffId})});
    try{return await post(expected)}
    catch(e){
      if(!state.handoffId||!(e.status===409||/另一个窗口|另一窗口|交接码/.test(e.message)))throw e;
      const latest=await api('/api/staged');
      const id=latest?.handoffId||'';
      if(id===expected)throw e;
      const message=id?'另一窗口有一批待接收的图纸（'+(latest.files?.length||0)+' 张，编号 '+id.slice(-6)+'）。替换后，那条未接收的指令将失效。':'其他窗口已经更改暂存列表。请确认本页选择仍是要翻译的图纸。';
      if(!await CADPanels.confirmAction('改用本页的 '+state.files.length+' 张图纸？',message,'确认替换并复制')){
        throw Object.assign(new Error('已取消替换，保留原来的交接。'),{cancelled:true});
      }
      if(!current())throw new Error('本页图纸或设置已变化，未替换其他窗口的交接。请核对后再复制。');
      return post(id);
    }
  }
  // 串行化同一页面的自动暂存与正式交接，较早的请求不能盖掉新图纸。
  function stager(post, onError) {
    let tail = Promise.resolve(), timer, latest = '', sent = '', inflight = 0;
    function flush(state) {
      clearTimeout(timer);
      const text = JSON.stringify(state);
      latest = text;
      inflight++;
      const request = tail.then(() => post(text)).finally(() => {inflight--});
      tail = request.then(() => { sent = text; }, () => { sent = ''; });
      return request;
    }
    function schedule(state) {
      clearTimeout(timer);
      const text = JSON.stringify(state);
      latest = text;
      if (!inflight && sent === text) return;
      timer = setTimeout(() => {
        flush(state).catch(err => { if (latest === text) onError(err); });
      }, 300);
    }
    return {flush, schedule, cancel: () => clearTimeout(timer)};
  }
  async function copy(text) {
    if (!text) return false;
    const d=window.CADFloat?.focused()||document;
    try {
      await d.defaultView.navigator.clipboard.writeText(text);
      return true;
    } catch (_) {
      const input = d.createElement('textarea');
      const active = d.activeElement;
      input.value = text;
      input.style.cssText = 'position:fixed;top:0;left:0;opacity:0;pointer-events:none';
      d.body.appendChild(input);
      try {
        input.select();
        return !!d.execCommand('copy');
      } catch (_) { return false; }
      finally { input.remove(); active?.focus({preventScroll:true}); }
    }
  }
  function canResumePaste(job) {
    return job?.engine==='paste'&&job.status==='waiting_finalize'&&
      !!job.entries?.some(e=>!String(e.dstCore??e.dst??'').trim());
  }
  function connect(config) {
    return `请帮我接入本机的 CADTrans 图纸翻译工具。只在当前助手中添加或更新 cadtrans 这一项，保留其他配置。修改前备份。如需我确认信任或重启助手，请告诉我。不要读取项目或开始翻译。\n${typeof config==='string'?config:JSON.stringify(config, null, 2)}`;
  }
  function test(nonce) {
    return `请仅调用 cadtrans 的 check_connection 工具，参数为 {"nonce":"${nonce}"}。请回报是否成功，不读取图纸、历史或其他配置。`;
  }
  function daily(handoffId, language) {
    if (!handoffId) return '';
    const args = JSON.stringify({handoffId});
    return `请用 cadtrans 翻译我这次放入的 DWG${language ? '，目标语言为' + language : ''}。
1. 调用 get_staged(${args}) 核对本次暂存。若已失效、图纸为空或不匹配，停止并提醒我在软件重新复制指令，不使用其他文件或历史任务。
2. 用 create_job(${args}) 创建本次任务，保留返回的 jobId。只处理这个任务。
3. 反复调用 get_pending(jobId, offset=0) 与 submit_translations，按 targetLanguage、translateRule 及术语提示翻译，保留编号、参数、格式和占位符。原样带回 get_pending 给的 id 和 s，在 t 内填译文，并按把握程度填写 0 至 1 的 confidence，有疑问时补 note。直到待译数为 0。若待译数不再减少，请停止并告诉我原因，避免重复建任务。
4. 完成后提醒我回 CADTrans 校对并生成 DWG。请勿自行调用 finalize_job。`;
  }
  function resume(jobId) {
    return `请用 cadtrans 继续任务 ${jobId}。先调用 get_job 核对状态，仅对该任务循环调用 get_pending(offset=0) 和 submit_translations。原样带回每条 id 和 s，在 t 内填译文，并按把握程度填 0 至 1 的 confidence，有疑问时补 note。保留编号、参数、格式和占位符。若待译数不再减少，请停止并告诉我原因。待译为零时提醒我回软件校对。请勿重建任务或自行回写 DWG。`;
  }
  // 按原文中的顺序展示 CAD 格式位。用户可点选插回，绝不自动猜测断行位置。
  function sourceText(e) {
    return String(e?.srcCore || e?.src || '').trim();
  }
  function slots(e){
    return String(e?.srcCore || '').match(/⟦\d+⟧/g)||[];
  }
  function sourceMarkup(e,esc) {
    const text=esc(sourceText(e));
    if(!e.srcCore)return text;
    return text.replace(/⟦\d+⟧/g,mark=>`<mark class="format-mark">${mark}</mark>`);
  }
  function slotControls(e) {
    const tokens=slots(e);
    if(!tokens.length)return '';
    return `<span class="slot-actions">按原顺序各保留一次 · 点按插入 ${tokens.map(t=>
      `<button type="button" class="format-mark" data-slot="${t}" aria-label="插入格式符 ${t}">${t}</button>`).join('')}</span>`;
  }
  function slotEvents(container) {
    container.addEventListener('mousedown',e=>{if(e.target.closest('[data-slot]'))e.preventDefault()});
    container.addEventListener('click',e=>{
      const btn=e.target.closest('[data-slot]');
      if(!btn)return;
      const input=btn.closest('tr,.rcard')?.querySelector('textarea,input');
      if(!input||input.disabled||input.readOnly)return;
      const token=btn.dataset.slot;
      if(!/^⟦\d+⟧$/.test(token))return;
      const pos=input.value.indexOf(token);
      input.focus({preventScroll:true});
      if(pos>=0){input.setSelectionRange(pos,pos+token.length);return}
      input.setRangeText(token,input.selectionStart,input.selectionEnd,'end');
      input.dispatchEvent(new Event('input',{bubbles:true}));
    });
  }
  function errorEntry(error,job) {
    const match=String(error?.message||'').match(/词条\s*ID\s*(\d+)/i);
    return match?(job?.entries||[]).find(e=>e.id===Number(match[1])):null;
  }
  // 在等助手或有任务运行时保持及时更新。空闲时降低轮询频率，回到窗口立即刷新。
  function watchJobs(tick,active,closed){
    let last=Date.now();
    function check(force=false){
      if(closed())return;
      const busy=active();
      const delay=busy?(document.hidden?3600:1600):(document.hidden?30000:8500);
      if(!force&&Date.now()-last<delay)return;
      last=Date.now();tick();
    }
    setInterval(check,1800);
    document.addEventListener('visibilitychange',()=>{if(!document.hidden)check(true)});
  }
  function revision(j) {
    return Number.isSafeInteger(j?.revision) ? j.revision : 0;
  }
  function editRequest(job, edits) {
    return {id:job.id, revision:revision(job), edits:{...edits}, rerun:false};
  }
  function controlURL(action,job) {
    return '/api/job/'+action+'?' + new URLSearchParams({id:job.id,revision:String(revision(job))});
  }
  function finalizeURL(job) {return controlURL('finalize',job)}
  function describeCheck(c) {
    if (!c) return '未核验';
    const items = [];
    if(c.failed>0||c.mismatch>0)items.push('复检未通过');
    else if(c.verified!==true)items.push('未核验');
    else if(c.reviewCount>0||c.residual>0||c.warning)items.push('文字已核验');
    if (c.failed > 0) items.push('写入失败 ' + c.failed + ' 处');
    if (c.residual > 0) items.push('可能漏译 ' + c.residual + ' 处');
    if (c.mismatch > 0) items.push('译文不符 ' + c.mismatch + ' 处');
    if (c.reviewCount > 0) items.push('需复核 ' + c.reviewCount + ' 处');
    if (c.warning) items.push(String(c.warning));
    return items.join(' · ') || '文字复检通过';
  }
  function drawingChecks(job) {
    const all = [];
    for (const f of job?.files || []) {
      const byPath = new Map();
      const add = (p,c) => {
        if (!p || !/\.dwg$/i.test(p)) return;
        const key = p.toLowerCase();
        if (!byPath.has(key) || c) byPath.set(key, {path:p, name:c?.name || '', check:c, file:f});
      };
      add(f.out, null);
      for (const p of f.outFiles || []) add(p,null);
      for (const c of f.checks || []) add(c.path,c);
      // 老任务可能只有主图记录，不能把主图结论套给其他排版。
      for (const d of byPath.values()) {
        if (!d.check && samePath(d.path,f.out)) d.check = f;
        all.push(d);
      }
    }
    return all;
  }
  function result(job) {
    const drawings = drawingChecks(job);
    const issue = drawings.some(d => d.check?.failed > 0 || d.check?.residual > 0 || d.check?.mismatch > 0 || d.check?.reviewCount > 0 || d.check?.warning);
    const failedCheck = d => d.check?.failed > 0 || d.check?.mismatch > 0;
    const unknown = drawings.filter(d=>!failedCheck(d)&&d.check?.verified!==true).length;
    const missing = (job?.files || []).filter(f => !drawings.some(d=>d.file===f)).length;
    const failed = !!missing || drawings.some(failedCheck) || (job?.files || []).some(f=>f.err);
    const reviewCount=drawings.reduce((n,d)=>n+(Number(d.check?.reviewCount)||0),0);
    const hasReport=!!job?.report&&/\.xlsx$/i.test(job.report);
    const manual=hasReport&&drawings.some(d=>d.file?.checks?.length);
    const ranked=reviewCount>0&&drawings.every(d=>!d.check?.reviewCount||
      (Number.isInteger(d.check.contentCount)&&Number.isInteger(d.check.layoutCount)));
    const content=drawings.reduce((n,d)=>n+(d.check?.contentCount||0),0);
    const layout=drawings.reduce((n,d)=>n+(d.check?.layoutCount||0),0);
    const priorities=ranked?[
      content&&'文字与参数 '+content+' 处',layout&&'空间与表格 '+layout+' 处',
      reviewCount>content+layout&&'其他图面 '+(reviewCount-content-layout)+' 处'
    ].filter(Boolean).join('，')+'。':'';
    const title = !drawings.length ? '未找到输出图纸' : failed ? '部分图纸生成或复检失败' : unknown === drawings.length ? '图纸已生成，尚未核验' : unknown ? '图纸已生成，部分未核验' : reviewCount ? '文字已核验，仍有 '+reviewCount+(ranked?' 处需复核':' 处需手调') : issue ? '图纸已生成，有待复核项' : '图纸已生成';
    const practice=job?.example&&manual&&!failed&&!unknown&&reviewCount>0&&drawings.some(d=>d.check?.reviewLayer);
    const help=practice?'先看 Excel「需手调」，再到图里找对应的 R 编号。练习图右上角有一枚斜放的印章，看看译文是否放得下。核对后在 CAD 保存并关图，点「另存无标记副本」。':
      manual&&(reviewCount||unknown||failed||issue)?
      priorities+'打开 Excel「需手调」按图纸筛选。有圈对照 R 编号，块内文字和表格按坐标、行列复核。':
      unknown||failed?'未核验或复检失败的图纸请先在 AutoCAD 中逐张核对，再决定是否交付。':'';
    return {drawings,issue,unknown,missing,failed,title,reviewCount,manual,hasReport,help,attention:!drawings.length||failed||!!unknown||issue};
  }
  function explanation(err) {
    const s = String(err?.message || err || '');
    if (/AutoCAD|accoreconsole|cadtr\.lsp/i.test(s)) return '检查本机 AutoCAD 是否已安装，打开设置核对程序位置。';
    if (/401|403|API Key|密钥|授权/i.test(s)) return '在翻译方式里检查服务地址与密钥，先用示例测试连接。';
    if (/429|限流|quota|额度/i.test(s)) return '服务暂时限流或额度不足，稍后重试或检查账户。';
    if (/timeout|timed out|超时|连接失败|connectex|网络/i.test(s)) return '先检查网络和翻译服务，再回到这个任务继续。';
    if (/权限|只读|占用|denied|access/i.test(s)) return '请关闭正在编辑的文件，并确认输出目录可以写入。';
    return '查看下方原因和任务日志。重试前请先确认源文件与输出目录仍可用。';
  }
  return {id,matchAssistant,assistantId,scanResult,upload,providerAdvice,preferences,watchJobs,ownHandoff,apiReady,sourceText,sourceMarkup,slots,slotControls,slotEvents,errorEntry,samePath,sameStage,sendStage,stager,copy,canResumePaste,connect,test,daily,resume,revision,editRequest,controlURL,finalizeURL,describeCheck,drawingChecks,result,explanation};
})();
