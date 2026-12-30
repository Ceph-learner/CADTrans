/* Optional appearance controls for floating panels. No background requests. */
window.CADAppearance=(()=>{
  'use strict';
  const KEY='cadtrans_liquid_glass';
  const original={level:1,blur:22,disp:.5,scope:'off'};
  const presets={
    crisp:{level:.6,blur:8,disp:.25,scope:'small'},
    standard:{level:1,blur:14,disp:.5,scope:'small'},
    rich:{level:1.8,blur:20,disp:.9,scope:'all'}
  };
  const labels={system:'现代',kai:'楷体',serif:'宋体',mono:'等宽'};
  const scopes={off:'关闭折射',small:'菜单和提示',all:'全部浮层'};
  const limit=(n,lo,hi,dft)=>Number.isFinite(n)?Math.min(hi,Math.max(lo,n)):dft;
  const opacity=v=>limit(v,.55,1,.74);
  const percent=n=>Math.round(n*100)+'%';
  function readGlass(){
    try{
      const p=JSON.parse(localStorage.getItem(KEY));
      if(p&&typeof p.scope==='string'&&Object.hasOwn(scopes,p.scope))return {
        level:limit(p.level,0,2,1),blur:Math.round(limit(p.blur,4,30,14)),
        disp:limit(p.disp,0,1,.5),scope:p.scope
      };
    }catch(_){}
    return null;
  }
  let glass=readGlass(),fontNames=null,fontRequest=false,fontHint='',stats=null;
  const root=document.documentElement;
  const reduced=matchMedia('(prefers-reduced-transparency:reduce)');
  const contrast=matchMedia('(forced-colors:active)');
  const plain=()=>reduced.matches||contrast.matches;
  const supported=/Chrom(?:e|ium)\//.test(navigator.userAgent)&&
    !!window.CSS?.supports('backdrop-filter','url(#cadtr-glass) blur(14px)');

  // Family names arrive from both settings and the Windows registry. Keep the
  // custom family one quoted CSS string, with a working Chinese fallback.
  function family(v){
    if(typeof v!=='string')return '';
    const name=v.trim();
    return name.length<=128&&/^[\p{L}\p{N}\p{M} ._+,'&·#（）()-]+$/u.test(name)?name:'';
  }
  function fontLabel(v){
    const name=family(v);
    return Object.hasOwn(labels,name)?labels[name]:name||labels.system;
  }
  function apply(name,alpha,fonts){
    const key=family(name);
    const value=Object.hasOwn(fonts,key)?fonts[key]:key?
      '"CTNum","'+key+'","Microsoft YaHei UI","Segoe UI","PingFang SC",sans-serif':fonts.system;
    root.style.setProperty('--sans',value);
    applyGlass(opacity(alpha));
  }
  async function loadFonts(){
    if(fontRequest||S.demo||S.gone)return;
    fontRequest=true;
    const button=CADFloat.byId('ap-read');
    if(button){button.disabled=true;button.textContent='读取中…'}
    try{
      const response=await api('/api/fonts');
      const list=Array.isArray(response?.fonts)?response.fonts:[];
      const seen=new Set(Object.keys(labels));
      const sort=new Intl.Collator('zh-Hans-CN');
      fontNames=list.map(family).filter(name=>{
        const lower=name.toLowerCase();
        if(!name||seen.has(lower))return false;
        seen.add(lower);return true;
      }).sort(sort.compare);
      fontHint=fontNames.length?'已读取 '+fontNames.length+' 种字体。':'未读取到本机字体，可用上方预设。';
    }catch(_){fontHint='读取失败，可重试或使用上方预设。'}
    finally{
      fontRequest=false;
      if(!S.gone&&CADFloat.byId('ap-read')){
        renderSettings();CADFloat.byId('ap-read')?.focus({preventScroll:true});
      }
    }
  }

  // One small normalized displacement field is shared by every floating panel.
  // It needs neither per-window bitmaps nor resize observers. Text stays sharp
  // because the filter only acts on the surface behind the panel.
  let field='',filterKey='';
  function edgeMap(){
    if(field)return field;
    const canvas=document.createElement('canvas'),size=128;
    canvas.width=canvas.height=size;
    const ctx=canvas.getContext('2d'),pixels=ctx.createImageData(size,size);
    const shift=x=>{
      const edge=Math.min(x,size-1-x)/10;
      return 128+(x<size/2?1:-1)*120*Math.max(0,1-edge)**3;
    };
    for(let y=0;y<size;y++)for(let x=0;x<size;x++){
      const i=4*(y*size+x);
      pixels.data[i]=shift(x);pixels.data[i+1]=shift(y);
      pixels.data[i+2]=128;pixels.data[i+3]=255;
    }
    ctx.putImageData(pixels,0,0);
    field=canvas.toDataURL('image/png');return field;
  }
  function svg(tag,attrs){
    const node=document.createElementNS('http://www.w3.org/2000/svg',tag);
    for(const [key,val] of Object.entries(attrs))node.setAttribute(key,val);
    return node;
  }
  function setFilter(p){
    const existing=document.getElementById('ap-filter');
    if(!p||!supported||plain()||!p.level||p.scope==='off'){
      existing?.remove();filterKey='';return false;
    }
    const key=p.level+'-'+p.disp;
    if(existing&&filterKey===key)return true;
    const host=svg('svg',{id:'ap-filter',width:0,height:0,'aria-hidden':true});
    const f=svg('filter',{id:'cadtr-glass',primitiveUnits:'objectBoundingBox',
      x:0,y:0,width:1,height:1,'color-interpolation-filters':'sRGB'});
    f.append(svg('feImage',{x:0,y:0,width:1,height:1,preserveAspectRatio:'none',href:edgeMap(),result:'edge'}));
    function refract(out,factor){
      f.append(svg('feDisplacementMap',{in:'SourceGraphic',in2:'edge',xChannelSelector:'R',
        yChannelSelector:'G',scale:(.024*p.level*factor).toFixed(5),result:out}));
    }
    if(!p.disp)refract('surface',1);
    else{
      const factors=[1+p.disp*.14,1,1-p.disp*.14];
      factors.forEach((factor,i)=>{
        refract('ray'+i,factor);
        const matrix=Array(20).fill(0);
        matrix[i*6]=1;matrix[18]=1;
        f.append(svg('feColorMatrix',{in:'ray'+i,type:'matrix',values:matrix.join(' '),result:'color'+i}));
      });
      f.append(svg('feComposite',{in:'color0',in2:'color1',operator:'arithmetic',k2:1,k3:1,result:'combined'}));
      f.append(svg('feComposite',{in:'combined',in2:'color2',operator:'arithmetic',k2:1,k3:1}));
    }
    host.append(f);
    if(existing)existing.replaceWith(host);else document.body.append(host);
    filterKey=key;return true;
  }
  function applyGlass(alpha){
    const active=glass||alpha!==.74;
    const p=glass||original;
    let enabled=false;
    try{enabled=setFilter(active?p:null)}catch(_){setFilter(null)}
    if(active&&!plain()){
      root.dataset.apGlass=enabled?p.scope:'off';
      root.style.setProperty('--ap-opacity',String(alpha));
      root.style.setProperty('--ap-blur',p.blur+'px');
    }else{
      delete root.dataset.apGlass;
      root.style.removeProperty('--ap-opacity');root.style.removeProperty('--ap-blur');
    }
    const status=CADFloat.byId('ap-status');
    if(status)status.textContent=statusText();
    for(const node of CADFloat.all('#ap-controls [data-ap-value]')){
      node.disabled=sliderDisabled(node.dataset.apValue);
    }
  }
  function statusText(){
    if(contrast.matches)return '系统已开启高对比度，优先使用实色。';
    if(reduced.matches)return '系统已开启降低透明度，优先使用实色。';
    if(!glass)return '沿用界面默认效果。';
    if(glass.scope==='off')return '仅使用毛玻璃。开启折射后可调边缘强度和色散。';
    if(!glass.level)return '强度为零时不显示折射。';
    if(!supported||root.dataset.apGlass==='off')return '当前环境使用毛玻璃，未启用折射。';
    return glass.scope==='all'?'全部浮层使用折射，可能增加显卡负担。':'仅菜单和提示使用折射。';
  }
  for(const preference of [reduced,contrast]){
    preference.addEventListener?.('change',()=>applyGlass(opacity(cv('glassOpacity'))));
  }
  function persist(reset=false){
    try{
      if(reset)localStorage.removeItem(KEY);
      else localStorage.setItem(KEY,JSON.stringify(glass));
    }catch(_){toast('本机无法保存折射偏好，本次仍可预览。')}
    applyGlass(opacity(cv('glassOpacity')));
  }

  const sliders={
    glassOpacity:['浮层不透明度',.55,1,.01],
    level:['边缘折射强度',0,2,.05],
    blur:['背景模糊',4,30,1],
    disp:['边缘色散',0,1,.05]
  };
  const display=(key,v)=>key==='blur'?v+' px':percent(v);
  function sliderDisabled(key){
    return plain()||((key==='level'||key==='disp')&&(!supported||!glass||glass.scope==='off'));
  }
  function controls(){
    const current=family(cv('fontFamily'));
    const custom=current&&!Object.hasOwn(labels,current)?current:'';
    const names=(fontNames||[]).slice();
    if(custom&&!names.includes(custom))names.unshift(custom);
    const p=glass||original;
    const slider=k=>{
      const [label,min,max,step]=sliders[k];
      const v=k==='glassOpacity'?opacity(cv(k)):p[k];
      return `<label class="ap-slider"><span>${label}</span>
        <input type="range" data-ap-value="${k}" aria-label="${label}" min="${min}" max="${max}" step="${step}" value="${v}" ${sliderDisabled(k)?'disabled':''}>
        <output>${display(k,v)}</output></label>`;
    };
    return `<details id="ap-controls" class="adv">
      <summary>高级 · 本机字体和浮层效果</summary>
      <div class="slist">
        <div class="ap-block">
          <div class="ap-head"><b>本机字体</b>
            <button id="ap-read" class="btn sm" type="button" ${fontRequest||S.demo?'disabled':''}>${fontRequest?'读取中…':fontNames?.length?'刷新字体列表':'读取本机字体'}</button></div>
          <select id="ap-font" class="ctl" aria-label="本机字体" ${names.length?'':'disabled'}>
            <option value="" disabled ${custom?'':'selected'}>${names.length?'选择字体':'请先读取本机字体'}</option>
            ${names.map(name=>`<option value="${esc(name)}" ${name===custom?'selected':''}>${esc(name)}</option>`).join('')}
          </select>
          <div class="ap-preview">图纸翻译 · 断路器 QF1 · 10 kV</div>
          <div class="ap-hint" role="status">${S.demo?'演示中不读取字体。':fontHint}只改变界面。缺少的字体会自动替换。</div>
        </div>
        <div class="ap-block">
          <div class="ap-head"><b>浮层效果</b>
            <button type="button" class="btn sm ghost" data-ap-preset="reset">恢复默认效果</button></div>
          <div class="ap-presets">${[['off','关闭折射'],['crisp','清爽'],['standard','标准'],['rich','浓郁']].map(([k,title])=>
            `<button type="button" class="btn sm" data-ap-preset="${k}">${title}</button>`).join('')}</div>
          <label class="ap-head">折射范围<select id="ap-scope" class="ctl">
            ${Object.entries(scopes).map(([k,t])=>`<option value="${k}" ${p.scope===k?'selected':''}>${t}</option>`).join('')}
          </select></label>
          ${slider('glassOpacity')}${slider('blur')}${slider('level')}${slider('disp')}
          <div class="ap-hint" role="status" id="ap-status">${statusText()}</div>
        </div>
      </div>
    </details>`;
  }
  CADFloat.on('click',e=>{
    const t=e.target.closest('#ap-controls button');
    if(!t||S.gone)return;
    if(t.id==='ap-read')return loadFonts();
    const k=t.dataset.apPreset;
    if(k==='reset'){
      glass=null;
      setCfg('glassOpacity',.74);
    }else if(k==='off')glass={...(glass||original),scope:'off'};
    else if(Object.hasOwn(presets,k))glass={...presets[k]};
    else return;
    persist(k==='reset');renderSettings();
    CADFloat.find('[data-ap-preset="'+k+'"]')?.focus({preventScroll:true});
  });
  CADFloat.on('change',e=>{
    const t=e.target;
    if(t.id==='ap-font'){
      const name=family(t.value);
      if(name&&fontNames?.includes(name)){
        setCfg('fontFamily',name);applyFont(name);renderSettings();
        CADFloat.byId('ap-font')?.focus({preventScroll:true});
      }
    }else if(t.id==='ap-scope'&&Object.hasOwn(scopes,t.value)){
      glass={...(glass||original),scope:t.value};
      persist();
    }else if(t.dataset?.apValue&&glass&&t.closest('#ap-controls')){
      persist();
    }
  });
  CADFloat.on('input',e=>{
    const t=e.target,k=t.dataset?.apValue;
    if(!Object.hasOwn(sliders,k)||t.disabled||!t.closest('#ap-controls'))return;
    const [,lo,hi]=sliders[k],v=limit(t.valueAsNumber,lo,hi,lo);
    t.nextElementSibling.textContent=display(k,v);
    if(!glass)glass={...original};
    if(k==='glassOpacity')setCfg(k,v);
    else glass[k]=v;
    applyGlass(opacity(cv('glassOpacity')));
  });

  // The existing visible-page poll supplies these readings. Never spawn a
  // separate query from the footer, the settings panel or a hover event.
  const pct=v=>Number.isFinite(v)&&v>=0&&v<=100?Math.round(v)+'%':'—';
  const memory=(v,total)=>Number.isFinite(total)&&total>0&&Number.isFinite(v)&&v>=0&&v<=total?
    v.toFixed(1)+' / '+total.toFixed(1)+' GB':'—';
  function updateStats(el,s){
    const gpu=s?.hasNvidia===true;
    const cpu=pct(s?.cpuPct),mem=s?.memTotalGB===0?'—':pct(s?.memLoad);
    const available=memory(s?.memAvailGB,s?.memTotalGB);
    const vram=gpu?memory(s.vramUsedGB,s.vramTotalGB):'—';
    const gpuPct=gpu?pct(s.gpuPct):'—';
    const name=gpu&&typeof s.gpuDesc==='string'?s.gpuDesc.trim().slice(0,128):'';
    stats=[
      ['CPU 占用',cpu],['内存占用',mem],['可用内存 / 总量',available],
      ['显卡',name||(gpu?'NVIDIA':'暂未取得显卡数据')],['GPU 占用',gpuPct],['已用显存 / 总量',vram]
    ];
    const warn=!!s?.isMemLow;
    if(warn)stats.push(['内存提醒','当前占用已达警戒线']);
    el.textContent='CPU '+cpu+' · 内存 '+mem+(gpu&&gpuPct!=='—'?' · GPU '+gpuPct:'');
    el.title=stats.map(([label,v])=>label+' '+v).join('\n');
    el.style.color=warn?'var(--danger)':'';
    const panel=CADFloat.byId('ap-stats');
    if(panel)panel.innerHTML=statRows();
  }
  function statRows(){
    if(!stats)return `<div class="ap-block ap-hint">${S.demo?'演示模式不读取本机资源。':'等待系统采样…'}</div>`;
    return stats.map(([label,v])=>`<div class="ap-line"><span>${label}</span><b>${esc(v)}</b></div>`).join('');
  }
  function statsPanel(){
    return `<div class="grp"><h4>本机资源</h4><div class="slist" id="ap-stats">${statRows()}</div>
      <p class="gf">显示整台电脑的占用情况。显卡数据仅在能读取 NVIDIA 监测信息时显示，刷新较慢。</p></div>`;
  }
  return Object.freeze({apply,fontLabel,controls,statsPanel,updateStats});
})();
