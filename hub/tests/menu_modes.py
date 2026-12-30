"""Authenticated settings test using synthetic intercepted requests only."""
from playwright.sync_api import sync_playwright,expect
from pathlib import Path
import os
web=Path(__file__).resolve().parents[1]/'web'
with sync_playwright() as pw:
    b=pw.chromium.launch(executable_path=os.getenv('CHROMIUM'))
    for phone in (False,True):
        p=b.new_page(viewport={'width':360 if phone else 1250,'height':800},has_touch=phone)
        p.set_default_timeout(3000)
        p.route('**/*',lambda r:r.fulfill(content_type='text/html',body=(web/'index.html').read_text().split('<script src=')[0]) if r.request.url=='https://fixture.invalid/' else r.fulfill(status=503))
        p.goto('https://fixture.invalid/')
        p.add_style_tag(path=str(web/'assets/hub.css'))
        for js in ['menu-modes','hub']:p.add_script_tag(path=str(web/'assets'/f'{js}.js'))
        p.locator('#main .err').wait_for(state='attached')
        p.evaluate("""() => {
          const choices=[{id:'phone-battery',kind:'Local',name:'Battery monitor'},{id:'places',kind:'Hub',name:'Places'}];
          S.me={user:'test',menu:[{id:'places',name:'Places'}],services:[],apps:[],clip:{enabled:false},dialdeck:{enabled:false},menuMode:{selected:'User',revision:0,choices}};
          window.writes=[];
          window.unraidKeysSection=()=>'';panicButtons=()=>{};
          api=async(m,path,d)=>{
            if(path==='/api/me') return S.me;
            if(path==='/api/sessions') return {sessions:[]};
            if(m==='GET') return null;
            writes.push(path);
            return {selected:d.mode,revision:d.revision+1,choices,hidden:d.mode==='Mobile'?['places']:d.mode==='Cloud'?['phone-battery']:d.id?[d.id]:[]};
          };
          return pageSettings(document.querySelector('main'),{timers:[]});
        }""")
        buttons=p.locator('[data-mode]')
        assert buttons.all_text_contents()==['Mobile','Cloud','All','User']
        for i in range(4):
            button=buttons.nth(i)
            assert button.bounding_box()['height']>=55
            if phone:button.tap()
            else:button.press('Enter')
            expect(button).to_have_attribute('aria-pressed','true')
            expect(p.locator('[data-go=places]')).to_have_count(0 if i==0 else 1)
        buttons.nth(2).click()
        p.locator('[data-modes] summary').click()
        p.locator('[data-choice=places]').evaluate('el=>el.click()')
        expect(buttons.nth(3)).to_have_attribute('aria-pressed','true')
        assert p.evaluate("writes.length===6&&writes.every(p=>p==='/api/menu-mode')")
        print('PASS','mobile' if phone else 'desktop')
        p.close()
    b.close()
