"""Offline regression for caption commands, safe dismissal and late results.

Use the actual UI in Chromium with intercepted localhost requests. No application,
CAD file, user profile or AI service is accessed.
"""
import re
from urllib.parse import parse_qs, urlsplit

from playwright.sync_api import expect, sync_playwright

from check_assistant import Fixture, ORIGIN
from check_desktop import notify


class DialogFixture(Fixture):
    def __init__(self):
        super().__init__()
        self.choice = {'id': 'doubao', 'route': 'files'}
        self.folders = []
        self.journal = []
        self.stale = False
        self.hold_css = False
        self.css = []

    def route(self, route):
        req = route.request
        if req.url.startswith(ORIGIN + '/'):
            path = urlsplit(req.url).path
            if self.hold_css and path == '/panels.css':
                self.css.append(route)
                return
            if path == '/api/scan-dir':
                self.folders.append(route)
                return
            if path == '/api/review-recovery':
                data = req.post_data_json
                self.journal.append(data['action'])
                return route.fulfill(json=dict(ok=True, count=1, stamp='test',
                                               revision=1 if self.stale else 2,
                                               previous={'1': '旧稿'}, edits={'1': '恢复稿'}))
            if path == '/api/glossary-search':
                return route.fulfill(json=dict(items=[]))
            if path == '/api/mcp/clients':
                return route.fulfill(json=dict(clients=[]))
        return super().route(route)


def caption(panel, menu=True):
    close = panel.locator('[data-panel-close]')
    expect(close).to_have_count(1)
    expect(close).to_be_visible()
    expect(close).to_have_accessible_name(re.compile('^关闭'))
    rect, host = close.bounding_box(), panel.bounding_box()
    assert rect['width'] == rect['height'] == 30
    assert close.locator('svg').bounding_box()['width'] == 16
    assert 0 <= host['x'] + host['width'] - rect['x'] - 30 <= 29
    assert 0 <= rect['y'] - host['y'] <= 25
    assert close.evaluate("""b => {
        const r=b.getBoundingClientRect();
        return b.ownerDocument.elementFromPoint(r.x+15,r.y+15)===b
    }""")
    expect(panel.locator('[data-panel-menu]')).to_have_count(int(menu))
    expect(panel.locator('.row,.review-draft-actions,.pBar').get_by_role(
        'button', name='关闭', exact=True)).to_have_count(0)
    return close


def start_scan(page):
    page.click('[data-act=pastedir]')
    scan = page.locator('[data-panel=scan]')
    expect(scan.locator('#scanIn')).to_be_focused()
    caption(scan)
    expect(scan.locator('[data-act=cancelModal]')).to_have_count(0)
    return scan


def check_menu(page):
    panel = start_scan(page)
    field = panel.locator('#scanIn')
    field.fill('X:/测试 路径')
    before = panel.bounding_box()
    menu = panel.locator('[data-panel-menu]')
    menu.press('ArrowDown')
    expect(panel.locator('[data-panel-pop]')).to_be_focused()
    page.keyboard.press('End')
    expect(panel.locator('[data-panel-reset]')).to_be_focused()
    page.keyboard.press('ArrowUp')
    expect(panel.locator('[data-panel-zoom]')).to_be_focused()
    page.keyboard.press('Enter')
    after = panel.bounding_box()
    assert after['width'] > before['width'] and abs(after['height'] - before['height']) <= 1
    expect(panel.locator('[data-resize=se]')).to_be_visible()
    expect(panel.locator('[role=menu]')).to_be_hidden()
    expect(menu).to_be_focused()
    menu.press('Space')
    page.keyboard.press('Escape')
    expect(menu).to_have_attribute('aria-expanded', 'false')
    expect(menu).to_be_focused()
    menu.click()
    panel.locator('[data-panel-zoom]').click()
    assert panel.bounding_box() == before
    panel.locator('.panel-heading h3').dblclick()
    grip = panel.locator('[data-resize=se]')
    grip.press('ArrowRight')
    assert panel.bounding_box()['width'] > after['width']
    menu.click()
    panel.locator('[data-panel-reset]').click()
    assert panel.bounding_box() == before
    menu.click()
    field.click()
    expect(menu).to_have_attribute('aria-expanded', 'false')
    expect(field).to_have_value('X:/测试 路径')
    menu.click()
    page.keyboard.press('Tab')
    expect(panel.locator('[data-panel-close]')).to_be_focused()
    page.keyboard.press('Escape')
    expect(panel).to_have_count(0)
    expect(page.locator('[data-act=pastedir]')).to_be_focused()


