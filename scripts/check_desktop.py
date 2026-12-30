"""Exercise the actual caption and inner resize grips on an offline test page.

No physical display, mouse, user profile, local server or installed application
is controlled. Window placement and native painting have a separate Win32 test.
"""
from urllib.parse import parse_qs, urlsplit

from playwright.sync_api import expect, sync_playwright

from check_assistant import DIALOG, ORIGIN, Fixture


def notify(page, event):
    page.evaluate("v => chrome.webview.dispatchEvent(new MessageEvent('message',{data:v}))", event)


def frame(page, owner=None, ticket=None):
    """Check all eight resize commands and the inner arms of the four corners."""
    owner = owner or page
    expect(page.locator('.window-grips')).to_have_count(1)
    width, height = page.evaluate('[innerWidth, innerHeight]')
    points = [(2, height//2, 'w'), (width-2, height//2, 'e'),
              (width//2, 2, 'n'), (width//2, height-2, 's')]
    for vertical, top in [('n', 0), ('s', height)]:
        for horizontal, left in [('w', 0), ('e', width)]:
            for x, y in [(9, 2), (2, 9)]:
                points.append((abs(left-x), abs(top-y), vertical+horizontal))
    prefix = f'panel-drag {ticket} ' if ticket else 'resize '
    owner.evaluate('messages.length=0')
    for x, y, direction in points:
        actual = page.evaluate('([x,y])=>document.elementFromPoint(x,y)?.dataset.edge', [x, y])
        assert actual == direction, (x, y, actual, direction)
        page.mouse.click(x, y)
    assert owner.evaluate('messages') == [prefix+d for _, _, d in points]
    notify(owner, f'panel-max {ticket}' if ticket else 'maximized')
    expect(page.locator('.window-grips')).to_be_hidden()
    if ticket:
        expect(page.locator('[data-float-root] > [data-resize]:visible')).to_have_count(0)
    else:
        expect(page.locator('[data-window=maximize]')).to_have_attribute('data-symbol', 'restore')
    notify(owner, f'panel-normal {ticket}' if ticket else 'normal')
    expect(page.locator('.window-grips')).to_be_visible()


def caption(page):
    expect(page.locator('#desktop-controls')).to_have_count(1)
    owner = page.locator('#desktop-controls')
    row = owner.bounding_box()
    assert row['height'] == 48
    page.evaluate('messages.length=0')
    for n, key in enumerate(['minimize', 'maximize', 'close']):
        button = owner.locator('[data-window='+key+']')
        rect = button.bounding_box()
        assert rect['width'] == rect['height'] == 28 and rect['y'] == 10
        assert abs(rect['x'] - (row['x']+30*n)) < 0.5
        button.hover()
        assert button.bounding_box() == rect
        assert button.evaluate("b => getComputedStyle(b).transform === 'none'")
        button.click()
    assert page.evaluate('messages') == ['minimize', 'maximize', 'close']


def detach(page, selector):
    with page.expect_popup() as popup:
        page.click(selector+' [data-panel-menu]')
        page.click(selector+' [data-panel-pop]')
    other = popup.value
    expect(other.locator(selector)).to_be_visible()
    ticket = parse_qs(urlsplit(other.url).query)['id'][0]
    expect(other.locator('#desktop-controls')).to_have_count(0)
    expect(page.locator('.window-grips')).to_have_count(1)
    frame(other, page, ticket)
    other.click(selector+' [data-panel-menu]')
    other.click(selector+' [data-panel-pop]')
    expect(page.locator(selector)).to_be_visible()
    expect(other.locator('.window-grips')).to_have_count(0)
    other.close()
    frame(page)


def exercise(browser, width, scale, theme):
    fixture = Fixture()
    fixture.choice = {'id': 'doubao', 'route': 'files'}
    context = browser.new_context(viewport=dict(width=width, height=710),
                                  device_scale_factor=scale, color_scheme=theme,
                                  reduced_motion='reduce', service_workers='block')
    context.route('**/*', fixture.route)
    context.on('weberror', lambda e: fixture.errors.append(str(e.error)))
    try:
        page = context.new_page()
        page.set_default_timeout(5000)
        page.add_init_script("""window.messages=[];
            window.chrome=window.chrome||{};
            chrome.webview=Object.assign(new EventTarget(),{
                postMessage:v=>messages.push(v)
            });
        """)
        page.goto(ORIGIN)
        expect(page.locator('#conn')).to_contain_text('豆包')
        notify(page, 'panel-enabled')
        if fixture.scans:
            fixture.scans.pop().fulfill(json={'clients': []})
        caption(page)
        frame(page)
        if width > 1140:
            nav = page.locator('.top .stepw').bounding_box()
            assert abs(nav['x']+nav['width']/2-width/2) < 1
        page.click('.top [data-act=drawer]')
        detach(page, '#drawer')
        expect(page.locator('#drawer > [data-resize=e]')).to_be_visible()
        page.click('#drawer [data-act=closeAll]')
        page.click('[data-act=pickdwg]')
        page.click('[data-act=copypaste]')
        expect(page.locator(DIALOG+' #desktop-controls')).to_have_count(1)
        caption(page)
        frame(page)
        detach(page, DIALOG)
        page.click(DIALOG+' [data-p=close]')
        expect(page.locator('body > .window-grips')).to_have_count(1)
        expect(page.locator('body > #desktop-controls')).to_have_count(1)
        assert not fixture.errors, fixture.errors
    finally:
        context.close()


if __name__ == '__main__':
    if not __debug__:
        raise SystemExit('Enable Python assertions to run this test.')
    with sync_playwright() as pw:
        browser = pw.chromium.launch(headless=True)
        try:
            for args in [(780, 1, 'dark'), (1239, 1.25, 'light'), (1600, 2, 'dark')]:
                exercise(browser, *args)
        finally:
            browser.close()
    print('PASS caption, hover, edge commands, corners, modal transfer, maximization, history and docking')
