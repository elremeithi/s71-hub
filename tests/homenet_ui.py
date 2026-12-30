"""Playwright regression for the embedded and desktop #/homenet route. No live API."""
import os
import time
from pathlib import Path
from playwright.sync_api import sync_playwright

assets = Path(__file__).resolve().parents[1] / 'hub/web/assets'
hub = (assets / 'hub.js').read_text()
# Retain the real router, API, page error handler and helpers. Stub the outer shell and timer.
script = hub[:hub.index("  if (kind === 'documents'")] + "}\n" + hub[hub.index("function showPage("):hub.index("const every = (pg,")]
script += """
const roomForKeys=()=>{}, setTitle=()=>{}, renderNav=()=>{};
const every=(pg,ms,fn)=>window.refresh=async()=>{pg.hnAt=0;document.activeElement.blur();await fn()};
S.me={homenet:{enabled:true}};
"""
origin = 'https://fixture.test'
html = '''<meta name="viewport" content="width=device-width,initial-scale=1">
<div class="shell"><main class="content" id="main"></main></div><div id="toast"></div>'''
settings = dict(watch=True, speedMost=100, ups='192.0.2.1:3493')
keys = 'aways hours speeds devices devicesFrom cuts'.split()
now = int(time.time())
stamp = '2026-01-01T00:00:00Z'
full = dict(settings=settings, aways=[], hours=[dict(t=t, ms=10, all=100) for t in (now-7200, now-3600)],
            line=dict(up=True, looked=stamp, ms=12, to=['1.1.1.1:443','9.9.9.9:443']), devicesFrom=['helper'],
            devices=[dict(id=str(i), name='Fixture '+str(i), ips=None, seen=stamp) for i in range(2)],
            speeds=[dict(t=t, down=22, up=10, ms=10) for t in (now-600,now-300)],
            ups=dict(status='OL', clients=['192.0.2.2'], day=[dict(t=t,c=90,l=12) for t in (now-180,now-60)]),
            cuts=[], home='192.0.2.2')
nulls = dict.fromkeys(keys, None)
nulls.update(settings=settings, line=dict(to=None,recent=None), ups=dict(day=None,names=None,clients=None))
empty = {k: [] for k in keys}
empty.update(settings=settings, line=dict(to=[],recent=[]), ups=dict(day=[],clients=[],clientsKnown=False))
missing = dict(settings=settings)

def exercise(browser, width):
    errors, calls = [], []
    data = None

    def serve(route):
        req = route.request
        if req.url == origin + '/':
            return route.fulfill(content_type='text/html', body=html)
        key = (req.method, req.url)
        calls.append(key)
        if key in [('GET', origin+'/api/homenet'), ('PUT', origin+'/api/homenet/settings'),
                    ('POST', origin+'/api/homenet/devices/known')]:
            return route.fulfill(json=data)
        errors.append(key)
        route.abort()

    mobile = width == 360
    page = browser.new_page(viewport=dict(width=width,height=800), is_mobile=mobile, has_touch=mobile)
    page.route('**/*', serve)
    page.set_default_timeout(3000)
    page.on('pageerror', lambda e: errors.append(str(e)))
    page.on('console', lambda m: errors.append(m.text) if m.type == 'error' else None)
    page.goto(origin + '/#/homenet')
    if mobile:
        page.evaluate('document.documentElement.classList.add("in-app")')
    page.add_style_tag(path=assets/'hub.css')
    page.add_script_tag(content=script)
    page.add_script_tag(path=assets/'homenet.js')

    def tab(name):
        page.locator('[data-tab="'+name+'"]').click()

    def check(expected):
        text = page.inner_text('#main')
        assert expected in text and 'undefined' not in text and 'NaN' not in text, (expected,text[:400])
        assert not errors and not page.locator('#toast .bad').count(), (errors, page.inner_text('#toast'))

    for case, data in [('null',nulls), ('empty',empty), ('missing',missing), ('full',full)]:
        page.evaluate("location.hash='#/homenet';route()")
        page.wait_for_selector('#hnBox,.err')
        check('Fine' if case=='full' else 'Unknown')
        if case == 'full':
            text = page.inner_text('#main')
            assert 'Cloudflare and Quad9' in text and '1.1.1.1' in text and '9.9.9.9' in text
            assert 'Google' not in text and '8.8.8.8' not in text
        if case != 'full':
            assert '100 %' not in page.inner_text('#main')
        if os.getenv('HN_SHOTS') and case in ('null','full'):
            page.screenshot(path=Path(os.environ['HN_SHOTS'])/f'home-{width}-{case}.png')
        tab('devices')
        check('Fixture 1' if case=='full' else 'No devices yet' if case=='empty' else 'Device list unavailable')
        tab('ups')
        check('Fine, on mains' if case=='full' else 'Status unavailable')
        tab('internet')
        data = full if case != 'full' else nulls
        page.evaluate('refresh()')
        check('Fine' if data is full else 'Unknown')

    data = full
    page.evaluate('refresh()')
    data = nulls
    page.evaluate("document.querySelector('#hnSay').click()")
    page.wait_for_selector('#toast div')
    check('Unknown')
    data = full
    tab('devices')
    page.evaluate('refresh()')
    data = missing
    page.click('#hnKnow')
    page.wait_for_selector('#hnList .empty')
    check('Device list unavailable')
    data = dict(full, aways=None, ups=dict(status='UNKNOWN', clients=None))
    page.evaluate('refresh()')
    tab('internet')
    check('History unavailable')
    tab('ups')
    check('Status unavailable')
    data = {}
    page.evaluate('refresh()')
    check('Home network status unavailable')
    data = full
    page.evaluate('refresh()')
    check('Fine, on mains')
    assert [m for m,_ in calls if m != 'GET'] == ['PUT','POST']
    print(width,'PASS', len(calls),'fixture requests')
    page.close()

with sync_playwright() as p:
    b = p.chromium.launch(executable_path=os.getenv('TEST_BROWSER'))
    for width in (360,1280):
        exercise(b,width)
    b.close()
