"""Render the original vector into Windows and embedded web resources.

Run with Python, Playwright and its Chromium renderer installed. Small sizes
have independently aligned paths so the drawing fold and type stay distinct.
"""
from pathlib import Path
import re
import struct
from playwright.sync_api import sync_playwright

ROOT = Path(__file__).resolve().parents[1]
SIZES = (16, 20, 24, 28, 32, 36, 40, 48, 64, 96, 128, 256)
SMALL = {
    16: (4, 'M2 7Q2 3 6 3H10V5H7Q5 5 5 7V9Q5 11 7 11V13H6Q2 13 2 9Z',
         'M10 3L13 5H10Z', 'M6 6H14V9H11V13H9V9H6Z'),
    20: (4.5, 'M3 9Q3 3 8 3H13V6H8Q6 6 6 9V11Q6 14 8 14H9V17H8Q3 17 3 11Z',
         'M13 3L16 6H13Z', 'M8 8H17V11H14V17H11V11H8Z'),
    24: (5.5, 'M3 10Q3 4 10 4H16V8H10Q7 8 7 11V13Q7 16 10 16H11V20H10Q3 20 3 14Z',
         'M16 4L20 8H16Z', 'M9 10H20V14H17V20H13V14H9Z'),
    32: (7, 'M4 14Q4 5 13 5H21V10H13Q9 10 9 14V18Q9 22 13 22H15V27H13Q4 27 4 18Z',
         'M21 5L26 10H21Z', 'M12 13H27V18H22V27H17V18H12Z'),
}


def draw(source, size):
    if size not in SMALL:
        return source
    radius, c, fold, t = SMALL[size]
    head = source[:source.index('<rect')].replace('0 0 64 64', f'0 0 {size} {size}')
    return (head + f'<rect width="{size}" height="{size}" rx="{radius}" fill="url(#paper)"/>'
            + f'<path fill="#fff" d="{c}"/><path fill="#bab1ff" d="{fold}"/>'
            + f'<path fill="#a8f8eb" d="{t}"/></svg>')


def pack(images):
    header = struct.pack('<HHH', 0, 1, len(images))
    offset = 6 + 16 * len(images)
    for size, data in images.items():
        assert struct.unpack_from('>II', data, 16) == (size, size)
        header += struct.pack('<BBBBHHII', size % 256, size % 256, 0, 0, 1, 32, len(data), offset)
        offset += len(data)
    return header + b''.join(images.values())


def main():
    source = (ROOT / 'branding/app.svg').read_text(encoding='utf8').strip()
    images = {}
    with sync_playwright() as runtime:
        browser = runtime.chromium.launch()
        page = browser.new_page()
        for size in SIZES:
            page.set_viewport_size({'width': size, 'height': size})
            page.set_content('<style>body{margin:0}svg{display:block;width:100%;height:100%}</style>'
                             + draw(source, size))
            images[size] = page.screenshot(omit_background=True)
        browser.close()
    (ROOT / 'app.ico').write_bytes(pack(images))
    (ROOT / 'web/favicon.ico').write_bytes(pack({i: images[i] for i in (16, 20, 24, 32, 48, 64)}))
    (ROOT / 'web/icon.png').write_bytes(images[256])
    guide = ROOT / 'installer/快速上手.html'
    text = guide.read_text(encoding='utf8')
    symbol = re.sub('width="64" height="64"', 'width="32" height="32" aria-hidden="true"', source)
    text, count = re.subn(r'<!--brand-->(.*?)<!--/brand-->',
                          '<!--brand-->' + symbol + '<!--/brand-->', text, flags=re.S)
    assert count == 1, 'guide must contain one brand symbol'
    guide.write_text(text, encoding='utf8', newline='\n')
    print('Icon resources:', list(images))


if __name__ == '__main__':
    main()
