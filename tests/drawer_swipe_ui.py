"""Exercise the real mobile menu handlers without a hub or an Android bridge."""
import os
from pathlib import Path
from playwright.sync_api import sync_playwright

root=Path(__file__).resolve().parents[1]
hub=(root/'hub/web/assets/hub.js').read_text()
script=hub[hub.index('function drawerSurface('):hub.index('// ---------------------------------------------------------------- boot')]
# Run the same hit-test predicate shipped in the APK against the actual DOM.
assert script.startswith((root/'android/app/src/main/assets/drawer-surface.js').read_text().strip())
script+="\nconst $=s=>document.querySelector(s);\n"+hub[hub.index("  $('#menuBtn').onclick"):hub.index('  // Tables turn into cards')]
html="""<!doctype html><meta name="viewport" content="width=device-width, initial-scale=1">
<div class="shell"><button id="menuBtn">Menu</button><button id="findBtn">Search</button>
<nav id="side" class="side">Drawer</nav><main class="content"><div class="page" style="padding:0">
<div id="surface" style="min-height:1500px"></div></div></main></div>"""

with sync_playwright() as pw:
    browser=pw.chromium.launch(executable_path=os.environ['TEST_BROWSER'])
    for width in [320,412,820,1200]:
        page=browser.new_page(is_mobile=True,has_touch=True,viewport=dict(width=width,height=720))
        page.route('**/*',lambda r:r.abort())
        page.set_content(html)
        page.add_style_tag(path=str(root/'hub/web/assets/hub.css'))
        page.add_script_tag(content=script)
        cd=page.context.new_cdp_session(page)
        def opened():
            return page.evaluate("document.body.classList.contains('menu-open')")
        def touch(points,cancel=False):
            for i,(x,y) in enumerate(points):
                cd.send('Input.dispatchTouchEvent',dict(type='touchMove' if i else 'touchStart',touchPoints=[dict(x=x,y=y)]))
                page.wait_for_timeout(20)
            cd.send('Input.dispatchTouchEvent',dict(type='touchCancel' if cancel else 'touchEnd',touchPoints=[]))
        def swipe(x=6,cancel=False):
            touch([(x,220),(x+40,223),(x+95,230)],cancel)
        page.mouse.move(5,220);page.mouse.down();page.mouse.move(140,220);page.mouse.up()
        assert not opened()
        swipe(65);assert not opened()
        swipe(cancel=True);assert not opened()
        touch([(6,220),(16,285),(115,300)]);assert not opened()
        touch([(6,220),(40,220)]);assert not opened()
        for element in ['<canvas></canvas>','<input type="range">','<div contenteditable="true"></div>',
                        '<div class="leaflet-container"></div>','<textarea></textarea>','<button></button>',
                        '<div style="overflow-x:auto"><div style="width:1900px;height:100%"></div></div>']:
            page.evaluate("""s=>{const box=document.querySelector('#surface');box.innerHTML=s;
              Object.assign(box.firstChild.style,{position:'fixed',left:0,top:'160px',width:'180px',height:'130px'})}""",element)
            assert not page.evaluate('drawerSurface(document.elementFromPoint(6,220))'),element
            swipe();assert not opened(),element
            page.evaluate("document.activeElement.blur();window.getSelection().removeAllRanges()")
        page.evaluate("document.querySelector('#surface').replaceChildren()")
        swipe()
        assert opened()==(width<=860),width
        if width<=860:
            page.wait_for_timeout(230)
            assert page.locator('#side').is_visible()
            touch([(165,240),(75,245),(15,248)])
            assert not opened()
        page.close()
        print('PASS mobile menu and mouse',width)
    browser.close()
