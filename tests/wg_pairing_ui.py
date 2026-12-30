"""Offline pairing UI. All network, QR and clipboard data are synthetic."""
import os
from pathlib import Path
from playwright.sync_api import sync_playwright

assets = Path(__file__).resolve().parents[1] / 'hub/web/assets'
source = (assets/'hub.js').read_text()
js = source[:source.index('// ---------------------------------------------------------------- state & routing')]
js += """
const S={me:{pihole:{enabled:true}}};
function showPage(key,render){return render(document.querySelector('main'),{});}
function every(){}
"""
js += source[source.index('function route()'):source.index('const currentKey =')]
js += source[source.index('async function pagePihole('):]
ini = '[Interface]\nAddress = 192.0.2.9/32\nPrivateKey = fixture-invalid\n\n[Peer]\nEndpoint = example.invalid:51820\n'
peer = dict(id='fixture',name='x270',ip='192.0.2.9')
config = dict(**peer,config=ini,file='x270.conf',qr='data:image/svg+xml,%3Csvg xmlns="http://www.w3.org/2000/svg"/%3E'.replace('"','%22'))
with sync_playwright() as pw:
    browser=pw.chromium.launch(executable_path=os.getenv('TEST_BROWSER'))
    for width,scheme in [(1280,'https'),(360,'https'),(1024,'http')]:
        p=browser.new_page(viewport={'width':width,'height':800},has_touch=width==360,accept_downloads=True)
        p.set_default_timeout(3500)
        blocked=[]
        mode='ok'
        def fixture(route):
            req=route.request
            path=req.url.split('fixture.invalid')[-1]
            if path=='/':
                return route.fulfill(content_type='text/html',body='<meta name="viewport" content="width=device-width,initial-scale=1"><main></main><div id="dlg"></div><div id="toast"></div>')
            if path=='/api/pihole':
                return route.fulfill(json={'url':'https://fixture.invalid'})
            if path=='/api/phones' and req.method=='GET':
                return route.fulfill(json={'phones':[peer],'endpoint':'example.invalid','listenPort':51820})
            if (path,req.method) in [('/api/phones/fixture/config','GET'),('/api/phones','POST'),('/api/phones/fixture','PUT')] and req.headers.get('x-s71')=='1':
                if mode=='deny':return route.fulfill(status=403,json={'error':'forbidden'})
                return route.fulfill(json=config if mode=='ok' else dict(config,config=''))
            blocked.append(req.method)
            route.abort()
        p.route('**/*',fixture)
        p.goto(scheme+'://fixture.invalid/#/pihole/phones')
        p.add_style_tag(path=assets/'hub.css')
        p.add_script_tag(content=js)
        p.evaluate("""() => {
          window.writes=[];window.strategy='api';
          Object.defineProperty(navigator,'clipboard',{value:{writeText:async t=>{
            if(strategy!=='api')throw Error('blocked');writes.push(t)
          }}});
          document.execCommand=cmd=>{
            if(cmd!=='copy'||strategy!=='legacy')return false;
            writes.push(document.activeElement.value);return true;
          };
          return route();
        }""")
        p.locator('[data-tab=phones]').click()
        p.locator('[data-qr]').click()
        p.get_by_alt_text('WireGuard QR code').click()
        assert p.locator('[data-tab=phones]').inner_text()=='Devices (1)'
        assert p.locator('#wgAdd').inner_text()=='Add a device'
        assert p.url.endswith('#/pihole/phones')
        assert p.evaluate('writes.length')==0
        p.wait_for_timeout(1200) # original bug revoked URL 1s after any dialog click
        d=p.get_by_role('dialog')
        copy=d.get_by_role('button',name='Copy configuration')
        assert d.locator('[data-manual]').is_hidden()
        copy.evaluate("x=>x.click()")
        assert p.evaluate('writes.length')==0
        if scheme=='http':
            p.evaluate("""() => {
                window.strategy='legacy';
                Object.defineProperty(navigator.clipboard,'writeText',{value:async()=>writes.push('wrong-path')});
            }""")
        if width==360:copy.tap()
        else:copy.click()
        assert p.evaluate('writes')==[ini]
        assert 'Configuration copied' in d.get_by_role('status').inner_text()
        assert d.locator('textarea').count()==0
        assert d.evaluate('x=>x.scrollWidth<=x.clientWidth')
        for attempt in range(2):
            with p.expect_download() as dl:
                d.get_by_text('Download settings file').click()
            if attempt:p.keyboard.press('Escape')
            assert dl.value.suggested_filename=='x270.conf'
            assert dl.value.path().read_bytes()==ini.encode()
        assert d.count()==0
        p.locator('#wgAdd').click()
        d.get_by_text('Add a device').wait_for()
        d.locator('#wgName').fill('x270')
        d.locator('#wgMake').click()
        copy.wait_for()
        p.evaluate("strategy='legacy'")
        copy.click()
        assert p.evaluate('writes')==[ini,ini]
        assert d.locator('textarea').count()==0
        d.get_by_text('Done').click()
        p.locator('[data-mode]').select_option('all')
        copy.wait_for()
        p.evaluate("strategy='deny'")
        copy.click()
        assert d.locator('textarea').count()==0
        assert 'unavailable' in d.get_by_role('status').inner_text()
        d.locator('[data-manual]').click()
        assert d.locator('textarea').input_value()==ini
        assert d.evaluate('x=>x.scrollWidth<=x.clientWidth')
        d.locator('[data-manual]').click()
        assert d.locator('textarea').count()==0
        d.get_by_text('Done').click()
        for mode,err in [('deny','Cannot load'),('empty','Configuration unavailable')]:
            p.locator('[data-qr]').click()
            p.get_by_text(err,exact=False).wait_for()
            assert d.count()==0
        assert p.evaluate('writes.length')==2 and not blocked
        p.close()
        print('PASS', width,scheme, 'route, labels, copy, downloads, add, edit, manual, denied, empty')
    browser.close()
