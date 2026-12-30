"""Run with python3 hub/tests/search_groups.py and Playwright. No live requests."""
from pathlib import Path
from playwright.sync_api import sync_playwright, expect
from os import getenv

ASSETS = Path(__file__).resolve().parents[1] / 'web/assets'
FIXTURE = """
const S = {me:{menu:[{id:'homenet',name:'Home network'},{id:'places',name:'Places'}],clip:{enabled:false}}};
const NATIVE={homenet:true,places:true}, homeApp=()=>false, icon=()=>'', currentKey=()=>location.hash.slice(2),
  $=(s,r=document)=>r.querySelector(s), $$=s=>[...document.querySelectorAll(s)],
  esc=s=>String(s).replaceAll('&','&amp;').replaceAll('<','&lt;').replaceAll('"','&quot;');
let requests=[];
window.fetch=async url=>{
  requests.push(url);
  const only=new URL(url,location.href).searchParams.get('part');
  return new Response(new ReadableStream({start(c){
    const emit=o=>c.enqueue(new TextEncoder().encode(JSON.stringify(o)+'\\n'));
    emit({parts:['notes','places','files'].map(id=>({id,name:id}))});
    const hit=id=>emit({id,near:id==='files',hits:[{name:'Result '+id,go:'#/'+id+'/fixture'}],all:3});
    if(only){hit(only);c.close();return;}
    hit('notes');
    window.finishStream=()=>{hit('places');hit('files');c.close()};
  }}));
};
"""
with sync_playwright() as pw:
    browser = pw.chromium.launch(executable_path=getenv('CHROMIUM'))
    for mobile in (False, True):
        page = browser.new_page(viewport={'width':360 if mobile else 1280,'height':780},has_touch=mobile)
        page.set_default_timeout(4000)
        page.route('**/*',lambda r:r.fulfill(content_type='text/html',body='<div id="dlg"></div><main class="page"></main>'))
        page.goto('https://fixture.invalid/')
        page.add_style_tag(path=str(ASSETS/'hub.css'))
        page.add_script_tag(content=FIXTURE)
        page.add_script_tag(path=str(ASSETS/'search.js'))
        if mobile:
            page.evaluate("document.documentElement.classList.add('in-app');Search.open()")
            assert page.evaluate('location.hash')=='#/search'
            page.evaluate("pageSearch($('.page'),{})")
        else:
            page.keyboard.press('Control+k')
        field=page.get_by_role('searchbox')
        field.fill('battery')
        expect(page.locator('[data-part=notes]')).to_have_count(1)
        expect(page.locator('[data-part=own] h3')).to_have_text('In RaidPilot')
        expect(page.locator('[data-part=own] .sr-s').last).to_have_text('Services & apps › Home network')
        page.keyboard.press('ArrowUp')
        notes = page.locator('[data-part=notes] .sr-hit')
        notes.focus()
        notes.dispatch_event('pointerdown', {'isPrimary': True})
        page.evaluate('finishStream()')
        page.evaluate("new Promise(resolve => requestAnimationFrame(() => resolve()))")
        expect(page.locator('.sr-part')).to_have_count(2)
        notes.dispatch_event('pointercancel', {'isPrimary': True})
        expect(page.locator('.sr-part')).to_have_count(4)
        assert page.locator('.sr-part').evaluate_all('a=>a.map(s=>s.dataset.part)')==['own','files','places','notes']
        expect(notes).to_be_focused()
        expect(page.locator('.sr-row.on')).to_contain_text('Result notes')
        page.locator('[data-only=places]').click()
        expect(page.locator('.sr-part')).to_have_count(1)
        expect(page.locator('.sr-part')).to_have_attribute('data-part','places')
        page.locator('[data-back]').click()
        expect(page.locator('[data-part=own]')).to_have_count(1)
        field.fill('الإعدادات')
        assert page.locator('[data-part=own] .sr-hit').count()>6
        field.fill('settings passkeys')
        expect(page.locator('.sr-hit').first).to_have_attribute('href','#/settings')
        expect(page.locator('.sr-s').first).to_have_text('Settings')
        assert page.evaluate("S.me.person=true;srOwn('passkeys').length") == 0
        page.evaluate('S.me.person=false')
        field.fill('بَطّارية')
        expect(page.locator('.sr-hit').first).to_have_attribute('href','#/homenet/ups')
        if mobile:
            page.locator('.sr-hit').first.tap()
        else:
            page.keyboard.press('Enter')
        assert page.evaluate('location.hash')=='#/homenet/ups'
        assert page.evaluate("requests.every(u=>u.startsWith('/api/search?q='))")
        page.close()
        print('PASS', 'in-app touch' if mobile else 'desktop keyboard')
    browser.close()
