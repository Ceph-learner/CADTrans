/* 新版首次使用向导。配置文件可识别、进程在线和测试通过是三个不同状态。 */
'use strict';
const W = {step:0, mode:'external', clients:null, selected:'', nonce:'', testing:false, request:0, route:'', tested:new Map()};
const UPD = {r:null};

function mcpTexts(){
  const exe=S.info?.exe||'';
  if(!exe)return {first:'',json:'',cli:''};
  const obj={mcpServers:{cadtrans:{type:'stdio',command:exe,args:['mcp']}}};
  return {first:CADFlow.connect(obj),json:JSON.stringify(obj,null,2),
    cli:`& '${exe.replaceAll("'","''")}' run "D:\\工程图纸" -o "D:\\翻译输出" -d zh2en -g "D:\\术语手册.md"`};
}
// 检测到安装、已写入配置和实时验证分开，未知助手可走通用步骤。
function assistantHelp(id){
  const guides=window.CADAssistants||{};
  return Object.hasOwn(guides,id)?guides[id]:null;
}
function selectedClient(){return W.clients?.find(c=>c.id===W.selected)}
function writableClient(c){return !!(c?.found&&c.mode==='direct'&&!c.current&&!c.disabled&&!c.err)}
function onlineFor(id){return !S.offline&&!S.demo&&CADAssistantSearch.online(S.info,id)}
function verifiedFor(id){
  if(S.offline||S.demo)return null;
  const saved=W.tested.get(id);
  return (S.info?.mcpClients||[]).find(c=>c.verifiedAt>0&&CADFlow.samePath(c.exe,S.info?.exe)&&
    (CADFlow.matchAssistant(c.name,id)||saved&&c.nonce===saved.nonce&&c.pid===saved.pid));
}
function knownClients(){
  const list=(S.info?.mcpClients||[]).filter(c=>CADFlow.samePath(c.exe,S.info?.exe));
  // 测试期间只认本轮选中的工具，退出后仍使用原先确认过的助手。
  const selecting=W.step===2&&$('#wiz').classList.contains('on');
  if(!selecting&&prefersFiles())return [];
  const selected=selecting?W.selected:savedAssistant();
  if(!selected)return list;
  const saved=W.tested.get(selected);
  // 有明确名称的其他工具不能替所选助手通过测试。通用连接只认本次测试码。
  return list.filter(c=>CADFlow.matchAssistant(c.name,selected)||
    (saved&&saved.nonce===c.nonce&&saved.pid===c.pid)||
    (W.nonce&&c.nonce===W.nonce&&(selected==='generic'||!recognizedAssistant(c.name))));
}
function recognizedAssistant(name){return !!CADFlow.assistantId(name)}
function rememberTest(){
  const checked=verifiedClient();
  if(checked&&W.nonce&&W.selected)W.tested.set(W.selected,{nonce:W.nonce,pid:checked.pid});
}
function assistantChoice(){return CADAssistantSearch.choice(S.info)}
function savedAssistant(){
  const id=assistantChoice()?.id||load('assistant');
  return id&&assistantHelp(id)?id:'';
}
function fileChoice(){return assistantChoice()?.route==='files'?assistantChoice().id:''}
function prefersFiles(){return assistantChoice()?.route==='files'}
function defaultRoute(c){
  if(c.mode==='files')return 'files';
  if(assistantChoice()?.id===c.id)return assistantChoice().route;
  if(!verifiedFor(c.id)&&!onlineFor(c.id)&&!c.current&&!writableClient(c))return 'files';
  return 'connect';
}
function chooseClient(id,moveFocus=false){
  const c=W.clients?.find(c=>c.id===id);
  if(!c||W.writing||W.scanning)return;
  const same=W.chosen&&W.selected===id;
  W.selected=id;W.chosen=true;W.written='';W.error='';
  if(!same||!W.route)W.route=defaultRoute(c);
  if(W.step===1){
    renderWizard();
    if(moveFocus)focusAssistant();
  }
}
function focusAssistant(){
  const title=$('#wiz .as-title');
  if(!title)return;
  title.focus({preventScroll:true});
  const pane=$('#wiz .wzb');
  const detail=title.closest('.as-help');
  if(detail)detail.scrollTop=0;
  if(title.getBoundingClientRect().bottom+80>pane.getBoundingClientRect().bottom)title.scrollIntoView({block:'start'});
}
function mountAssistantPicker(){
  const root=$('#wiz [data-picker=guide]');
  if(!root)return;
  CADAssistantSearch.mount(root,{
    clients:W.clients||[],selected:W.step===1||W.chosen||selectedClient()?.found||selectedClient()?.current?W.selected:'',
    scanning:!W.clients||W.scanning,error:W.scanError,verified:verifiedFor,active:onlineFor,
    onPick(id){
      if(W.scanning||W.writing||W.step>1||!root.isConnected)return;
      W.mode='external';
      chooseClient(id);
      if(W.step===0)wizStep(1);
      focusAssistant();
    }
  });
}
async function loadClients(retry=false){
  const request=++W.request;
  W.error='';W.scanError='';
  const cached=S.demo?{clients:CADAssistantSearch.catalog([]),error:''}:!retry&&CADAssistantSearch.current();
  W.scanning=!cached;
  if(W.scanning&&$('#wiz').classList.contains('on'))renderWizard();
  const result=cached||await CADAssistantSearch.scan(api,retry);
  if(request!==W.request)return;
  W.scanning=false;W.scanError=result.error;
  W.clients=result.clients;
  // 弹窗重新扫描时保留最近一次成功的结果，关闭或失败不能把旧连接当作已修复。
  if(!W.scanError)W.lastScan=W.clients;
  const preferred=W.chosen&&selectedClient();
  const live=W.clients.find(c=>verifiedFor(c.id))||W.clients.find(c=>onlineFor(c.id));
  const c=preferred||live||W.clients.find(c=>c.found||c.current)||W.clients.find(c=>c.id==='generic');
  W.selected=c.id;
  if(c.mode==='files')W.route='files';
  else if(!preferred||!W.route)W.route=defaultRoute(c);
  if($('#wiz').classList.contains('on')&&W.step<2)renderWizard();
}
function assistantConfig(){
  const c=selectedClient();
  if(!S.info?.exe||!c||c.mode==='files')return '';
  if(typeof window.CADAssistantConfig==='function')return window.CADAssistantConfig(c.id,S.info.exe)||'';
  return mcpTexts().json;
}
function safeGuideLinks(doc){
  return (doc?.links||[]).map(link=>{
    try{
      const u=new URL(link.url);
      if(u.protocol!=='https:'||u.username||u.password)return '';
      return `<a href="${esc(u.href)}" target="_blank" rel="noopener noreferrer" referrerpolicy="no-referrer" title="在浏览器中打开 ${esc(u.hostname)}">${esc(link.title||'官方说明')} ↗</a>`;
    }catch(e){return ''}
  }).join(' ');
}
function configuredAssistants(){
  const list=(W.clients||[]).filter(c=>c.current||verifiedFor(c.id));
  if(!list.length)return '';
  return `<div class="setup-joined"><span>已配置或已验证</span>${list.map(c=>
    `<button class="setup-tag" data-act="wpick" data-id="${esc(c.id)}" aria-pressed="${c.id===W.selected}">${esc(c.name)} · ${verifiedFor(c.id)?'已验证':'已配置'}</button>`
  ).join('')}</div>`;
}
function liveClient(){
  const clients=knownClients();
  return clients.find(c=>c.nonce===W.nonce && W.nonce && c.verifiedAt>0)
    ||clients.find(c=>c.verifiedAt>0)||clients[0];
}
function verifiedClient(){
  if(S.offline||S.demo||W.step===2&&$('#wiz').classList.contains('on')&&!W.nonce)return null;
  return knownClients().find(c=>c.verifiedAt>0&&(!W.nonce||c.nonce===W.nonce));
}
function connName(){
  return S.offline?'':prettyAI(liveClient()?.name);
}
function connCaption(){
  if(S.demo)return '演示模式';
  if(S.offline)return '本机服务未响应';
  if(prefersFiles())return CADAssistantSearch.choiceName(S.info);
  const verified=verifiedClient(),live=liveClient();
  if(verified)return (prettyAI(verified.name)||'助手')+' 已验证';
  if(live)return (prettyAI(live.name)||'助手')+' 待测试';
  if(staleExe())return '助手路径需检查';
  return CADAssistantSearch.choiceName(S.info)||'连接 AI 助手';
}
function renderConn(){
  const el=$('#conn'),engine=S.set.engine||'external';
  const ext=engine==='external';
  const text=S.demo||S.offline||ext?connCaption():engine==='api'?'直连 · '+(cv('model')||'设置服务'):'仅用词库';
  el.hidden=false;
  const copy=ext&&prefersFiles()&&!S.offline&&!S.demo;
  el.className='conn '+(S.offline?'off':copy?'by-files':ext&&verifiedClient()?'ok':ext?'off':'');
  el.innerHTML=`<i class="dotc"></i><span>${esc(text)}</span>`;
  el.title=text+(copy?' · 本机任务，点击切换助手':ext?' · 点击切换助手或检查连接':' · 点击设置翻译方式');
  el.setAttribute('aria-label',el.title);
}
function updFootInfo(){
  if(!S.info)return;
  if(S.info.version)$('#version').textContent='v'+S.info.version;
  $('#mdot').className=S.demo||S.offline?'demo':'';
  $('#mtext').textContent=S.demo?'演示模式 · 仅演练流程，不读写真实图纸':S.offline?'本机服务未响应 · 请重新打开 CADTrans，保留本页修改':
    '已连接本机 · '+acadShort()+' · 记忆库 '+fmtN(S.info.memCount||0)+' 条';
}
async function refreshInfo(){
  if(S.demo||S.gone||S.infoBusy||CADAssistantSearch.saving())return;
  const generation=CADAssistantSearch.revision(),before=assistantChoice();
  S.infoBusy=true;
  const prev=connCaption(),wasOffline=S.offline,wasAcad=S.info?.activeAcad;
  try{
    const info=await api('/api/info');
    if(generation!==CADAssistantSearch.revision())return;
    if(!info?.settings)throw new Error('未收到设置');
    S.info=info;
    S.offline=false;
    if(!$('#setp').classList.contains('on')&&!saveT&&!SV.saving&&!SV.dirty){
      S.cfg=CADFlow.preferences(info.settings);
    }
  }catch(e){S.offline=true}
  finally{S.infoBusy=false}
  renderConn();updFootInfo();renderUpdPill();
  if($('#wiz').classList.contains('on')&&W.step===2&&prev!==connCaption())renderWizard();
  const after=assistantChoice();
  if(S.view===0&&(prev!==connCaption()||wasAcad!==S.info?.activeAcad||before?.id!==after?.id||before?.route!==after?.route)&&!S.pop&&!S.busy)renderImport();
  if(wasOffline&&!S.offline)toast('本机服务已恢复');
}
function setupRec(){try{return JSON.parse(localStorage.getItem('cadtrans_setup')||'null')}catch(e){return null}}
function saveSetupRec(){
  if(S.demo)return;
  try{localStorage.setItem('cadtrans_setup',JSON.stringify({engine:S.set.engine,exe:S.info?.exe,version:S.info?.version,at:Date.now()}))}catch(e){}
}
function openWizard(at,repairId=''){
  CADPanels.enter($('#wiz'));CADPanels.center('guide');
  W.mode=at==='connect'?'external':S.cfg?.engine||'external';
  W.clients=null;W.error='';W.written='';W.lastStep=-1;W.testing=false;W.nonce='';
  // 从旧路径提醒进入时，只定位提醒中的助手。浏览本机任务教程不会改动原有选择。
  W.route=repairId?'connect':'';
  W.selected=repairId||savedAssistant()||'';
  W.scanning=false;W.chosen=!!W.selected;
  $('#wiz').classList.add('on');
  wizStep(at==='connect'?1:0);
  clearInterval(W.t);
  W.t=setInterval(()=>{if(W.step===2&&W.testing)refreshInfo()},1400);
}
function closeWizard(){
  clearInterval(W.t);W.request++;
  W.nonce='';W.testing=false;
  $('#wiz').classList.remove('on');$('#wiz').innerHTML='';
  CADPanels.leave($('#wiz'));
  // 取消或稍后设置时，本机任务的推荐也不能沿用刚浏览的助手。
  W.selected=savedAssistant()||
    W.lastScan?.find(c=>verifiedFor(c.id))?.id||W.lastScan?.find(c=>c.current||c.found)?.id||'';
  renderConn();
  if(S.view===0)renderImport();
}
function wizStep(step){
  W.step=step;W.nonce='';W.testing=false;W.error='';
  if(step<2&&W.clients===null&&!W.scanning)loadClients();
  else renderWizard();
}
function chooseMode(){
  const option=(v,icon,title,tip)=>`<button class="oc ${W.mode===v?'on':''}" role="radio" aria-checked="${W.mode===v}" data-act="wmode" data-v="${v}" title="${tip}"><span class="oi">${icon}</span><b>${title}</b></button>`;
  return `<h2>用什么翻译图纸？</h2>
    <p class="lead">放入 DWG → 翻译文字 → 人工校对 → 生成新图。原图保留。</p>
    <div class="opts3" role="radiogroup" aria-label="翻译方式">
      ${option('external',ICS.plug,'本机 AI 助手','让助手在电脑上处理文字，或使用连接器')}
      ${option('api',ICS.chip,'直连翻译服务','使用接口地址和密钥，或连接本地模型')}
      ${option('none',ICS.book,'只用词库','不用 AI，缺少的词条手动补译')}
    </div>
    ${W.mode==='external'?'<div data-picker="guide"></div>':`<p class="mode-tip">${W.mode==='api'?'使用单位提供的接口地址和密钥，或已在本机启动的模型。点下方「设置翻译服务」填写。':'只用已有词库匹配图纸文字，未命中的词条留给你手动补译。'}</p>`}
    <div class="setup-ready"><div class="setup-note">${S.info?.activeAcad?'已找到 '+esc(acadShort()):'未找到 AutoCAD，出图前请先在「设置 → AutoCAD 与输出」检查。'}</div>
    ${exampleLink()}</div>
    <p class="gf">${W.mode==='none'?'此方式不会向 AI 发送图纸文字。':W.mode==='api'?'使用前请确认图纸文字和术语可以交给所选服务。':'点助手名称查看用法。请先确认图纸文字和术语可以交给该助手。'}</p>`;
}
function connectorSteps(c,doc){
  const config=assistantConfig();
  const instructions=doc?.steps?.length?doc.steps:['在支持本机 MCP 工具的助手中，打开连接器或工具设置。','添加 cadtrans，保留其他已有配置，保存后重启助手。'];
  const steps=`<ol class="assist-steps">${instructions.map(s=>`<li>${esc(s)}</li>`).join('')}</ol>`;
  const manual=`${steps}
    ${config?`<div class="setup-line">
      <button class="btn sm" data-act="wconfig">${ICS.copy} 复制连接配置</button>
      <button class="btn sm ghost" data-act="winstruction">复制接入说明</button>
      ${writableClient(c)?'<button class="btn sm ghost" data-act="wmanual">已手动配置，去测试</button>':''}
    </div>
    <details class="adv"><summary>查看连接配置</summary><div class="codeb"><pre>${esc(config)}</pre></div></details>`:''}`;
  const blocked=!!(c.err||c.disabled);
  const text=c.err?String(c.err):c.disabled?'此助手已停用 cadtrans。请在助手里重新启用，再点「重新检查」。':
    c.current?'已配置当前程序，无需重复写入。打开助手，点下方按钮测试即可。':
    writableClient(c)?c.has?(S.info.installed?'确认后，只把所选助手的连接切到安装版。':'将更新所选助手的程序路径和启动参数。'):'点下方按钮添加连接，再完全退出并重新打开助手。':
    verifiedFor(c.id)?'这个助手已通过本机测试，可以直接使用。':
    onlineFor(c.id)?'已检测到助手进程。点下方按钮测试连接。':
    '';
  const use=verifiedFor(c.id)&&!blocked&&!writableClient(c)?'<button class="btn sm" data-act="wuse">使用已验证的连接</button>':'';
  const path=c.path||c.command?`<details class="adv"><summary>查看本次配置路径</summary><div class="paths">${c.path?'配置文件 · '+esc(c.path):''}${c.command?`<br>原程序 · ${esc(c.command)}`:''}<br>现程序 · ${esc(S.info?.exe)}</div></details>`:'';
  return `${text?`<p class="setup-msg ${blocked?'warning':''}" role="status">${esc(text)}</p>`:''}
    ${use}
    ${writableClient(c)?'<p class="gf">只更改选中的助手。已有文件会先备份，保留其他连接和信任设置。</p>':''}
    ${writableClient(c)||c.current?`<details class="adv manualConfig"><summary>${esc(c.name)} 手动连接教程</summary>${manual}</details>`:manual}${path}`;
}
function fileSteps(doc){
  return `<ol class="assist-steps local-steps">
      <li>放入 DWG，点<strong>「复制任务指令」</strong>。</li>
      <li>${esc(doc?.promptTip||'把指令发给能读写本机文件的助手，只授权本次任务文件夹。')}</li>
      <li>助手写好译文后，回这里点<strong>「导入并校对」</strong>。</li>
    </ol>
    <p class="gf">只授权本次任务文件夹。助手可能调用云端模型，请先确认可以提供待译文字。</p>`;
}
function connectStep(){
  const title='<div class="as-side"><h2>选择 AI 助手</h2><div data-picker="guide"></div></div>';
  if(!W.clients||W.scanning)return title;
  const c=selectedClient(),doc=assistantHelp(c.id);
  const route=W.route==='files';
  const source=c.id==='generic'?'需支持本机工具或文件读写':W.scanError?'已手动选择':
    verifiedFor(c.id)?'连接已验证':onlineFor(c.id)?'已在线，等待测试':c.current?'已配置当前程序':
    c.found?(CADAssistantSearch.configOnly(c)?'发现配置':'本机已发现')+(c.detectedBy?' · '+c.detectedBy:''):
    '本机未检测到';
  const method=(v,text)=>`<button data-act="wroute" data-v="${v}" aria-pressed="${W.route===v}" class="${W.route===v?'on':''}">${text}</button>`;
  const links=safeGuideLinks(doc);
  return `${title}
    <div class="as-help">
    ${W.error?`<p class="setup-msg warning" role="alert">${esc(W.error)}</p>`:''}
    <div class="setup-main">
      <h3 class="as-title" tabindex="-1">${esc(c.name)}<small>${esc(source)}</small></h3>
      <div class="setup-line">
        ${c.mode==='files'?'<b>本机任务</b>':`<div class="segc" role="group" aria-label="使用方式">${method('files','本机任务')}${method('connect','连接器')}</div>`}
        ${links?`<div class="assist-links">${links}</div>`:''}
      </div>
      ${route?fileSteps(doc):connectorSteps(c,doc)}
      ${doc?.model?`<p class="assist-model"><b>模型建议</b>　${esc(doc.model)}<br><small>以助手菜单和单位权限为准。</small></p>`:''}
    </div>
    ${configuredAssistants()}</div>`;
}
function verifyStep(){
  const c=selectedClient(),name=c?.name||'AI 助手';
  const verified=verifiedClient();
  const stage=verified?'测试通过 · '+(prettyAI(verified.name)||'助手')+' 已调用本机工具':
    S.offline?'本机服务未响应，重新打开 CADTrans 后再试。':
    W.testing?'等待助手返回本次测试码…':liveClient()?'已检测到助手进程，尚未验证本次调用。':'等待你发送测试指令。';
  return `<h2>${verified?'可以交给助手翻译了':'测试一次连接'}</h2>
    ${W.error?`<p class="setup-msg warning" role="alert">${esc(W.error)}</p>`:''}
    <p class="lead">${W.written?'配置已保存。':''}本次测试不会打开图纸，也不会创建任务。</p>
    <ol class="olist">
      <li><div>${W.written?'完全退出 '+esc(name)+'，重新打开后新建对话。':'打开 '+esc(name)+'，新建一个对话。'}如提示启用工具，请核对程序路径后确认。</div></li>
      <li><div>点 <button class="btn sm ${verified?'':'primary'}" data-act="wtest">${ICS.copy} ${W.testing?'再复制测试指令':'复制测试指令'}</button>，到助手中按 <span class="kb">Ctrl + V</span> 粘贴并发送。</div></li>
      <li><div>回到这里查看测试结果。若找不到 cadtrans，请完全退出助手后重试。</div></li>
    </ol>
    <div class="live ${verified?'ok':''}" role="status">${W.testing&&!verified?'<span class="spin"></span>':''}${esc(stage)}</div>
    <p class="gf">${verified?'以后放好图纸，复制本次翻译指令发给助手。译完后回本页校对，再点「确认生成 DWG」。':'没有连接权限时，可返回上一步选「本机任务」。'}</p>
    ${configuredAssistants()}
    <button class="inline-link" type="button" data-act="wmore">继续连接其他助手</button>`;
}
function renderWizard(){
  const modal=$('#wiz');
  if(!modal.classList.contains('on'))return;
  const c=selectedClient(),install=W.step===1&&writableClient(c);
  const checking=(W.step===1||W.step===0&&W.mode==='external')&&(W.clients===null||W.scanning);
  const next=checking?'正在查找…':W.step===0?(W.mode==='api'?'设置翻译服务':W.mode==='none'?'使用词库':c?.id==='generic'?'查看通用教程':'查看助手用法'):
    W.step===1?W.route==='files'?'使用这个助手':
    install?(c.has?'更新所选助手路径':'只配置 '+c.name):'去测试连接':
    verifiedClient()?'开始使用':'选用并稍后测试';
  const changed=W.lastStep!==W.step;
  const active=modal.contains(modal.ownerDocument.activeElement)?modal.ownerDocument.activeElement:null;
  const focus=active?.dataset?.act;
  const old=modal.querySelector('.wzb')?.scrollTop||0;
  const sideScroll=modal.querySelector('.as-side')?.scrollTop||0;
  modal.innerHTML=`<div data-step="${W.step}" class="wz glass ${W.lastStep<0?'enter':''}" role="document">
    <div class="wzh"><img src="icon.png" alt=""><b>CADTrans · 快速上手</b>
      <div class="wdots" aria-hidden="true">${(W.step===1&&W.route==='files'?[0,1]:[0,1,2]).map(i=>`<i class="${i===W.step?'on':i<W.step?'done':''}"></i>`).join('')}</div>
      <button data-act="wclose" aria-label="关闭向导" ${W.writing||S.exampleBusy?'disabled':''}></button></div>
    <div class="wzb ${changed?'fwd':''}">${[chooseMode,connectStep,verifyStep][W.step]()}</div>
    <div class="wzf">${W.step?'<button class="btn" data-act="wprev">上一步</button>':''}
      <span class="sp"></span><button class="btn ghost" data-act="wskip">稍后设置</button>
      <button class="btn primary" data-act="wnext" ${W.writing||checking?'disabled':''}>${W.writing?'正在保存…':esc(next)} ${IC.arrow}</button>
    </div></div>`;
  CADPanels.mount(modal.firstElementChild,'guide');
  mountAssistantPicker();
  const side=modal.querySelector('.as-side');
  if(side&&!changed)side.scrollTop=sideScroll;
  if(W.writing)modal.querySelector('.wzb').inert=true;
  if(!changed&&!W.error)modal.querySelector('.wzb').scrollTop=old;
  const nextFocus=changed?modal.querySelector('h2'):active?.id==='guide-search'?$('#guide-search'):
    focus&&[...modal.querySelectorAll('[data-act]')].find(b=>b.dataset.act===focus&&b.dataset.v===active.dataset.v&&b.dataset.id===active.dataset.id);
  if(nextFocus){if(changed)nextFocus.tabIndex=-1;nextFocus.focus({preventScroll:true})}
  W.lastStep=W.step;
}
async function openFileTask(assistant=''){
  if(S.demo)return toast('演示模式不读取或翻译真实图纸。');
  if(S.handoff)return toast('已有助手等待接收本次图纸。要换方式，请先点「返回修改图纸」。');
  if(S.view!==0||!S.files.length)return toast('请先在「导入」放入 DWG，再点「复制任务指令」。');
  if(S.busy||!canStart('external')||!await finishSettings())return;
  if(!window.CADPaste?.open)return toast('本机任务组件未载入，请重新打开 CADTrans。');
  return window.CADPaste.open({assistant:assistant||fileChoice(),copyOnReady:true});
}
function testSelected(){
  const c=selectedClient();
  if(!c||c.mode==='files')return;
  wizStep(2);
}
async function wizNext(reuseId=''){
  if(W.writing||(W.step===1||W.step===0&&W.mode==='external')&&(!W.clients||W.scanning))return;
  if(W.step===0&&W.mode==='external')return wizStep(1);
  const useFiles=W.step===1&&W.route==='files';
  if(W.step===1&&!useFiles){
    const c=selectedClient();
    if(!c||c.mode==='files')return;
    if(writableClient(c)){
      if(S.demo)return toast('演示模式不修改助手配置');
      W.writing=true;W.error='';
      renderWizard();
      try{
        const result=await api('/api/mcp/install',{method:'POST',body:JSON.stringify({id:c.id,expectedCommand:c.command||''})});
        if(result?.ok===false)throw new Error(result.error||'未能保存连接，请重新检查。');
        W.written=c.name;c.current=true;c.has=true;c.command=S.info.exe;
      }catch(e){W.error='配置未更改。'+e.message;return}
      finally{W.writing=false;renderWizard()}
    }
    return testSelected();
  }
  const mode=W.mode,step=W.step,chosen=W.selected,request=W.request;
  const confirmed=step===2&&(!reuseId||reuseId===chosen&&verifiedFor(chosen));
  if(W.step===2)rememberTest();
  if(cv('engine')!==mode){
    S.cfg.engine=mode;SV.dirty=true;
    if(!await saveCfgNow())return;
  }
  if(request!==W.request||step!==W.step||((confirmed||useFiles)&&chosen!==W.selected))return;
  S.set.engine=mode;
  if((confirmed||useFiles)&&chosen&&!S.demo){
    W.writing=true;
    try{await CADAssistantSearch.remember(api,S.info,chosen,useFiles?'files':'connect')}
    catch(error){W.writing=false;W.error='未能记住选择。'+error.message;renderWizard();return}
    finally{W.writing=false}
  }
  saveSetupRec();closeWizard();
  // 切换首选助手只改后续交接，继续留在当前校对、出图或交付页。
  if(mode==='api')openSettings('engine');
}
async function maybeWizard(){
  if(S.demo||S.gone)return;
  if(location.hash==='#connect'){
    history.replaceState(null,'',location.pathname+location.search);
    return openWizard('connect');
  }
  if(S.set.engine!=='external')return;
  const rec=setupRec();
  if(!S.cur&&!rec&&!assistantChoice()&&!S.jobs.length&&!S.handoff&&!liveClient())return openWizard();
  // A returning user can go directly to a drawing without opening the
  // wizard. Scan once on this route too. Never write a client's file here.
  W.selected=savedAssistant()||'';
  W.chosen=!!W.selected;
  await loadClients();
  if(S.gone||S.set.engine!=='external'||$('#wiz').classList.contains('on')||!W.clients)return;
  renderConn();
  if(S.view===0&&!S.pop&&!S.busy&&!S.handoff)renderImport();
  // 点击「稍后设置」只抑制重复弹出的通知，实际配置仍以扫描结果为准。
  const old=oldConnector();
  if(old&&S.view===0&&!S.handoff&&!CADFlow.samePath(rec?.exe,S.info.exe)){
    toast(old.name+' 仍指向旧程序。点右上角「助手路径需检查」，按向导切到安装版。');
  }
}
async function copyText(text){
  if(!text)return toast('没有可复制的内容');
  if(await CADFlow.copy(text)){toast('已复制');return true}
  openModal(`<div class="dlg"><h3>请按 Ctrl + C 手动复制</h3>
    <textarea class="copy-fallback" readonly aria-label="待复制的指令">${esc(text)}</textarea></div>`);
  $('.copy-fallback').focus();$('.copy-fallback').select();
  return false;
}

