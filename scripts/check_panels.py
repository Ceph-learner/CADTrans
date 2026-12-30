"""Exercise the real local page with its built-in demo and an isolated Chromium profile."""
from pathlib import Path

from playwright.sync_api import expect, sync_playwright

PAGE = Path(__file__).resolve().parents[1] / 'web' / 'index.html'


def box(node):
    r = node.evaluate("el => el.getBoundingClientRect().toJSON()")
    assert r["width"] and r["height"], node
    return tuple(round(r[k]) for k in ('x', 'y', 'width', 'height'))


def near(actual, expected):
    assert len(actual) == len(expected)
    assert all(abs(x - y) <= 1 for x, y in zip(actual, expected)), (actual, expected)


def drag(node, dx, dy, cancel=False):
    pointer = node.page.mouse
    x, y, w, h = box(node)
    x, y = x + w / 2, y + h / 2
    pointer.move(x, y)
    pointer.down()
    try:
        pointer.move(x + dx, y + dy, steps=5)
        if cancel:
            node.page.keyboard.press('Escape')
    finally:
        pointer.up()
    settle(node.page)


def settle(page):
    # A WebView can report the previous compositor frame immediately after input.
    page.evaluate('() => new Promise(done => requestAnimationFrame(() => requestAnimationFrame(done)))')


def touch_drag(node, dx, dy):
    # Use the private Chromium page. Touch initially captures the child grip.
    page = node.page
    x, y, w, h = box(node)
    cdp = page.context.new_cdp_session(page)
    try:
        for step in range(6):
            event = 'touchStart' if not step else 'touchMove'
            point = {'id': 1, 'x': x+w/2+dx*step/5, 'y': y+h/2+dy*step/5}
            cdp.send('Input.dispatchTouchEvent', {'type': event, 'touchPoints': [point]})
        cdp.send('Input.dispatchTouchEvent', {'type': 'touchEnd', 'touchPoints': []})
        settle(page)
    finally:
        cdp.detach()


def inside(panel):
    x, y, w, h = box(panel)
    viewport = panel.page.viewport_size
    assert x >= 0 and y >= 0
    assert x + w <= viewport['width'] + 1 and y + h <= viewport['height'] + 1
    # A grip must not steal clicks from title or bottom action buttons.
    blocked = panel.evaluate("""el => [...el.querySelectorAll(
        ':scope > :is([data-panel-drag], .wzf, .row) button'
    )].filter(button => {
        const r = button.getBoundingClientRect();
        if (!r.width || !r.height) return false;
        return [[r.left+6,r.top+6], [r.right-6,r.top+6],
                [r.left+6,r.bottom-6], [r.right-6,r.bottom-6]]
          .some(([x,y]) => document.elementFromPoint(x,y)?.matches('[data-resize]'));
    }).map(n => n.title || n.textContent)""")
    assert not blocked, blocked


