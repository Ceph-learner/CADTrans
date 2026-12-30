"""Exercise the local assistant UI offline, including a real child browser window.

All URLs are intercepted. No server, installed assistant, clipboard or DWG is used.
"""

from pathlib import Path
from urllib.parse import urlsplit

from playwright.sync_api import expect, sync_playwright

WEB = Path(__file__).resolve().parents[1] / 'web'
ORIGIN = 'http://127.0.0.1:17555'
DIALOG = 'dialog.cad-paste[open]'


class Fixture:
    def __init__(self):
        self.choice = {}
        self.errors = []
        self.scans = []
        self.jobs = []
        self.imports = []
        self.prepared = []
        self.ready = False
        self.stage = {}

    def route(self, route):
        req = route.request
        path = urlsplit(req.url).path
        if not req.url.startswith(ORIGIN + '/'):
            self.errors.append('unexpected external request')
            return route.abort()
        if path == '/_panel':
            return route.fulfill(content_type='text/html', body='<!doctype html><html><body></body></html>')
        if not path.startswith('/api/'):
            source = (WEB / (path[1:] or 'index.html')).resolve()
            if WEB in source.parents and source.is_file():
                return route.fulfill(path=source)
        post = req.method == 'POST'
        data = req.post_data_json if post else {}
        if path == '/api/info':
            return route.fulfill(json=dict(installed=True, settings=dict(engine='external', direction='zh2en'),
                                           activeAcad='mock', assistantChoice=self.choice, exe='mock.exe'))
        if path == '/api/mcp/clients':
            self.scans.append(route)
            return
        if path == '/api/assistant-choice':
            self.choice = data
            return route.fulfill(json=data)
        if path == '/api/system-stats':
            return route.fulfill(json={})
        if path == '/api/staged':
            if post:
                self.stage = data
            return route.fulfill(json=self.stage)
        if path == '/api/pick':
            return route.fulfill(json={'paths': ['X:/mock.dwg']})
        if path == '/api/jobs':
            if not post:
                return route.fulfill(json=self.jobs)
            assert data['engine'] == 'paste'
            job = dict(id='20261230-090000-001', name='mock.dwg', status='waiting_finalize',
                       engine='paste', direction='zh2en', revision=1, fileCount=1, entryCount=1,
                       files=[dict(name='mock.dwg')], entries=[dict(id=1, src='控制电源', count=1)])
            self.jobs.append(job)
            return route.fulfill(json=job)
        if path == '/api/job':
            return route.fulfill(json={'job': self.jobs[0]})
        if path == '/api/agent-files':
            assert data['id'] == self.jobs[0]['id']
            if data['action'] == 'import':
                self.imports.append(route)
                return
            if data['action'] == 'prepare':
                self.prepared.append(data['id'])
            return route.fulfill(json=dict(total=1, pending=1, batch='test', prompt='test',
                                           folder='X:/mock', direction='中译英', ready=self.ready))
        self.errors.append(path)
        route.abort()


def choose(page, fixture):
    page.goto(ORIGIN)
    picker = page.locator('[data-picker=guide]')
    expect(picker).to_have_attribute('aria-busy', 'true')
    expect(picker.locator('[data-tool]')).to_have_count(0)
    expect(page.locator('[data-act=wnext]')).to_be_disabled()
    assert len(fixture.scans) == 1
    fixture.scans.pop().fulfill(status=500, json={'error': 'offline'})
    expect(picker).to_contain_text('可重新检查')
    page.click('[data-act=wnext]')
    expect(picker).to_have_attribute('data-current', 'generic')
    page.click('[data-tool=doubao]')
    expect(page.locator('.as-help')).to_contain_text('操作电脑')
    expect(page.locator('[data-act=wroute]')).to_have_count(0)
    assert not fixture.choice
    page.click('[data-act=wnext]')
    expect(page.locator('#wiz.on')).to_have_count(0)
    assert fixture.choice == {'id': 'doubao', 'route': 'files'}
    page.evaluate('localStorage.clear()')
    page.reload()
    expect(page.locator('#conn')).to_contain_text('豆包')