def check_scan(page, fixture):
    scan = start_scan(page)
    field = scan.locator('#scanIn')
    field.fill('X:/A')
    field.dispatch_event('keydown', {'key': 'Enter', 'isComposing': True})
    assert not fixture.folders
    run = scan.locator('[data-act=doscan]')
    with page.expect_request('**/api/scan-dir'):
        field.press('Enter')
    expect(run).to_be_disabled()
    field.press('Enter')
    assert len(fixture.folders) == 1
    caption(scan).click()
    start_scan(page)
    field.fill('X:/B')
    with page.expect_response('**/api/scan-dir'):
        fixture.folders.pop().fulfill(json={'files': ['X:/A/old.dwg'], 'unreadable': 1})
    expect(field).to_have_value('X:/B')
    expect(page.locator('.panel-question')).to_have_count(0)
    assert not page.evaluate('S.files.length')
    for action in ['close', 'Escape', 'cancel', 'accept']:
        with page.expect_request('**/api/scan-dir'):
            run.click()
        expect(run).to_be_disabled()
        fixture.folders.pop().fulfill(json=dict(files=['X:/B/new.dwg'], unreadable=2,
                                                firstUnreadable='<b>restricted</b>'))
        box = page.locator('dialog.panel-question')
        expect(box.locator('p')).to_contain_text('<b>restricted</b>')
        expect(box.locator('.question-actions [value=cancel]')).to_be_focused()
        close = caption(box, False)
        if action == 'close':
            close.click()
        elif action == 'Escape':
            page.keyboard.press('Escape')
        else:
            box.locator('.question-actions [value='+action+']').click()
        expect(box).to_have_count(0)
        expect(page.locator('body > #desktop-controls')).to_have_count(1)
        if action != 'accept':
            expect(run).to_be_enabled()
            expect(field).to_have_value('X:/B')
            assert not page.evaluate('S.files.length')
    expect(scan).to_have_count(0)
    assert page.evaluate('S.files.map(f=>f.name)') == ['new.dwg']
    page.click('[data-act=clearfiles]')


def check_detached_scan(page, fixture):
    panel = start_scan(page)
    page.fill('#scanIn', 'X:/test')
    # Finish a pending scan while a new WebView is still loading its styles.
    with page.expect_request('**/api/scan-dir'):
        page.click('[data-act=doscan]')
    fixture.hold_css = True
    with page.expect_popup() as pop:
        panel.locator('[data-panel-menu]').click()
        panel.locator('[data-panel-pop]').click()
    child = pop.value
    try:
        for _ in range(100):
            if fixture.css:
                break
            page.wait_for_timeout(10)
        assert fixture.css
        fixture.folders.pop().fulfill(json=dict(files=['X:/test/1.dwg'], unreadable=1))
        question = page.locator('.panel-question')
        expect(question).to_be_visible()
        fixture.hold_css = False
        fixture.css.pop().fulfill(content_type='text/css', body='')
        ticket = parse_qs(urlsplit(child.url).query)['id'][0]
        page.wait_for_function("id=>messages.includes('panel-close '+id)", arg=ticket)
        expect(panel).to_be_visible()
        expect(page.locator('#panel-away')).to_have_count(0)
        caption(question, False).click()
    finally:
        child.close()
    with page.expect_popup() as pop:
        panel.locator('[data-panel-menu]').click()
        panel.locator('[data-panel-pop]').click()
    child = pop.value
    ticket = parse_qs(urlsplit(child.url).query)['id'][0]
    child.set_viewport_size(dict(width=394, height=178))
    expect(child.locator('#scanIn')).to_have_value('X:/test')
    for reason in ['dismiss', 'dock']:
        with page.expect_request('**/api/scan-dir'):
            child.click('[data-act=doscan]')
        fixture.folders.pop().fulfill(json=dict(files=['X:/test/1.dwg'], unreadable=1,
                                                firstUnreadable='目录名'*30))
        box = child.locator('.panel-question')
        caption(box, False)
        assert box.locator('p').evaluate('p=>p.clientHeight>=38')
        for b in box.locator('.question-actions button').all():
            assert b.evaluate("""b=>{
                const r=b.getBoundingClientRect();
                return b.ownerDocument.elementFromPoint(r.x+5,r.y+5)===b &&
                    r.bottom<=b.ownerDocument.defaultView.innerHeight
            }""")
        if reason == 'dismiss':
            notify(page, 'panel-dismiss '+ticket)
            expect(box).to_have_count(0)
            expect(child.locator('#scanIn')).to_be_visible()
        else:
            page.locator('#panel-away button').first.click()
            expect(page.locator('#scanIn')).to_have_value('X:/test')
            expect(page.locator('[data-act=doscan]')).to_be_enabled()
    assert not page.evaluate('S.files.length')
    caption(panel).click()
    child.close()


