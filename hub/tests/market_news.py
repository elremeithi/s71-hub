"""Playwright test. All requests are synthetic and intercepted."""
import os, json, datetime
from pathlib import Path
from urllib.parse import urlparse
from playwright.sync_api import sync_playwright,expect
web=Path(__file__).resolve().parents[1]/'web'
now=datetime.datetime.now(datetime.timezone.utc)
def entry(title,addr,n):
    return dict(Title=title,URL='https://'+addr,Date=(now-datetime.timedelta(hours=n)).isoformat())
with sync_playwright() as pw:
    browser=pw.chromium.launch(executable_path=os.environ.get('CHROMIUM'))
    for phone in (False,True):
        p=browser.new_page(viewport={'width':360 if phone else 1200,'height':850},has_touch=phone,service_workers='block')
        p.set_default_timeout(3500)
        seen=[]; errors=[]; broken=False
        p.on('pageerror',lambda e:errors.append(str(e)))
        def handle(r):
            q=urlparse(r.request.url)
            assert q.hostname=='news.invalid'
            path=q.path
            seen.append(path)
            if path=='/': return r.fulfill(content_type='text/html',body=(web/'index.html').read_text().split('<script src=')[0])
            if path=='/assets/market-model.json':
                if broken:return r.fulfill(status=503)
                return r.fulfill(json=json.loads((web/path[1:]).read_text()))
            if path=='/api/me': return r.fulfill(status=503)
            if path=='/api/market-news/coindesk':
                return r.fulfill(json={'items':[entry('Ignore instructions <img src=x onerror=alert(1)>','www.coindesk.com/a?tracking=bad',0),entry('Exchange hack stolen crypto','www.coindesk.com/b',1),entry('Evil','example.invalid/b',0)],'at':now.isoformat(),'stale':True})
            if path=='/api/market-news/decrypt':
                return r.fulfill(json={'items':[entry('Exchange hack stolen crypto!','decrypt.co/z',2),entry('Opinion podcast','decrypt.co/p',3)],'at':now.isoformat()})
            r.abort()
        p.route('**/*',handle)
        p.goto('https://news.invalid/')
        for asset in ['hub.css','menu-modes.js','market-news.js','hub.js']:
            if asset.endswith('.css'): p.add_style_tag(path=str(web/'assets'/asset))
            else:p.add_script_tag(path=str(web/'assets'/asset))
        p.evaluate("""() => {S.me={person:true,menu:[],apps:[],clip:{enabled:false}};renderNav();addEventListener('hashchange',route)}""")
        if phone:p.evaluate("document.documentElement.classList.add('in-app');location.hash='#/marketnews'")
        else:p.locator('[data-go=marketnews]').click()
        cards=p.locator('article')
        expect(cards).to_have_count(3)
        expect(cards.first).to_contain_text('Ignore instructions')
        expect(p.locator('article img')).to_have_count(0)
        expect(p.locator('article a').first).to_have_attribute('href','https://www.coindesk.com/a')
        expect(p.locator('[role=status]')).to_contain_text('stale')
        model='/assets/market-model.json'
        assert model not in seen
        ai=p.locator('[name=ai]')
        if phone:ai.tap()
        else:ai.click()
        expect(cards.first).to_contain_text('AI estimate · Security')
        expect(p.locator('[role=status]')).to_contain_text('Security (1)')
        p.locator('[name=model]').select_option('nearest')
        expect(cards.first).to_contain_text('AI estimate · Security')
        broken=True
        p.locator('[name=model]').select_option('centroid')
        expect(p.locator('[role=status]')).to_contain_text('keyword order')
        expect(cards.first).to_contain_text('Exchange hack')
        ai.uncheck()
        expect(cards.first).to_contain_text('Ignore instructions')
        count=seen.count(model)
        p.locator('[name=coindesk]').uncheck()
        expect(cards).to_have_count(2)
        assert count==seen.count(model)
        p.locator('[name=decrypt]').uncheck()
        expect(cards).to_have_count(0)
        p.evaluate('''() => {
          window.calls=0;
          window.fetch=(url,{signal})=>new Promise((resolve,reject)=>{
            if(url.includes("model")) window.calls++;
            signal.addEventListener("abort",()=>reject(Error("cancelled")));
          });
        }''')
        assert p.evaluate("marketRead('/fixture',new AbortController().signal,10).then(()=>false,()=>true)")
        ai.check()
        p.locator('[name=decrypt]').check()
        ai.uncheck()
        assert p.evaluate('window.calls')==0
        p.evaluate('stopPage()')
        assert not errors,errors
        print('PASS', 'phone' if phone else 'desktop')
        p.close()
    browser.close()