def resume(page, fixture):
    # Deliberately keep the startup scan pending during both opens.
    page.click('[data-act=pickdwg]')
    start = page.locator('[data-act=copypaste]')
    expect(start).to_be_enabled()
    start.evaluate('b=>{b.click();b.click()}')
    expect(page.locator('[data-p=check]')).to_be_visible()
    page.click('[data-p=close]')
    expect(page.locator('[data-act=resumepaste]')).to_be_focused()
    page.keyboard.press('Enter')
    assert page.evaluate('seenSet().size') == 0
    expect(page.locator('[data-p=check]')).to_be_visible()
    assert len(fixture.scans) == 1
    fixture.scans.pop().fulfill(json={'clients': []})
    expect(page.locator('[data-p=copy]')).to_be_enabled()
    assert len(fixture.jobs) == 1
    assert fixture.prepared == [fixture.jobs[0]['id']] * 2
    assert not page.evaluate('copies')
    page.click('[data-p=close]')
    expect(page.locator('[data-act=resumepaste]')).to_be_focused()
    page.click('#conn')
    page.click('[data-tool=workbuddy]')
    page.click('[data-act=wroute][data-v=files]')
    page.click('[data-act=wnext]')
    expect(page.locator('#wiz.on')).to_have_count(0)
    assert fixture.choice == {'id': 'workbuddy', 'route': 'files'}
    assert page.evaluate('[S.view,S.cur]') == [2, fixture.jobs[0]['id']]
    page.click('[data-act=resumepaste]')
    expect(page.locator('[data-p=check]')).to_be_visible()
    expect(page.locator('[data-p=toolname]')).to_contain_text('WorkBuddy')


def keyboard(page, fixture, detach):
    owner = page
    if detach:
        page.evaluate("CADFloat.message('panel-enabled')")
        with page.expect_popup() as opened:
            page.click(DIALOG + ' [data-panel-menu]')
            page.click(DIALOG + ' [data-panel-pop]')
        owner = opened.value
        expect(owner.locator(DIALOG)).to_be_visible()
    fixture.ready = True
    if detach:
        # A restored child checks for new translations without waiting for its parent.
        owner.focus('[data-p=check]')
        owner.evaluate("""() => {
            Object.defineProperty(document,'hidden',{value:true, configurable:true});
            document.dispatchEvent(new Event('visibilitychange'));
            delete document.hidden;
            document.dispatchEvent(new Event('visibilitychange'));
        }""")
    else:
        owner.click('[data-p=check]')
    submit = owner.locator('[data-p=submit]')
    expect(submit).to_be_visible()
    expect(owner.locator('[data-p=state]')).to_be_focused()
    owner.keyboard.press('Enter')
    owner.keyboard.press('Control+Shift+Enter')
    owner.keyboard.press('Control+Alt+Enter')
    owner.evaluate("""() => {
        const send = extra => document.body.dispatchEvent(new KeyboardEvent(
            'keydown', {bubbles:true, cancelable:true, key:'Enter', ctrlKey:true, ...extra}));
        send({isComposing:true});
        send({repeat:true});
        const overlay = document.createElement('dialog');
        document.body.append(overlay);
        overlay.showModal();
        send({});
        overlay.close();
        overlay.remove();
        const modal = document.getElementById('modal');
        const cover = modal || document.createElement('div');
        if (!modal) {
            cover.id = 'modal';
            document.body.append(cover);
        }
        cover.classList.add('on');
        send({});
        cover.classList.remove('on');
        if (!modal) cover.remove();
        document.hasFocus = () => false;
        send({});
        delete document.hasFocus;
    }""")
    if detach:
        page.keyboard.press('Control+Enter')
    expect(submit).to_be_enabled()
    assert not fixture.imports
    # Chromium can leave focus on the body when a focused node disappears.
    owner.evaluate('document.activeElement.blur()')
    owner.keyboard.press('Control+Enter')
    expect(submit).to_be_disabled()
    owner.keyboard.press('Control+Enter')
    owner.keyboard.press('Escape')
    expect(owner.locator(DIALOG)).to_be_visible()
    assert len(fixture.imports) == 1
    fixture.jobs[0]['entries'][0]['dst'] = 'Control supply'
    fixture.imports[0].fulfill(json=dict(total=1, pending=0, direction='中译英'))
    expect(owner.locator(DIALOG)).to_have_count(0)
    expect(page.locator('#dstTa')).to_have_value('Control supply')
    assert len(fixture.imports) == len(fixture.jobs) == 1


def main():
    if not __debug__:
        raise SystemExit('Enable Python assertions to run this test.')
    with sync_playwright() as pw:
        browser = pw.chromium.launch(headless=True)
        try:
            for width, detach in [(390, False), (1093, True)]:
                fixture = Fixture()
                context = browser.new_context(viewport=dict(width=width, height=625), service_workers='block')
                context.route('**/*', fixture.route)
                context.on('weberror', lambda error: fixture.errors.append(str(error.error)))
                context.add_init_script("""window.copies=[];
                    Object.defineProperty(navigator,'clipboard',{value:{
                        writeText:async text=>window.copies.push(text)}});
                    document.execCommand=()=>false;
                """)
                page = context.new_page()
                page.set_default_timeout(5000)
                page.add_init_script("""window.chrome=window.chrome||{};
                    window.chrome.webview={postMessage(){},addEventListener(){}};""")
                choose(page, fixture)
                resume(page, fixture)
                keyboard(page, fixture, detach)
                assert not fixture.errors, fixture.errors
                context.close()
        finally:
            browser.close()
    print('PASS scan fallback, saved choice, resume, task retention and guarded shortcut in both windows')


if __name__ == '__main__':
    main()
