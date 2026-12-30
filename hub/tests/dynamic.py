"""Isolated desktop and Android WebView-sized test. No upstream requests."""
from playwright.sync_api import sync_playwright,expect
from pathlib import Path
import os
web=Path(__file__).resolve().parents[1]/'web'
with sync_playwright() as pw:
    b=pw.chromium.launch(executable_path=os.getenv('CHROMIUM'))
    for phone in (False,True):
        p=b.new_page(viewport={'width':360 if phone else 1250,'height':800},has_touch=phone)
        p.set_default_timeout(3500)
        def handle(r):
            if r.request.url=='https://fixture.invalid/':
                r.fulfill(content_type='text/html',body=(web/'index.html').read_text().split('<script src=')[0])
            else:r.fulfill(status=503)
        p.route('**/*',handle)
        p.goto('https://fixture.invalid/')
        p.add_style_tag(path=str(web/'assets/hub.css'))
        for js in ['domain-policy','hub']:p.add_script_tag(path=str(web/'assets'/f'{js}.js'))
        p.locator("#main .err").wait_for(state="attached")
        p.evaluate("""() => {
          S.me={menu:[],apps:[],clip:{enabled:false},pihole:{enabled:true}};
          window.requests=[];
          const policy={Version:1,Preview:[{Domain:'pixel.example.com',Sources:5},{Domain:'signin.example.com',Sources:6}]};
          api=async (m,path,x)=>{requests.push(path); if(x?.Action==='ai')policy.AI=x.Confirm;return {ready:false,policy}};
          return pagePihole(document.querySelector('main'),{},'dynamic');
        }""")
        expect(p.locator('[name=domain]')).to_have_count(2)
        expect(p.locator('[data-op=enable]')).to_be_disabled()
        expect(p.locator('[data-op=auto]')).to_be_disabled()
        expect(p.locator('[name=rank]')).not_to_be_checked()
        toggle=p.locator('[name=rank]')
        if phone:toggle.tap()
        else:toggle.click()
        expect(p.locator('main')).to_contain_text('AI estimate · Security')
        toggle.uncheck()
        expect(p.locator('main')).not_to_contain_text('AI estimate · Security')
        assert p.evaluate("requests.length===3 && requests.every(v=>v==='/api/pihole/dynamic')")
        print('PASS', 'touch' if phone else 'desktop')
        p.close()
    b.close()