def check_nested(page):
    page.click('.top [data-act=settings]')
    settings = page.locator('#setp .sheet')
    caption(settings)
    lookup = settings.locator('[data-act=glosearch]').first
    lookup.click()
    caption(page.locator('#modal .dlg')).click()
    expect(lookup).to_be_focused()
    with page.expect_popup() as owner:
        settings.locator('[data-panel-menu]').click()
        settings.locator('[data-panel-pop]').click()
    child = owner.value
    ticket = parse_qs(urlsplit(child.url).query)['id'][0]
    pane = child.locator('#setp .sheet')
    expect(pane).to_be_visible()
    child.locator('[data-act=glosearch]').first.click()
    nested = child.locator('#modal .dlg')
    caption(nested)
    nested.locator('[data-panel-menu]').click()
    expect(nested.locator('[data-panel-pop]')).to_be_hidden()
    child.keyboard.press('Escape')
    expect(nested).to_be_visible()
    page.locator('#panel-away button').first.press('Escape')
    expect(nested).to_be_visible()
    notify(page, 'panel-dismiss '+ticket)
    expect(nested).to_have_count(0)
    expect(pane).to_be_visible()
    notify(page, 'panel-dismiss '+ticket)
    expect(page.locator('#panel-away')).to_have_count(0)
    expect(page.locator('#setp.on')).to_have_count(0)
    expect(page.locator('.top [data-act=settings]')).to_be_focused()
    child.close()

    # Bringing both windows home must keep the current edit and restore the
    # option to detach the lookup by itself.
    page.click('.top [data-act=settings]')
    with page.expect_popup() as opened:
        settings.locator('[data-panel-menu]').click()
        settings.locator('[data-panel-pop]').click()
    child = opened.value
    child.locator('[data-act=glosearch]').first.click()
    child.fill('#gq', '控制电源')
    child.locator('#gq').evaluate('el=>el.setSelectionRange(1,3)')
    page.locator('#panel-away button').first.click()
    expect(page.locator('#gq')).to_be_focused()
    assert page.locator('#gq').evaluate('el=>[el.value,el.selectionStart,el.selectionEnd]') == ['控制电源', 1, 3]
    page.click('#modal [data-panel-menu]')
    expect(page.locator('#modal [data-panel-pop]')).to_be_visible()
    page.click('#modal [data-panel-close]')
    caption(settings).click()
    child.close()