def exercise(page):
    page.goto(PAGE.as_uri())
    page.wait_for_function('S.demo && S.booted')
    page.evaluate("openWizard('connect')")
    guide = page.locator('#wiz .wz')
    split = guide.locator('[data-panel-split]')
    grip = guide.locator('[data-resize=se]')
    title = guide.locator('.wzh b')
    side = guide.locator('.as-side')
    guide.locator('[data-tool=workbuddy]').click()
    expect(guide.locator('[data-resize]')).to_have_count(8)
    settle(page)
    initial = box(guide)
    default_side = box(side)[2]
    inside(guide)
    assert float(split.get_attribute("aria-valuenow")) == default_side
    for direction in ['n', 's', 'e', 'w', 'sw', 'nw', 'ne', 'se']:
        handle = guide.locator(f'[data-resize={direction}]')
        dx = 22 * (('e' in direction) - ('w' in direction))
        dy = 18 * (('s' in direction) - ('n' in direction))
        drag(handle, dx, dy)
        x, y, w, h = initial
        near(box(guide), (x + min(dx, 0), y + min(dy, 0), w + abs(dx), h + abs(dy)))
        drag(handle, -dx, -dy)
        near(box(guide), initial)

    touch_drag(grip, 40, 30)
    near(box(guide)[2:], (initial[2]+40, initial[3]+30))
    touch_drag(grip, -40, -30)
    near(box(guide), initial)
    drag(title, -31, -20)
    drag(grip, 85, 52)
    drag(split, 44, 0)
    split.press('ArrowLeft')
    settle(page)
    wanted = box(guide)
    near(wanted, (initial[0]-31, initial[1]-20, initial[2]+85, initial[3]+52))
    near((box(side)[2],), (default_side+34,))
    drag(grip, -54, -36, cancel=True)
    near(box(guide), wanted)
    guide.locator('[data-tool=codex]').click()
    near(box(guide), wanted)
    near((box(side)[2],), (default_side+34,))
    title.dblclick()
    expect(guide).to_have_attribute('data-panel-max', '')
    inside(guide)
    guide.locator('[data-panel-menu]').click()
    guide.locator('[data-panel-zoom]').click()
    settle(page)
    near(box(guide), wanted)
    guide.locator('[data-act=wclose]').click()
    page.reload()
    page.wait_for_function('S.demo && S.booted')
    page.evaluate("openWizard('connect')")
    expect(split).to_be_visible()
    near(box(guide)[2:], wanted[2:])
    near((box(side)[2],), (default_side+34,))

    page.set_viewport_size({'width': 390, 'height': 525})
    expect(split).to_be_hidden()
    inside(guide)
    page.set_viewport_size({'width': 1300, 'height': 850})
    settle(page)
    expect(split).to_be_visible()
    near(box(guide)[2:], wanted[2:])
    split.dblclick()
    grip.dblclick()
    settle(page)
    near(box(guide), initial)
    near((box(side)[2],), (default_side,))
    guide.locator('[data-act=wclose]').click()

    page.click('[data-act=drawer]')
    settle(page)
    history = page.locator('#drawer')
    before = box(history)
    drag(history.locator('[data-resize=e]'), 74, 0)
    near((box(history)[2],), (before[2]+74,))
    history.locator('[data-act=closeAll]').click()

    page.click('[data-act=settings]')
    sheet = page.locator('#setp .sheet')
    start = box(sheet)
    drag(sheet.locator('[data-resize=se]'), -178, -107)
    adjusted = box(sheet)
    near(adjusted[2:], (start[2]-178, start[3]-107))
    sheet.locator('[data-act=glosearch]').first.click()
    lookup = page.locator('#modal .dlg')
    inside(lookup)
    lookup.locator('[data-panel-menu]').click()
    lookup.locator('[data-panel-zoom]').click()
    lookup.locator('[data-act=closeModal]').click()
    near(box(sheet), adjusted)
    sheet.locator('[data-act=sv][data-v=about]').click()
    inside(sheet)
    sheet.locator('[data-act=resetpanels]').click()
    settle(page)
    near(box(sheet), start)
    sheet.locator('[data-act=closeset]').click()
    page.click('[data-act=drawer]')
    settle(page)
    near((box(history)[2],), (before[2],))


def main():
    if not __debug__:
        raise SystemExit('Enable Python assertions to run this test.')
    with sync_playwright() as pw:
        browser = pw.chromium.launch(headless=True)
        try:
            page = browser.new_page(viewport={'width': 1300, 'height': 850},
                                    device_scale_factor=1.25, has_touch=True, reduced_motion='reduce')
            page.set_default_timeout(4000)
            errors = []
            page.on('pageerror', lambda err: errors.append(str(err)))
            page.route('http**/*', lambda route: route.abort())
            exercise(page)
            assert not errors, errors
        finally:
            browser.close()
    print('PASS panel edges, touch, title, splitter, keyboard, restore, persistence, nested dialogs and reset')


if __name__ == '__main__':
    main()
