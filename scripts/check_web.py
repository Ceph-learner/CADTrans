"""Validate the embedded UI, the Go embed manifest and assistant guides."""
from pathlib import Path
import json
import re
import subprocess

ROOT = Path(__file__).resolve().parents[1]


def read(name):
    return (ROOT / name).read_text(encoding='utf-8-sig')


def check(condition, msg):
    if not condition:
        raise SystemExit(msg)


def main():
    # A missing /api/info version leaves the footer supplied by index.html.
    # Check every packaged version label when advancing the Go app version.
    match = re.search(r'const appVersion = "(\d+\.\d+\.\d+)"', read('main.go'))
    check(match, "Missing application version")
    version = match.group(1)
    for path, labels in {
        'web/index.html': ['图纸翻译 '+version+'</title>', 'id="version">v'+version+'</span>',
                           "version:'"+version+"'", "I.version||'"+version+"'"],
        'installer/CADTrans.iss': ['#define Version "'+version+'"'],
        'installer/快速上手.html': ['图纸翻译 · '+version+'</small>'],
    }.items():
        contents = read(path)
        for label in labels:
            check(label in contents, f"Check {path} for version {version}")
    check(not re.search(r"S\.info\.version\s*\|\|\s*['\x22]\d+\.", read("web/guide.js")),
          "Use the bundled footer when the server does not supply a version")
    embedded = set()
    for match in re.findall(r"^//go:embed (web/[^\n]+)", read('server.go'), re.M):
        embedded.update(match.split())
    check(embedded, "No UI assets are embedded")
    for path in sorted(embedded):
        check((ROOT / path).is_file(), f"Missing {path}")
    entries = ['web/index.html']
    check(not any('classic' in x for x in embedded), 'Unexpected legacy UI payload')
    check(sorted(p.name for p in (ROOT/'web').glob('*.html')) == ['index.html'], 'Only one desktop page is expected')
    for name in embedded:
        if name.endswith(('.js', '.css', '.html')):
            check(not re.search(r'classic(?:[.\-]|State)|data-act=["\x27]?classic|经典版|cadtrans_ui', read(name), re.I), f'Unexpected legacy interface in {name}')
    js = sorted('web/' + p.name for p in (ROOT / 'web').glob('*.js'))
    loaded = set()
    count = 0
    for path in js:
        check(path in embedded, f"{path} is missing from the Go embed list")
        subprocess.run(['node', '--check', path], cwd=ROOT, check=True)
    for path in entries:
        body = read(path)
        scripts = re.findall(r'<script\b([^>]*)>(.*?)</script>', body, flags=re.S | re.I)
        check(scripts, f"Missing scripts in {path}")
        srcs = []
        for attrs, script in scripts:
            ref = re.search(r'\bsrc=["\']([^"\']+)["\']', attrs)
            if ref:
                src = 'web/' + ref[1]
                check(src in embedded, f"{path} has an unknown script {src}")
                srcs.append(src)
                loaded.add(src)
            elif script.strip():
                subprocess.run(['node', '--check', '-'], input=script.encode('utf-8'), cwd=ROOT, check=True)
                count += 1
        check(len(srcs) == len(set(srcs)), f"Duplicate script in {path}")
        for name in ['floating.js', 'panels.js', 'assistants.js', 'assistant-config.js', 'assistant-search.js', 'paste.js', 'flow.js', 'desktop.js', 'review-recovery.js']:
            check('web/' + name in srcs, f"{path} did not load {name}")
        check(srcs.index('web/floating.js') < srcs.index('web/panels.js') < srcs.index('web/guide.js') < srcs.index('web/paste.js'),
              f"{path} loads the resizable panel controls too late")
        check(srcs.index('web/review-recovery.js') < srcs.index('web/flow.js'),
              f"{path} loads review recovery too late")
        check(srcs.index('web/assistants.js') < srcs.index('web/assistant-config.js') < srcs.index('web/paste.js'),
              f"{path} loads assistant guides out of order")
        for ref in re.findall(r'<link\b[^>]*href=["\']([^"\']+\.css)["\']', body, re.I):
            check('web/' + ref in embedded, f"Stylesheet missing for {path}: {ref}")
    check(loaded == set(js), f"Unused script files: {set(js) - loaded}")
    catalog = dict(re.findall(r'\{id: "(\w+)", name: "[^"]+", mode: mode(\w+)', read('assistant_detect.go')))
    check(catalog, 'Assistant detection catalog was empty')
    catalog['generic'] = 'Manual'
    verify = r"""
global.window = {};
require('./web/assistants.js');
require('./web/assistant-config.js');
const vm = require('node:vm');
const fs = require('node:fs');
const flow = vm.runInNewContext(fs.readFileSync('./web/flow.js','utf8')+'\nCADFlow', {window,FormData:class{append(){}}});
const guides = window.CADAssistants;
const catalog = JSON.parse(process.argv[1]);
const exe = "C:\\Example Files\\O'Brien\\CADTrans.exe";
const assert = require('node:assert/strict');
assert.deepEqual(Object.keys(guides).sort(), Object.keys(catalog).sort());
for(const [name,expected] of Object.entries({
  'DeepSeek Harness':'deepseekharness','dsh-mcp-client':'deepseekharness','DeepSeek':'',
  'Kiro IDE':'kiro','cursor-vscode':'cursor','WorkBuddy Code':'codebuddy','WorkBuddy':'workbuddy',
  'WorkBuddy AI':'workbuddy','WorkBuddy Code CN':'codebuddy','CodeBuddy CN':'codebuddy',
  'Gemini CLI':'gemini','Gemini web':'','Google Gemini':'','文心一言':'',
  '讯飞星火':'','MiniMax Code':'minimaxcode','Grok':'','Mistral Vibe':'mistral','Perplexity AI':'',
  'Claude Code':'claudecode','Claude Desktop':'claude',
  'Qoder CN':'lingma','Qoder':'qoder','Trae CN':'traecn','TRAE':'trae','Kimi Code CLI':'kimicli',
  'VS Code':'vscode','GitHub Copilot':'vscode','Microsoft Copilot':'','Unknown Kiro test':''
})){
  assert.equal(flow.assistantId(name),expected,name);
  const ids=Object.keys(guides).filter(id=>flow.matchAssistant(name,id));
  assert.deepEqual(ids,expected?[expected]:[],name+' must match only one tool');
}
(async()=>{
  const files=[{name:'A.dwg',size:13},{name:'book.markdown',size:12},{name:'B.DWG',size:99}];
  await assert.rejects(flow.upload(files,async()=>['wrong.dwg']),/清单不完整/);
  await assert.rejects(flow.upload(files,async()=>['A.dwg','B.dwg','x.txt']),/清单不完整/);
  const ok=await flow.upload(files,async()=>['a/A.dwg','b/book.markdown','c/B.DWG']);
  assert.equal(ok.sizes['c/B.DWG'],99);
  assert.equal(ok.glossaries[0],'b/book.markdown');
})().catch(err=>{console.error(err);process.exitCode=1});
for (const retired of ['chatgpt','deepseek','geminiweb','wenxin','perplexity','grok','ollama','yuanbao','iflow','qclaw']) {
  assert.equal(Object.hasOwn(guides,retired),false,retired+' must not return as a local assistant');
}
require('./web/assistant-search.js');
const picker=window.CADAssistantSearch;
assert.equal(picker.choice({assistantChoice:{id:'doubao',route:'paste'}}).route,'files');
assert.equal(picker.choice({assistantChoice:{id:'doubao',route:'connect'}}),null);
assert.ok(!picker.catalog([{id:'geminiweb',name:'G',found:true}]).some(c=>c.id==='geminiweb'));
assert.equal(picker.matches(picker.catalog([]),'dsh')[0].name,'DeepSeek Harness');
let n = 0;
for (const [id, doc] of Object.entries(guides)) {
  for (const key of ['name','model','promptTip']) assert.ok(doc[key]?.trim(), id + ' missing ' + key);
  assert.ok(Array.isArray(doc.steps), id+' missing steps');
  assert.equal(doc.steps.length===0,catalog[id]==='Files',id+' tutorial mode');
  assert.ok(doc.links?.length, id+' missing source');
  for (const l of doc.links) {
    assert.equal(new URL(l.url).protocol,'https:',id+' guide link');
    assert.ok(l.title?.trim(),id+' source title');
    n++;
  }
  const config = window.CADAssistantConfig(id,exe);
  if (catalog[id]==='Files') {
    assert.equal(config,'',id+' desktop files mode');
  } else {
    assert.ok(config.includes('CADTrans.exe') && config.includes('mcp'),id+' command');
    if (doc.format==='json'||doc.format==='vscode') {
      const target = JSON.parse(config).mcpServers.cadtrans;
      assert.equal(target.command,exe,id+' exe');
      assert.deepEqual(target.args,['mcp'],id+' args');
    }
  }
}
console.log(Object.keys(guides).length + ' guide entries, ' + n + ' HTTPS links checked locally');
"""
    subprocess.run(['node', '-e', verify, json.dumps(catalog)], cwd=ROOT, check=True)
    print(f"{len(entries)} page, {len(js)} external and {count} inline scripts, {len(embedded)} embedded assets verified")


if __name__ == '__main__':
    main()