def check_safety(page, fixture):
    page.evaluate("""() => {
        S.confirmDel={id:'old'};
        confirmDlg('删除这个任务？','测试消息','确认删除','dodel');
    }""")
    modal = page.locator('#modal .dlg')
    expect(modal.locator('[data-act=cancelModal]')).to_be_focused()
    caption(modal, False).click()
    assert page.evaluate('S.confirmDel===null')
    page.evaluate("""() => {
        window.switchCalled=false;
        Object.assign(S,{cur:'test',detail:{job:{id:'test'}},edits:{1:'手改内容'}});
        guardEdits(()=>{switchCalled=true});
    }""")
    caption(modal, False).click()
    assert page.evaluate("!switchCalled && !S.pendingNav && S.edits[1]==='手改内容'")
    page.evaluate("""() => {
        const [v,m]=[S.view,S.rv.mode], old=cancelEdit;
        let n=0;
        try{
            cancelEdit=()=>{n++};
            S.view=2;S.rv.mode='card';
            document.dispatchEvent(new KeyboardEvent('keydown',{key:'Escape',repeat:true}));
            if(n)throw Error('Esc repeat reached the review editor');
        } finally {
            cancelEdit=old;S.view=v;S.rv.mode=m;
            Object.assign(S,{cur:null,detail:null,edits:{}});
        }
    }""")
    for stale, action in [(True, 'Escape'), (False, 'close'), (False, 'restore'), (False, 'discard')]:
        fixture.stale = stale
        fixture.journal.clear()
        page.evaluate("""id=>{
            window.recovered=null;
            window.record={id,status:'waiting_finalize',revision:2,name:'测试',entries:[{id:1}]};
            CADReviewRecovery.open(record,()=>true,edits=>{recovered=edits},()=>{});
        }""", 'job-'+action)
        box = page.locator('dialog.review-recovery')
        close = caption(box, False)
        if action == 'close':
            close.click()
        elif action == 'Escape':
            page.keyboard.press('Escape')
        else:
            box.locator('[value='+action+']').click()
        page.wait_for_function('!CADReviewRecovery.pending(record)')
        expect(box).to_have_count(0)
        assert fixture.journal == (['probe', action] if action in ['restore', 'discard'] else ['probe'])
        assert page.evaluate("recovered") == ({'1': '恢复稿'} if action == 'restore' else None)
        if action == 'close':
            page.evaluate("""()=>{
                const offer=j=>CADReviewRecovery.open(j,()=>true,()=>{},()=>{});
                offer(record);
                if(CADReviewRecovery.pending(record))throw Error('prompt loop');
                offer({...record});
            }""")
            caption(box, False).click()
            page.wait_for_function('!CADReviewRecovery.pending(record)')
            assert fixture.journal == ['probe', 'probe']


def check_replace(page):
    for confirm, current in [(False, True), (True, False), (True, True)]:
        page.evaluate('v=>{window.valid=v}', current)
        page.evaluate("""()=>{
            window.posted=[];window.done=null;
            const api=async(_,req)=>{
                if(!req)return {handoffId:'other',files:['X:/old.dwg']};
                posted.push(JSON.parse(req.body).expectedHandoffId);
                if(posted.length===1)throw Object.assign(Error('changed'),{status:409});
                return {};
            };
            CADFlow.sendStage(api,{files:['X:/new.dwg'],handoffId:'new'},'first',()=>valid)
                .then(()=>{done=true},()=>{done=false});
        }""")
        question = page.locator('dialog.panel-question')
        close = caption(question, False)
        if confirm:
            question.locator('[value=accept]').click()
        else:
            close.click()
        page.wait_for_function('done!==null')
        assert page.evaluate('done') == (confirm and current)
        assert page.evaluate('posted') == (['first', 'other'] if confirm and current else ['first'])


def exercise(browser):
    fixture = DialogFixture()
    context = browser.new_context(viewport=dict(width=1238, height=815),
                                  device_scale_factor=1.25, reduced_motion='reduce', service_workers='block')
    context.route('**/*', fixture.route)
    context.on('weberror', lambda e: fixture.errors.append(str(e.error)))
    context.set_default_timeout(4500)
    try:
        page = context.new_page()
        page.add_init_script("""window.messages=[];
            window.chrome=window.chrome||{};
            chrome.webview=Object.assign(new EventTarget(),{postMessage:v=>messages.push(v)});
        """)
        page.goto(ORIGIN + '/#reviewRecovery=mockwindow123456')
        page.wait_for_function('S.booted')
        notify(page, 'panel-enabled')
        check_menu(page)
        check_scan(page, fixture)
        check_detached_scan(page, fixture)
        check_nested(page)
        check_safety(page, fixture)
        check_replace(page)
        assert not fixture.errors, fixture.errors
    finally:
        context.close()


if __name__ == '__main__':
    if not __debug__:
        raise SystemExit('Enable Python assertions to run this test.')
    with sync_playwright() as pw:
        browser = pw.chromium.launch(headless=True)
        try:
            exercise(browser)
        finally:
            browser.close()
    print('PASS window menu, focus, late scans, nested windows, safe close, recovery and handoff confirmation')
