// The Windows host provides one owned window for a live panel. Move its DOM,
// never a copy of application or task state. No token is put in the new URL.
window.CADFloat = (() => {
  'use strict';
  const main = document, listeners = [], bridge=window.chrome?.webview;
  const stage = main.createElement('div');
  let enabled = false, current = null;
  const doc=()=>current?.doc;
  const find=s=>doc()?.querySelector(s)||main.querySelector(s);
  const byId=s=>doc()?.getElementById(s)||main.getElementById(s);
  const all=s=>doc()?[...doc().querySelectorAll(s),...main.querySelectorAll(s)]:main.querySelectorAll(s);
  const focused=()=>doc()?.hasFocus()?doc():main;
  const owns=el=>!!current?.doc && el?.ownerDocument===current.doc &&
    (current.host===el||current.host===el?.parentElement);
  const nested=el=>!!current?.doc && el?.ownerDocument===current.doc && !owns(el);
  const visible=host=>host.matches('dialog')?host.open:host.classList.contains('on');
  const headOf=el=>el.querySelector(':scope > :is(.shd,.wzh,.pTop,.panel-heading,.dh)');
  const panelOf=host=>host.matches('dialog,aside')?host:host.querySelector(':scope > [data-panel]');
  function on(type,fn,opts) {
    main.addEventListener(type,fn,opts);
    doc()?.addEventListener(type,fn,opts);
    listeners.push([type,fn,opts]);
  }
  function send(p,verb,...args){
    if(!p||!bridge)return;
    bridge.postMessage(['panel-'+verb,p.id,...args].join(' '));
  }
  // A WebView child can be the first recipient of a hit just inside the
  // system stroke. Delegate only the press, never a stream of move events.
  function grips(d, resize) {
    const layer=d.createElement('div');
    layer.className='window-grips';
    layer.setAttribute('aria-hidden','true');
    for(const dir of ['n','s','w','e','nw','ne','sw','se']){
      const edge=d.createElement('span');
      edge.dataset.edge=dir;
      edge.addEventListener('pointerdown',e=>{
        if(!e.isPrimary || e.button!==0 || layer.hidden)return;
        e.preventDefault();
        e.stopPropagation();
        resize(dir);
      });
      layer.append(edge);
    }
    return layer;
  }
  function notify(text){
    if(typeof toast==='function')toast(text);
  }
  function theme(p){
    if(!p.doc)return;
    const a=main.documentElement,b=p.doc.documentElement;
    for(const at of [...b.attributes])if(at.name.startsWith('data-')&&at.name!=='data-floating'&&!a.hasAttribute(at.name))b.removeAttribute(at.name);
    for(const at of [...a.attributes])if(at.name.startsWith('data-')&&at.name!=='data-panel-action')b.setAttribute(at.name,at.value);
    b.style.cssText=a.style.cssText;
    b.dataset.floating='';
    p.doc.body.className=main.body.className;
    p.doc.getElementById('ap-filter')?.remove();
    const filter=main.getElementById('ap-filter');
    if(filter)p.doc.body.append(filter.cloneNode(true));
  }
  function remember(root){
    const d=root.ownerDocument,a=d.activeElement;
    const scroll=[root,...root.querySelectorAll('*')].filter(e=>e.scrollTop||e.scrollLeft)
      .map(e=>[e,e.scrollLeft,e.scrollTop]);
    const focus=a && root.contains(a)?a:null;
    const range=focus&&typeof focus.selectionStart==='number'?[focus.selectionStart,focus.selectionEnd]:null;
    return ()=>{
      if(focus?.isConnected){
        focus.focus({preventScroll:true});
        if(range&&focus.setSelectionRange)focus.setSelectionRange(...range);
      }
      for(const [node,x,y] of scroll)if(node.isConnected){node.scrollLeft=x;node.scrollTop=y}
    };
  }
  function transfer(node,d,before=null){
    const modal=node.matches('dialog[open]');
    if(modal){
      for(const b of node.querySelectorAll('#desktop-controls,#desktop-drag,.window-grips'))main.body.append(b);
      node.removeAttribute('open');
    }
    d.body.insertBefore(node,before?.parentNode===d.body?before:null);
    if(modal)node.showModal();
  }
  function resize(p){
    if(current!==p||!p.doc||!visible(p.host))return;
    CADPanels.refresh();
  }
  function dock(p,reason=''){
    if(!p || p!==current)return;
    clearTimeout(p.timer);clearInterval(p.poll);
    p.observer?.disconnect();p.styles?.disconnect();
    // Returning from the host while a nested question is open must cancel
    // that question before its document goes away.
    p.doc?.querySelector('dialog.panel-question[open] [data-panel-close]')?.click();
    const overlay=p.doc?.querySelector('#modal.on');
    const restoreOverlay=overlay&&overlay!==p.host?remember(overlay):null;
    const restore=p.doc?remember(p.host):null;
    current=null;
    if(p.doc){
      p.win.removeEventListener('pagehide',p.returnHome);
      p.win.removeEventListener('resize',p.resize);
      p.win.removeEventListener('blur',p.blur);
      for(const args of listeners)p.doc.removeEventListener(...args);
      p.grips?.remove();
      delete p.host.dataset.floatRoot;
      for(const [el,placeholder] of p.moved){
        transfer(el,main,placeholder);
        placeholder.remove();
      }
      stage.remove();stage.replaceChildren();
      for(const [n,v] of p.inert)n.inert=v;
      const el=panelOf(p.host);
      if(el){
        CADPanels.center(el.dataset.panel);
        CADPanels.mount(el,el.dataset.panel);
      }
      if(restoreOverlay){
        const panel=panelOf(overlay);
        if(panel)CADPanels.mount(panel,panel.dataset.panel);
      }
      CADPanels.refresh();
      if(visible(p.host))restore?.();
      restoreOverlay?.();
    }
    send(p,'close');
    if(reason)notify(reason);
  }
  function update(p){
    if(current!==p || !p.doc)return;
    if(!visible(p.host))return dock(p);
    const el=panelOf(p.host);
    if(!el) {
      // A short confirmation may have replaced the current dialog.
      dock(p);return;
    }
    if(p.kind!==el.dataset.panel){
      p.kind=el.dataset.panel;
      const [mw,mh]=CADPanels.minimum(p.kind);
      const [w,h]=CADPanels.preferred(p.kind);
      send(p,'size',w,h,mw,mh);
    }
  }
  function dismiss(p){
    if(!p.doc)return dock(p);
    // Use the same close path as the visible ×, including blocking during
    // writes. A confirmation in front must never dismiss its parent.
    const target=CADPanels.topLayer(p.doc)||p.host;
    target.querySelector('[data-panel-close]')?.click();
  }
  function mount(p,d){
    // Loading the child document is asynchronous. A confirmation or a
    // different panel may have appeared before the stylesheet finished.
    if(current!==p||!visible(p.host)||CADPanels.topLayer(main)!==p.host)return dock(p);
    const el=panelOf(p.host);
    if(!el||el.dataset.panel!==p.kind)return dock(p);
    const restore=remember(p.host);
    p.doc=d;
    d.title='CADTrans · '+p.title;
    theme(p);
    p.returnHome=()=>dock(p);
    p.resize=()=>resize(p);
    p.blur=()=>CADPanels.stop();
    p.win.addEventListener('pagehide',p.returnHome);
    p.win.addEventListener('resize',p.resize);
    p.win.addEventListener('blur',p.blur);
    for(const args of listeners)d.addEventListener(...args);
    const others=[main.getElementById('toastWrap')];
    const modal=main.getElementById('modal');
    if(modal && modal!==p.host && !visible(modal))others.unshift(modal);
    p.host.dataset.floatRoot='';
    for(const node of [p.host,...others.filter(Boolean)]){
      const placeholder=main.createComment('panel');
      node.before(placeholder);
      p.moved.push([node,placeholder]);
      transfer(node,d);
    }
    for(const n of main.querySelectorAll('#app,#drawer,#setp,#wiz,#modal,#scrim')){
      p.inert.push([n,n.inert]);n.inert=true;
    }
    p.grips=grips(d,dir=>{if(current===p && !p.max)send(p,'drag',dir)});
    (d.querySelector('dialog:modal')||d.body).append(p.grips);
    stage.id='panel-away';
    stage.innerHTML='<div><b></b><p>已在独立窗口打开</p><div><button class="btn sm" type="button">回到主窗口</button><button class="btn sm primary" type="button">定位窗口</button></div></div>';
    stage.querySelector('b').textContent=p.title;
    const buttons=stage.querySelectorAll('button');
    buttons[0].onclick=()=>dock(p);
    buttons[1].onclick=()=>send(p,'focus');
    main.body.append(stage);
    p.observer=new MutationObserver(()=>update(p));
    p.observer.observe(p.host,{attributes:true,attributeFilter:['open','class'],childList:true});
    p.styles=new MutationObserver(()=>theme(p));
    p.styles.observe(main.documentElement,{attributes:true});
    p.styles.observe(main.body,{attributes:true,attributeFilter:['class']});
    CADPanels.mount(el,el.dataset.panel);
    const [mw,mh]=CADPanels.minimum(p.kind);
    send(p,'show',...p.rect,mw,mh,...p.drop);
    restore();
    p.win.requestAnimationFrame(()=>{
      if(current===p){resize(p);restore()}
    });
  }
  function detach(el,target){
    if(!enabled||!el||current)return;
    const host=el.matches('dialog,aside')?el:el.parentElement;
    if(!visible(host)||el.closest('[inert]')||CADPanels.topLayer(main)!==host)return;
    const r=el.getBoundingClientRect(),t=headOf(el);
    const title=t?.querySelector('b,h3,strong')?.textContent?.trim()||'图纸翻译';
    const id=Array.from(crypto.getRandomValues(new Uint8Array(8)),b=>b.toString(16).padStart(2,'0')).join('');
    const url='/_panel?id='+id;
    const rect=[target?.x??r.left,target?.y??r.top,target?.width??r.width,target?.height??r.height].map(Math.round);
    const drop=target?[Math.round(target.clientX),Math.round(target.clientY)]:[];
    const p={id,host,title,rect,drop,kind:el.dataset.panel,moved:[],inert:[],max:false};
    current=p;
    const failed=()=>dock(p,'独立窗口暂时不可用，已保留在主窗口。');
    try{
      p.win=window.open(url,'cadtrans-'+id,`popup,width=${rect[2]},height=${rect[3]}`);
      if(!p.win)return failed();
      p.timer=setTimeout(failed,6500);
      p.poll=setInterval(()=>{
        if(!visible(host)||p.kind!==panelOf(host)?.dataset.panel)return dock(p);
        let d;
        try{
          if(p.win.closed)return failed();
          if(p.win.location.href!==location.origin+url||p.win.document.readyState==='loading')return;
          d=p.win.document;
        }catch{return}
        clearInterval(p.poll);
        const waits=[];
        for(const node of main.head.querySelectorAll('style,link[rel=stylesheet]')){
          const copy=node.cloneNode(true);
          if(copy.tagName==='LINK')waits.push(new Promise((ok,bad)=>{copy.onload=ok;copy.onerror=bad}));
          d.head.append(copy);
        }
        Promise.all(waits).then(()=>{
          if(current!==p)return;
          clearTimeout(p.timer);
          mount(p,d);
        }).catch(failed);
      },24);
    }catch{failed()}
  }
  function message(data){
    if(data==='panel-enabled'&&bridge&&location.hostname==='127.0.0.1'){
      enabled=true;
      for(const el of all('[data-panel]'))CADPanels.mount(el,el.dataset.panel);
      return;
    }
    if(typeof data!=='string'||!current)return;
    const [verb,id]=data.split(' '),p=current;
    if(id!==p.id)return;
    if(verb==='panel-dismiss')dismiss(p);
    if(verb==='panel-failed')dock(p,'未能打开独立窗口，已回到主窗口。');
    if(verb==='panel-max'||verb==='panel-normal'){
      p.max=verb==='panel-max';
      if(p.grips)p.grips.hidden=p.max;
      resize(p);
    }
  }
  function move(dir){if(current?.doc)send(current,'drag',dir)}
  function zoom(){if(current?.doc)send(current,'zoom')}
  function reset(){if(current)dock(current)}
  return {find,byId,all,on,focused,grips,detach,dock:reset,message,move,zoom,owns,nested,
    enabled:()=>enabled, maximized:()=>!!current?.max,
    size:(w,h)=>{if(current?.doc)send(current,'size',w,h,...CADPanels.minimum(current.kind))}
  };
})();
