/* Configuration examples only. Never run a command, fetch a site or change trust on page load. */
(() => {
  'use strict';
  const official = [
    {title:'本地连接说明',url:'https://developers.openai.com/codex/mcp/'},
    {title:'Codex 模型选择',url:'https://developers.openai.com/codex/models/'}
  ];
  window.CADAssistants = {...(window.CADAssistants||{}),
    codex:{
      name:'Codex', format:'toml',
      steps:[
        '在 Codex 的设置里打开 MCP 服务器，添加名为 cadtrans 的本地 STDIO 服务。命令选下方的 CADTrans.exe，参数填 mcp。',
        '也可在用户 config.toml 中添加下方配置。已有 [mcp_servers.cadtrans] 时只更新命令和参数，不要再加一份。',
        '保存并重启连接，复制本页的测试指令发给 Codex。使用本地电脑会话，云端环境不能直接启动这台电脑的程序。'
      ],
      promptTip:'用 Codex 打开本次任务文件夹，在本机任务中粘贴指令并发送。',
      model:'常规批次建议用 Sol。多页技术说明或术语冲突，可选 GPT-6.3 Astra 复核，以账户列表为准。',
      links:official
    }
  };
  const names=['check_connection','get_staged','get_settings','list_jobs','get_job','create_job','get_pending','submit_translations','finalize_job'];
  const asJson=value=>JSON.stringify(value,null,2);
  window.CADAssistantConfig=(id,exe)=>{
    if(!exe||typeof exe!=='string'||/[\x00-\x1f]/.test(exe))return '';
    const d=Object.hasOwn(window.CADAssistants,id)?window.CADAssistants[id]:null;
    if(Array.isArray(d?.steps)&&!d.steps.length)return '';
    const fmt=d?.format||'json';
    const args=['mcp'];
    const command=exe;
    if(fmt==='toml')return '[mcp_servers.cadtrans]\ncommand = '+JSON.stringify(exe)+'\nargs = ["mcp"]';
    if(fmt==='fields')return '名称    cadtrans\n类型    STDIO\n命令    '+exe+'\n参数    mcp';
    if(fmt==='cli'&&id==='claudecode')return "claude mcp add --scope user --transport stdio cadtrans -- '"+exe.replaceAll("'","''")+"' mcp";
    if(fmt==='vscode')return asJson({mcpServers:{cadtrans:{type:'stdio',command,args,tools:names}}});
    if(fmt==='opencode')return asJson({mcp:{servers:{cadtrans:{type:'local',command:[exe,'mcp']}}}});
    if(id==='workbuddy'||id==='generic')return asJson({mcpServers:{cadtrans:{type:'stdio',command,args}}});
    return asJson({mcpServers:{cadtrans:{command,args}}});
  };
})();
