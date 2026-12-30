"""Authenticated settings test using synthetic intercepted requests only."""
from playwright.sync_api import sync_playwright,expect
from pathlib import Path
import os
web=Path(__file__).resolve().parents[4]/'hub/web'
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
          history.replaceState(null,'','#/settings'); const choices=[{id:'phone-ticker',kind:'Online',name:'Crypto ticker'},{id:'phone-battery',kind:'Local',name:'Battery monitor'},{id:'places',kind:'Hub',name:'Places'}];
          S.me={user:'test',menu:[{id:'places',name:'Places'}],services:[{id:'office',name:'Office',on:true}],apps:[],clip:{enabled:false},dialdeck:{enabled:false},menuMode:{selected:'User',revision:0,choices}};
          window.writes=[];
          window.unraidKeysSection=()=>'';panicButtons=()=>{};
          api=async(m,path,d)=>{
            if(path==='/api/me') return S.me;
            if(path==='/api/sessions') return {sessions:[]};
            if(m==='GET') return null;
            writes.push(path);
            return {selected:d.mode,revision:d.revision+1,choices,hidden:d.mode==='Mobile'?['places','phone-ticker']:d.mode==='Cloud'?['phone-battery']:d.id&&!d.on?[d.id]:[]};
          };
          return pageSettings(document.querySelector('main'),{timers:[]});
        }""")
        modes=p.locator('[data-mode]')
        assert modes.all_text_contents()==['Mobile','Cloud','All','User']
        master=p.get_by_label('Enable crypto ticker')
        shortcut=p.locator('[data-choice=phone-ticker]')
        expect(master).to_have_count(0)
        expect(shortcut).to_have_count(1)
        if not phone:
            modes.nth(0).press('Enter')
            expect(shortcut).not_to_be_checked()
            modes.nth(1).press('Enter')
            expect(shortcut).to_be_checked()
            print('PASS desktop shortcut without a phone master')
            continue
        script=(Path(__file__).parents[1]/'main/assets/ticker-settings.js').read_text()
        def attach(on):
            p.evaluate(script+"('s71hub:ticker-test-',"+str(on).lower()+");")
        p.evaluate("""() => {
          window.events=[];
          navigation.addEventListener('navigate',e=>{
            if(e.destination.url.startsWith('s71hub:ticker-')){
              events.push(e.destination.url);e.preventDefault();
            }
          });
        }""")
        attach(False)
        attach(False)
        expect(master).to_have_count(1)
        expect(master).not_to_be_checked()
        expect(p.locator('[data-svc=office]').locator('../..').locator('..').locator('[data-ticker-master]')).to_have_count(1)
        target=master.locator('..').bounding_box()
        assert min(target['height'],target['width'])>=48
        assert abs(master.bounding_box()['y']-p.locator('[data-ticker-master] b').bounding_box()['y'])<24
        assert modes.first.bounding_box()['y'] < master.bounding_box()['y']
        assert p.evaluate('document.documentElement.scrollWidth<=innerWidth')
        modes.nth(0).tap()
        expect(master).to_be_disabled()
        modes.nth(1).tap()
        expect(master).to_be_enabled()
        expect(master).not_to_be_checked()
        master.evaluate('x=>x.click()')
        assert p.evaluate('events.length')==0
        master.tap()
        assert p.evaluate('events')==['s71hub:ticker-test-on']
        attach(True)
        expect(master).to_be_checked()
        p.locator('[data-modes] summary').tap()
        expect(shortcut).not_to_be_visible()
        p.get_by_role('button',name='Hide shortcut').tap()
        expect(modes.nth(3)).to_have_attribute('aria-pressed','true')
        expect(master).to_be_checked()
        master.tap()
        assert p.evaluate('events.at(-1)')=='s71hub:ticker-test-off'
        attach(False)
        expect(master).to_be_disabled()
        p.get_by_role('button',name='Show shortcut').tap()
        expect(master).to_be_enabled()
        expect(master).not_to_be_checked()
        print('PASS touch, presets, visibility, single master and user activation')
    b.close()