// 安装版只通过 Setup 更新。便携版仅检查同目录中可识别的程序副本。
function oldConnector(){
  if(!S.info?.installed||S.demo||knownClients().length)return null;
  if(prefersFiles())return null;
  const rows=W.lastScan||[],id=savedAssistant();
  // 已选助手只检查它自己的配置。没有指定时，优先保留现有可用连接。
  const candidates=id?rows.filter(c=>c.id===id):rows;
  if(candidates.some(c=>c.current))return null;
  return candidates.find(c=>writableClient(c)&&c.has&&c.command&&!CADFlow.samePath(c.command,S.info.exe))||null;
}
function staleExe(){
  const i=S.info||{};
  if(prefersFiles()||knownClients().length)return '';
  const old=oldConnector();
  if(old)return old.command;
  const id=savedAssistant();
  if(id&&i.mcpClient&&!CADFlow.matchAssistant(i.mcpClient,id))return '';
  if(i.aiStale?.old&&!CADFlow.samePath(i.aiStale.old,i.exe))return i.aiStale.old;
  return i.mcpExe&&i.mcpClient&&!CADFlow.samePath(i.mcpExe,i.exe)?i.mcpExe:'';
}
function renderUpdPill(){
  const b=$('#updpill');
  const need=S.info?.installed?'':UPD.r?.action;
  b.hidden=!need;
  b.innerHTML=`<i class="dotc"></i><span>${need==='update'?'发现便携新版':'整理便携版'}</span>`;
}
async function checkUpdate(auto){
  if(S.demo||S.info?.installed){
    if(!auto)toast(S.demo?'演示模式不检查更新':'安装版请退出后双击新版 Setup');
    return;
  }
  try{
    UPD.r=await api('/api/update/check');renderUpdPill();
    if(auto)return;
    if(!UPD.r.action)return toast('当前文件夹内没有其他可用的便携版本');
    const list=(UPD.r.copies||[]).map(c=>`<div class="urow"><div><b title="${esc(c.path)}">${esc(c.name)}</b><small>${c.version?'v'+esc(c.version):'版本未知'}</small></div>
      <span class="sp"></span><span class="tag ${c.best?'ok':'warn'}">${c.best?'保留':'移入备份'}</span></div>`).join('');
    const busy=nEdits()||CADReviewShelf.count()||S.busy||UPD.r.busy;
    openModal(`<div class="dlg upd"><h3>整理当前文件夹的便携版</h3>
      <p>保留识别到的较新版本，改名为 CADTrans.exe。其余便携版移至备份，最多保留 3 份。需要时软件将重新打开。</p>
      <div class="ulist">${list}</div>
      <p class="gf">本操作不会安装 Setup 或更改助手配置。若路径有变化，重启助手后请检查连接。</p>
      ${busy?'<p class="warning">请先保存校对并等待运行中的任务完成。</p>':''}
      <div class="row"><button class="btn" data-act="cancelModal">取消</button><button class="btn primary" data-act="updnow" ${busy?'disabled':''}>整理并使用较新版</button></div></div>`);
  }catch(e){if(!auto)toast('检查失败。'+e.message)}
}
async function stopForSetup(button,portable){
  if(S.demo||S.gone||S.busy||portable&&S.info?.installed)return;
  if(CADReviewShelf.count())return toast('历史任务里还有暂存修改，请先保存或放弃。');
  if(nEdits())return toast('请先保存校对，再退出软件');
  if(!await finishSettings())return;
  button.disabled=true;
  try{
    const d=await api(portable?'/api/update/apply':'/api/exit',{method:'POST'});
    if(portable&&!d.restart){
      closeModal();toast('便携版整理完成');await checkUpdate(true);return;
    }
    S.gone=true;
    $('#app').inert=true;
    $('#setp').classList.remove('on');
    openModal(`<div class="dlg exit-status" role="status"><h3>${portable?'正在重启便携版':'已请求退出 CADTrans'}</h3>
      <p>${portable?'请在新窗口中继续使用。':'请关闭本页并完全退出 AI 助手，再双击新版 Setup。'}</p></div>`);
  }catch(e){button.disabled=false;toast('操作未完成。'+e.message)}
}
const GUIDE_ACTIONS={
  async copyx(t){
    if(t.dataset.w==='daily'){
      if(!S.files.length||S.view!==0)return toast('请先到导入页放入图纸');
      if(!await finishSettings())return;
      closeSettings();return S.handoff?copyHandoff():prefersFiles()?openFileTask():startHandoff();
    }
    await copyText(mcpTexts()[t.dataset.w]||'');
  },
  async wizard(t){
    if(!await finishSettings())return;
    closeSettings();openWizard(t.dataset.w==='2'?'connect':0,t.dataset.repair||'');
  },
  wclose(){if(!W.writing)closeWizard()},
  wskip(){if(W.writing)return;saveSetupRec();closeWizard()},
  wprev(){if(!W.writing)wizStep(Math.max(0,W.step-1))},
  wnext(){return wizNext()},
  wmode(t){W.mode=t.dataset.v;renderWizard()},
  wrefresh(){if(!W.writing&&!W.scanning)return loadClients(true)},
  wpick(t){
    if(W.step===2)rememberTest();
    chooseClient(t.dataset.id,true);
    if(W.step===2)wizStep(1);
  },
  wroute(t){if(!W.writing){W.chosen=true;W.route=t.dataset.v;W.error='';renderWizard()}},
  wmore(){
    rememberTest();
    const next=W.clients.find(c=>c.id!==W.selected&&writableClient(c))||
      W.clients.find(c=>c.id!==W.selected&&c.found&&!c.current&&c.mode!=='files')||
      W.clients.find(c=>c.id==='generic');
    chooseClient(next.id);
    if(next.id==='generic')W.route='connect';
    wizStep(1);
    $('#guide-search')?.focus({preventScroll:true});
  },
  wuse(){
    const c=selectedClient();
    if(!c||!verifiedFor(c.id)||c.disabled||c.err||writableClient(c)||W.scanning)return;
    wizStep(2);
    return wizNext(c.id);
  },
  wmanual(){if(!W.writing){W.written='';testSelected()}},
  wconfig(){return copyText(assistantConfig())},
  winstruction(){const cfg=assistantConfig();if(cfg)return copyText(CADFlow.connect(cfg))},
  copypaste(){return openFileTask()},
  async wtest(){
    if(S.demo)return toast('演示模式不连接真实助手');
    if(!W.testing||verifiedClient())W.nonce=CADFlow.id();
    W.testing=true;renderWizard();renderConn();
    await copyText(CADFlow.test(W.nonce));
  },
  updopen(){checkUpdate(false)},updcheck(){checkUpdate(false)},
  updnow(t){stopForSetup(t,true)},
  exitsetup(){
    if(CADReviewShelf.count())return toast('历史任务里还有暂存修改，请先保存或放弃。');
    if(nEdits())return toast('请先回到审阅页保存修改');
    confirmDlg('退出 CADTrans？','请先保存其他窗口的校对。退出后，完全关闭 AI 助手，再双击新版 Setup 升级。','退出软件','exitnow');
  },
  exitnow(t){stopForSetup(t,false)},
  conn(){if(S.set.engine==='external')openWizard('connect',oldConnector()?.id);else openSettings('engine')},
  ambient(t){
    const on=!t.classList.contains('on');
    document.documentElement.dataset.ambient=on?'on':'off';save('ambient',on?'on':'off');
    t.classList.toggle('on',on);t.setAttribute('aria-checked',on);
  }
};
