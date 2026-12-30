"""History removal checks with synthetic jobs and all requests intercepted.

No native host, local server, user account, drawing or real trash operation.
"""
from contextlib import contextmanager
from urllib.parse import parse_qs, urlsplit

from playwright.sync_api import expect, sync_playwright

from check_assistant import Fixture, ORIGIN, WEB
from check_desktop import notify

DRAWER = '#drawer.on'
BOX = '#history-delete'
REMOVE = BOX + ' [data-act=dodel]'
CANCEL = BOX + ' [data-act=cancelModal]'
OPTION = BOX + ' [data-recycle]'
PREVIEW = '/api/job/delete-preview'
DELETE = '/api/job/delete'


def job(n):
    return dict(id=f'20261230-142651-01{n}', name='端子排练习图', created='2026-12-30 14:26:51',
                outDir=f'X:/练习/端子排_{n}', status='waiting_finalize', direction='zh2en',
                engine='none', revision=12, progress=.9, entryCount=1, fileCount=1,
                files=[dict(name='端子排练习图.dwg')], entries=[dict(id=1, src='控制电源', count=1)])


class HistoryFixture(Fixture):
    def __init__(self):
        super().__init__()
        self.jobs = [job(1), job(2)]
        self.choice = {'id': 'doubao', 'route': 'files'}
        self.opens = []
        self.previews = []
        self.deletes = []
        self.waiting = []
        self.hold = None
        self.failed_list = False
        self.preview = dict(hasOutput=True, hasMarks=True, hasDraft=True, canRecycle=True,
                            files=['练习_EN.dwg', '对照表.xlsx'], bytes=1572864, reason='')

    def route(self, route):
        req = route.request
        if not req.url.startswith(ORIGIN + '/'):
            return super().route(route)
        path = urlsplit(req.url).path
        query = parse_qs(urlsplit(req.url).query)
        key = query.get('id', [None])[0]
        if path == '/api/mcp/clients':
            return route.fulfill(json={'clients': []})
        if path == '/api/job/open-folder':
            self.opens.append(key)
            return route.fulfill(json={'ok': True})
        if path == '/api/jobs' and self.failed_list:
            return route.fulfill(status=503, json={'error': '刷新失败'})
        if path == '/api/jobs' and self.hold == path:
            self.hold = None
            self.waiting.append(route)
            return
        if path == '/api/job':
            return route.fulfill(json={'job': next(x for x in self.jobs if x['id'] == key)})
        if path not in (PREVIEW, DELETE):
            return super().route(route)
        data = req.post_data_json if req.post_data else None
        record = (req.method, key, query.get('revision'), data)
        (self.deletes if path == DELETE else self.previews).append(record)
        if self.hold == path:
            self.waiting.append(route)
            return
        self.answer(route)

    def answer(self, route=None, warning=''):
        route = route or self.waiting.pop(0)
        url = urlsplit(route.request.url)
        key = parse_qs(url.query)['id'][0]
        current = next(j for j in self.jobs if j['id'] == key)
        if url.path == PREVIEW:
            data = {k: current[k] for k in ('id', 'revision', 'name', 'created', 'outDir')}
            return route.fulfill(json={**data, 'token': 'preview-' + key, **self.preview})
        self.jobs.remove(current)
        recycle = route.request.post_data_json['recycle']
        route.fulfill(json=dict(ok=True, recycled=recycle, keptOutput=not recycle, warning=warning))


@contextmanager
def screen(browser, theme='light', demo=False):
    f = HistoryFixture()
    ctx = browser.new_context(viewport={'width': 1140, 'height': 762}, offline=True,
                              service_workers='block', reduced_motion='reduce', color_scheme=theme)
    ctx.set_default_timeout(4000)
    ctx.on('weberror', lambda e: f.errors.append(str(e.error)))
    try:
        p = ctx.new_page()
        if demo:
            ctx.route('**/*', lambda r: r.continue_() if r.request.url.startswith('file:') else r.abort())
            p.goto((WEB / 'index.html').as_uri())
            p.wait_for_function('S.booted && S.demo')
        else:
            ctx.route('**/*', f.route)
            p.add_init_script("""window.messages=[];window.chrome=window.chrome||{};
                chrome.webview=Object.assign(new EventTarget(),{postMessage:v=>messages.push(v)});
                window.AudioContext=window.webkitAudioContext=undefined;""")
            p.goto(ORIGIN)
            p.wait_for_function('S.booted && S.view===2')
            notify(p, 'panel-enabled')
        p.click('.top [data-act=drawer]')
        expect(p.locator(DRAWER)).to_be_visible()
        yield p, f
        assert not f.errors and not f.waiting, (f.errors, f.waiting)
    finally:
        ctx.close()


