"""Synthetic browser gestures through the real sidebar, with external traffic blocked."""
from pathlib import Path
import os
from playwright.sync_api import sync_playwright

assets=Path(__file__).resolve().parents[1]/'hub/web/assets'
source=(assets/'hub.js').read_text()
script=source[:source.index('function route()')]
script+=source[source.index('const currentKey ='):source.index('async function saveOrder(')]
script+=(assets/'menu-modes.js').read_text()
script+="""
function panicButtons(){}
function dragOrder(){}
const Search={open() {window.opened=true}};
S.me={user:"fixture", assistant:{on:true},clip:{enabled:true},
    menu:[{id:"office",name:"Office"},{id:"example",name:"Example"}],
    apps:[{id:"example",state:"running"}]};
renderNav();
"""
with sync_playwright() as pw:
    browser=pw.chromium.launch(executable_path=os.environ.get('TEST_BROWSER'))
    for width in (1280,360):
        p=browser.new_page(viewport={'width':width,'height':840},has_touch=width==360)
        errors=[]
        p.on('pageerror',lambda e:errors.append(str(e)))
        p.set_default_timeout(3000)
        p.route('**/*',lambda r:r.fulfill(content_type='text/html',body='<meta name="viewport" content="width=device-width,initial-scale=1"><nav id="side" class="side"></nav><div id="dlg"></div><div id="toast"></div>') if r.request.is_navigation_request() else r.abort())
        p.goto('https://fixture.invalid/?secret=synthetic#/home')
        p.add_style_tag(path=assets/'hub.css')
        p.add_script_tag(content=script)
        p.evaluate("document.body.classList.add('menu-open')")
        assert not errors,errors
        for button in p.locator('#side [data-go], #navSearch').all():
            route=button.get_attribute('data-go') or 'search'
            button.dispatch_event('contextmenu',dict(button=2))
            assert p.locator('[data-destination]').get_attribute('href')=='https://fixture.invalid/#/'+route
            p.get_by_text('Cancel',exact=True).click()
        dest=p.locator('[data-go="office"]')
        dest.scroll_into_view_if_needed()
        box=dest.bounding_box()
        x,y=box['x']+box['width']/2,box['y']+box['height']/2
        if width==360:
            touch=p.context.new_cdp_session(p)
            touch.send('Input.dispatchTouchEvent',{'type':'touchStart','touchPoints':[dict(x=x,y=y)]})
        else:
            p.mouse.move(x,y)
            p.mouse.down()
        p.locator('[data-menu-target]').wait_for()
        dest.dispatch_event('contextmenu',dict(button=2))
        if width==360:touch.send('Input.dispatchTouchEvent',{'type':'touchEnd','touchPoints':[]})
        else:p.mouse.up()
        assert p.locator('[role=dialog]').count()==1 and p.url.endswith('#/home')
        p.get_by_text('Cancel',exact=True).click()
        dest.press('Shift+F10')
        assert p.locator('[role=dialog]').count()==1
        p.locator('[data-menu-target]').click()
        assert p.url=='https://fixture.invalid/#/office'
        normal=p.locator('[data-go="settings"]')
        normal.tap() if width==360 else normal.click()
        assert p.url.endswith('#/settings')
        dest.dispatch_event('pointerdown',dict(button=0,isPrimary=True))
        dest.dispatch_event('pointercancel')
        p.wait_for_timeout(600)
        assert not p.locator('[role=dialog]').count()
        p.evaluate("S.me.apps[0].state='stopped'; S.me.person=true; S.me.menuMode={hidden:['office']};renderNav()")
        assert not dest.count() and not p.locator('[data-go="logs"]').count()
        p.locator('[data-go="app/example"]').dispatch_event('contextmenu',dict(button=2))
        assert not p.locator('[role=dialog]').count()
        p.evaluate("S.editing=true;renderNav()")
        dest.dispatch_event('contextmenu',dict(button=2))
        assert not p.locator('[role=dialog]').count()
        assert not errors,errors
        print('PASS',width,'sidebar destination links, hold, context menu, keyboard, tap, cancel, permissions, edit mode')
        p.close()
    browser.close()
