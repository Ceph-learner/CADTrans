// Native window controls only exist inside our Windows host. Both the normal
// browser and file-based previews retain their usual browser chrome.
(() => {
  'use strict';
  const host = window.chrome?.webview;
  if (top !== window || !host?.postMessage || location.hostname !== '127.0.0.1') return;
  const root = document.documentElement;
  const send = value => host.postMessage(value);
  const paths = {
    minimize: 'M3 8.5h10',
    maximize: 'M4.5 3h7Q13 3 13 4.5v7Q13 13 11.5 13h-7Q3 13 3 11.5v-7Q3 3 4.5 3Z',
    restore: 'M5.5 5V4q0-1.5 1.5-1.5h5q1.5 0 1.5 1.5v5q0 1.5-1.5 1.5h-1 M4 5.5h5q1.5 0 1.5 1.5v5q0 1.5-1.5 1.5H4q-1.5 0-1.5-1.5V7q0-1.5 1.5-1.5Z',
    close: 'M3.5 3.5l9 9m0-9-9 9'
  };
  const bar = document.createElement('div');
  bar.id = 'desktop-controls';
  bar.setAttribute('role','group');
  bar.setAttribute('aria-label','窗口操作');
  const drag = document.createElement('div');
  drag.id = 'desktop-drag';
  drag.setAttribute('aria-hidden','true');
  const edges = CADFloat.grips(document,dir=>send('resize '+dir));
  const buttons = {};
  function label(key, text, symbol = key) {
    const button = buttons[key];
    button.title = text;
    button.setAttribute('aria-label',text);
    if (button.dataset.symbol !== symbol) {
      button.dataset.symbol = symbol;
      button.innerHTML = `<svg viewBox="0 0 16 16" aria-hidden="true" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><path d="${paths[symbol]}"/></svg>`;
    }
  }
  for (const [key, text] of [['minimize','最小化'],['maximize','最大化'],['close','收进托盘']]) {
    const button = document.createElement('button');
    button.type = 'button';
    button.dataset.window = key;
    button.addEventListener('click', e => {e.stopPropagation();send(key)});
    bar.append(button);
    buttons[key] = button;
    label(key,text);
  }
  root.classList.add('desktop-window');
  const syncFocus = () => root.toggleAttribute('data-window-inactive', !document.hasFocus());
  window.addEventListener('focus',syncFocus);
  window.addEventListener('blur',syncFocus);
  syncFocus();
  function place() {
    const modal = document.querySelector('dialog:modal');
    const parent = modal || document.body;
    if (bar.parentElement !== parent || edges.parentElement !== parent) parent.append(drag,bar,edges);
  }
  place();
  window.CADPanels?.refresh();
  new MutationObserver(place).observe(document.body,{subtree:true,attributes:true,attributeFilter:['open']});
  const theme = () => send(root.dataset.theme === 'dark' ? 'dark' : 'light');
  new MutationObserver(theme).observe(root,{attributes:true,attributeFilter:['data-theme']});
  theme();

  // The native webview normally handles drag, double click and snap through
  // app-region. Runtimes without that feature still have a mouse fallback.
  const draggable = e => e.target.closest('#app > .top,#desktop-drag') &&
    !e.target.closest('a,input,button,textarea,select,[role=button],.tools,.sys-monitor,nav');
  document.addEventListener('mousedown',e=>{
    if(e.button===0 && draggable(e)) {e.preventDefault();send('drag')}
  });
  document.addEventListener('dblclick',e=>{
    if(e.button===0 && draggable(e)) send('maximize');
  });

  let requesting = false;
  async function exitFromTray() {
    send('exit-ack');
    CADFloat.dock();
    if (requesting) return;
    requesting = true;
    const note = text => {
      send('attention');
      if (document.querySelector('dialog:modal')) return window.alert(text);
      if (typeof toast === 'function') return toast(text);
      window.alert(text);
    };
    try {
      if(window.CADReviewShelf?.count())return note('历史任务里还有暂存修改，请先保存或放弃。');
      if(window.CADAssistantSearch?.saving())return note('正在保存助手选择，请稍后退出。');
      if (typeof S === 'undefined' || typeof W === 'undefined' || S.busy || W.writing ||
          S.exampleBusy || S.cleaning) return note('正在处理，请稍后再退出。');
      if (!await finishSettings()) return note('设置还未保存，请检查后再退出。');
      // Use the same guard as closing a page with unsaved edits.
      const guard = new Event('beforeunload', {cancelable:true});
      if (!window.dispatchEvent(guard)) {
        return note(document.querySelector('dialog:modal')
          ? '请先提交或保留对话中的译文，等操作完成后再退出。'
          : '请先保存校对，等正在执行的操作完成后再退出。');
      }
      await api('/api/exit',{method:'POST'});
      S.gone = true;
    } catch (error) {
      note(error.message || '暂时无法退出，请稍后再试。');
    } finally {requesting = false}
  }
  host.addEventListener('message',event=>{
    CADFloat.message(event.data);
    switch (event.data) {
    case 'maximized': edges.hidden=true; label('maximize','还原窗口','restore'); break;
    case 'normal': edges.hidden=false; label('maximize','最大化'); break;
    case 'tray': label('close','收进托盘'); break;
    case 'no-tray': label('close','托盘不可用，最小化到任务栏'); break;
    case 'exit': exitFromTray(); break;
    }
  });
  send('ready');
})();