def start(p, index=0, ready=True):
    button = p.locator('#drawer [data-act=deljob]').nth(index)
    button.click()
    expect(p.locator(CANCEL)).to_be_focused()
    if ready:
        expect(p.locator(REMOVE)).to_be_enabled()
    return button


def check_identity(browser):
    with screen(browser) as (p, f):
        first, second = [j['id'] for j in f.jobs]
        rows = p.locator('#drawer .tj').all_inner_texts()
        assert rows[0] != rows[1] and '2026-12-30 14:26:51' in rows[0]
        refresh = p.locator('#drawer [data-act=historyrefresh]')
        refresh.focus()
        refresh.press('Enter')
        expect(refresh).not_to_have_attribute('aria-busy', 'true')
        expect(refresh).to_be_focused()
        p.click('#drawer [data-act=outroot]')
        f.hold = PREVIEW
        first_button = start(p, ready=False)
        expect(p.locator(REMOVE)).to_be_disabled()
        p.keyboard.press('Escape')
        expect(first_button).to_be_focused()
        p.evaluate('refreshJobs()')
        expect(first_button).to_be_focused()
        f.hold = None
        second_button = start(p, 1)
        f.answer()  # A delayed preview from the first, canceled dialog.
        p.evaluate('refreshJobs()')
        expect(p.locator(BOX)).to_contain_text(f.jobs[1]['outDir'])
        expect(p.locator(BOX)).not_to_contain_text(f.jobs[0]['outDir'])
        expect(p.locator(BOX)).to_contain_text('2 个文件')
        expect(p.locator(BOX)).to_contain_text('1.5 MB')
        expect(p.locator(BOX)).to_contain_text('未恢复')
        expect(p.locator(BOX)).to_contain_text('无标记副本')
        p.click(BOX + ' summary')
        expect(p.locator(BOX + ' li')).to_have_count(2)
        p.click(BOX + ' [data-act=jobfolder]')
        p.locator(REMOVE).press('Enter')
        p.locator(REMOVE).evaluate('b=>b.click()')
        p.click(BOX + ' [data-panel-close]')
        expect(second_button).to_be_focused()
        assert not f.deletes and f.opens == [None, second]
        assert f.previews == [('POST', k, ['12'], None) for k in (first, second)]


def check_default(browser):
    with screen(browser) as (p, f):
        key = f.jobs[0]['id']
        f.hold = DELETE
        start(p)
        expect(p.locator(OPTION)).not_to_be_checked()
        expect(p.locator(REMOVE)).to_have_text('仅删除历史')
        expect(p.locator(BOX)).to_contain_text('原图、导入副本和成果保留')
        f.failed_list = True
        with p.expect_request('**/api/job/delete?*'):
            p.click(REMOVE)
        for selector in [REMOVE, CANCEL, OPTION, BOX + ' [data-panel-close]']:
            expect(p.locator(selector)).to_be_disabled()
        p.keyboard.press('Escape')
        p.evaluate("()=>{A.closeAll();document.getElementById('dstTa').focus()}")
        assert p.evaluate('S.busy && document.getElementById("s2").inert && !nEdits()')
        expect(p.locator(BOX)).to_be_visible()
        assert f.deletes == [('POST', key, ['12'], {'recycle': False, 'token': 'preview-' + key})]
        f.answer(warning='个别临时文件未清理')
        p.wait_for_function('S.cur===null && !S.busy && S.view===0')
        expect(p.locator('#toastWrap')).to_contain_text('个别临时文件')
        assert p.evaluate('refreshJobs()') is False
        assert p.evaluate('S.jobs.map(j=>j.id)') == [f.jobs[0]['id']]
        expect(p.locator('#drawer .tj')).to_have_count(1)
        expect(p.locator('#drawer [data-act=openjob]')).to_be_focused()


