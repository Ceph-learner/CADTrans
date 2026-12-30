// Geometry belongs to a kind of panel, never a particular job or assistant.
// Settings and the setup wizard can replace their markup during a gesture.
window.CADPanels = (() => {
  'use strict';
  const key = 'cadtrans_panel_sizes_v1';
  const layouts = new Map();
  const minimum = {
    guide:[500,338], settings:[480,320], paste:[472,364], 'paste-tools':[510,400],
    details:[470,316], glossary:[430,314], keywords:[420,284], draft:[430,306],
    quiz:[440,284], scan:[394,178], notes:[390,240], copy:[420,246], update:[452,300],
    history:[304,0]
  };
  const clamp = (n,min,max) => Math.min(max,Math.max(min,Math.round(n)));
  const px = n => Math.round(n)+'px';
  let gesture;
  function layout(id) {
    if (!layouts.has(id)) {
      const state = {};
      try {
        const pref = JSON.parse(localStorage.getItem(key + '.' + id));
        if (pref && typeof pref === 'object') {
          for (const k of ['w','h','side']) {
            if (Number.isInteger(pref[k]) && pref[k]>0 && pref[k]<=16384) state[k]=pref[k];
          }
          if (pref.max === true) state.max = true;
        }
      } catch {}
      layouts.set(id,state);
    }
    return layouts.get(id);
  }
  function save(id) {
    // Recenter when reopening the application on another screen.
    const {w,h,side,max} = layout(id);
    try {
      if (w || h || side || max) localStorage.setItem(key+'.'+id,JSON.stringify({w,h,side,max}));
      else localStorage.removeItem(key+'.'+id);
    } catch {} // Still usable in this session with storage disabled.
  }
  function center(id) {
    const s=layout(id);
    delete s.x;delete s.y;delete s.max;
  }
  function defaults(el){
    const id=el.dataset.panel;
    layouts.set(id,{});
    save(id);place(el);
  }
  function preferred(id){
    const s=layout(id), [w,h]=id==='paste-tools'?[972,646]:id==='paste'?[620,518]:[760,500];
    return [s.w||w,s.h||h];
  }
  function limits(id,d=document) {
    const [minW,minH] = minimum[id];
    const width = d.documentElement.clientWidth, height = d.defaultView.innerHeight;
    const left = 8, top = (d.getElementById('desktop-controls')?.offsetHeight||0)+8;
    const right = width-8, bottom = height-8;
    const historyRight = width>490 && top>8 ? width-146 : width-8;
    const maxW = Math.max(1,id==='history' ? Math.min(Math.floor(width*.92),historyRight) : right-left);
    const maxH = Math.max(1,bottom-top);
    return {left,top,right,bottom,maxW,maxH,minW:Math.min(minW,maxW),minH:Math.min(minH,maxH)};
  }
  function separator(el,min,max,now) {
    el.setAttribute('aria-valuemin',min);
    el.setAttribute('aria-valuemax',max);
    el.setAttribute('aria-valuenow',now);
    el.setAttribute('aria-valuetext',now+' 像素');
  }
  function listWidth(el,state) {
    const split = el.querySelector('[data-panel-split]');
    if (!split) return;
    const grid=split.parentElement, w=grid.clientWidth;
    const min=232, max=Math.max(min, Math.min(440,w-366));
    const current=clamp(state.side ?? Math.min(300,w*.313),min,max);
    grid.style.setProperty('--list-width',px(current));
    separator(split,min,max,current);
  }
  function place(el) {
    const id=el.dataset.panel, state=layout(id), r=limits(id,el.ownerDocument);
    const floating=CADFloat.owns(el);
    const max=floating?CADFloat.maximized():!!state.max;
    const wide=id==='scan'&&!floating;
    el.toggleAttribute('data-panel-max',max);
    el.toggleAttribute('data-panel-wide',wide&&max);
    const zoom=el.querySelector('[data-panel-zoom]');
    if(zoom){
      const label=max?'还原窗口大小':wide?'加宽窗口':'放大窗口';
      if(zoom.textContent!==label)zoom.textContent=label;
      zoom.title=label+'（双击标题栏）';
    }
    if (id==='history') {
      const width=clamp(state.w || 380,r.minW,r.maxW);
      el.style.width=px(width);
      separator(el.querySelector('[data-resize]'),r.minW,r.maxW,width);
      return;
    }
    const fixed=max || !!(state.w && state.h);
    el.toggleAttribute('data-panel-fixed',fixed);
    if (fixed) {
      // A path needs horizontal space only. Do not stretch the scan form
      // to full height and strand its buttons at the bottom of the app.
      const w=max ? (wide?Math.min(r.maxW,Math.max(860,state.w||0)):r.maxW) : clamp(state.w,r.minW,r.maxW);
      const h=max&&!wide?r.maxH:clamp(state.h||r.minH,r.minH,r.maxH);
      const x=clamp((max?null:state.x) ?? r.left+(r.maxW-w)/2, r.left,r.right-w);
      const y=clamp((max?null:state.y) ?? r.top+(r.maxH-h)/2, r.top,r.bottom-h);
      el.style.setProperty('--panel-x',px(x));
      el.style.setProperty('--panel-y',px(y));
      el.style.setProperty('--panel-w',px(w));
      el.style.setProperty('--panel-h',px(h));
    }
    listWidth(el,state);
  }
  function change(el,action) {
    if(CADFloat.owns(el) && action!=='split'){
      if(action==='zoom')CADFloat.zoom();
      else{CADFloat.dock();defaults(el)}
      return;
    }
    const id=el.dataset.panel, state=layout(id);
    if (action==='zoom') state.max=!state.max;
    else if (action==='split') delete state.side;
    else for (const k of ['x','y','w','h','max']) delete state[k];
    place(el);
    save(id);
  }
  function handle(parent,attribute,value,title,role) {
    const h=document.createElement('span');
    h.setAttribute(attribute,value);
    if (title) h.title=title;
    if (role) {
      h.tabIndex=0;
      h.setAttribute('role',role);
      h.setAttribute('aria-label',title);
      if (role==='separator') h.setAttribute('aria-orientation','vertical');
    } else h.setAttribute('aria-hidden','true');
    parent.append(h);
    return h;
  }
  function topLayer(d){
    return d.querySelector('dialog:modal')||d.querySelector('#panel-away')||
      d.querySelector('#modal.on')||d.querySelector('#wiz.on')||d.querySelector('#setp.on')||d.querySelector('#drawer.on');
  }
  const openers=new WeakMap();
  function enter(host){
    if(host.classList.contains('on')||host.open)return;
    const active=host.ownerDocument.activeElement;
    if(active&&active!==host.ownerDocument.body)openers.set(host,active);
  }
  function leave(host){
    hideMenu(host.querySelector('[data-panel-menu][aria-expanded=true]')?.parentElement);
    const opener=openers.get(host);
    openers.delete(host);
    if(!opener)return;
    // A detached host is reparented by the window observer first. Avoid
    // stealing focus if a command immediately opened another dialog.
    queueMicrotask(()=>{
      if(!opener.isConnected||opener.closest('[inert]'))return;
      const d=opener.ownerDocument;
      if(d.activeElement!==d.body&&d.activeElement!==opener&&!host.contains(d.activeElement))return;
      const top=topLayer(d);
      if(!top||top.contains(opener))opener.focus({preventScroll:true});
    });
  }
  function closeButton(b,label='关闭'){
    b.type='button';
    b.setAttribute('data-panel-close','');
    b.setAttribute('aria-label',b.getAttribute('aria-label')||label);
    b.title=b.getAttribute('aria-label')+'（Esc）';
    b.innerHTML='<svg viewBox="0 0 16 16" width="16" height="16" aria-hidden="true" fill="none" stroke="currentColor" stroke-linecap="round" stroke-width="1.35"><path d="M3.5 3.5l9 9m0-9-9 9"/></svg>';
    return b;
  }
  // These questions can appear above another panel. Using a separate
  // dialog preserves the underlying path, selection and keyboard focus.
  function confirmAction(title,detail,action,d=document){
    const box=d.createElement('dialog');
    box.className='panel-question';
    box.setAttribute('aria-labelledby','question-title');
    box.setAttribute('aria-describedby','question-detail');
    box.innerHTML=`<div class="panel-heading"><h2 id="question-title"></h2><button type="button" value="cancel"></button></div>
      <p id="question-detail"></p>
      <div class="question-actions"><button type="button" class="btn" value="cancel" autofocus>取消</button>
      <button type="button" class="btn primary" value="accept"></button></div>`;
    closeButton(box.querySelector('.panel-heading button'));
    box.querySelector('h2').textContent=title;
    box.querySelector('p').textContent=detail;
    box.querySelector('[value=accept]').textContent=action;
    const view=d.defaultView;
    if(!view||d.querySelector('.panel-question')||d.querySelector('#panel-away'))return Promise.resolve(false);
    d.body.append(box);
    return new Promise(resolve=>{
      const cancel=()=>finish(false);
      function finish(ok){
        view.removeEventListener('pagehide',cancel);
        box.close();box.remove();resolve(ok);
      }
      box.onkeydown=e=>e.stopPropagation();
      box.oncancel=e=>{e.preventDefault();cancel()};
      box.onclick=e=>{
        const button=e.target.closest('button[value]');
        if(button)finish(button.value==='accept');
      };
      view.addEventListener('pagehide',cancel);
      box.showModal();
    });
  }
  function menuOpen(d){
    return d.querySelector('[data-panel-menu][aria-expanded=true]')?.parentElement;
  }
  function hideMenu(bar,focus=false){
    if(!bar)return;
    const toggle=bar.querySelector('[data-panel-menu]');
    toggle.setAttribute('aria-expanded','false');
    bar.querySelector('[role=menu]').hidden=true;
    if(focus)toggle.focus({preventScroll:true});
  }
  function items(bar){
    return [...bar.querySelectorAll('[role=menuitem]:not([hidden]):enabled')];
  }
  function fitMenu(bar){
    const room=bar.closest('[data-panel]').getBoundingClientRect().bottom-bar.getBoundingClientRect().bottom;
    bar.style.setProperty('--menu-room',px(Math.max(40,room-12)));
  }
  function showMenu(bar,last=false){
    const d=bar.ownerDocument;
    hideMenu(menuOpen(d));
    bar.querySelector('[data-panel-menu]').setAttribute('aria-expanded','true');
    const popup=bar.querySelector('[role=menu]');
    fitMenu(bar);
    popup.hidden=false;
    items(bar).at(last?-1:0)?.focus({preventScroll:true});
  }
  // Only the window menu and close button occupy the caption. Menus
  // attached to the same node are reused on refresh and transfer.
  function controls(el,head){
    if(!head)return;
    const floating=CADFloat.owns(el), history=el.dataset.panel==='history';
    let bar=head.querySelector('.panel-controls');
    if(!bar){
      const x=head.querySelector('[data-p=close],[data-act=wclose],[data-act=closeset],[data-act=closeAll],[data-act=closeModal]');
      if(!x)return;
      bar=el.ownerDocument.createElement('div');
      bar.className='panel-controls';
      bar.innerHTML=`<button type="button" data-panel-menu aria-haspopup="menu" aria-expanded="false">窗口<svg viewBox="0 0 12 12" aria-hidden="true" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round" stroke-width="1.4"><path d="M2.5 4.5 6 8l3.5-3.5"/></svg></button>
        <div class="panel-options" role="menu" aria-label="窗口操作" hidden>
          <button type="button" role="menuitem" tabindex="-1" data-panel-pop></button>
          <button type="button" role="menuitem" tabindex="-1" data-panel-zoom></button>
          <button type="button" role="menuitem" tabindex="-1" data-panel-reset></button>
        </div>`;
      bar.append(closeButton(x));
      head.append(bar);
      bar.querySelector('[data-panel-menu]').onclick=event=>{
        event.stopPropagation();
        if(event.currentTarget.getAttribute('aria-expanded')==='true')hideMenu(bar,true);
        else showMenu(bar);
      };
      bar.querySelector('[role=menu]').onclick=event=>{
        const item=event.target.closest('[role=menuitem]');
        if(!item||item.hidden)return;
        event.stopPropagation();
        hideMenu(bar,true);
        if(item.hasAttribute('data-panel-zoom'))change(el,'zoom');
        else if(item.hasAttribute('data-panel-pop')){
          if(CADFloat.owns(el))CADFloat.dock();
          else CADFloat.detach(el);
        }else{
          if(CADFloat.owns(el))CADFloat.dock();
          defaults(el);
        }
      };
    }
    const pop=bar.querySelector('[data-panel-pop]');
    pop.hidden=!CADFloat.enabled()||CADFloat.nested(el);
    pop.textContent=floating?'移回主窗口':'在独立窗口打开';
    pop.title=floating?'保留内容，回到主窗口':'可拖到副屏';
    bar.querySelector('[data-panel-zoom]').hidden=history&&!floating;
    const reset=bar.querySelector('[data-panel-reset]');
    reset.textContent=floating?'移回并恢复默认布局':history?'恢复默认宽度':'恢复默认布局';
    reset.title=history?'恢复历史任务列表的默认宽度':'恢复此窗口的大小、位置和分栏';
  }
  function menuKey(e){
    if(e.isComposing||e.keyCode===229)return;
    const bar=e.target.closest?.('.panel-controls');
    const open=menuOpen(e.currentTarget);
    const key=e.key;
    if(open && key==='Escape'){
      e.preventDefault();e.stopImmediatePropagation();
      if(!e.repeat)hideMenu(open,true);
      return;
    }
    if(!bar)return;
    if(open!==bar){
      if(e.target.matches('[data-panel-menu]')&&(key==='ArrowDown'||key==='ArrowUp')){
        e.preventDefault();e.stopImmediatePropagation();showMenu(bar,key==='ArrowUp');
      }
      return;
    }
    if(key==='Tab'){
      // Let the surrounding dialog's Tab loop proceed from the trigger.
      hideMenu(bar,true);
      return;
    }
    e.stopImmediatePropagation();
    if(e.ctrlKey||e.metaKey||e.altKey){if(key==='Enter')e.preventDefault();return}
    if(!['ArrowDown','ArrowUp','Home','End'].includes(key))return;
    e.preventDefault();
    const list=items(bar),i=list.indexOf(e.target);
    const next=key==='Home'?0:key==='End'?list.length-1:(i+list.length+(key==='ArrowDown'?1:-1))%list.length;
    list[next]?.focus({preventScroll:true});
  }
  for(const event of ['pointerdown','focusin'])CADFloat.on(event,e=>{
    const bar=menuOpen(e.currentTarget);
    if(bar&&!e.target.closest?.('[data-panel-menu],.panel-options'))hideMenu(bar);
  },true);
  CADFloat.on('keydown',menuKey,true);
  function mount(el,id) {
    el.dataset.panel=id;
    if (id==='history') {
      const heading=el.querySelector('.dh');
      if(heading){
        heading.toggleAttribute('data-panel-drag',CADFloat.enabled());
        if(CADFloat.enabled())heading.title='拖到主窗口外，在独立窗口查看历史';
      }
      controls(el,heading);
      if (!el.querySelector('[data-resize]')) {
        const h=handle(el,'data-resize','e','拖动调整历史任务宽度，双击恢复默认','separator');
        h.setAttribute('aria-controls','drawer');
      }
      place(el);
      return;
    }
    const title=el.querySelector(':scope > :is(.shd,.wzh,.pTop,.panel-heading)');
    if (title) {
      title.setAttribute('data-panel-drag','');
      title.title=id==='scan'&&!CADFloat.owns(el)?'拖动移动窗口，双击加宽或还原':'拖动移动窗口，双击放大或还原';
      controls(el,title);
    }
    const list=el.querySelector('.as-side');
    if (list && !el.querySelector('[data-panel-split]')) {
      if (!list.id) list.id='guide-assistants';
      const split=handle(list.parentElement,'data-panel-split','','调整助手列表宽度，双击恢复默认','separator');
      split.setAttribute('aria-controls',list.id);
    }
    if (!el.querySelector(':scope > [data-resize]')) {
      for (const dir of ['n','e','s','w','nw','ne','sw']) handle(el,'data-resize',dir,'拖动调整窗口大小');
      handle(el,'data-resize','se','拖动或用方向键调整大小，双击或按 Enter 恢复默认','button');
    }
    if (gesture?.id===id) gesture.el=el;
    place(el);
  }

  // Keep the actions and title stationary while the content scrolls.
  function dialog(el,fresh=true) {
    if (!el?.matches('.dlg')||el.matches('.exit-status')) return;
    const id=el.id==='task-details'?'details':el.matches('.shelf-review')?'draft':
      el.querySelector('#gq')?'glossary':el.querySelector('#kwl')?'keywords':
      el.querySelector('.qz')?'quiz':el.querySelector('#scanIn')?'scan':
      el.querySelector('.ulist')?'update':el.querySelector('.copy-fallback')?'copy':
      el.querySelector('pre') && !el.id?'notes':'';
    const h=el.querySelector(':scope > h3');
    if (!h) return;
    h.id='modal-title';
    if(!h.title&&id&&h.textContent.length>14)h.title=h.textContent;
    el.parentElement.setAttribute('aria-labelledby',h.id);
    const head=el.ownerDocument.createElement('div'),scroll=el.ownerDocument.createElement('div');
    head.className='panel-heading';
    scroll.className='panel-content';
    let footer=el.lastElementChild?.matches('.row,.review-draft-actions')?el.lastElementChild:null;
    if(footer&&!footer.childElementCount){footer.remove();footer=null}
    const x=el.ownerDocument.createElement('button');
    if(!id)closeButton(x);
    x.dataset.act='closeModal';
    head.append(h,x);
    for (const child of [...el.children]) if (child!==footer) scroll.append(child);
    el.prepend(head,scroll);
    if (!id) return; // Brief confirmations stay compact and cannot be detached.
    if(fresh)center(id);
    mount(el,id);
  }

  function target(e) {
    const node=e.target.closest?.('[data-resize],[data-panel-split],[data-panel-drag]');
    if (!node || e.target.closest('.panel-controls,button,input,textarea,select,a,summary,[contenteditable]')) return;
    const el=node.closest('[data-panel]');
    if (!el) return;
    const dir=node.dataset.resize || (node.hasAttribute('data-panel-split')?'split':'move');
    return {node,el,id:el.dataset.panel,dir};
  }
  function begin(e) {
    if (gesture || !e.isPrimary || e.button!==0) return;
    const hit=target(e);
    if (!hit || (hit.el.matches('[data-panel-max]:not([data-panel-wide])') && hit.dir!=='split')) return;
    const {el,id,dir,node}=hit;
    const host=el.matches('dialog,aside')?el:el.parentElement;
    e.preventDefault();
    const rect=el.getBoundingClientRect();
    const attr=name=>Number(node.getAttribute('aria-value'+name));
    gesture={...hit,host,pointer:e.pointerId,startX:e.clientX,startY:e.clientY,
      rect,area:limits(id,el.ownerDocument),before:{...layout(id)},now:attr('now'),min:attr('min'),max:attr('max')};
  }
  function drag(e) {
    const g=gesture;
    if (!g || e.pointerId!==g.pointer) return;
    if (e.type==='pointermove' && !e.buttons) return end(true);
    const dx=Math.round(e.clientX-g.startX), dy=Math.round(e.clientY-g.startY);
    if (!g.moved && Math.max(Math.abs(dx),Math.abs(dy))<2) return;
    if (!g.el.isConnected) return end(false);
    if(CADFloat.owns(g.el) && g.dir!=='split') {
      // Win32 takes over title and edge drags, including cross-monitor DPI.
      end(false);
      CADFloat.move(g.dir);
      return;
    }
    if (!g.moved) {
      // Capture only once the pointer travels. A click must still reach its
      // original target so Windows can deliver a double click to the handle.
      g.moved=true;
      if (e.type==='pointermove' && g.host.isConnected) g.host.setPointerCapture(e.pointerId);
      g.el.ownerDocument.documentElement.dataset.panelAction=g.dir;
    }
    const {el,id,dir,area:a,rect:r}=g,state=layout(id);
    // Widening the scan form is not a full maximize. A deliberate resize or
    // drag starts at its visible rectangle and takes precedence.
    if(el.hasAttribute('data-panel-wide'))delete state.max;
    if(dir==='move' && CADFloat.enabled() && el.ownerDocument===document){
      const outside=e.clientX<0||e.clientY<0||e.clientX>=innerWidth||e.clientY>=innerHeight;
      g.drop=outside?{x:r.left+dx,y:r.top+dy,width:r.width,height:r.height,clientX:e.clientX,clientY:e.clientY}:null;
      el.toggleAttribute('data-panel-release',outside);
    }
    if (id==='history' && dir==='move')return;
    if (id==='history') state.w=clamp(g.now+dx,g.min,g.max);
    else if (dir==='split') state.side=clamp(g.now+dx,g.min,g.max);
    else if (dir==='move') {
      state.w=Math.round(r.width);state.h=Math.round(r.height);
      state.x=clamp(r.left+dx,a.left,a.right-state.w);
      state.y=clamp(r.top+dy,a.top,a.bottom-state.h);
    } else {
      const l=dir.includes('w')?clamp(r.left+dx,a.left,r.right-a.minW):r.left;
      const t=dir.includes('n')?clamp(r.top+dy,a.top,r.bottom-a.minH):r.top;
      const right=dir.includes('e')?clamp(r.right+dx,l+a.minW,a.right):r.right;
      const bottom=dir.includes('s')?clamp(r.bottom+dy,t+a.minH,a.bottom):r.bottom;
      Object.assign(state,{w:Math.round(right-l),h:Math.round(bottom-t),x:Math.round(l),y:Math.round(t)});
    }
    place(el);
  }
  function end(commit) {
    const g=gesture;
    if (!g) return;
    gesture=null;
    delete g.el.ownerDocument.documentElement.dataset.panelAction;
    g.el.removeAttribute('data-panel-release');
    if (g.host.hasPointerCapture(g.pointer)) g.host.releasePointerCapture(g.pointer);
    if (!g.moved) return;
    if(commit&&g.drop){
      layouts.set(g.id,g.before);place(g.el);
      CADFloat.detach(g.el,g.drop);
    }
    else if (commit) save(g.id);
    else {
      layouts.set(g.id,g.before);
      if (g.el.isConnected) place(g.el);
    }
  }
  function keydown(e) {
    if(e.isComposing||e.keyCode===229)return;
    if(e.key==='Escape'&&e.repeat){e.preventDefault();e.stopImmediatePropagation();return}
    if (gesture && e.key==='Escape') {
      e.preventDefault();e.stopImmediatePropagation();end(false);return;
    }
    const hit=target(e);
    if (!hit || hit.dir==='move' || e.altKey || e.metaKey || e.ctrlKey) return;
    const {node,el,id,dir}=hit;
    const arrow={ArrowLeft:-1,ArrowRight:1,ArrowUp:-1,ArrowDown:1}[e.key];
    const reset=e.key==='Enter'||e.key===' ';
    if (!reset && !arrow && e.key!=='Home' && e.key!=='End') return;
    e.preventDefault();e.stopPropagation();
    if (reset) return change(el,dir);
    const delta=(e.shiftKey?40:10)*(arrow||0);
    const adjust=(v,lo,hi)=>e.key==='Home'?lo:e.key==='End'?hi:clamp(v+delta,lo,hi);
    const state=layout(id);
    if(CADFloat.owns(el) && dir!=='split'){
      const d=el.ownerDocument.defaultView;
      const [minW,minH]=CADPanels.minimum(id);
      const next=(v,min)=>adjust(v,min,Math.max(min,d.screen.availWidth));
      const w=(arrow&&e.key!=='ArrowLeft'&&e.key!=='ArrowRight')?d.innerWidth:next(d.innerWidth,minW);
      const h=(id==='history'||(arrow&&e.key!=='ArrowUp'&&e.key!=='ArrowDown'))?d.innerHeight:adjust(d.innerHeight,minH,Math.max(minH,d.screen.availHeight));
      CADFloat.size(w,h);return;
    }
    if (dir==='split' || id==='history') {
      const attr=name=>Number(node.getAttribute('aria-value'+name));
      state[dir==='split'?'side':'w']=adjust(attr('now'),attr('min'),attr('max'));
    } else {
      const a=limits(id,el.ownerDocument),rect=el.getBoundingClientRect();
      if(el.hasAttribute('data-panel-wide'))delete state.max;
      state.w=adjust(rect.width,a.minW,a.maxW);
      state.h=adjust(rect.height,a.minH,a.maxH);
      if (arrow) {
        if (e.key==='ArrowLeft'||e.key==='ArrowRight') state.h=Math.round(rect.height);
        else state.w=Math.round(rect.width);
      }
      delete state.x;delete state.y;
    }
    place(el);save(id);
  }
  function refresh() {
    end(true);
    for (const el of CADFloat.all('[data-panel]')) {
      if (!el.matches('dialog:not([open])')) place(el);
      const bar=el.querySelector('[data-panel-menu][aria-expanded=true]')?.parentElement;
      if(bar)fitMenu(bar);
    }
  }
  CADFloat.on('pointerdown',begin);
  CADFloat.on('pointermove',drag);
  CADFloat.on('pointerup',e=>{if(e.pointerId===gesture?.pointer){drag(e);end(true)}});
  CADFloat.on('pointercancel',e=>{if(e.pointerId===gesture?.pointer)end(false)});
  // Touch and pen start with implicit capture on the grip. Moving capture to
  // the stable host releases that grip, without ending the current gesture.
  CADFloat.on('lostpointercapture',e=>{
    if (e.pointerId===gesture?.pointer && e.target===gesture.host) end(false);
  });
  CADFloat.on('dblclick',e=>{
    const hit=target(e);
    if (!hit) return;
    e.preventDefault();e.stopPropagation();
    if(hit.dir==='move'&&hit.id==='history'&&!CADFloat.owns(hit.el))return CADFloat.detach(hit.el);
    change(hit.el,hit.dir==='move'?'zoom':hit.dir);
  });
  CADFloat.on('keydown',keydown,true);
  window.addEventListener('blur',()=>end(true));
  window.addEventListener('resize',refresh);
  function reset() {
    end(false);CADFloat.dock();
    for (const id of Object.keys(minimum)) {
      layouts.set(id,{});
      save(id);
    }
    refresh();
  }
  return {mount,dialog,enter,leave,topLayer,closeButton,confirmAction,refresh,reset,defaults,center,preferred,
    stop:()=>end(true),minimum:id=>id==='history'?[304,254]:minimum[id]};
})();
