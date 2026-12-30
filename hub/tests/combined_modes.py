"""Run through TestMenuModeBrowser with the loopback fixture only."""
import sys,os
from pathlib import Path
from playwright.sync_api import sync_playwright,expect
base=sys.argv[1]
assert base.startswith('http://127.0.0.1:')
web=Path(__file__).resolve().parents[1]/'web'
with sync_playwright() as pw:
    browser=pw.chromium.launch(executable_path=os.environ.get("CHROMIUM"))
    for phone in [False,True]:
        p=browser.new_page(viewport={'width':360 if phone else 1280,'height':800},has_touch=phone)
        p.set_default_timeout(3300)
        def mock(r):
            url=r.request.url
            if url==base+'/':return r.fulfill(content_type='text/html',body=(web/'index.html').read_text().split('<script src=')[0])
            if url in [base+x for x in ['/fixture','/api/menu-mode','/api/services/office','/api/pihole/dynamic']]:return r.continue_()
            r.fulfill(status=503)
        p.route('**/*',mock)
        p.goto(base+'/')
        p.add_style_tag(path=str(web/'assets/hub.css'))
        for js in ['search','menu-modes','market-news','domain-policy','hub']:
            p.add_script_tag(path=str(web/'assets'/f'{js}.js'))
        p.locator('#main .err').wait_for(state='attached')
        p.evaluate("""() => {
          const real=api;
          window.unraidKeysSection=()=>'';panicButtons=()=>{};
          api=async (m,path,d)=>{
            if(path==='/api/me')return real('GET','/fixture');
            if(path==='/api/sessions')return {sessions:[]};
            if(m==='GET')return null;
            return real(m,path,d);
          };
          return pageSettings(document.querySelector('main'),{timers:[]});
        }""")
        def press(mode):
            btn=p.locator('[data-mode='+mode+']')
            if phone:btn.tap()
            else:btn.press('Enter')
            if p.locator('[data-ok]').count():p.locator('[data-ok]').click()
            expect(btn).to_have_attribute('aria-pressed','true')
        office=p.locator('[data-svc=office]')
        baseline=p.evaluate("Array.from(document.querySelectorAll('[data-svc]')).filter(c=>!S.me.menuMode.managed.includes(c.dataset.svc)).map(c=>c.checked)")
        press('Mobile')
        expect(office).not_to_be_checked()
        expect(p.locator('[data-go=marketnews]')).to_have_count(0)
        press('Cloud')
        expect(office).to_be_checked()
        expect(p.locator('[data-go=marketnews]')).to_have_count(1)
        assert p.evaluate("Array.from(document.querySelectorAll('[data-svc]')).filter(c=>!S.me.menuMode.managed.includes(c.dataset.svc)).map(c=>c.checked)")==baseline
        office.evaluate('c=>c.click()')
        expect(p.locator('[data-mode=User]')).to_have_attribute('aria-pressed','true')
        press('All')
        expect(office).to_be_checked()
        press('User')
        expect(office).not_to_be_checked()
        print('PASS', 'touch' if phone else 'desktop')
        p.close()
    browser.close()