def check_conflict(browser):
    with screen(browser) as (p, f):
        key = f.jobs[1]['id']
        f.hold = DELETE
        f.preview.update(reason='旧版文件须先核对')
        for status in [409, 400]:
            start(p, 1)
            expect(p.locator(BOX + ' .delete-reason')).to_be_hidden()
            p.check(OPTION)
            expect(p.locator(BOX + ' .delete-reason')).to_contain_text('先核对')
            expect(p.locator(REMOVE)).to_have_text('删除并回收成果')
            expect(p.locator(BOX)).not_to_contain_text('和成果保留')
            p.click(REMOVE)
            f.waiting.pop().fulfill(status=status, json={'error': '请核对已改动的成果'})
            expect(p.locator(BOX + ' .delete-error')).to_contain_text('已改动')
            expect(p.locator(REMOVE)).to_be_disabled()
            expect(p.locator(CANCEL)).to_be_focused()
            p.keyboard.press('Escape')
        assert f.deletes == [('POST', key, ['12'], {'recycle': True, 'token': 'preview-' + key})] * 2
        assert p.evaluate('S.jobs.length===2 && !S.busy')
        f.hold = None
        start(p, 1)
        f.jobs[1]['revision'] += 1
        p.evaluate('refreshJobs()')
        expect(p.locator(REMOVE)).to_be_disabled()
        p.keyboard.press('Escape')
        f.hold = PREVIEW
        start(p, 1, ready=False)
        f.waiting.pop().fulfill(status=409, json={'error': '任务不同步'})
        expect(p.locator(BOX)).to_contain_text('任务不同步')
        expect(p.locator(REMOVE)).to_be_disabled()
        assert len(f.deletes) == 2


def check_references(browser):
    with screen(browser) as (p, f):
        for assign in ["S.files=[{path:'x:/练习/端子排_1/子目录/A.dwg'}]",
                       "S.set.glossaries=['X:/练习/其他/../端子排_1/B.xlsx']",
                       r"S.cfg.glossaries=['X:\\练习\\端子排_1\\b.md']"]:
            p.evaluate('()=>{S.files=[];S.set.glossaries=[];S.cfg.glossaries=[];' + assign + '}')
            start(p)
            expect(p.locator(OPTION)).to_be_disabled()
            expect(p.locator(BOX)).to_contain_text('已选作待翻译图纸或术语表')
            p.keyboard.press('Escape')
        p.evaluate("()=>{S.cfg.glossaries=[];S.files=[{path:'X:/练习/端子排_10/a.dwg'}]}")
        start(p)
        p.check(OPTION)
        p.evaluate("S.set.glossaries=['X:/练习/端子排_1/新文件.xlsx']")
        p.click(REMOVE)
        expect(p.locator(BOX + ' .delete-error')).to_be_visible()
        assert not f.deletes
        p.keyboard.press('Escape')
        f.preview.update(canRecycle=False, reason='另一个任务正在使用', files=None, bytes=0)
        start(p, 1)
        expect(p.locator(OPTION)).to_be_disabled()
        expect(p.locator(BOX)).to_contain_text('另一个任务正在使用')
        p.click(REMOVE)
        expect(p.locator(BOX)).to_have_count(0)
        assert f.deletes[0][-1]['recycle'] is False
        assert p.evaluate('S.view===2 && S.cur') == f.jobs[0]['id']


def check_detached(browser):
    with screen(browser, 'dark') as (p, f):
        key = f.jobs[1]['id']
        with p.expect_popup() as popup:
            p.click('#drawer [data-panel-menu]')
            p.click('#drawer [data-panel-pop]')
        q = popup.value
        q.set_viewport_size(dict(width=304, height=254))
        expect(q.locator(DRAWER)).to_be_visible()
        expect(q.locator('link[href="history.css"]')).to_have_count(1)
        ticket = parse_qs(urlsplit(q.url).query)['id'][0]
        f.preview['files'] += ['<img src=x onerror=alert(1)>_' + '长文件名' * 30 + '.dwg']
        start(q, 1)
        q.click(BOX + ' summary')
        assert q.locator(BOX + ' img').count() == 0
        assert q.locator(BOX).evaluate("""b=>{
            const selectors=['[data-panel-close]','[data-act=dodel]','[data-act=cancelModal]'];
            const scroll=b.querySelector('.panel-content');
            return scroll.scrollWidth<=scroll.clientWidth+1&&selectors.every(s=>{
                const e=b.querySelector(s),r=e.getBoundingClientRect();
                return e.contains(b.ownerDocument.elementFromPoint(r.x+r.width/2,r.y+r.height/2));
            })
        }""")
        q.check(OPTION)
        notify(p, 'panel-dismiss ' + ticket)
        expect(q.locator(BOX)).to_have_count(0)
        assert not f.deletes
        start(q, 1)
        expect(q.locator(OPTION)).not_to_be_checked()
        q.check(OPTION)
        f.hold = DELETE
        q.click(REMOVE)
        notify(p, 'panel-dismiss ' + ticket)
        expect(q.locator(BOX)).to_be_visible()
        p.click('#panel-away button:first-child')
        expect(p.locator(BOX)).to_be_visible()
        expect(p.locator(REMOVE)).to_be_disabled()
        f.answer()
        expect(p.locator(BOX)).to_have_count(0)
        expect(p.locator('#drawer .tj')).to_have_count(1)
        assert f.deletes == [('POST', key, ['12'], {'recycle': True, 'token': 'preview-' + key})]
        assert p.evaluate('S.view===2 && !S.busy && !document.getElementById("s2").inert')


def check_stale_get(browser):
    with screen(browser) as (p, f):
        old = f.jobs.copy()
        start(p, 1)
        f.hold = '/api/jobs'
        with p.expect_request('**/api/jobs'):
            p.evaluate('()=>{window.late=refreshJobs()}')
        p.click(REMOVE)
        expect(p.locator(BOX)).to_have_count(0)
        f.waiting.pop().fulfill(json=old)
        assert p.evaluate('late') is False
        expect(p.locator('#drawer .tj')).to_have_count(1)
        p.click('#drawer [data-panel-close]')
        p.fill('#dstTa', '手工修改')
        p.click('.top [data-act=drawer]')
        p.click('#drawer [data-act=deljob]')
        expect(p.locator(BOX)).to_have_count(0)
        assert p.evaluate('S.edits[1]') == '手工修改'
        assert len(f.previews) == len(f.deletes) == 1


def check_no_output(browser):
    with screen(browser) as (p, f):
        f.preview.update(hasOutput=False, hasMarks=False, hasDraft=False, files=[], bytes=0,
                         canRecycle=False, reason='没有可回收的成果。')
        start(p)
        expect(p.locator(OPTION)).to_be_disabled()
        expect(p.locator(BOX)).to_contain_text('没有可回收')
        expect(p.locator(BOX + ' [data-act=jobfolder]')).to_have_count(0)
        p.keyboard.press('Escape')
        f.preview.update(token='')
        start(p, ready=False)
        expect(p.locator(BOX + ' .delete-error')).to_be_visible()
        expect(p.locator(REMOVE)).to_be_disabled()
        assert not f.deletes


def check_agent_warning(browser):
    with screen(browser) as (p, f):
        f.preview.update(hasOutput=False, hasMarks=False, hasDraft=False, files=[], bytes=0,
                         canRecycle=False, hasAgentFiles=True)
        start(p)
        expect(p.locator(BOX)).to_contain_text('请先确认助手已停止')
        p.keyboard.press('Escape')
        f.preview.update(hasAgentReply=True)
        start(p)
        expect(p.locator(BOX)).to_contain_text('请先取消并导入译文')
        expect(p.locator(BOX)).not_to_contain_text('请先确认助手已停止')
        p.keyboard.press('Enter')
        expect(p.locator(BOX)).to_have_count(0)
        assert not f.deletes
        start(p)
        f.hold = DELETE
        with p.expect_request('**/api/job/delete?*'):
            p.click(REMOVE)
        f.waiting.pop().fulfill(status=409, json={'error': '助手任务文件有更新，历史和助手文件已保留。请先检查并导入译文'})
        expect(p.locator(BOX + ' .delete-error')).to_contain_text('历史和助手文件已保留')
        expect(p.locator(REMOVE)).to_be_disabled()
        p.keyboard.press('Escape')
        expect(p.locator('#drawer .tj')).to_have_count(2)


def check_demo(browser):
    with screen(browser, demo=True) as (p, f):
        row = p.locator('#drawer .tj').filter(has_text='已生成').first
        row.locator('[data-act=deljob]').click()
        expect(p.locator(REMOVE)).to_be_enabled()
        expect(p.locator(OPTION)).not_to_be_checked()
        p.check(OPTION)
        p.click(REMOVE)
        expect(p.locator(BOX)).to_have_count(0)
        expect(p.locator('#toastWrap')).to_contain_text('回收站')
        assert p.evaluate('Object.keys(DEMO.jobs).length===3 && S.jobs.length===3')


if __name__ == '__main__':
    if not __debug__:
        raise SystemExit('Enable Python assertions to run this check.')
    with sync_playwright() as pw:
        browser = pw.chromium.launch(headless=True)
        try:
            for test in (check_identity, check_default, check_conflict, check_references,
                         check_detached, check_stale_get, check_no_output, check_agent_warning, check_demo):
                test(browser)
                print('PASS', test.__name__)
        finally:
            browser.close()
